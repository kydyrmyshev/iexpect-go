//go:build unix

package runner

import (
	"os/exec"
	"syscall"
)

// killProcessGroup запускает команду в своей группе процессов и при отмене
// контекста убивает всю группу, а не только первый процесс.
func killProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
