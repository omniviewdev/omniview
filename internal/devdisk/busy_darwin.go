package devdisk

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

// lsofTimeout bounds one read of the processes.
const lsofTimeout = 30 * time.Second

// processBusy reads the working directory and executable of every process once.
// It answers busy for every path when it cannot read them.
func processBusy(ctx context.Context) func(string) bool {
	ctx, cancel := context.WithTimeout(ctx, lsofTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-w", "-n", "-P", "-d", "cwd,txt", "-Fn")
	// Without a UTF-8 locale lsof escapes non-ASCII names, which would not match.
	cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
	output, err := cmd.Output()
	// lsof exits with 1 when it could not inspect some process.
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) || ctx.Err() != nil {
		return alwaysBusy
	}
	used := parseLsof(output)
	if len(used) == 0 {
		return alwaysBusy
	}
	return busyMatcher(used, true)
}

// parseLsof returns the file names of lsof -Fn output.
func parseLsof(output []byte) []string {
	var paths []string
	for line := range bytes.Lines(output) {
		if name, ok := bytes.CutPrefix(bytes.TrimSuffix(line, []byte("\n")), []byte("n/")); ok {
			paths = append(paths, "/"+string(name))
		}
	}
	return paths
}
