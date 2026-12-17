//go:build windows

package bisect

import (
	"os/exec"
	"strconv"
)

func shellCmd(line string) *exec.Cmd { return exec.Command("cmd", "/C", line) }

func setProcAttr(c *exec.Cmd) {}

// killTree kills c and its children.
func killTree(c *exec.Cmd) {
	if c.Process != nil {
		_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)).Run()
		_ = c.Process.Kill()
	}
}
