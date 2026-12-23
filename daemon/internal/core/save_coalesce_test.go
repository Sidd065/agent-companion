package core

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// When disk writes take longer than saveDebounce, rapid session updates must
// coalesce into at most one follow-up save instead of stacking goroutines on
// saveMu (which otherwise stalls finishPrompt and blocks Claude stdout reading).
func TestScheduleSaveCoalescesSlowWrites(t *testing.T) {
	oldDebounce := saveDebounce
	saveDebounce = 15 * time.Millisecond
	defer func() { saveDebounce = oldDebounce }()

	var writes atomic.Int32
	blockFirst := make(chan struct{})
	firstStarted := make(chan struct{})
	oldWrite := writeSessionFile
	writeSessionFile = func(path string, b []byte) error {
		n := writes.Add(1)
		if n == 1 {
			close(firstStarted)
			<-blockFirst
		}
		return oldWrite(path, b)
	}
	defer func() { writeSessionFile = oldWrite }()

	dir := t.TempDir()
	mgr := NewManager(Config{
		StateDir:  filepath.Join(dir, "state"),
		ConfigDir: filepath.Join(dir, "config"),
		HomeDir:   dir,
	}, NewHub())
	t.Cleanup(mgr.Shutdown)

	s := newSession(mgr, SessionMeta{ID: "slow-save-test", Agent: "claude", Cwd: dir, Title: "Slow"})
	s.mu.Lock()
	s.tr.AddNotice("info", "msg-0")
	s.scheduleSaveLocked()
	s.mu.Unlock()

	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first save did not start")
	}

	// Hammer scheduleSaveLocked for 10x saveDebounce while the first write is blocked.
	for i := 0; i < 20; i++ {
		s.mu.Lock()
		s.tr.AddNotice("info", "burst")
		s.scheduleSaveLocked()
		s.mu.Unlock()
		time.Sleep(8 * time.Millisecond)
	}

	// Release the first slow write.
	close(blockFirst)

	// Wait for the single coalesced follow-up save to persist the burst.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if writes.Load() >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(80 * time.Millisecond)

	if got := writes.Load(); got != 2 {
		t.Fatalf("writes = %d, want exactly 2 (initial + 1 coalesced follow-up)", got)
	}

	// Synchronous saveSession after the burst must complete promptly without a backlog.
	t0 := time.Now()
	mgr.saveSession(s)
	if d := time.Since(t0); d > 500*time.Millisecond {
		t.Fatalf("synchronous saveSession took %v, expected immediate completion", d)
	}
	if _, err := os.Stat(mgr.sessionFile("slow-save-test")); err != nil {
		t.Fatalf("session file missing: %v", err)
	}
}
