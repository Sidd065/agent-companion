package desktop

import (
	"image/png"
	"os"
	"testing"
	"time"
)

// A look at the desktop of the computer the test runs on, for whoever wants
// to see what the daemon makes of a real session. It is not part of any
// normal run: it only does something when AGENTC_TEST_REAL_DESKTOP says what.
//
//	AGENTC_TEST_REAL_DESKTOP=info     says what the daemon finds, and changes nothing
//	AGENTC_TEST_REAL_DESKTOP=look     shows the desktop for a moment (unlocking it first if
//	                                  it is locked, and locking it again), and writes the
//	                                  picture to AGENTC_TEST_REAL_PICTURE if that is set
//
// The test can be built for another computer (GOARCH=arm64 go test -c) and run there by itself.
func TestReal_ThisComputersDesktop(t *testing.T) {
	what := os.Getenv("AGENTC_TEST_REAL_DESKTOP")
	if what != "info" && what != "look" {
		t.Skip("only on request (AGENTC_TEST_REAL_DESKTOP=info or look)")
	}
	// AGENTC_TEST_REAL_MONITOR=eDP-1 shows that monitor even where the daemon would not choose it.
	planMonitor = os.Getenv("AGENTC_TEST_REAL_MONITOR")
	defer func() { planMonitor = "" }()
	m := NewManager(Config{Logf: t.Logf})
	defer m.Close()
	info := m.Info()
	t.Logf("the daemon finds: %+v", info)
	if what == "info" {
		return
	}
	wasLocked := info.Locked
	if info.Locked {
		if !info.CanUnlock {
			t.Fatal("locked, and the daemon cannot unlock it")
		}
		start := time.Now()
		if err := m.Unlock(); err != nil {
			t.Fatalf("unlock: %v", err)
		}
		t.Logf("unlocked in %v", time.Since(start).Round(time.Millisecond))
		info = m.Info()
		t.Logf("after unlocking: %+v", info)
	}
	if !info.Available {
		t.Fatalf("not available: %s", info.Problem)
	}
	t.Setenv("AGENTC_DESKTOP_ENCODER", "jpeg")
	// What this test's viewer can read: the daemon's own JPEG tiles, or (AGENTC_TEST_REAL_RAW=1, for a desktop
	// that is shown through a VNC server) raw pixels, which every VNC server can send.
	encodings := allEncodings
	raw := os.Getenv("AGENTC_TEST_REAL_RAW") != ""
	if raw {
		encodings = []int32{0, pseudoDesktopSize, pseudoCursor}
	}
	c, done := look(t, m, Request{Width: 1280, Height: 800}, encodings...)
	t.Logf("the screen is %dx%d", c.fb.Bounds().Dx(), c.fb.Bounds().Dy())
	// Let it paint, move the pointer a little, and keep what is seen.
	time.Sleep(1500 * time.Millisecond)
	for i := 0; i < 10; i++ {
		c.pointer(0, 200+i*30, 200+i*10)
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond)
	c.mu.Lock()
	updates, cursors := c.updates, c.cursors
	c.mu.Unlock()
	t.Logf("%d updates of the picture arrived, and %d shapes of the pointer", updates, cursors)
	c.mu.Lock()
	if c.err != nil {
		t.Errorf("the test's viewer gave up: %v", c.err)
	}
	c.mu.Unlock()
	switch {
	case raw:
		// A VNC server that leaves the pointer to the viewer (wayvnc does) sends its shape, and no new
		// picture for a pointer that moves over a still screen.
		if updates < 1 {
			t.Errorf("no picture arrived")
		}
		if updates < 2 && cursors == 0 {
			t.Errorf("the pointer is neither in the picture nor given to the viewer to draw")
		}
	case updates < 2:
		t.Errorf("the picture did not change when the pointer moved")
	}
	if path := os.Getenv("AGENTC_TEST_REAL_PICTURE"); path != "" {
		c.mu.Lock()
		f, err := os.Create(path)
		if err == nil {
			err = png.Encode(f, c.fb)
			_ = f.Close()
		}
		c.mu.Unlock()
		if err != nil {
			t.Errorf("the picture could not be written: %v", err)
		}
	}
	t.Logf("while it is shown: %+v", m.Info())
	_ = c.conn.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the viewer's leaving was not noticed")
	}
	if wasLocked {
		// The daemon locks again a moment after the last viewer has left.
		deadline := time.Now().Add(20 * time.Second)
		for !m.Info().Locked {
			if time.Now().After(deadline) {
				t.Fatal("THE SCREEN WAS NOT LOCKED AGAIN")
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Logf("locked again")
	}
}
