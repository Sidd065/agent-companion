package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agentc/internal/desktop"
	"agentc/internal/secure"

	"github.com/flynn/noise"
)

// desktopDial opens a connection of the kind a desktop viewer has, as that device.
func desktopDial(t *testing.T, h *shareHarness, key noise.DHKey) (*secure.Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return secure.Dial(ctx, secure.ClientConfig{URL: h.ts.URL, DaemonKey: h.daemonPub, DeviceKey: key, Mode: secure.ModeConnect,
		Hello: secure.Hello{V: 1, Purpose: "desktop", Name: "TestTablet", Platform: "android", App: "test"}})
}

// The desktop reaches a paired device through a connection of its own: the
// device says what it wants, and from there on it is RFB.
func TestDesktop_APairedDeviceLooksAtTheDesktop(t *testing.T) {
	h := newShareHarness(t, true)
	h.srv.Desktop = desktop.NewManager(desktop.Config{Fake: "640x480"})
	t.Cleanup(h.srv.Desktop.Close)
	t.Setenv("AGENTC_DESKTOP_ENCODER", "jpeg") // the same on every machine

	hello := h.owner.call(t, "hello", map[string]any{"device": "Owner's laptop", "app": "test"}).(map[string]any)
	if !strings.Contains(asJSON(hello["capabilities"]), `"desktop"`) {
		t.Fatalf("the daemon does not say that it knows about desktops: %v", hello["capabilities"])
	}
	info := h.owner.call(t, "desktop.info", nil).(map[string]any)
	if info["available"] != true || info["kind"] != "test" || info["resizable"] != true || info["viewers"].(float64) != 0 || info["video"] == "" {
		t.Fatalf("desktop.info before anyone looks: %v", info)
	}
	events := &eventLog{c: h.owner}

	conn, err := desktopDial(t, h, h.devKey)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	start, _ := json.Marshal(map[string]any{"type": "start", "width": 800, "height": 600, "quality": "balanced"})
	if err := conn.WriteMessage(secure.TextMessage, start); err != nil {
		t.Fatal(err)
	}
	var rfb []byte
	var texts []map[string]any
	need := func(n int) []byte {
		for len(rfb) < n {
			_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			mt, data, err := conn.ReadMessage()
			if err != nil {
				t.Fatalf("reading from the daemon: %v (have %d of %d bytes; texts %v)", err, len(rfb), n, texts)
			}
			if mt == secure.TextMessage {
				var m map[string]any
				_ = json.Unmarshal(data, &m)
				texts = append(texts, m)
				continue
			}
			rfb = append(rfb, data...)
		}
		b := rfb[:n]
		rfb = rfb[n:]
		return b
	}
	send := func(b []byte) {
		if err := conn.WriteMessage(secure.BinaryMessage, b); err != nil {
			t.Fatal(err)
		}
	}
	if v := string(need(12)); v != "RFB 003.008\n" {
		t.Fatalf("the daemon's greeting: %q", v)
	}
	send([]byte("RFB 003.008\n"))
	// No password: whoever is here is a paired device on an encrypted connection.
	if types := need(2); !bytes.Equal(types, []byte{1, 1}) {
		t.Fatalf("ways to sign in: %v", types)
	}
	send([]byte{1})
	need(4)
	send([]byte{1})
	init := need(24)
	if w, hh := binary.BigEndian.Uint16(init), binary.BigEndian.Uint16(init[2:]); w != 640 || hh != 480 {
		t.Fatalf("the screen is %dx%d", w, hh)
	}
	need(int(binary.BigEndian.Uint32(init[20:])))
	send([]byte{2, 0, 0, 1, 0, 0, 0, 7})                   // I can show Tight
	send([]byte{3, 0, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff}) // show me everything
	if kind := need(1)[0]; kind != 0 {
		t.Fatalf("the first message after the greeting is of kind %d, not a picture", kind)
	}
	head := need(3 + 12)
	if n := binary.BigEndian.Uint16(head[1:]); n == 0 {
		t.Fatal("a picture without rectangles")
	}
	if enc := int32(binary.BigEndian.Uint32(head[3+8:])); enc != 7 {
		t.Fatalf("the picture is encoded as %d", enc)
	}

	// The apps are told that somebody looks.
	changed := events.wait(t, "word that the desktop is being looked at", func(ev string, d map[string]any) bool {
		return ev == "desktop.changed" && d["viewers"].(float64) == 1
	})
	if changed["kind"] != "test" {
		t.Errorf("desktop.changed: %v", changed)
	}
	ready := false
	for _, m := range texts {
		if m["type"] == "ready" && m["width"].(float64) == 640 && m["smoothScroll"] == true {
			ready = true
		}
	}
	if !ready {
		t.Errorf("no word from the daemon that the screen is ready: %v", texts)
	}
	_ = conn.Close()
	events.wait(t, "word that nobody looks any more", func(ev string, d map[string]any) bool {
		return ev == "desktop.changed" && d["viewers"].(float64) == 0
	})
}

func TestDesktop_OnlyPairedDevicesGetToIt(t *testing.T) {
	h := newShareHarness(t, true)
	h.srv.Desktop = desktop.NewManager(desktop.Config{Fake: "640x480"})
	t.Cleanup(h.srv.Desktop.Close)

	// A device that is not paired: no connection at all.
	stranger, _ := noise.DH25519.GenerateKeypair(rand.Reader)
	if c, err := desktopDial(t, h, stranger); err == nil {
		_ = c.Close()
		t.Fatal("a device that is not paired got a desktop connection")
	}

	// The holder of a share link who asks for the desktop gets what a link gives: its session, nothing else.
	sid := h.session(t, "Thread", "hello")
	_, id, key := h.link(t, sid, map[string]any{"prompt": "direct", "show": "all"})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	visit, _ := noise.DH25519.GenerateKeypair(rand.Reader)
	guest, err := secure.Dial(ctx, secure.ClientConfig{URL: h.ts.URL, DaemonKey: h.daemonPub, DeviceKey: visit, Mode: secure.ModeShare, PairID: id, PSK: key,
		Hello: secure.Hello{V: 1, Purpose: "desktop"}})
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	_ = guest.WriteMessage(secure.TextMessage, []byte(`{"type":"start","width":800,"height":600}`))
	_ = guest.WriteMessage(secure.TextMessage, []byte(`{"id":1,"method":"desktop.info","params":{}}`))
	_ = guest.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		mt, data, err := guest.ReadMessage()
		if err != nil {
			t.Fatalf("the guest's connection: %v", err)
		}
		if mt == secure.BinaryMessage || bytes.Contains(data, []byte("RFB")) {
			t.Fatalf("the holder of a share link was sent a desktop: %q", data)
		}
		var m map[string]any
		_ = json.Unmarshal(data, &m)
		if m["id"] != nil {
			if m["error"] == nil {
				t.Fatalf("the holder of a share link was told about the desktop: %s", data)
			}
			break
		}
	}
	if n := h.srv.Desktop.Info().Viewers; n != 0 {
		t.Errorf("%d viewers of the desktop after a guest asked for it", n)
	}
}

func TestDesktop_SwitchedOff_IsNotOffered(t *testing.T) {
	h := newShareHarness(t, true)
	hello := h.owner.call(t, "hello", map[string]any{"device": "Owner's laptop", "app": "test"}).(map[string]any)
	if strings.Contains(asJSON(hello["capabilities"]), `"desktop"`) {
		t.Errorf("a daemon without a desktop says it has one: %v", hello["capabilities"])
	}
	if info := h.owner.call(t, "desktop.info", nil).(map[string]any); info["available"] == true || info["problem"] == nil {
		t.Errorf("desktop.info: %v", info)
	}
	h.srv.Desktop = desktop.NewManager(desktop.Config{Fake: "640x480", Disabled: true})
	if info := h.owner.call(t, "desktop.info", nil).(map[string]any); info["available"] == true || !strings.Contains(info["problem"].(string), "switched off") {
		t.Errorf("desktop.info of a daemon whose desktop is switched off: %v", info)
	}
	conn, err := desktopDial(t, h, h.devKey)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.WriteMessage(secure.TextMessage, []byte(`{"type":"start"}`))
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	mt, data, err := conn.ReadMessage()
	if err != nil || mt != secure.TextMessage || !strings.Contains(string(data), "switched off") {
		t.Errorf("what a viewer of a switched-off desktop is told: %q %v", data, err)
	}
}
