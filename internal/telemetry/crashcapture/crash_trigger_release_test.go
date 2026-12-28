//go:build production

package crashcapture

import "testing"

// A release build has no crash trigger: the call returns whatever the variable says.
func TestReleaseBuildHasNoCrashTrigger(t *testing.T) {
	FireTestCrash(func(string) string { return "panic" })
}
