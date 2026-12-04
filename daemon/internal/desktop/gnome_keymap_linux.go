package desktop

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

// Typing what the desktop's keyboard has no key for.
//
// Mutter types a character only if the layout in use has a key for it
// (gnome.go, Key). A viewer's keyboard is another keyboard: a phone set to
// English (India) has ₹, the desktop set to English (US) has not, and the ₹
// was dropped.
//
// Since GNOME 50 a remote session may give the desktop a keymap of its own
// (SetKeymap). The one given here is the session's own keymap, read from the
// compositor as any Wayland program may read it (wlkeymap_linux.go), with
// keys added that no keyboard has, one for every character that was needed
// and missing. Those keys are then pressed by their number. Every key of a
// real keyboard keeps its meaning, so whoever sits at the computer notices
// nothing; and when the last viewer has left, the session gets its own keymap
// back.
//
// Limits: programs that still run through X11 (XWayland) only know keys up
// to number 255 and do not see the added ones. Before GNOME 50 there is no
// SetKeymap, and things are as they were.

// keyOverlay is the keys added to the session's keymap, and their state.
type keyOverlay struct {
	base    string         // the session's own keymap, as text
	free    []int          // key numbers that keymap gives no meaning to, the preferred first
	codes   map[uint32]int // character (keysym) to the number of the key that was added for it
	recent  []uint32       // the same characters, the one used longest ago first
	held    map[uint32]int // keys that are down, by the character that pressed them
	applied bool           // the session has our keymap
	off     bool           // it does not work here: not tried again
}

// The key numbers that may be used for added keys: ones Mutter accepts from a
// remote session (it takes key codes 1 to 248, 352 to 542 and 560 to 613 of
// the Linux input layer; XKB numbers are 8 higher), beyond what a keyboard
// has. Many of them are keys of laptops, remote controls and phones and mean
// something in the session's keymap (a laptop's touchpad switch is one):
// only those that mean nothing there are used (freeKeycodes).
var spareKeycodes = func() []int {
	var out []int
	for c := 568; c <= 621; c++ {
		out = append(out, c)
	}
	for c := 550; c >= 360; c-- {
		out = append(out, c)
	}
	return out
}()

// freeKeycodes lists the spare key numbers to which the keymap gives no meaning.
func freeKeycodes(base string) []int {
	kc := strings.Index(base, "xkb_keycodes")
	sy := strings.Index(base, "xkb_symbols")
	if kc < 0 || sy < kc {
		return nil
	}
	nameOf := map[int]string{}
	for _, m := range reKeycodeLine.FindAllStringSubmatch(base[kc:sy], -1) {
		n, _ := strconv.Atoi(m[2])
		nameOf[n] = m[1]
	}
	meaning := map[string]bool{}
	for _, m := range reSymbolsKey.FindAllStringSubmatch(base[sy:], -1) {
		meaning[m[1]] = true
	}
	var out []int
	for _, c := range spareKeycodes {
		if name, named := nameOf[c]; !named || !meaning[name] {
			out = append(out, c)
		}
	}
	return out
}

// outsideLayout says whether a keysym is a character that a keyboard layout
// may well lack. Plain ASCII is on every layout a desktop is used with, and
// keys that are not characters (arrows, F-keys, modifiers, media keys) are
// keys of the keyboard itself: those go the ordinary way.
func outsideLayout(sym uint32) bool {
	switch {
	case sym < 0xa0:
		return false
	case sym >= 0xfd00 && sym <= 0xffff: // function keys, modifiers, the number pad, dead keys
		return false
	case sym == 0xffffff: // VoidSymbol
		return false
	case sym >= 0x1008fe00 && sym <= 0x1008ffff: // XF86 keys
		return false
	case sym >= 0x01000000:
		return sym >= 0x010000a0 && sym <= 0x0110ffff
	}
	return true // Latin-1 beyond ASCII, and the older names of other scripts
}

// keysymText writes a keysym the way a keymap's text takes it.
func keysymText(sym uint32) string {
	if sym >= 0x01000100 && sym <= 0x0110ffff {
		return fmt.Sprintf("U%04X", sym-0x01000000)
	}
	return fmt.Sprintf("0x%x", sym)
}

var (
	reKeycodeLine = regexp.MustCompile(`(?m)^\s*<([^>\s]{1,4})>\s*=\s*(\d+)\s*;`)
	reMaximum     = regexp.MustCompile(`maximum\s*=\s*(\d+)\s*;`)
	reGroupName   = regexp.MustCompile(`name\[(?:Group)?(\d+)\]\s*=\s*"([^"]*)"`)
	reSymbolsKey  = regexp.MustCompile(`(?m)^\s*key\s+<([^>\s]{1,4})>`)
)

// withExtraKeys returns the keymap with a key added for each character of
// extra, at the key number given for it. base is a keymap as a compositor
// writes it out: its four parts in order, each closed by "};" on a line of
// its own.
func withExtraKeys(base string, extra map[uint32]int) (string, error) {
	kc := strings.Index(base, "xkb_keycodes")
	sy := strings.Index(base, "xkb_symbols")
	if kc < 0 || sy < kc {
		return "", errors.New("the session's keymap is not in the form expected")
	}
	kcEnd := strings.Index(base[kc:], "\n};")
	end := strings.LastIndex(base, "\n};")
	if kcEnd < 0 || end < sy {
		return "", errors.New("the session's keymap is not in the form expected")
	}
	kcEnd += kc
	syEnd := strings.LastIndex(base[:end], "\n};")
	if syEnd < sy || kcEnd > sy {
		return "", errors.New("the session's keymap is not in the form expected")
	}
	keycodes, symbols := base[kc:kcEnd], base[sy:syEnd]

	nameOf := map[int]string{}
	taken := map[string]bool{}
	for _, m := range reKeycodeLine.FindAllStringSubmatch(keycodes, -1) {
		n, _ := strconv.Atoi(m[2])
		nameOf[n] = m[1]
		taken[m[1]] = true
	}
	syms := make([]uint32, 0, len(extra))
	highest := 0
	for sym, code := range extra {
		syms = append(syms, sym)
		highest = max(highest, code)
	}
	sort.Slice(syms, func(i, j int) bool { return extra[syms[i]] < extra[syms[j]] })

	var newCodes, newSyms strings.Builder
	for _, sym := range syms {
		code := extra[sym]
		name, known := nameOf[code]
		if known {
			// The key has a name already, and perhaps a meaning (a key of a remote control): ours replaces it.
			re := regexp.MustCompile(`(?s)\n[ \t]*key\s+<` + regexp.QuoteMeta(name) + `>\s*\{.*?\};`)
			if loc := re.FindStringIndex(symbols); loc != nil {
				symbols = symbols[:loc[0]] + symbols[loc[1]:]
			}
		} else {
			// Names of keys are four characters at most (X11 programs get this keymap too).
			name = fmt.Sprintf("I%d", code)
			for i := 0; taken[name]; i++ {
				name = fmt.Sprintf("Q%s", strconv.FormatInt(int64(code*7+i), 36))
				if len(name) > 4 {
					name = name[:4]
				}
			}
			taken[name] = true
			fmt.Fprintf(&newCodes, "\n\t<%s> = %d;", name, code)
		}
		fmt.Fprintf(&newSyms, "\n\tkey <%s> { [ %s ] };", name, keysymText(sym))
	}
	// Mutter looks through the keys up to, and not including, the highest number the keymap allows.
	keycodes = reMaximum.ReplaceAllStringFunc(keycodes, func(m string) string {
		cur, _ := strconv.Atoi(reMaximum.FindStringSubmatch(m)[1])
		if cur > highest {
			return m
		}
		return fmt.Sprintf("maximum = %d;", highest+1)
	})
	return base[:kc] + keycodes + newCodes.String() + base[kcEnd:sy] + symbols + newSyms.String() + base[syEnd:], nil
}

// keymapGroup finds which of the keymap's layouts is the one called name (0 for the first, and when none is).
func keymapGroup(base, name string) uint32 {
	if name == "" {
		return 0
	}
	for _, m := range reGroupName.FindAllStringSubmatch(base, -1) {
		if m[2] == name {
			if n, err := strconv.Atoi(m[1]); err == nil && n >= 1 {
				return uint32(n - 1)
			}
		}
	}
	return 0
}

// keycodeFor returns the number of the added key that types sym, adding one
// when the character is new, or 0 when the key is to be pressed the ordinary
// way. For a key going up it is what went down. Called in the order of input.
func (s *gnomeSource) keycodeFor(sym uint32, down bool) int {
	s.kbMu.Lock()
	defer s.kbMu.Unlock()
	k := &s.kb
	if !down {
		code := k.held[sym]
		delete(k.held, sym)
		return code
	}
	if k.off || !outsideLayout(sym) {
		return 0
	}
	code, known := k.codes[sym]
	if !known || !k.applied {
		if k.base == "" {
			if !s.takesKeymaps() {
				s.keymapOff("this GNOME cannot be given a keymap (it can from GNOME 50)")
				return 0
			}
			base, err := waylandKeymap(waylandSocket(), 2*time.Second)
			if err != nil {
				s.keymapOff(err.Error())
				return 0
			}
			k.base = base
			k.free = freeKeycodes(base)
			if len(k.free) == 0 {
				s.keymapOff("the session's keymap has no key to spare")
				return 0
			}
		}
		if !known {
			code = k.assign(sym)
		}
		if err := s.applyKeymap(); err != nil {
			s.keymapOff(err.Error())
			return 0
		}
		k.applied = true
	}
	k.use(sym)
	if k.held == nil {
		k.held = map[uint32]int{}
	}
	k.held[sym] = code
	return code
}

// takesKeymaps asks the session whether it can be given a keymap as text: it says so itself where it can.
func (s *gnomeSource) takesKeymaps() bool {
	v, err := s.rd.GetProperty(mutterRD + ".Session.KeymapCapabilities")
	if err != nil {
		return false
	}
	caps, ok := v.Value().(map[string]dbus.Variant)
	if !ok {
		return false
	}
	// That the session has this to say at all is the sign (GNOME 50 has it and says nothing in it; GNOME 49
	// does not have it). Where it does list what it takes, the text of an XKB keymap, version 1, has to be in
	// the list: kind 0, format 1.
	lists := func(key string, want uint32) bool {
		v, there := caps[key]
		if !there {
			return true
		}
		list, _ := v.Value().([]uint32)
		for _, x := range list {
			if x == want {
				return true
			}
		}
		return false
	}
	return lists("supported-keymap-types", 0) && lists("supported-xkb-keymap-formats", 1)
}

// assign gives a character a key: a free one, or the one of the character used longest ago.
func (k *keyOverlay) assign(sym uint32) int {
	if k.codes == nil {
		k.codes = map[uint32]int{}
	}
	used := map[int]bool{}
	for _, c := range k.codes {
		used[c] = true
	}
	for _, c := range k.free {
		if !used[c] {
			k.codes[sym] = c
			return c
		}
	}
	for i, old := range k.recent {
		if _, down := k.held[old]; down {
			continue
		}
		code := k.codes[old]
		delete(k.codes, old)
		k.recent = append(k.recent[:i], k.recent[i+1:]...)
		k.codes[sym] = code
		return code
	}
	// (Every key is down at once: not with any keyboard.)
	code := k.free[0]
	k.codes[sym] = code
	return code
}

func (k *keyOverlay) use(sym uint32) {
	for i, r := range k.recent {
		if r == sym {
			k.recent = append(k.recent[:i], k.recent[i+1:]...)
			break
		}
	}
	k.recent = append(k.recent, sym)
}

func (s *gnomeSource) keymapOff(why string) {
	s.kb.off = true
	s.b.m.logf("desktop: characters that this computer's keyboard layout lacks cannot be typed: %s", why)
}

// keymapFile puts a keymap's text into a file in memory, of exactly the kind
// Mutter takes.
//
// Mutter (50.1) seals the file it is given, and if that fails it goes on with
// nothing in its hands and falls over: the whole desktop session with it. It
// fails for a file that is not a memory file that allows sealing, and for one
// that is already sealed against further sealing. So: a memory file, sealing
// allowed, no seal put on it here, and that is checked before it is handed
// over. (Found by doing it wrong in the test's own GNOME Shell, which is what
// that shell is for.)
func keymapFile(text string) (int, error) {
	// (An empty file makes it fall over as well. Text that is no keymap it refuses, as it should.)
	if !strings.Contains(text, "xkb_keymap") || !strings.Contains(text, "xkb_symbols") {
		return -1, errors.New("this is no keymap")
	}
	fd, err := unix.MemfdCreate("agentc-keymap", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return -1, err
	}
	if _, err := unix.Write(fd, []byte(text)); err != nil {
		_ = unix.Close(fd)
		return -1, err
	}
	seals, err := unix.FcntlInt(uintptr(fd), unix.F_GET_SEALS, 0)
	if err != nil || seals&unix.F_SEAL_SEAL != 0 {
		_ = unix.Close(fd)
		return -1, errors.New("the keymap's file cannot be sealed by the desktop")
	}
	return fd, nil
}

// applyKeymap gives the session its own keymap with our keys added.
func (s *gnomeSource) applyKeymap() error {
	text, err := withExtraKeys(s.kb.base, s.kb.codes)
	if err != nil {
		return err
	}
	fd, err := keymapFile(text)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	group := uint32(0)
	if v, err := s.rd.GetProperty(mutterRD + ".Session.CurrentKeymap"); err == nil {
		if m, ok := v.Value().(map[string]dbus.Variant); ok {
			if name, ok := m["name"].Value().(string); ok {
				group = keymapGroup(s.kb.base, name)
			}
		}
	}
	return s.rd.Call(mutterRD+".Session.SetKeymap", 0, map[string]dbus.Variant{
		"keymap-type":             dbus.MakeVariant(uint32(0)), // XKB
		"xkb-keymap-format":       dbus.MakeVariant(uint32(1)), // its text, version 1
		"xkb-keymap":              dbus.MakeVariant(dbus.UnixFD(fd)),
		"xkb-keymap-layout-index": dbus.MakeVariant(group),
		"lock-keymap":             dbus.MakeVariant(false),
	}).Err
}

// keymapChanged is told what Mutter says about the keymap in use. When the
// session itself has put another one in place (its user switched layouts),
// ours is gone: the next character that needs a key gets the new one, with our
// keys added again.
func (s *gnomeSource) keymapChanged(current map[string]dbus.Variant) {
	source, ok := current["source"].Value().(uint32)
	if !ok || source != 0 {
		return
	}
	s.do(func() {
		s.kbMu.Lock()
		defer s.kbMu.Unlock()
		if s.kb.applied {
			s.kb.applied = false
			s.kb.base = ""
		}
	})
}

// resetKeymap gives the session its own keymap back.
func (s *gnomeSource) resetKeymap() {
	s.kbMu.Lock()
	defer s.kbMu.Unlock()
	if !s.kb.applied {
		return
	}
	s.kb.applied = false
	_ = s.rd.Call(mutterRD+".Session.SetKeymap", 0, map[string]dbus.Variant{}).Err
}
