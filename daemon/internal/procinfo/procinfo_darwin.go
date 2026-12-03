//go:build darwin

package procinfo

import (
	"os/exec"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Args returns what the process was started with.
func Args(pid int) ([]string, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, err
	}
	return parseProcArgs2(b)
}

// The memory each process holds, as ps last reported it. sysctl has no such
// figure, and asking ps once per process would start a program for every
// agent each time somebody opens the health view. One listing of all
// processes answers for all of them and is good for a second.
var (
	psMu    sync.Mutex
	psTable map[int]int64
	psAt    time.Time
)

// RSSKiB returns the memory the process holds, in KiB; 0 when it is not known.
func RSSKiB(pid int) int64 {
	if pid <= 0 {
		return 0
	}
	psMu.Lock()
	defer psMu.Unlock()
	if psTable == nil || time.Since(psAt) > time.Second {
		out, err := exec.Command("/bin/ps", "-axo", "pid=,rss=").Output()
		if err != nil {
			return 0
		}
		psTable, psAt = parsePsTable(string(out)), time.Now()
	}
	return psTable[pid]
}

// szomb is the state of a process that has exited and waits to be collected
// (SZOMB in <sys/proc.h>).
const szomb = 5

// Zombie reports whether the process has exited and is only waiting to be
// collected by its parent. Such a process still answers a signal.
func Zombie(pid int) bool {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp == nil {
		return false
	}
	return kp.Proc.P_stat == szomb
}

// ReadHost asks sysctl for the machine's memory and load.
//
// "Available" is what Activity Monitor leaves out of "Memory Used": the free
// pages and the ones the system gives up the moment something asks for memory
// (read-ahead it guessed at, memory programs marked as disposable, and files
// kept in memory).
func ReadHost() Host {
	var h Host
	if total, err := unix.SysctlUint64("hw.memsize"); err == nil {
		h.MemTotalKiB = int64(total / 1024)
	}
	if page, err := unix.SysctlUint32("hw.pagesize"); err == nil && page > 0 {
		var pages int64
		for _, name := range []string{
			"vm.page_free_count",
			"vm.page_speculative_count",
			"vm.page_purgeable_count",
			"vm.page_pageable_external_count",
		} {
			if v, err := unix.SysctlUint32(name); err == nil {
				pages += int64(v)
			}
		}
		h.MemAvailableKiB = pages * int64(page) / 1024
		if h.MemAvailableKiB > h.MemTotalKiB {
			h.MemAvailableKiB = h.MemTotalKiB
		}
	}
	if b, err := unix.SysctlRaw("vm.loadavg"); err == nil {
		h.LoadAvg1, h.LoadAvg5 = parseLoadAvg(b)
	}
	return h
}
