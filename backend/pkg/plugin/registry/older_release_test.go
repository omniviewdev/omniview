package registry

import (
	"testing"

	regclient "github.com/omniviewdev/registry"
)

// A resource plugin built before 0.37 speaks a resource wire this host refuses. The registry says only the minimum
// Omniview it was published with, and releases for the new wire are published with 0.37.0.
func TestReleaseBuiltForAnOlderOmniviewSaysSo(t *testing.T) {
	const older = "Built for an older Omniview."
	resource, theme := []string{"ui", "resource"}, []string{"theme"}
	for _, tc := range []struct {
		name         string
		channel      string
		minimum      string
		capabilities []string
		nightly      bool
		want         string
	}{
		{"published for 0.36, capabilities not recorded", "", "0.36.0", nil, false, older},
		{"published for 0.35 with resources", "stable", "0.35.1", resource, false, older},
		{"no resources", "", "0.35.0", theme, false, ""},
		{"no minimum declared", "", "", nil, false, ""},
		{"feature channel build of the new interface", "ui-next", "0.35.0", nil, false, ""},
		{"nightly host", "", "0.35.0", nil, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := projectVersion(regclient.PluginVersion{
				Version: "1.0.0", Channel: tc.channel, MinIDEVersion: tc.minimum, Capabilities: tc.capabilities,
			}, "source", "darwin_arm64", false, tc.nightly)
			if got.CompatibilityReason != tc.want || got.Compatible != (tc.want == "") {
				t.Fatalf("compatible=%v reason=%q, want reason %q", got.Compatible, got.CompatibilityReason, tc.want)
			}
		})
	}
}
