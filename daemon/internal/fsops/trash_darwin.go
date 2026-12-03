//go:build darwin

package fsops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// trash moves a path into the user's Trash (~/.Trash), where the Finder shows
// it and it can be dragged back out. unsupported says it could not go there:
// the path is on another disk (each disk has a trash of its own, which is not
// handled here), or macOS does not let this program into the Trash. The caller
// then offers to delete for good instead; nothing has been touched.
func (f FS) trash(_ context.Context, p string) (unsupported bool, err error) {
	dir := filepath.Join(f.HomeDir(), ".Trash")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return true, err
	}
	taken := func(name string) bool {
		// Anything but a clear "not there" counts as taken: macOS may refuse even to say what is in the Trash.
		_, err := os.Lstat(filepath.Join(dir, name))
		return !errors.Is(err, os.ErrNotExist)
	}
	dst := filepath.Join(dir, trashName(filepath.Base(p), taken, time.Now()))
	err = os.Rename(p, dst)
	if err == nil {
		return false, nil
	}
	if errors.Is(err, syscall.EXDEV) || errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EPERM) {
		return true, err
	}
	return false, err
}
