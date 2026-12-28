//go:build !production

package crashcapture

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseTestCrash(t *testing.T) {
	for _, name := range []string{"panic", "fatal", "segv", "goroutine-panic"} {
		c, ok := parseTestCrash(name)
		require.True(t, ok, name)
		require.Equal(t, testCrash(name), c)
	}
	for _, name := range []string{"", "PANIC", "panic ", "exit", "goroutine"} {
		_, ok := parseTestCrash(name)
		require.False(t, ok, name)
	}
}

func TestFireTestCrashIgnoresUnsetAndUnknown(_ *testing.T) {
	FireTestCrash(func(string) string { return "" })
	FireTestCrash(func(string) string { return "nonsense" })
}
