package desktop

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// A keyboard of the daemon's own in a wlroots session, for what the session's
// VNC server cannot type.
//
// wayvnc types a character by pressing the key its keyboard layout has for
// it, and drops what the layout has no key for: on a British layout that is
// "₹", "ж", every emoji. A viewer's keyboard is not the desktop's (a phone's
// keyboard on the screen writes any script), so such characters are typed
// here instead: through a virtual keyboard (the zwp_virtual_keyboard_v1
// protocol that wlroots compositors offer programs) whose keymap holds
// exactly the characters it has been asked for so far, one key each. It is
// what the tool wtype does.
//
// The compositor takes the keymap of whichever keyboard pressed a key last,
// so this keyboard and wayvnc's take turns without getting in each other's
// way.

type virtualKeyboard struct {
	c *net.UnixConn

	mu    sync.Mutex
	syms  []uint32       // the character on key i (key code i+1 on the wire, i+9 in the keymap)
	index map[uint32]int // and the other way round
	err   error          // what the compositor said when it gave up on this connection
	began time.Time
	// heard is told when the compositor has answered a "have you got this far?" (handled).
	heard chan struct{}
	// late is what the compositor said, some time after the keyboard was made, when it gave up on it.
	errMu sync.Mutex
	late  error
}

// What the objects are called on this connection.
const (
	wlDisplay  = 1
	wlRegistry = 2
	wlSeat     = 4
	wlManager  = 5
	wlKeyboard = 6
	// wlAsked is the one question that may be open at a time: "have you got this far?" (wl_display.sync).
	// Its number is free again when the compositor has answered and said so.
	wlAsked = 8
)

// maxVirtualKeys is how many characters the keyboard holds before it starts over (key codes 9 to 255).
const maxVirtualKeys = 240

func wlMessage(obj, op uint32, args []byte) []byte {
	b := make([]byte, 8, 8+len(args))
	binary.LittleEndian.PutUint32(b, obj)
	binary.LittleEndian.PutUint32(b[4:], uint32(8+len(args))<<16|op)
	return append(b, args...)
}

func wlUints(v ...uint32) []byte {
	b := make([]byte, 0, 4*len(v))
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	return b
}

func wlString(s string) []byte {
	n := len(s) + 1
	b := binary.LittleEndian.AppendUint32(nil, uint32(n))
	b = append(b, s...)
	b = append(b, 0)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// openVirtualKeyboard gives the compositor at that socket a keyboard of the daemon's.
func openVirtualKeyboard(socket string) (*virtualKeyboard, error) {
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	k := &virtualKeyboard{c: c, index: map[uint32]int{}, began: time.Now(), heard: make(chan struct{}, 1)}
	if err := k.setUp(); err != nil {
		_ = c.Close()
		return nil, err
	}
	go k.listen()
	return k, nil
}

// setUp finds the seat and the maker of virtual keyboards, and asks for one.
func (k *virtualKeyboard) setUp() error {
	_ = k.c.SetDeadline(time.Now().Add(3 * time.Second))
	defer k.c.SetDeadline(time.Time{})
	le := binary.LittleEndian
	// The list of what the compositor offers, and a marker after it.
	const listed = 3
	if _, err := k.c.Write(append(wlMessage(wlDisplay, 1, wlUints(wlRegistry)), wlMessage(wlDisplay, 0, wlUints(listed))...)); err != nil {
		return err
	}
	var seatName, seatVersion, managerName uint32
	var haveSeat, haveManager bool
	var buf []byte
	read := func() error {
		chunk := make([]byte, 8192)
		n, err := k.c.Read(chunk)
		if err != nil {
			return err
		}
		buf = append(buf, chunk[:n]...)
		return nil
	}
	// await reads events until the marker with that id has come back.
	await := func(marker uint32) error {
		for {
			for len(buf) >= 8 {
				obj, word := le.Uint32(buf), le.Uint32(buf[4:])
				size, op := int(word>>16), word&0xffff
				if size < 8 {
					return errors.New("the compositor sent a message that is none")
				}
				if len(buf) < size {
					break
				}
				body := buf[8:size]
				buf = buf[size:]
				switch {
				case obj == wlDisplay && op == 0:
					return fmt.Errorf("the compositor refused: %s", wlErrorText(body))
				case obj == wlRegistry && op == 0 && len(body) >= 8:
					name := le.Uint32(body)
					n := int(le.Uint32(body[4:]))
					padded := (n + 3) &^ 3
					if n == 0 || len(body) < 8+padded+4 {
						continue
					}
					iface := strings.TrimRight(string(body[8:8+n]), "\x00")
					version := le.Uint32(body[8+padded:])
					switch iface {
					case "wl_seat":
						if !haveSeat {
							seatName, seatVersion, haveSeat = name, version, true
						}
					case "zwp_virtual_keyboard_manager_v1":
						managerName, haveManager = name, true
					}
				case obj == marker && op == 0:
					return nil
				}
			}
			if err := read(); err != nil {
				return err
			}
		}
	}
	if err := await(listed); err != nil {
		return err
	}
	if !haveSeat {
		return errors.New("the session has no seat")
	}
	if !haveManager {
		return errors.New("this compositor gives programs no keyboards of their own")
	}
	bind := func(name uint32, iface string, version, id uint32) []byte {
		args := append(wlUints(name), wlString(iface)...)
		return wlMessage(wlRegistry, 0, append(args, wlUints(version, id)...))
	}
	const made = 7
	msg := bind(seatName, "wl_seat", min(seatVersion, 5), wlSeat)
	msg = append(msg, bind(managerName, "zwp_virtual_keyboard_manager_v1", 1, wlManager)...)
	msg = append(msg, wlMessage(wlManager, 0, wlUints(wlSeat, wlKeyboard))...)
	msg = append(msg, wlMessage(wlDisplay, 0, wlUints(made))...)
	if _, err := k.c.Write(msg); err != nil {
		return err
	}
	// (A compositor that keeps virtual keyboards to programs it trusts says so here.)
	return await(made)
}

func wlErrorText(body []byte) string {
	if len(body) < 12 {
		return "(no reason given)"
	}
	n := int(binary.LittleEndian.Uint32(body[8:]))
	if n <= 0 || len(body) < 12+n {
		return "(no reason given)"
	}
	return strings.TrimRight(string(body[12:12+n]), "\x00")
}

// listen takes in what the compositor says from here on. Nothing of it is
// needed but its giving up, and it must be read all the same: a program that
// stops listening is one the compositor stops talking to.
func (k *virtualKeyboard) listen() {
	le := binary.LittleEndian
	var buf []byte
	chunk := make([]byte, 4096)
	for {
		n, err := k.c.Read(chunk)
		if err != nil {
			k.errMu.Lock()
			if k.late == nil {
				k.late = errors.New("the compositor closed the keyboard's connection")
			}
			k.errMu.Unlock()
			return
		}
		buf = append(buf, chunk[:n]...)
		for len(buf) >= 8 {
			obj, word := le.Uint32(buf), le.Uint32(buf[4:])
			size, op := int(word>>16), word&0xffff
			if size < 8 || len(buf) < size {
				break
			}
			switch {
			case obj == wlDisplay && op == 0:
				k.errMu.Lock()
				k.late = fmt.Errorf("the compositor refused: %s", wlErrorText(buf[8:size]))
				k.errMu.Unlock()
			case obj == wlDisplay && op == 1 && size >= 12 && le.Uint32(buf[8:]) == wlAsked:
				// The answer to the open question has been given and its number is free again.
				select {
				case k.heard <- struct{}{}:
				default:
				}
			}
			buf = buf[size:]
		}
	}
}

// virtualKeymap is a keymap with one key for each of those characters and nothing else.
func virtualKeymap(syms []uint32) string {
	var codes, keys strings.Builder
	for i, sym := range syms {
		fmt.Fprintf(&codes, "\t<K%d> = %d;\n", i, i+9)
		fmt.Fprintf(&keys, "\tkey <K%d> { [ %s ] };\n", i, keysymText(sym))
	}
	return "xkb_keymap {\n" +
		"xkb_keycodes \"agentc\" {\n\tminimum = 8;\n\tmaximum = 255;\n" + codes.String() + "};\n" +
		"xkb_types \"agentc\" { include \"complete\" };\n" +
		"xkb_compatibility \"agentc\" { include \"complete\" };\n" +
		"xkb_symbols \"agentc\" {\n" + keys.String() + "};\n" +
		"};\n"
}

// Type presses or lets go of the key for a character, giving the keyboard that key first if it has none.
func (k *virtualKeyboard) Type(sym uint32, down bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.errMu.Lock()
	if k.err == nil {
		k.err = k.late
	}
	k.errMu.Unlock()
	if k.err != nil {
		return k.err
	}
	i, ok := k.index[sym]
	if !ok {
		if !down {
			return nil // let go of a key that was pressed before the keyboard started over
		}
		if len(k.syms) >= maxVirtualKeys {
			k.syms, k.index = nil, map[uint32]int{}
		}
		i = len(k.syms)
		k.syms = append(k.syms, sym)
		k.index[sym] = i
		if err := k.sendKeymap(); err != nil {
			k.err = err
			return err
		}
	}
	state := uint32(0)
	if down {
		state = 1
	}
	ms := uint32(time.Since(k.began).Milliseconds())
	// The key, and the question whether the compositor has got that far: what the viewer types next may go
	// by another road (the VNC server's keyboard), and must not get there first.
	select {
	case <-k.heard: // (an answer that came after its question was given up on)
	default:
	}
	msg := append(wlMessage(wlKeyboard, 1, wlUints(ms, uint32(i+1), state)), wlMessage(wlDisplay, 0, wlUints(wlAsked))...)
	if _, err := k.c.Write(msg); err != nil {
		k.err = err
		return err
	}
	select {
	case <-k.heard:
	case <-time.After(time.Second):
		// A compositor that takes this long is not waited for: the key is on its way all the same.
	}
	return nil
}

// sendKeymap hands the compositor the keymap as it now stands: as a file, the way the protocol wants it.
func (k *virtualKeyboard) sendKeymap() error {
	text := virtualKeymap(k.syms) + "\x00"
	fd, err := unix.MemfdCreate("agentc-keymap", unix.MFD_CLOEXEC)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if _, err := unix.Write(fd, []byte(text)); err != nil {
		return err
	}
	msg := wlMessage(wlKeyboard, 0, wlUints(1, uint32(len(text)))) // keymap: format (XKB v1), the file, its size
	if _, _, err := k.c.WriteMsgUnix(msg, syscall.UnixRights(fd), nil); err != nil {
		return err
	}
	// No modifier is held on this keyboard, whatever is held on another.
	_, err = k.c.Write(wlMessage(wlKeyboard, 2, wlUints(0, 0, 0, 0)))
	return err
}

func (k *virtualKeyboard) Close() {
	_, _ = k.c.Write(wlMessage(wlKeyboard, 3, nil))
	_ = k.c.Close()
}

// wlrootsTyper types, in a wlroots session, the characters its VNC server has
// no key for. The keyboard is made when the first such character comes.
type wlrootsTyper struct {
	socket string
	logf   func(string, ...any)

	mu     sync.Mutex
	kb     *virtualKeyboard
	failed bool
}

func newWlrootsTyper(socket string, logf func(string, ...any)) *wlrootsTyper {
	return &wlrootsTyper{socket: socket, logf: logf}
}

// wants says whether a key is the daemon's to type: a character that a keyboard layout may lack.
func (w *wlrootsTyper) wants(sym uint32) bool {
	if !outsideLayout(sym) {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.failed
}

// typeKey takes a key of the viewer's and says whether it has been dealt with here.
func (w *wlrootsTyper) typeKey(sym uint32, down bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed {
		return false
	}
	if w.kb == nil {
		kb, err := openVirtualKeyboard(w.socket)
		if err != nil {
			w.failed = true
			if w.logf != nil {
				w.logf("desktop: characters outside the desktop's keyboard layout are left to wayvnc: %v", err)
			}
			return false
		}
		w.kb = kb
	}
	if err := w.kb.Type(sym, down); err != nil {
		w.failed = true
		w.kb.Close()
		w.kb = nil
		if w.logf != nil {
			w.logf("desktop: the daemon's keyboard in the session stopped working (%v); what the layout lacks is left to wayvnc", err)
		}
		return false
	}
	return true
}

func (w *wlrootsTyper) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.kb != nil {
		w.kb.Close()
		w.kb = nil
	}
}
