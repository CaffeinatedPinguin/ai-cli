//go:build windows

package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

func StateFileBusy(err error) bool {
	return errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.Errno(33))
}

var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var getProcessTimes = kernel32.NewProc("GetProcessTimes")
var waitForSingleObject = kernel32.NewProc("WaitForSingleObject")
var getExitCodeProcess = kernel32.NewProc("GetExitCodeProcess")

func PrepareWorkerTimeout(_ *exec.Cmd) {} // The Windows worker already has CREATE_NO_WINDOW.

func StopWorker(pid int, identity string) error {
	// Keep the process object alive so Windows cannot recycle the PID during taskkill.
	handle, err := syscall.OpenProcess(0x1000, false, uint32(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
	if err != nil {
		return fmt.Errorf("opening worker process: %w", err)
	}
	defer syscall.CloseHandle(handle)
	if identity == "" || ProcessStatus(pid, identity) != "alive" {
		return errors.New("cannot confirm worker process identity")
	}
	systemRoot := os.Getenv("SystemRoot")
	if !filepath.IsAbs(systemRoot) {
		return errors.New("SystemRoot is missing or not an absolute path")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(systemRoot, "System32", "taskkill.exe"),
		"/pid", strconv.Itoa(pid), "/t", "/f")
	SuppressConsoleWindow(cmd)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("taskkill: %w: %s", err, output)
	}
	return nil
}

func ProcessIdentity(pid int) string {
	h, err := syscall.OpenProcess(0x1000, false, uint32(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	var created, exited, kernel, user syscall.Filetime
	r, _, _ := getProcessTimes.Call(uintptr(h), uintptr(unsafe.Pointer(&created)), uintptr(unsafe.Pointer(&exited)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if r == 0 {
		return ""
	}
	return fmt.Sprintf("%08x%08x", created.HighDateTime, created.LowDateTime)
}

func ProcessStatus(pid int, expected string) string {
	h, err := syscall.OpenProcess(0x1000|syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if errno, ok := err.(syscall.Errno); ok && errno == 87 {
			return "dead"
		}
		return "unknown"
	}
	defer syscall.CloseHandle(h)
	wait, _, _ := waitForSingleObject.Call(uintptr(h), 0)
	if wait == 0 {
		return "dead"
	}
	if wait != 258 {
		return "unknown"
	}
	var exitCode uint32
	r, _, _ := getExitCodeProcess.Call(uintptr(h), uintptr(unsafe.Pointer(&exitCode)))
	if r == 0 {
		return "unknown"
	}
	if exitCode != 259 {
		return "dead"
	}
	got := ProcessIdentity(pid)
	if got == "" {
		return "unknown"
	}
	if got != expected {
		return "dead"
	}
	return "alive"
}
