//go:build windows

package reveal

import (
	"os/exec"
	"syscall"
)

// setCommandLine gives explorer.exe the exact command line it reads: `/select,"path"`, the name quoted once and not the whole argument, which Go would otherwise do.
func setCommandLine(cmd *exec.Cmd, c Command) {
	if c.CmdLine != "" {
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: c.CmdLine}
	}
}
