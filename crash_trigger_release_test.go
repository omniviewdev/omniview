//go:build production

package main

import "testing"

// A release build has no crash trigger: the call returns whatever the variable says.
func TestReleaseBuildHasNoCrashTrigger(t *testing.T) {
	fireTestCrash(func(string) string { return "panic" })
}
