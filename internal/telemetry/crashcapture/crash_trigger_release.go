//go:build production

package crashcapture

// FireTestCrash does nothing in a release build: OMNIVIEW_TEST_CRASH is a development tool (crash_trigger_dev.go).
func FireTestCrash(func(string) string) {}
