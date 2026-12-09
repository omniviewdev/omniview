package devworkspace

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devsdk"
)

func environmentOf(module, directory, version string) func(string) string {
	return func(key string) string {
		return map[string]string{historyProviderModuleEnv: module, historyProviderDirEnv: directory, historyProviderVersionEnv: version}[key]
	}
}

func TestHistoryProviderBuildSaysWhichProviderTheHostIsBuiltWithAndWhetherItsBuildMayBeAdopted(t *testing.T) {
	commit := strings.Repeat("0123456789", 4)
	for name, test := range map[string]struct {
		module, directory, version string
		name                       string
		adoptable                  bool
	}{
		"none is named": {name: "", adoptable: true},
		"a checkout, whose files may have been edited": {directory: "/work/provider", name: "checkout /work/provider"},
		"a release":                           {module: "example.com/provider", version: "v1.2.3", name: "example.com/provider@v1.2.3", adoptable: true},
		"a pre-release":                       {module: "example.com/provider", version: "v1.2.3-rc.1", name: "example.com/provider@v1.2.3-rc.1", adoptable: true},
		"a pseudo-version":                    {module: "example.com/provider", version: "v0.0.0-20261209024934-f76df4e3856b", name: "example.com/provider@v0.0.0-20261209024934-f76df4e3856b", adoptable: true},
		"a full commit":                       {module: "example.com/provider", version: commit, name: "example.com/provider@" + commit, adoptable: true},
		"a branch, which moves":               {module: "example.com/provider", version: "main", name: "example.com/provider@main"},
		"a short commit, which is a query":    {module: "example.com/provider", version: "f76df4e", name: "example.com/provider@f76df4e"},
		"latest":                              {module: "example.com/provider", version: "latest", name: "example.com/provider@latest"},
		"surrounding space is not part of it": {module: " example.com/provider ", version: " v1.2.3 ", name: "example.com/provider@v1.2.3", adoptable: true},
	} {
		t.Run(name, func(t *testing.T) {
			got, adoptable := historyProviderBuild(environmentOf(test.module, test.directory, test.version))
			require.Equal(t, test.name, got)
			require.Equal(t, test.adoptable, adoptable)
		})
	}
}

func TestAHostThatLinksAProviderTheGraphCannotFingerprintIsNeverAdopted(t *testing.T) {
	for name, test := range map[string]struct {
		directory, version string
		refused            bool
	}{
		"a checkout":     {directory: t.TempDir(), refused: true},
		"a branch":       {version: "main", refused: true},
		"a pinned build": {version: "v1.2.3"},
		"no provider":    {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(historyProviderModuleEnv, map[bool]string{true: "example.com/provider", false: ""}[test.version != ""])
			t.Setenv(historyProviderDirEnv, test.directory)
			t.Setenv(historyProviderVersionEnv, test.version)
			supervisor := &workspaceSupervisor{}

			err := supervisor.hostReuse()(context.Background(), devsdk.Identity{})

			if test.refused {
				require.ErrorIs(t, err, errHistoryProviderUnfingerprinted)
				return
			}
			require.NotErrorIs(t, err, errHistoryProviderUnfingerprinted, "the graph adopts the host as it did before, and says why it could not when it cannot")
		})
	}
}

func TestTheHostVariantNamesTheProviderOnlyWhenOneIsNamed(t *testing.T) {
	supervisor := &workspaceSupervisor{options: LaunchOptions{Mode: "native"}}
	t.Setenv(historyProviderModuleEnv, "")
	t.Setenv(historyProviderDirEnv, "")
	t.Setenv(historyProviderVersionEnv, "")
	plain := supervisor.hostVariant()
	require.NotContains(t, plain, "history-provider", "a host without a provider keeps the variant, and so the reuse records, it always had")

	t.Setenv(historyProviderModuleEnv, "example.com/provider")
	t.Setenv(historyProviderVersionEnv, "v1.2.3")
	linked := supervisor.hostVariant()
	require.Equal(t, plain+" history-provider=example.com/provider@v1.2.3", linked)

	t.Setenv(historyProviderVersionEnv, "v1.2.4")
	require.NotEqual(t, linked, supervisor.hostVariant(), "another version of the provider is another host")
}
