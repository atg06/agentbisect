//go:build !windows

package bisect

import (
	"os/exec"
	"syscall"
)

func shellCmd(line string) *exec.Cmd { return exec.Command("sh", "-c", line) }

func setProcAttr(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// killTree kills the whole process group of c.
func killTree(c *exec.Cmd) {
	if c.Process != nil {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		_ = c.Process.Kill()
	}
}
