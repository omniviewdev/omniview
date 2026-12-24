package version

import (
	"runtime"
	"testing"
)

func TestResolveCompatibilityVersion(t *testing.T) {
	for _, tc := range []struct {
		name        string
		build       string
		development bool
		want        string
	}{
		{"stable patch uses release version", "0.27.3", false, "0.27.3"},
		{"stable tag prefix is normalized", "v0.27.3", false, "0.27.3"},
		{"build metadata does not alter compatibility", "0.27.3+build.9", false, "0.27.3"},
		{"development label cannot inflate capabilities", "99.0.0", true, sourceCompatibilityVersion},
		{"nightly uses source baseline", "0.0.0-nightly.20261110", true, sourceCompatibilityVersion},
		{"release candidate uses source baseline", "0.28.0-rc1", false, sourceCompatibilityVersion},
		{"PR label uses source baseline", "pr-build-macos", false, sourceCompatibilityVersion},
		{"malformed semantic version uses source baseline", "0.27.invalid", false, sourceCompatibilityVersion},
		{"incomplete version is not a stable release", "0.27", false, sourceCompatibilityVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveCompatibilityVersion(tc.build, tc.development); got != tc.want {
				t.Fatalf("build=%q development=%v: compatibility=%q, want %q", tc.build, tc.development, got, tc.want)
			}
		})
	}
}

func TestOlderJudgesABuildByTheReleaseItHolds(t *testing.T) {
	baseline := sourceCompatibilityVersion
	for _, tc := range []struct {
		name        string
		build       string
		development bool
		minimum     string
		want        bool
	}{
		{"an older release", "0.36.0", false, "0.37.0", true},
		{"an older patch", "0.37.0", false, "0.37.1", true},
		{"that release", "0.37.0", false, "0.37.0", false},
		{"a newer release", "0.38.0", false, "0.37.0", false},
		{"no minimum", "0.36.0", false, "", false},
		// A build that is no stable release is compared as the release its source holds, never by its own number.
		{"a feature prerelease", "0.1.1-feature-ui-next.7.1", true, baseline, false},
		{"a nightly", "0.0.0-nightly.20261224.1.1", false, baseline, false},
		{"a nightly and a later release", "0.0.0-nightly.20261224.1.1", false, "999.0.0", true},
		{"a development build and a later release", "0.0.0-dev", true, "999.0.0", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := resolveCompatibilityVersion(tc.build, tc.development)
			if got := older(host, tc.minimum); got != tc.want {
				t.Fatalf("host=%q minimum=%q: older=%v, want %v", host, tc.minimum, got, tc.want)
			}
		})
	}
}

func TestUserAgent(t *testing.T) {
	old := Version
	defer func() { Version = old }()
	for in, want := range map[string]string{
		"1.2.3":                    "1.2.3",
		"0.0.0-nightly.20261110+x": "0.0.0-nightly.20261110+x",
		"pr build/7 (a)":           "pr-build-7--a-",
	} {
		Version = in
		got := UserAgent()
		prefix := "Omniview/" + want + " (" + runtime.GOOS + "; " + runtime.GOARCH + ")"
		if got != prefix {
			t.Errorf("Version=%q: got %q, want %q", in, got, prefix)
		}
	}
}
