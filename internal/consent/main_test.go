//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// childModes are the stand-ins for the consent child: the test executable runs
// one when it is launched with an argument that starts with its key. The
// function gets the rest of the argument.
func childModes() map[string]func(rest string) int {
	modes := map[string]func(rest string) int{fakeChildArgument: runFakeChild}
	registerNativeModes(modes)
	return modes
}

func TestMain(m *testing.M) {
	if len(os.Args) == 2 {
		for prefix, run := range childModes() {
			if rest, ok := strings.CutPrefix(os.Args[1], prefix); ok {
				os.Exit(run(rest))
			}
		}
	}
	os.Exit(m.Run())
}

// waitForFile waits for another process to leave name behind. Nothing else
// can say when it has: the file is the event.
func waitForFile(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for {
		if _, err := os.Stat(name); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}
