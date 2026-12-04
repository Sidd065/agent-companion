package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"agentc/internal/core"
	"agentc/internal/desktop"
	"agentc/internal/secure"
)

// The computer's desktop, shown to a paired device (internal/desktop).
//
// As a terminal has, a desktop has a connection of its own (purpose
// "desktop"): pictures are many and large, and must not hold up the rest.
// Only paired devices get here; the holder of a share link never does.

// CapDesktop tells an app that this daemon knows about desktops at all.
// Whether this computer has one to show is what desktop.info says.
const CapDesktop = "desktop"

// desktopConn is the encrypted connection as a desktop's transport.
type desktopConn struct{ c *secure.Conn }

func (d desktopConn) ReadMessage() (bool, []byte, error) {
	mt, data, err := d.c.ReadMessage()
	if err == nil {
		d.c.ExtendRead(75 * time.Second)
	}
	return mt == secure.BinaryMessage, data, err
}

func (d desktopConn) WriteBinary(p []byte) error { return d.c.WriteMessage(secure.BinaryMessage, p) }
func (d desktopConn) WriteText(p []byte) error   { return d.c.WriteMessage(secure.TextMessage, p) }
func (d desktopConn) Close() error               { return d.c.Close() }

func (s *Server) serveDesktop(conn *secure.Conn) {
	defer conn.Close()
	fail := func(msg string) {
		b, _ := json.Marshal(map[string]any{"type": "error", "message": msg})
		_ = conn.WriteMessage(secure.TextMessage, b)
	}
	if s.Desktop == nil {
		fail("This daemon does not show desktops.")
		return
	}
	conn.KeepAlive(25 * time.Second)
	// The viewer speaks first: what it would like. That it can say anything
	// at all shows that it holds the keys of this connection.
	mt, data, err := conn.ReadMessage()
	if err != nil {
		return
	}
	var start struct {
		Type string `json:"type"`
		desktop.Request
	}
	if mt != secure.TextMessage || json.Unmarshal(data, &start) != nil || start.Type != "start" {
		fail("A desktop connection starts with a \"start\" message.")
		return
	}
	who := "?"
	if conn.Device != nil {
		who = conn.Device.Name
	}
	log.Printf("desktop: %s is looking (asked for %dx%d, %q)", who, start.Width, start.Height, start.Quality)
	// Tell the apps that somebody looks, shortly after it began and when it is over.
	announce := func() { s.Mgr.Hub().Broadcast("desktop.changed", s.Desktop.Info()) }
	t := time.AfterFunc(500*time.Millisecond, announce)
	err = s.Desktop.Serve(desktopConn{conn}, start.Request)
	t.Stop()
	if err != nil {
		log.Printf("desktop: %s: %v", who, err)
	} else {
		log.Printf("desktop: %s left", who)
	}
	announce()
}

func (s *Server) registerDesktopMethods() {
	m := s.methods
	m["desktop.info"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		if s.Desktop == nil {
			return desktop.Info{Problem: "This daemon does not show desktops."}, nil
		}
		return s.Desktop.Info(), nil
	}
	// The lock screen is taken away for whoever is about to look, and put back when they leave. A paired
	// device may ask for that: it can already do anything on this computer that its user can.
	m["desktop.unlock"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		if s.Desktop == nil {
			return nil, errors.New("this daemon does not show desktops")
		}
		if err := s.Desktop.Unlock(); err != nil {
			return nil, err
		}
		log.Printf("desktop: unlocked at the request of %s", c.Device)
		return s.Desktop.Info(), nil
	}
}
