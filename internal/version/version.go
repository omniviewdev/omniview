package version

import (
	"fmt"
	"runtime"
	"strings"

	"golang.org/x/mod/semver"
)

// sourceCompatibilityVersion describes capabilities in development and nightly builds.
const sourceCompatibilityVersion = "0.37.0"

var (
	Version     = "0.0.0-dev"
	GitCommit   = "unknown"
	BuildDate   = "unknown"
	Development = "true" // string; ldflags can only inject strings

	compatibilityVersion = resolveCompatibilityVersion(Version, IsDevelopment())
)

func IsDevelopment() bool {
	return Development != "false"
}

// CompatibilityVersion returns the stable release version or the source baseline
// for development and prerelease builds. Linker-stamped identity is resolved once.
func CompatibilityVersion() string {
	return compatibilityVersion
}

// Older reports whether this build is older than the release minimum, such as 0.37.0; no build is older than an empty
// one. A build that is not a stable release is compared as CompatibilityVersion says.
func Older(minimum string) bool {
	return older(CompatibilityVersion(), minimum)
}

func older(host, minimum string) bool {
	return minimum != "" && semver.Compare("v"+host, "v"+minimum) < 0
}

func resolveCompatibilityVersion(build string, development bool) string {
	if !development {
		release := strings.TrimPrefix(build, "v")
		core, _, _ := strings.Cut(release, "+")
		semantic := "v" + release
		if strings.Count(core, ".") == 2 && semver.IsValid(semantic) && semver.Prerelease(semantic) == "" {
			return core
		}
	}
	return sourceCompatibilityVersion
}

// UserAgent identifies this build to the update and registry services:
// "Omniview/<version> (<os>; <arch>)".
func UserAgent() string {
	return fmt.Sprintf("Omniview/%s (%s; %s)", productToken(Version), runtime.GOOS, runtime.GOARCH)
}

// productToken replaces each byte that an HTTP product token does not permit.
func productToken(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			strings.ContainsRune("!#$%&'*+-.^_`|~", r):
			return r
		}
		return '-'
	}, s)
}
