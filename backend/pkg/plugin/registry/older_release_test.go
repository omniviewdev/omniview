package registry

import (
	"testing"

	regclient "github.com/omniviewdev/registry"
)

// A plugin that runs a process and was built before 0.37 speaks a resource wire, and a manifest, that this host refuses: it is not offered. What the registry
// cannot tell, a release with no minimum, stays installable.
func TestAReleaseBuiltForAnOlderPluginFormatDoesNotFit(t *testing.T) {
	const older, unstated = "No version for Omniview 0.37 yet", "No minimum Omniview declared."
	resource, theme := []string{"ui", "resource"}, []string{"themes"}
	for _, tc := range []struct {
		name         string
		channel      string
		minimum      string
		capabilities []string
		nightly      bool
		want         string
	}{
		{"published for 0.35, capabilities not recorded", "", "0.35.0", nil, false, older},
		{"published for 0.35 with resources", "stable", "0.35.1", resource, false, older},
		{"a process that provides no resources, as Flux 0.4.2", "", "0.35.1", []string{"ui", "tools"}, false, older},
		{"data and pages alone", "", "0.35.0", []string{"ui", "themes"}, false, ""},
		{"no resources", "", "0.35.0", theme, false, ""},
		{"no minimum declared", "", "", nil, false, unstated},
		{"feature channel build of the new interface", "ui-next", "0.35.0", nil, false, ""},
		{"nightly host", "", "0.35.0", nil, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := projectVersion(regclient.PluginVersion{
				Version: "1.0.0", Channel: tc.channel, MinIDEVersion: tc.minimum, Capabilities: tc.capabilities,
			}, "source", "darwin_arm64", false, tc.nightly)
			if got.Compatible == (tc.want == older) || got.CompatibilityReason != tc.want {
				t.Fatalf("compatible=%v reason=%q, want %q", got.Compatible, got.CompatibilityReason, tc.want)
			}
		})
	}
}
