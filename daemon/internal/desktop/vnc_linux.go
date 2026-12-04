package desktop

import (
	"os/exec"
	"syscall"
)

// endWithParent has the kernel end the program when the thread that starts it is gone.
func endWithParent(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGTERM
}
