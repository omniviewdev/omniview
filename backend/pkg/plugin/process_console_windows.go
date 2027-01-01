//go:build windows

package plugin

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// hideConsoleWindow gives the plugin's process a console without a window. The installed app has no console, so Windows
// would otherwise open a window for each plugin. The console tools that a plugin starts share the hidden console.
func hideConsoleWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
