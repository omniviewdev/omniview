package devdisk

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// processBusy reads the working directory and executable of every readable
// process once. It answers busy for every path when it cannot read any.
func processBusy(context.Context) func(string) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return alwaysBusy
	}
	var used []string
	for _, entry := range entries {
		if _, err = strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		for _, link := range []string{"cwd", "exe"} {
			// Processes of other users and exited processes cannot be read.
			if target, linkErr := os.Readlink(filepath.Join("/proc", entry.Name(), link)); linkErr == nil {
				used = append(used, strings.TrimSuffix(target, " (deleted)"))
			}
		}
	}
	if len(used) == 0 {
		return alwaysBusy
	}
	return busyMatcher(used, false)
}
