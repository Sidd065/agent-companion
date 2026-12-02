//go:build !darwin

package tunnel

import (
	"fmt"
	"os"
	"strings"
)

// procArgs returns pid's argv from /proc.
func procArgs(pid int) ([]string, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(string(b), "\x00"), "\x00"), nil
}
