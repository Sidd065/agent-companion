package desktop

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// The keyboard layout of a Wayland session, as the compositor has it.
//
// A compositor hands every program that asks the keymap in use: the whole of
// it, as text (XKB), with the layouts and options of the session resolved.
// Asking takes a few messages of the Wayland protocol and no window: connect,
// look up the seat, ask for its keyboard, read the keymap that arrives with it.
// That is all of Wayland this file speaks.

// waylandSocket is where the session's compositor listens.
func waylandSocket() string {
	name := os.Getenv("WAYLAND_DISPLAY")
	if name == "" {
		name = "wayland-0"
	}
	if filepath.IsAbs(name) {
		return name
	}
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if rt == "" {
		rt = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return filepath.Join(rt, name)
}

// waylandKeymap asks the compositor at that socket for its keymap.
func waylandKeymap(socket string, timeout time.Duration) (string, error) {
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(timeout))
	le := binary.LittleEndian // messages are in the machine's byte order: little-endian wherever GNOME runs today

	u32 := func(v ...uint32) []byte {
		b := make([]byte, 0, 4*len(v))
		for _, x := range v {
			b = le.AppendUint32(b, x)
		}
		return b
	}
	str := func(s string) []byte {
		n := len(s) + 1
		b := le.AppendUint32(nil, uint32(n))
		b = append(b, s...)
		for len(b)%4 != 0 || len(b) < 4+n {
			b = append(b, 0)
		}
		return b
	}
	send := func(obj uint32, op uint32, args []byte) error {
		b := u32(obj, uint32(8+len(args))<<16|op)
		_, err := c.Write(append(b, args...))
		return err
	}
	const (
		display  = 1
		registry = 2
		seat     = 3
		keyboard = 4
	)
	// wl_display.get_registry
	if err := send(display, 1, u32(registry)); err != nil {
		return "", err
	}

	var buf []byte
	var fds []int
	defer func() {
		for _, fd := range fds {
			_ = syscall.Close(fd)
		}
	}()
	read := func() error {
		data := make([]byte, 8192)
		oob := make([]byte, 256)
		n, oobn, _, _, err := c.ReadMsgUnix(data, oob)
		if err != nil {
			return err
		}
		if n == 0 && oobn == 0 {
			return errors.New("the compositor closed the connection")
		}
		buf = append(buf, data[:n]...)
		if oobn > 0 {
			msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
			if err == nil {
				for _, m := range msgs {
					if got, err := syscall.ParseUnixRights(&m); err == nil {
						fds = append(fds, got...)
					}
				}
			}
		}
		return nil
	}
	argString := func(b []byte) (string, []byte) {
		if len(b) < 4 {
			return "", nil
		}
		n := int(le.Uint32(b))
		padded := (n + 3) &^ 3
		if n == 0 || len(b) < 4+padded {
			return "", nil
		}
		return strings.TrimRight(string(b[4:4+n]), "\x00"), b[4+padded:]
	}

	seatBound, asked := false, false
	for {
		for len(buf) >= 8 {
			obj, word := le.Uint32(buf), le.Uint32(buf[4:])
			size, op := int(word>>16), word&0xffff
			if size < 8 {
				return "", errors.New("the compositor sent a message that is none")
			}
			if len(buf) < size {
				break
			}
			body := buf[8:size]
			buf = buf[size:]
			switch {
			case obj == display && op == 0: // wl_display.error: object, code, message
				msg := ""
				if len(body) >= 8 {
					msg, _ = argString(body[8:])
				}
				return "", fmt.Errorf("the compositor refused: %s", msg)
			case obj == registry && op == 0 && len(body) >= 8: // wl_registry.global: name, interface, version
				name := le.Uint32(body)
				iface, rest := argString(body[4:])
				if iface == "wl_seat" && !seatBound && len(rest) >= 4 {
					seatBound = true
					version := min(le.Uint32(rest), 5)
					// wl_registry.bind: name, interface, version, new id
					args := append(u32(name), str("wl_seat")...)
					args = append(args, u32(version, seat)...)
					if err := send(registry, 0, args); err != nil {
						return "", err
					}
				}
			case obj == seat && op == 0 && len(body) >= 4: // wl_seat.capabilities
				if le.Uint32(body)&2 != 0 && !asked {
					asked = true
					// wl_seat.get_keyboard
					if err := send(seat, 1, u32(keyboard)); err != nil {
						return "", err
					}
				}
			case obj == keyboard && op == 0 && len(body) >= 8: // wl_keyboard.keymap: format, (the file), size
				format, n := le.Uint32(body), int(le.Uint32(body[4:]))
				if len(fds) == 0 {
					return "", errors.New("the compositor sent a keymap without its file")
				}
				f := os.NewFile(uintptr(fds[0]), "keymap")
				fds = fds[1:]
				defer f.Close()
				if format != 1 {
					return "", fmt.Errorf("the compositor's keymap is of a kind nobody knows (%d)", format)
				}
				if n <= 0 || n > 4<<20 {
					return "", errors.New("the compositor's keymap has an impossible size")
				}
				text := make([]byte, n)
				if _, err := f.ReadAt(text, 0); err != nil {
					return "", fmt.Errorf("the compositor's keymap could not be read: %w", err)
				}
				return strings.TrimRight(string(text), "\x00"), nil
			}
		}
		if err := read(); err != nil {
			if asked {
				return "", fmt.Errorf("the compositor sent no keymap: %w", err)
			}
			if seatBound {
				return "", fmt.Errorf("this session has no keyboard yet: %w", err)
			}
			return "", fmt.Errorf("the compositor named no seat: %w", err)
		}
	}
}
