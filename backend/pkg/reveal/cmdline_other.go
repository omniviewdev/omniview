//go:build !windows

package reveal

import "os/exec"

// setCommandLine does nothing: the arguments are passed as the array they are.
func setCommandLine(_ *exec.Cmd, _ Command) {}
