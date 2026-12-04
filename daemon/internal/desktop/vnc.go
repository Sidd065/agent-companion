package desktop

import (
	"crypto/des"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Desktops that have a VNC server of their own.
//
// Where the daemon cannot get at the screen itself, something on the
// computer that can is asked: a VNC server. The daemon does not run one for
// the world: it connects to it locally, signs in there itself (the apps
// never see a VNC password), and from then on passes the bytes of the
// protocol both ways inside the app's encrypted connection. The apps are
// whole VNC clients, so nothing has to be translated.
//
// Two kinds:
//
//   - wlroots compositors (labwc on a Raspberry Pi, sway, wayfire…): the
//     daemon starts a wayvnc of its own for as long as somebody looks, on a
//     socket in the user's runtime folder that nobody else can reach. (The
//     pointer comes one of two ways, and the compositor decides which: as a
//     shape for the viewer to draw where it has the screen's own pointer
//     layer in use, in the picture where it paints the pointer itself. The
//     apps show either.)
//   - anything else (macOS screen sharing, KDE's krfb, x11vnc): a VNC server
//     that is already running, named in the daemon's configuration
//     ("desktopVnc": {"address": "127.0.0.1:5900", "password": "…"}).

// VNCConfig names a VNC server that is already running on this computer.
type VNCConfig struct {
	// Address is "host:port", or "unix:/path/to/socket".
	Address string `json:"address"`
	// Password is the server's VNC password, if it asks for one.
	Password string `json:"password,omitempty"`
	// Name is what the desktop is called in the apps; "Desktop" when empty.
	Name string `json:"name,omitempty"`
}

func dialVNC(address string) (net.Conn, error) {
	if path, ok := strings.CutPrefix(address, "unix:"); ok {
		return net.DialTimeout("unix", path, 3*time.Second)
	}
	return net.DialTimeout("tcp", address, 3*time.Second)
}

// vncKey is the key VNC makes of a password: its first eight bytes, each with its bits in reverse order.
func vncKey(password string) []byte {
	key := make([]byte, 8)
	copy(key, password)
	for i, b := range key {
		var r byte
		for bit := 0; bit < 8; bit++ {
			if b&(1<<bit) != 0 {
				r |= 1 << (7 - bit)
			}
		}
		key[i] = r
	}
	return key
}

// vncResponse answers a VNC server's challenge with the password.
func vncResponse(password string, challenge []byte) ([]byte, error) {
	c, err := des.NewCipher(vncKey(password))
	if err != nil {
		return nil, err
	}
	out := make([]byte, 16)
	c.Encrypt(out[:8], challenge[:8])
	c.Encrypt(out[8:], challenge[8:16])
	return out, nil
}

// signInVNC does the start of the protocol with a VNC server, up to the point
// where it has let us in.
func signInVNC(up net.Conn, password string) error {
	_ = up.SetDeadline(time.Now().Add(10 * time.Second))
	defer up.SetDeadline(time.Time{})
	read := func(n int) ([]byte, error) {
		b := make([]byte, n)
		_, err := io.ReadFull(up, b)
		return b, err
	}
	reason := func() string {
		n, err := read(4)
		if err != nil {
			return ""
		}
		l := binary.BigEndian.Uint32(n)
		if l == 0 || l > 4096 {
			return ""
		}
		msg, _ := read(int(l))
		return ": " + string(msg)
	}
	ver, err := read(12)
	if err != nil {
		return fmt.Errorf("the VNC server said nothing: %w", err)
	}
	if !strings.HasPrefix(string(ver), "RFB ") {
		return errors.New("what answers at that address is not a VNC server")
	}
	old := string(ver[:11]) < "RFB 003.007"
	if old {
		_, err = up.Write([]byte("RFB 003.003\n"))
	} else {
		_, err = up.Write([]byte("RFB 003.008\n"))
	}
	if err != nil {
		return err
	}
	var kind byte
	if old {
		// The first version of the protocol: the server decides.
		b, err := read(4)
		if err != nil {
			return err
		}
		switch binary.BigEndian.Uint32(b) {
		case 0:
			return errors.New("the VNC server refused the connection" + reason())
		case 1, 2:
			kind = b[3]
		default:
			return errors.New("the VNC server asks for a way of signing in that agentc does not know")
		}
	} else {
		n, err := read(1)
		if err != nil {
			return err
		}
		if n[0] == 0 {
			return errors.New("the VNC server refused the connection" + reason())
		}
		kinds, err := read(int(n[0]))
		if err != nil {
			return err
		}
		has := func(k byte) bool { return strings.IndexByte(string(kinds), k) >= 0 }
		switch {
		case has(1):
			kind = 1
		case has(2) && password != "":
			kind = 2
		case has(2):
			return errors.New("the VNC server asks for its password: put it in agentc's configuration (desktopVnc.password)")
		default:
			return errors.New("the VNC server asks for a way of signing in that agentc does not know (it knows none, and a VNC password)")
		}
		if _, err := up.Write([]byte{kind}); err != nil {
			return err
		}
	}
	if kind == 2 {
		if password == "" {
			return errors.New("the VNC server asks for its password: put it in agentc's configuration (desktopVnc.password)")
		}
		challenge, err := read(16)
		if err != nil {
			return err
		}
		answer, err := vncResponse(password, challenge)
		if err != nil {
			return err
		}
		if _, err := up.Write(answer); err != nil {
			return err
		}
	}
	if kind == 2 || !old {
		// (The first version says nothing after "no sign-in needed".)
		res, err := read(4)
		if err != nil {
			return err
		}
		if binary.BigEndian.Uint32(res) != 0 {
			why := ""
			if !old {
				why = reason()
			}
			if kind == 2 {
				return errors.New("the VNC server did not accept the password" + why)
			}
			return errors.New("the VNC server refused the connection" + why)
		}
	}
	return nil
}

// keyTyper types some of a viewer's keys itself, in the place of the VNC
// server the viewer is handed to: the ones that server has no way of typing
// (wlkeyboard_linux.go).
type keyTyper interface {
	// wants says whether a key is one of them.
	wants(keysym uint32) bool
	// typeKey presses or lets go of it, and says whether it did.
	typeKey(keysym uint32, down bool) bool
}

// clientMessageLen is how long the message at the start of what a viewer
// sent is: 0 while more of it has to come, -1 for something this code does
// not know.
func clientMessageLen(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	need := func(n int) bool { return len(b) >= n }
	n := 0
	switch b[0] {
	case 0: // SetPixelFormat
		n = 20
	case 2: // SetEncodings
		if !need(4) {
			return 0
		}
		n = 4 + 4*int(binary.BigEndian.Uint16(b[2:]))
	case 3: // FramebufferUpdateRequest
		n = 10
	case 4: // KeyEvent
		n = 8
	case 5: // PointerEvent; with the buttons beyond the seventh, a byte more
		if !need(2) {
			return 0
		}
		n = 6
		if b[1]&0x80 != 0 {
			n = 7
		}
	case 6: // ClientCutText, also the kind that carries any text (a length below nought)
		if !need(8) {
			return 0
		}
		l := int64(int32(binary.BigEndian.Uint32(b[4:])))
		if l < 0 {
			l = -l
		}
		if l > 64<<20 {
			return -1
		}
		n = 8 + int(l)
	case 150: // EnableContinuousUpdates
		n = 10
	case 248: // ClientFence
		if !need(9) {
			return 0
		}
		n = 9 + int(b[8])
	case 251: // SetDesktopSize
		if !need(7) {
			return 0
		}
		n = 8 + 16*int(b[6])
	case 255: // QEMU's messages: the key event with a scan code is the one there is
		if !need(2) {
			return 0
		}
		if b[1] != 0 {
			return -1
		}
		n = 12
	default:
		return -1
	}
	if !need(n) {
		return 0
	}
	return n
}

// pseudoQEMUKeys is how a viewer says that it can send keys by their place on
// the keyboard (QEMU's extended key event) instead of by the character.
const pseudoQEMUKeys = -258

// withoutKeysByPlace takes that offer out of a viewer's list of what it can
// do. A key's place means the character of the *desktop's* keyboard layout
// at that place: with a British layout on the computer and an American one
// on the laptop in front of the user, Shift+2 would type " for @. Sent by
// character, a key types what is printed on it where the user sits; that is
// what every viewer does when the server never takes up the offer.
func withoutKeysByPlace(msg []byte) []byte {
	n := int(binary.BigEndian.Uint16(msg[2:]))
	out := make([]byte, 4, len(msg))
	copy(out, msg[:4])
	kept := 0
	for i := 0; i < n; i++ {
		e := msg[4+4*i : 8+4*i]
		if int32(binary.BigEndian.Uint32(e)) == pseudoQEMUKeys {
			continue
		}
		out = append(out, e...)
		kept++
	}
	binary.BigEndian.PutUint16(out[2:], uint16(kept))
	return out
}

// clientStream passes on what a viewer sends to a computer's own VNC server,
// with two things changed on the way: keys are always sent by their character
// (withoutKeysByPlace), and the keys a keyTyper types itself are left out.
// For that it cuts the stream into the protocol's messages; the moment it
// meets one it does not know, it stops looking and passes everything on as
// it comes.
type clientStream struct {
	keys    keyTyper
	forward func([]byte) error
	buf     []byte
	plain   bool
	sentAt  time.Time
}

// settle is how long the VNC server is given to act on what it was sent
// before the daemon types something itself: the two reach the desktop by
// different roads, and the letters of a word must arrive in their order.
const settle = 30 * time.Millisecond

func (s *clientStream) feed(data []byte) error {
	if s.plain {
		return s.forward(data)
	}
	s.buf = append(s.buf, data...)
	var out []byte
	flush := func() error {
		if len(out) == 0 {
			return nil
		}
		err := s.forward(out)
		out, s.sentAt = nil, time.Now()
		return err
	}
	for len(s.buf) > 0 {
		n := clientMessageLen(s.buf)
		if n == 0 {
			break
		}
		if n < 0 {
			s.plain = true
			out = append(out, s.buf...)
			s.buf = nil
			break
		}
		msg := s.buf[:n]
		s.buf = s.buf[n:]
		if msg[0] == 2 {
			msg = withoutKeysByPlace(msg)
		}
		if msg[0] == 4 && s.keys != nil {
			if sym := binary.BigEndian.Uint32(msg[4:]); s.keys.wants(sym) {
				if err := flush(); err != nil {
					return err
				}
				if wait := settle - time.Since(s.sentAt); wait > 0 {
					time.Sleep(wait)
				}
				if s.keys.typeKey(sym, msg[1] != 0) {
					continue
				}
			}
		}
		out = append(out, msg...)
	}
	if len(s.buf) == 0 {
		s.buf = nil // (not the tail of a large message's memory, held for good)
	}
	return flush()
}

// relayVNC hands a viewer to the VNC server at the other end of up. keys, if
// any, types what that server cannot.
func relayVNC(t Transport, up net.Conn, password, name string, keys keyTyper, logf func(string, ...any)) error {
	defer up.Close()
	defer t.Close()
	fail := func(err error) error {
		_ = t.WriteText(mustJSON(map[string]any{"type": "error", "message": err.Error()}))
		return err
	}
	if err := signInVNC(up, password); err != nil {
		return fail(err)
	}
	// The viewer's side of the start: it needs no way of signing in, it came through the daemon's own connection.
	var in []byte
	need := func(n int) ([]byte, error) {
		for len(in) < n {
			bin, data, err := t.ReadMessage()
			if err != nil {
				return nil, err
			}
			if bin {
				in = append(in, data...)
			}
		}
		b := in[:n]
		in = in[n:]
		return b, nil
	}
	if err := t.WriteBinary([]byte("RFB 003.008\n")); err != nil {
		return nil
	}
	ver, err := need(12)
	if err != nil || !strings.HasPrefix(string(ver), "RFB 003.") {
		return nil // the viewer went away, or was not one
	}
	if string(ver[8:11]) == "003" {
		if err := t.WriteBinary([]byte{0, 0, 0, 1}); err != nil {
			return nil
		}
	} else {
		if err := t.WriteBinary([]byte{1, 1}); err != nil {
			return nil
		}
		if _, err := need(1); err != nil {
			return nil
		}
		if err := t.WriteBinary([]byte{0, 0, 0, 0}); err != nil {
			return nil
		}
	}
	// "May others look too?" goes on as the viewer says it; the screen's size and name come back.
	shared, err := need(1)
	if err != nil {
		return nil
	}
	if _, err := up.Write(shared); err != nil {
		return fail(errors.New("the VNC server went away"))
	}
	_ = up.SetReadDeadline(time.Now().Add(10 * time.Second))
	head := make([]byte, 24)
	if _, err := io.ReadFull(up, head); err != nil {
		return fail(errors.New("the VNC server did not show its screen"))
	}
	n := binary.BigEndian.Uint32(head[20:])
	if n > 4096 {
		return fail(errors.New("the VNC server did not show its screen"))
	}
	title := make([]byte, n)
	if _, err := io.ReadFull(up, title); err != nil {
		return fail(errors.New("the VNC server did not show its screen"))
	}
	_ = up.SetReadDeadline(time.Time{})
	w, h := int(binary.BigEndian.Uint16(head)), int(binary.BigEndian.Uint16(head[2:]))
	if err := t.WriteBinary(append(head, title...)); err != nil {
		return nil
	}
	_ = t.WriteText(mustJSON(map[string]any{"type": "ready", "name": name, "width": w, "height": h, "smoothScroll": false, "passThrough": true}))
	_ = t.WriteText(mustJSON(map[string]any{"type": "encoder", "name": "vnc", "width": w, "height": h}))
	if logf != nil {
		logf("desktop: %dx%d through the VNC server (%s)", w, h, strings.TrimSpace(string(title)))
	}

	// From here on the two talk to each other. Whichever way it is noticed that the VNC server has gone
	// (nothing more comes from it, or nothing can be sent to it), the viewer is told so; a viewer that
	// leaves needs no telling.
	gone := errors.New("the VNC server closed the connection")
	done := make(chan error, 2)
	var sent int64
	var mu sync.Mutex
	go func() {
		buf := make([]byte, 256<<10)
		for {
			n, err := up.Read(buf)
			if n > 0 {
				mu.Lock()
				sent += int64(n)
				mu.Unlock()
				if werr := t.WriteBinary(append([]byte(nil), buf[:n]...)); werr != nil {
					done <- nil
					return
				}
			}
			if err != nil {
				done <- gone
				return
			}
		}
	}()
	go func() {
		stream := clientStream{keys: keys, forward: func(b []byte) error {
			_, err := up.Write(b)
			return err
		}}
		if len(in) > 0 {
			if err := stream.feed(in); err != nil {
				done <- gone
				return
			}
		}
		for {
			bin, data, err := t.ReadMessage()
			if err != nil {
				done <- nil
				return
			}
			if !bin {
				continue // what the daemon's own server would be told (quality, scrolling): a VNC server has no word for it
			}
			if err := stream.feed(data); err != nil {
				done <- gone
				return
			}
		}
	}()
	stats := time.NewTicker(2 * time.Second)
	defer stats.Stop()
	at := time.Now()
	for {
		select {
		case err := <-done:
			if err != nil {
				_ = t.WriteText(mustJSON(map[string]any{"type": "ended", "message": "The desktop's VNC server ended the connection."}))
			}
			return err
		case <-stats.C:
			mu.Lock()
			n := sent
			sent = 0
			mu.Unlock()
			d := time.Since(at).Seconds()
			at = time.Now()
			_ = t.WriteText(mustJSON(map[string]any{"type": "stats", "fps": 0, "kbps": int(float64(n) * 8 / 1000 / d), "rttMs": 0}))
		}
	}
}

// vncBackend is a VNC server that is already running, named in the configuration.
type vncBackend struct {
	m   *Manager
	cfg VNCConfig
}

func (b *vncBackend) name() string {
	if b.cfg.Name != "" {
		return b.cfg.Name
	}
	return "Desktop"
}

func (b *vncBackend) info() Info {
	i := Info{Kind: "vnc", Name: b.name()}
	c, err := dialVNC(b.cfg.Address)
	if err != nil {
		i.Problem = "The VNC server named in agentc's configuration (" + b.cfg.Address + ") does not answer."
		i.Hint = "Start the computer's screen sharing or VNC server, or correct desktopVnc.address in the configuration."
		return i
	}
	_ = c.Close()
	i.Available = true
	return i
}

func (b *vncBackend) open(Request) (Source, error) {
	return nil, errors.New("a VNC server is talked to directly")
}

func (b *vncBackend) serve(t Transport, req Request) error {
	up, err := dialVNC(b.cfg.Address)
	if err != nil {
		_ = t.WriteText(mustJSON(map[string]any{"type": "error", "message": "The desktop's VNC server (" + b.cfg.Address + ") does not answer.", "hint": err.Error()}))
		_ = t.Close()
		return err
	}
	return relayVNC(t, up, b.cfg.Password, b.name(), nil, b.m.cfg.Logf)
}

// ---- wlroots: a wayvnc of the daemon's own ----

// wayvncProc is the daemon's wayvnc: started for the first viewer, stopped a
// moment after the last one has left.
type wayvncProc struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	exited  chan struct{} // closed when cmd has ended
	socket  string
	viewers int
	stop    *time.Timer
	log     *tailBuffer
}

// startTied starts a program that is to end when the daemon does, however the
// daemon ends. The kernel's word for that ("signal the child when its parent
// dies") is about the thread that started the child, so the program gets a
// thread of its own for as long as it runs. The channel is closed when the
// program has ended.
func startTied(cmd *exec.Cmd) (chan struct{}, error) {
	started, exited := make(chan error, 1), make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		endWithParent(cmd)
		err := cmd.Start()
		started <- err
		if err != nil {
			return
		}
		_ = cmd.Wait()
		close(exited)
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	return exited, nil
}

// keyboardEnv is the keyboard layout wayvnc is to type with: the computer's
// own. A compositor is told its layout through XKB_DEFAULT_…; a daemon that
// systemd started has none of that, so what Debian and its relatives write
// down for the whole computer is read (the Raspberry Pi's own wayvnc is
// started the same way).
func keyboardEnv(file string) []string {
	if os.Getenv("XKB_DEFAULT_LAYOUT") != "" {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	names := map[string]string{"XKBMODEL": "XKB_DEFAULT_MODEL", "XKBLAYOUT": "XKB_DEFAULT_LAYOUT", "XKBVARIANT": "XKB_DEFAULT_VARIANT", "XKBOPTIONS": "XKB_DEFAULT_OPTIONS"}
	var env []string
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if to := names[k]; ok && to != "" {
			if v = strings.Trim(strings.TrimSpace(v), `"'`); v != "" {
				env = append(env, to+"="+v)
			}
		}
	}
	return env
}

// systemKeyboard is where Debian, Ubuntu and Raspberry Pi OS keep the computer's keyboard layout.
var systemKeyboard = "/etc/default/keyboard"

func runtimeDir() string {
	if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" {
		return rt
	}
	return fmt.Sprintf("/run/user/%d", os.Getuid())
}

// acquire makes sure wayvnc runs and returns where it listens.
func (w *wayvncProc) acquire(logf func(string, ...any)) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stop != nil {
		w.stop.Stop()
		w.stop = nil
	}
	if w.cmd != nil {
		select {
		case <-w.exited:
			// It ended by itself (the session's compositor went away, say): start another.
			w.cmd = nil
		default:
			if _, err := os.Stat(w.socket); err == nil {
				w.viewers++
				return w.socket, nil
			}
			w.kill()
		}
	}
	bin, err := exec.LookPath("wayvnc")
	if err != nil {
		return "", errors.New("wayvnc is not installed")
	}
	dir := filepath.Join(runtimeDir(), "agentc")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	socket, control := filepath.Join(dir, "desktop-vnc.sock"), filepath.Join(dir, "wayvncctl.sock")
	// (What a wayvnc that was ended the hard way left behind.)
	_ = os.Remove(socket)
	_ = os.Remove(control)
	// A configuration of nothing: the user's own wayvnc configuration (a password, a certificate, an address
	// to listen on) is for the wayvnc they run themselves. This one listens on a socket that only this user
	// can reach, and only the daemon connects to it.
	empty := filepath.Join(dir, "wayvnc.config")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		return "", err
	}
	// Without its "GPU features": pictures are packed by the processor either way where the viewer gets them
	// as tiles, and where video was asked for with them, this build of wayvnc (0.10 on a Raspberry Pi 4)
	// chose tiles all the same.
	cmd := exec.Command(bin, "--config", empty, "--socket", control, "--unix-socket", "--max-fps", "30", socket)
	cmd.Env = append(os.Environ(), "WAYLAND_DISPLAY="+filepath.Base(waylandSocketPath()), "XDG_RUNTIME_DIR="+filepath.Dir(waylandSocketPath()))
	cmd.Env = append(cmd.Env, keyboardEnv(systemKeyboard)...)
	began := time.Now()
	log := &tailBuffer{}
	cmd.Stdout, cmd.Stderr = log, log
	exited, err := startTied(cmd)
	if err != nil {
		return "", fmt.Errorf("wayvnc could not be started: %w", err)
	}
	w.log = log
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c, err := net.DialTimeout("unix", socket, 300*time.Millisecond); err == nil {
			_ = c.Close()
			break
		}
		select {
		case <-exited:
			msg := lastLine(log.String())
			if msg == "" {
				msg = "it ended at once"
			}
			return "", fmt.Errorf("wayvnc cannot show this desktop: %s", msg)
		default:
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			return "", errors.New("wayvnc did not start listening")
		}
		time.Sleep(50 * time.Millisecond)
	}
	w.cmd, w.exited, w.socket, w.viewers = cmd, exited, socket, 1
	if logf != nil {
		logf("desktop: started wayvnc for this session's screen (it took %v)", time.Since(began).Round(10*time.Millisecond))
	}
	return socket, nil
}

// release is a viewer leaving. wayvnc goes on for a moment: a viewer whose connection broke is often back at once.
func (w *wayvncProc) release(linger time.Duration, logf func(string, ...any)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.viewers--
	if w.viewers > 0 {
		return
	}
	w.stop = time.AfterFunc(linger, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.viewers > 0 || w.cmd == nil {
			return
		}
		w.kill()
		if logf != nil {
			logf("desktop: nobody is looking any more, wayvnc stopped")
		}
	})
}

func (w *wayvncProc) kill() {
	if w.cmd != nil && w.cmd.Process != nil {
		_ = w.cmd.Process.Signal(os.Interrupt)
		p := w.cmd.Process
		time.AfterFunc(2*time.Second, func() { _ = p.Kill() })
	}
	w.cmd = nil
	if w.socket != "" {
		_ = os.Remove(w.socket)
		_ = os.Remove(filepath.Join(filepath.Dir(w.socket), "wayvncctl.sock"))
	}
}

func (w *wayvncProc) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stop != nil {
		w.stop.Stop()
	}
	w.kill()
}

// waylandSocketPath is where the session's compositor listens (the same place wlkeymap looks on Linux).
func waylandSocketPath() string {
	name := os.Getenv("WAYLAND_DISPLAY")
	if name == "" {
		name = "wayland-0"
	}
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(runtimeDir(), name)
}

// wlrootsBackend shows a wlroots compositor's screen through wayvnc.
type wlrootsBackend struct {
	m *Manager
}

// findWlroots reports a Wayland session that is not GNOME's on a computer that has wayvnc.
func findWlroots(m *Manager) backend {
	if _, err := exec.LookPath("wayvnc"); err != nil {
		return nil
	}
	if fi, err := os.Stat(waylandSocketPath()); err != nil || fi.Mode()&os.ModeSocket == 0 {
		return nil
	}
	return &wlrootsBackend{m: m}
}

func (b *wlrootsBackend) info() Info {
	return Info{Available: true, Kind: "wlroots", Name: "Desktop"}
}

func (b *wlrootsBackend) open(Request) (Source, error) {
	return nil, errors.New("wayvnc is talked to directly")
}

func (b *wlrootsBackend) serve(t Transport, req Request) error {
	socket, err := b.m.wayvnc.acquire(b.m.cfg.Logf)
	if err != nil {
		_ = t.WriteText(mustJSON(map[string]any{"type": "error", "message": "This computer's desktop cannot be shown: " + err.Error(),
			"hint": "agentc shows this kind of desktop through wayvnc, which works with wlroots compositors (labwc, sway, wayfire and the like)."}))
		_ = t.Close()
		return err
	}
	defer b.m.wayvnc.release(b.m.cfg.Linger, b.m.cfg.Logf)
	up, err := net.DialTimeout("unix", socket, 3*time.Second)
	if err != nil {
		_ = t.WriteText(mustJSON(map[string]any{"type": "error", "message": "This computer's desktop cannot be shown: wayvnc does not answer."}))
		_ = t.Close()
		return err
	}
	// What wayvnc's keyboard layout has no key for, the daemon types itself.
	typer := newWlrootsTyper(waylandSocketPath(), b.m.cfg.Logf)
	defer typer.close()
	return relayVNC(t, up, "", "Desktop", typer, b.m.cfg.Logf)
}
