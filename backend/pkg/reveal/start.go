package reveal

import (
	"context"
	"os/exec"
)

// start starts the program and does not wait for the file manager.
func start(c Command) error {
	cmd := exec.CommandContext(context.Background(), c.Name, c.Args...) //nolint:gosec // the program is one of three fixed names and the path is one argument of the array: no shell reads it
	setCommandLine(cmd, c)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
