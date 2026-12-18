//go:build !production

package main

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
	fireTestCrash(func(string) string { return "" })
	fireTestCrash(func(string) string { return "nonsense" })
}
