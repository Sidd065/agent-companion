//go:build !linux

package desktop

import "os/exec"

// endWithParent: only Linux has a word for it. (wayvnc, the one program started this way, only runs there.)
func endWithParent(*exec.Cmd) {}
