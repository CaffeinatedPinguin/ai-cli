//go:build linux

package main

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func stateFileBusy(_ error) bool { return false }

func prepareWorkerTimeout(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func stopWorker(pid int, identity string) error {
	if identity == "" || processStatus(pid, identity) != "alive" {
		return errors.New("cannot confirm worker process identity")
	}
	return syscall.Kill(-pid, syscall.SIGKILL)
}

func processIdentity(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	closeParen := strings.LastIndexByte(string(b), ')')
	if closeParen < 0 {
		return ""
	}
	fields := strings.Fields(string(b[closeParen+1:]))
	if len(fields) <= 19 {
		return ""
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(boot)) + ":" + fields[19] // boot ID + field 22 (starttime), protects against PID reuse/reboot.
}

func processStatus(pid int, expected string) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		if os.IsNotExist(err) {
			return "dead"
		}
		return "unknown"
	}
	closeParen := strings.LastIndexByte(string(b), ')')
	if closeParen < 0 {
		return "unknown"
	}
	fields := strings.Fields(string(b[closeParen+1:]))
	if len(fields) == 0 {
		return "unknown"
	}
	if fields[0] == "Z" {
		return "dead"
	}
	got := processIdentity(pid)
	if got == "" {
		if _, err := os.Stat("/proc/" + strconv.Itoa(pid)); os.IsNotExist(err) {
			return "dead"
		}
		return "unknown"
	}
	if got != expected {
		return "dead"
	}
	return "alive"
}
