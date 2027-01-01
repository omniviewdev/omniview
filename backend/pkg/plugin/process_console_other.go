//go:build !windows

package plugin

import "os/exec"

// hideConsoleWindow does nothing: only Windows opens a console window for a process.
func hideConsoleWindow(*exec.Cmd) {}
