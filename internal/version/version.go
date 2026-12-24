package version

import (
	"fmt"
	"runtime"
	"strings"

	"golang.org/x/mod/semver"
)

// sourceCompatibilityVersion describes capabilities in development and nightly builds.
const sourceCompatibilityVersion = "0.35.2"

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
