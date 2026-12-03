package procinfo

import (
	"encoding/binary"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The same questions, on whichever of the two systems the tests run on.

func TestArgsOfThisProcess(t *testing.T) {
	args, err := Args(os.Getpid())
	if err != nil {
		t.Fatalf("Args(self): %v", err)
	}
	if len(args) == 0 || !strings.Contains(args[0], "procinfo") {
		t.Fatalf("Args(self) = %q, want the test binary first", args)
	}
	if len(args) != len(os.Args) {
		t.Fatalf("Args(self) has %d entries (%q), the process was started with %d (%q)", len(args), args, len(os.Args), os.Args)
	}
}

func TestArgsOfAnotherProcess(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skipf("no sleep to start: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	var args []string
	var err error
	// Right after the start the process may still be the copy of this one that is about to become `sleep`.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		args, err = Args(cmd.Process.Pid)
		if err == nil && len(args) == 2 && strings.HasSuffix(args[0], "sleep") {
			break
		}
	}
	if err != nil || !reflect.DeepEqual(args[1:], []string{"30"}) || !strings.HasSuffix(args[0], "sleep") {
		t.Fatalf("Args(sleep 30) = %q, %v", args, err)
	}
}

func TestArgsOfAProcessThatIsNotThere(t *testing.T) {
	// Process ids stop well below this on both systems.
	if args, err := Args(1 << 30); err == nil {
		t.Fatalf("Args of a process that does not exist = %q, want an error", args)
	}
}

func TestMemoryOfThisProcess(t *testing.T) {
	rss := RSSKiB(os.Getpid())
	// A Go test binary holds a few MiB at least, and never anything like 64 GiB.
	if rss < 512 || rss > 64<<20 {
		t.Fatalf("RSSKiB(self) = %d KiB", rss)
	}
	if got := RSSKiB(0); got != 0 {
		t.Fatalf("RSSKiB(0) = %d, want 0", got)
	}
	if got := RSSKiB(1 << 30); got != 0 {
		t.Fatalf("RSSKiB of a process that does not exist = %d, want 0", got)
	}
}

func TestZombie(t *testing.T) {
	if Zombie(os.Getpid()) {
		t.Fatal("this process is reported as exited")
	}
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Skipf("no true to start: %v", err)
	}
	pid := cmd.Process.Pid
	// It exits at once and stays a zombie until it is waited for: exactly the state that used to be taken for
	// "still running" on macOS.
	found := false
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if Zombie(pid) {
			found = true
			break
		}
	}
	_ = cmd.Wait()
	if !found {
		t.Fatal("a process that exited and was not yet waited for was never reported as a zombie")
	}
	if Zombie(pid) {
		t.Fatal("still a zombie after it was waited for")
	}
}

func TestHost(t *testing.T) {
	h := ReadHost()
	if h.MemTotalKiB < 256*1024 {
		t.Fatalf("total memory = %d KiB", h.MemTotalKiB)
	}
	if h.MemAvailableKiB <= 0 || h.MemAvailableKiB > h.MemTotalKiB {
		t.Fatalf("available memory = %d KiB of %d KiB", h.MemAvailableKiB, h.MemTotalKiB)
	}
	if h.LoadAvg1 < 0 || h.LoadAvg1 > 4096 || h.LoadAvg5 < 0 || h.LoadAvg5 > 4096 {
		t.Fatalf("load averages = %v, %v", h.LoadAvg1, h.LoadAvg5)
	}
	// macOS has no such figure; a Linux kernel may or may not (it is a start-up option).
	if runtime.GOOS == "darwin" && h.PSIKnown {
		t.Fatal("memory pressure reported as measured on macOS")
	}
	if _, err := os.Stat("/proc/pressure/memory"); (err == nil) != h.PSIKnown {
		t.Fatalf("PSIKnown = %v, but reading /proc/pressure/memory gives: %v", h.PSIKnown, err)
	}
	if !h.PSIKnown && (h.PSISomeAvg10 != 0 || h.PSIFullAvg10 != 0) {
		t.Fatalf("pressure figures %v %v without a measurement", h.PSISomeAvg10, h.PSIFullAvg10)
	}
	t.Logf("memory %d MiB, available %d MiB, load %.2f %.2f, pressure %.2f %.2f (measured: %v)",
		h.MemTotalKiB/1024, h.MemAvailableKiB/1024, h.LoadAvg1, h.LoadAvg5, h.PSISomeAvg10, h.PSIFullAvg10, h.PSIKnown)
}

// What macOS hands back, read on any system.

func procargs2(argc uint32, path string, pad int, rest ...string) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, argc)
	b = append(b, path...)
	b = append(b, make([]byte, pad)...)
	for _, s := range rest {
		b = append(b, s...)
		b = append(b, 0)
	}
	return b
}

func TestParseProcArgs2(t *testing.T) {
	b := procargs2(4, "/opt/homebrew/bin/cloudflared", 3,
		"cloudflared", "tunnel", "--url", "http://127.0.0.1:9473", "HOME=/Users/me", "PATH=/usr/bin")
	got, err := parseProcArgs2(b)
	want := []string{"cloudflared", "tunnel", "--url", "http://127.0.0.1:9473"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("parseProcArgs2 = %q, %v; want %q (the environment after the arguments is not part of them)", got, err, want)
	}
	// An argument that is empty stays an argument.
	got, err = parseProcArgs2(procargs2(3, "/bin/sh", 1, "sh", "", "x"))
	if err != nil || !reflect.DeepEqual(got, []string{"sh", "", "x"}) {
		t.Fatalf("parseProcArgs2 with an empty argument = %q, %v", got, err)
	}
	for name, bad := range map[string][]byte{"nothing": nil, "three bytes": {1, 0, 0}, "no end of the path": append([]byte{1, 0, 0, 0}, "/bin/sh"...)} {
		if got, err := parseProcArgs2(bad); err == nil {
			t.Errorf("%s: parseProcArgs2 = %q, want an error", name, got)
		}
	}
}

func TestParsePsTable(t *testing.T) {
	got := parsePsTable("    1  12345\n  431   2048\n66001 1048576\n\nnot a line\n 77 x\n")
	want := map[int]int64{1: 12345, 431: 2048, 66001: 1048576}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parsePsTable = %v, want %v", got, want)
	}
}

func TestParseLoadAvg(t *testing.T) {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint32(b[0:], 3072) // 1.5 at a scale of 2048
	binary.LittleEndian.PutUint32(b[4:], 1024) // 0.5
	binary.LittleEndian.PutUint32(b[8:], 512)
	binary.LittleEndian.PutUint64(b[16:], 2048)
	one, five := parseLoadAvg(b)
	if one != 1.5 || five != 0.5 {
		t.Fatalf("parseLoadAvg = %v, %v; want 1.5, 0.5", one, five)
	}
	if one, five := parseLoadAvg(b[:20]); one != 0 || five != 0 {
		t.Fatalf("a short answer gave %v, %v", one, five)
	}
	if one, five := parseLoadAvg(make([]byte, 24)); one != 0 || five != 0 {
		t.Fatalf("a scale of zero gave %v, %v", one, five)
	}
}

func TestStatState(t *testing.T) {
	cases := map[string]string{
		"4242 (cloudflared) S 1 4242 4242 0 -1": "S",
		"4243 (cloudflared) Z 1 4243 4243 0 -1": "Z",
		"99 (tmux: server) S 1 99 99 0 -1":      "S",
		"100 (a) Z b) Z 1 100 100 0 -1":         "Z",
		"101 (weird (name)) R 1 101 101 0 -1":   "R",
		"no brackets at all":                    "",
		"7 (ends here)":                         "",
	}
	for in, want := range cases {
		if got := statState(in); got != want {
			t.Errorf("statState(%q) = %q, want %q", in, got, want)
		}
	}
}
