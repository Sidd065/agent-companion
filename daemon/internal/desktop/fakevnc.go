package desktop

import (
	"errors"
	"net"
	"sync"
)

// A stand-in for a computer's own VNC server, for tests of the daemon and of
// the apps (Config.FakeVNC, AGENTC_DESKTOP_FAKE_VNC): the test screen, served
// over a socket by this package's own RFB server, and shown to the apps the
// way any VNC server's screen is: the daemon connects to it and passes the
// protocol on (vnc.go). What an app does on it is written down as on the test
// screen itself, and so is the picture quality it asks the server for.
//
// It is a VNC server as the apps meet one: no words beside the protocol reach
// it (no quality setting, no smooth scrolling, no figures), and it says
// nothing beside it either.

type standInVNC struct {
	mu    sync.Mutex
	ln    net.Listener
	inner *Manager
}

// address starts the stand-in if need be and says where it listens.
func (s *standInVNC) address(m *Manager) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		return s.ln.Addr().String(), nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	inner := NewManager(Config{Fake: m.cfg.Fake, FakeLog: m.cfg.FakeLog, Linger: m.cfg.Linger})
	s.ln, s.inner = ln, inner
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _ = inner.Serve(&streamTransport{c: c}, Request{}) }()
		}
	}()
	return ln.Addr().String(), nil
}

func (s *standInVNC) close() {
	s.mu.Lock()
	ln, inner := s.ln, s.inner
	s.ln, s.inner = nil, nil
	s.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	if inner != nil {
		inner.Close()
	}
}

// streamTransport is a plain connection as this package's server wants one:
// bytes of the protocol, and nothing else.
type streamTransport struct {
	c   net.Conn
	buf [32 << 10]byte
}

func (s *streamTransport) ReadMessage() (bool, []byte, error) {
	n, err := s.c.Read(s.buf[:])
	if n > 0 {
		return true, append([]byte(nil), s.buf[:n]...), nil
	}
	return true, nil, err
}

func (s *streamTransport) WriteBinary(p []byte) error {
	_, err := s.c.Write(p)
	return err
}

func (s *streamTransport) WriteText([]byte) error { return nil }
func (s *streamTransport) Close() error           { return s.c.Close() }

// standInBackend is the desktop that is shown through the stand-in.
type standInBackend struct {
	m *Manager
}

func (b *standInBackend) info() Info {
	return Info{Available: true, Kind: "vnc", Name: "Test screen"}
}

func (b *standInBackend) open(Request) (Source, error) {
	return nil, errors.New("a VNC server is talked to directly")
}

func (b *standInBackend) serve(t Transport, req Request) error {
	addr, err := b.m.standIn.address(b.m)
	if err == nil {
		var up net.Conn
		if up, err = dialVNC(addr); err == nil {
			return relayVNC(t, up, "", "Test screen", nil, b.m.cfg.Logf)
		}
	}
	_ = t.WriteText(mustJSON(map[string]any{"type": "error", "message": "The stand-in VNC server could not be started: " + err.Error()}))
	_ = t.Close()
	return err
}
