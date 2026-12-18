//go:build windows

package daemon

import (
	"os/exec"
	"syscall"
)

// setSysProcAttr sets platform-specific process attributes for daemon detachment.
// On Windows, we use CREATE_NEW_PROCESS_GROUP to detach from the console.
func setSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
}

// Windows does not support Unix signal 0. A zero-timeout wait distinguishes
// a live process from an exited process whose handle is still open.
func isProcessRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return err == syscall.ERROR_ACCESS_DENIED
	}
	defer syscall.CloseHandle(handle)
	status, err := syscall.WaitForSingleObject(handle, 0)
	return err == nil && status == syscall.WAIT_TIMEOUT
}
