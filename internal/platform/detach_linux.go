//go:build linux

package platform

import (
	"os/exec"
	"syscall"
)

func SuppressConsoleWindow(_ *exec.Cmd) {}

func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
