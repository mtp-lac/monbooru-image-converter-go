//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps console tools from flashing a window on Windows.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
