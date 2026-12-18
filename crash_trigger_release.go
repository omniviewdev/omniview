//go:build production

package main

// fireTestCrash does nothing in a release build: OMNIVIEW_TEST_CRASH is a development tool (crash_trigger_dev.go).
func fireTestCrash(func(string) string) {}
