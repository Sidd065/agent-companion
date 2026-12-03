//go:build !darwin

package procinfo

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Args returns what the process was started with.
func Args(pid int) ([]string, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(string(b), "\x00"), "\x00"), nil
}

// RSSKiB returns the memory the process holds, in KiB; 0 when it is not known.
func RSSKiB(pid int) int64 {
	if pid <= 0 {
		return 0
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				n, _ := strconv.ParseInt(f[1], 10, 64)
				return n
			}
		}
	}
	return 0
}

// Zombie reports whether the process has exited and is only waiting to be
// collected by its parent. Such a process still answers a signal.
func Zombie(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	return statState(string(b)) == "Z"
}

// ReadHost reads /proc/meminfo, /proc/pressure/memory and /proc/loadavg.
func ReadHost() Host {
	var h Host
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			v, _ := strconv.ParseInt(f[1], 10, 64)
			switch f[0] {
			case "MemTotal:":
				h.MemTotalKiB = v
			case "MemAvailable:":
				h.MemAvailableKiB = v
			}
		}
	}
	if b, err := os.ReadFile("/proc/pressure/memory"); err == nil {
		h.PSIKnown = true
		for _, line := range strings.Split(string(b), "\n") {
			for _, tok := range strings.Fields(line) {
				if strings.HasPrefix(tok, "avg10=") {
					v, _ := strconv.ParseFloat(strings.TrimPrefix(tok, "avg10="), 64)
					if strings.HasPrefix(line, "some ") {
						h.PSISomeAvg10 = v
					} else if strings.HasPrefix(line, "full ") {
						h.PSIFullAvg10 = v
					}
				}
			}
		}
	}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		f := strings.Fields(string(b))
		if len(f) >= 2 {
			h.LoadAvg1, _ = strconv.ParseFloat(f[0], 64)
			h.LoadAvg5, _ = strconv.ParseFloat(f[1], 64)
		}
	}
	return h
}
