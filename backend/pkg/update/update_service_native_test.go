//go:build !server

package update

import "testing"

func TestNativeBuildSupportsUpdates(t *testing.T) {
	if reason := buildUnsupportedReason(); reason != "" {
		t.Fatalf("buildUnsupportedReason() = %q", reason)
	}
}
