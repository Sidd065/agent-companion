// Package procinfo answers the few questions the daemon asks about processes
// and about the machine it runs on: what a process was started with, how much
// memory it holds, whether it has exited, how much memory is left and how
// loaded the machine is.
//
// Linux answers all of them from /proc. macOS has no /proc: there the answers
// come from sysctl, and from ps for the one figure sysctl does not give (the
// memory a process holds). Everything that asked /proc directly used to find
// nothing on a Mac and carry on as if nothing were there: no memory figures
// in the health view, Claude Code sessions running in a terminal never shown
// as live, and a cloudflared that had exited taken for a running one.
package procinfo

import (
	"encoding/binary"
	"errors"
	"strconv"
	"strings"
)

// Host is what the machine has to spare. A figure the system does not offer is
// zero: macOS has no counterpart of Linux's memory pressure (PSI) numbers.
type Host struct {
	MemTotalKiB     int64
	MemAvailableKiB int64
	// PSISomeAvg10 and PSIFullAvg10 are the share of the last ten seconds in
	// which some, or all, tasks waited for memory (Linux /proc/pressure).
	// PSIKnown says whether the system measures this at all: macOS does not,
	// and neither does a Linux kernel started without it. Zero then means
	// "not measured", not "no pressure".
	PSISomeAvg10 float64
	PSIFullAvg10 float64
	PSIKnown     bool
	LoadAvg1     float64
	LoadAvg5     float64
}

// parseProcArgs2 reads what macOS's kern.procargs2 gives for a process: the
// number of arguments, the path it was started from, padding, and then the
// arguments themselves (the environment follows and is left alone).
func parseProcArgs2(b []byte) ([]string, error) {
	if len(b) < 4 {
		return nil, errors.New("short procargs2")
	}
	argc := int(binary.LittleEndian.Uint32(b[:4]))
	b = b[4:]
	i := strings.IndexByte(string(b), 0) // the path it was started from
	if i < 0 {
		return nil, errors.New("bad procargs2")
	}
	b = b[i:]
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	args := make([]string, 0, argc)
	for len(args) < argc && len(b) > 0 {
		j := strings.IndexByte(string(b), 0)
		if j < 0 {
			args = append(args, string(b))
			break
		}
		args = append(args, string(b[:j]))
		b = b[j+1:]
	}
	return args, nil
}

// parsePsTable reads the output of `ps -axo pid=,rss=`: a process id and the
// memory it holds, in KiB, on each line.
func parsePsTable(out string) map[int]int64 {
	table := map[int]int64{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		rss, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		table[pid] = rss
	}
	return table
}

// parseLoadAvg reads macOS's vm.loadavg: three fixed-point averages (1, 5 and
// 15 minutes) and, after padding to eight bytes, what they are scaled by.
func parseLoadAvg(b []byte) (one, five float64) {
	if len(b) < 24 {
		return 0, 0
	}
	scale := float64(binary.LittleEndian.Uint64(b[16:24]))
	if scale <= 0 {
		return 0, 0
	}
	return float64(binary.LittleEndian.Uint32(b[0:4])) / scale, float64(binary.LittleEndian.Uint32(b[4:8])) / scale
}

// statState returns the state letter of a Linux /proc/<pid>/stat line. The
// command name before it is in brackets and may itself hold spaces and
// brackets ("(tmux: server)"), so the state is what follows the last ")".
func statState(stat string) string {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return ""
	}
	f := strings.Fields(stat[i+1:])
	if len(f) == 0 {
		return ""
	}
	return f[0]
}
