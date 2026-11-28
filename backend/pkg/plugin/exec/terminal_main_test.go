//go:build !windows

package exec

import (
	"os"
	"testing"

	"github.com/omniviewdev/omniview/internal/shellenv"
)

// The host records the environment it was launched with first thing in main, and a terminal starts no shell without it
// (shellenv.ErrLaunchEnvironmentUnrecorded). The tests record one the same way, with a throwaway HOME so that no shell
// of these tests reads the real user's profile.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "omniview-exec-home-")
	if err != nil {
		panic(err)
	}
	saved, had := os.LookupEnv("HOME")
	if setErr := os.Setenv("HOME", home); setErr != nil {
		panic(setErr)
	}
	shellenv.RememberLaunchEnvironment()
	if had {
		_ = os.Setenv("HOME", saved)
	} else {
		_ = os.Unsetenv("HOME")
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
