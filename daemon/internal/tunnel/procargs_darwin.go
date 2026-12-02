//go:build darwin

package tunnel

import (
	"encoding/binary"
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

// procArgs returns pid's argv. macOS has no /proc, so it reads kern.procargs2:
// int32 argc, the exec path, NUL padding, then argc NUL-terminated arguments.
func procArgs(pid int) ([]string, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, err
	}
	if len(b) < 4 {
		return nil, errors.New("short procargs2")
	}
	argc := int(binary.LittleEndian.Uint32(b[:4]))
	b = b[4:]
	i := strings.IndexByte(string(b), 0) // skip the exec path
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
