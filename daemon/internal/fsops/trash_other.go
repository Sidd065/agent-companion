//go:build !darwin

package fsops

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// trash moves a path to the desktop's trash (through gio, which knows where
// that is for every disk). unsupported says there is no trash to use here: a
// machine without a desktop, or without gio. The caller then offers to delete
// for good instead.
func (f FS) trash(ctx context.Context, p string) (unsupported bool, err error) {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	out, err := exec.CommandContext(cctx, "gio", "trash", "--", p).CombinedOutput()
	cancel()
	if err == nil {
		return false, nil
	}
	msg := strings.TrimSpace(string(out))
	combined := strings.ToLower(msg + " " + err.Error())
	unsupported = errors.Is(err, exec.ErrNotFound)
	for _, sub := range []string{
		"not supported",
		"unable to find or create trash",
		"trash portal",
		"dbus",
		"message bus",
		"without x11",
		"connection is closed",
		"executable file not found",
	} {
		if strings.Contains(combined, sub) {
			unsupported = true
			break
		}
	}
	if msg != "" {
		return unsupported, errors.New(msg)
	}
	return unsupported, err
}
