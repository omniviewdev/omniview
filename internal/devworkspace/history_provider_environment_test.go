package devworkspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The tests name a history provider themselves: one that the shell of the person who runs them names would change what they build.
func TestMain(m *testing.M) {
	for _, key := range []string{historyProviderModuleEnv, historyProviderDirEnv, historyProviderVersionEnv} {
		if err := os.Unsetenv(key); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

func writeProviderFile(t *testing.T, host, text string) {
	t.Helper()
	file := filepath.Join(host, filepath.FromSlash(historyProviderFile))
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte(text), 0o600))
}

func TestTheHistoryProviderIsNamedByTheEnvironmentThenByTheUntrackedFileAndNothingElseIsRead(t *testing.T) {
	host := t.TempDir()
	writeProviderFile(t, host, "# the provider\n"+
		historyProviderDirEnv+"=/work/provider\n"+
		historyProviderModuleEnv+"=\"example.com/provider\"\n"+
		"GOFLAGS=-overlay=/tmp/x\n"+
		"  "+historyProviderVersionEnv+" = 'v1.2.3'\n"+
		"not a line\n"+
		"PATH=/tmp/bin\n")

	require.Equal(t, map[string]string{
		historyProviderDirEnv:     "/work/provider",
		historyProviderModuleEnv:  "example.com/provider",
		historyProviderVersionEnv: "v1.2.3",
	}, readHistoryProviderFile(filepath.Join(host, filepath.FromSlash(historyProviderFile))), "the three keys, and no other")

	t.Setenv(historyProviderDirEnv, "/other")
	t.Setenv(historyProviderVersionEnv, "")
	getenv := historyProviderEnvironmentOf(host)

	require.Equal(t, "/other", getenv(historyProviderDirEnv), "the environment wins")
	require.Equal(t, "example.com/provider", getenv(historyProviderModuleEnv), "the file names what the environment does not")
	require.Empty(t, getenv(historyProviderVersionEnv), "an empty variable is a choice: it keeps the file's out of the build")
}

func TestAHostWithNoFileAndNoVariableNamesNoProvider(t *testing.T) {
	getenv := historyProviderEnvironmentOf(t.TempDir())

	name, adoptable := historyProviderBuild(getenv)

	require.Empty(t, name)
	require.True(t, adoptable)
}
