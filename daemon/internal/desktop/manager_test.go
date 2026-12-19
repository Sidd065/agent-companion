package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A locked screen, as the Manager deals with it. (The test screen can be
// locked the way GNOME's is: nothing is shown until the daemon has unlocked
// it, and the daemon locks it again.)

func lockedManager(t *testing.T) (*Manager, string, *atomic.Int32) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "screen.jsonl")
	changes := &atomic.Int32{}
	m := NewManager(Config{Fake: "320x240", FakeLog: log, FakeLocked: true, Linger: 150 * time.Millisecond, UnlockWait: 600 * time.Millisecond,
		OnChange: func() { changes.Add(1) }, Logf: t.Logf})
	t.Cleanup(m.Close)
	return m, log, changes
}

func locks(t *testing.T, log string) string {
	t.Helper()
	b, _ := os.ReadFile(log)
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		switch {
		case strings.Contains(line, `"kind":"unlock"`):
			out = append(out, "unlock")
		case strings.Contains(line, `"kind":"lock"`):
			out = append(out, "lock")
		}
	}
	return strings.Join(out, " ")
}

func TestManager_ALockedScreen_IsUnlockedForAViewer_AndLockedAgainWhenItLeaves(t *testing.T) {
	m, log, changes := lockedManager(t)

	info := m.Info()
	if info.Available || !info.Locked || !info.CanUnlock || info.Problem == "" {
		t.Fatalf("a locked screen: %+v", info)
	}
	// Whoever tries to look is told why there is nothing to see.
	s, c := memPair()
	err := m.Serve(s, Request{})
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("looking at a locked screen: %v", err)
	}
	if bin, data, err := c.ReadMessage(); err != nil || bin || !strings.Contains(string(data), `"locked":true`) {
		t.Fatalf("what the viewer was told: %s (%v)", data, err)
	}

	if err := m.Unlock(); err != nil {
		t.Fatal(err)
	}
	if info := m.Info(); !info.Available || info.Locked {
		t.Fatalf("after unlocking: %+v", info)
	}
	if changes.Load() != 1 {
		t.Errorf("the apps were told %d times that it changed", changes.Load())
	}
	v, done := look(t, m, Request{}, allEncodings...)
	waitFor(t, "the picture", func() bool { return near(v.at(50, 50), FakeRed, 12) })
	// It stays open for as long as somebody looks, however long that is.
	time.Sleep(900 * time.Millisecond)
	if info := m.Info(); info.Locked || info.Viewers != 1 {
		t.Fatalf("while somebody looks: %+v", info)
	}
	_ = v.conn.Close()
	<-done
	// The screen says it is locked a moment before the lock is written down and the apps are told (lockAgain):
	// wait for all three.
	waitFor(t, "the lock to be back", func() bool {
		return m.Info().Locked && locks(t, log) == "unlock lock" && changes.Load() == 2
	})
}

func TestManager_AScreenUnlockedForNobody_IsLockedAgain(t *testing.T) {
	m, log, _ := lockedManager(t)
	if err := m.Unlock(); err != nil {
		t.Fatal(err)
	}
	if m.Info().Locked {
		t.Fatal("still locked")
	}
	waitFor(t, "the lock to be back and written down", func() bool { return m.Info().Locked && locks(t, log) == "unlock lock" })
}

func TestManager_AScreenThatWasOpen_IsNotLockedByALook(t *testing.T) {
	log := filepath.Join(t.TempDir(), "screen.jsonl")
	m := NewManager(Config{Fake: "320x240", FakeLog: log, Linger: 100 * time.Millisecond, UnlockWait: 300 * time.Millisecond, Logf: t.Logf})
	t.Cleanup(m.Close)
	// An app that asks for the lock to be taken away where there is none.
	if err := m.Unlock(); err != nil {
		t.Fatal(err)
	}
	v, done := look(t, m, Request{}, allEncodings...)
	waitFor(t, "the picture", func() bool { return near(v.at(50, 50), FakeRed, 12) })
	_ = v.conn.Close()
	<-done
	time.Sleep(700 * time.Millisecond)
	if m.Info().Locked {
		t.Fatal("the daemon locked a screen that its user had left open")
	}
	if got := locks(t, log); got != "" {
		t.Errorf("the lock: %s", got)
	}
}

func TestManager_ThatStops_LocksWhatItUnlocked(t *testing.T) {
	m, log, _ := lockedManager(t)
	if err := m.Unlock(); err != nil {
		t.Fatal(err)
	}
	m.Close()
	if got := locks(t, log); got != "unlock lock" {
		t.Errorf("the lock: %s", got)
	}
}

// A daemon that stops does not tell its viewers that the screen went away:
// their connection just drops, and the apps come back when the daemon is back.
// (Told "ended", the phone gives up and says "The screen is no longer there.")
func TestManager_ThatStops_DropsItsViewersWithoutSayingTheScreenIsGone(t *testing.T) {
	m := NewManager(Config{Fake: "320x240", Logf: t.Logf})
	t.Cleanup(m.Close)
	v, done := look(t, m, Request{}, allEncodings...)
	waitFor(t, "the picture", func() bool { return near(v.at(50, 50), FakeRed, 12) })

	m.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer is still served after the daemon stopped")
	}
	waitFor(t, "the connection to drop", func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		return v.closed
	})
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, msg := range v.texts {
		if msg["type"] == "ended" || msg["type"] == "error" {
			t.Fatalf("the viewer was told %v", msg)
		}
	}
}
