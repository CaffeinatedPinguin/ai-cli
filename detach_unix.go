//go:build linux

package main

import (
	"os/exec"
	"syscall"
)

func suppressConsoleWindow(_ *exec.Cmd) {}

func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
