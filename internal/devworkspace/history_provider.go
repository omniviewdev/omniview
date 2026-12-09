package devworkspace

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The history provider that a host build links is named by the environment of the supervisor, or for a variable the environment does not set by the untracked
// file .local/history-provider.env of the host, as it is for the Taskfile (docs/development-native-toolchain.md): scripts/hostmod reads the same variables from the
// same two places, and makes the link. The build graph only needs to know which provider the host is built with, to tell a host that links another one apart, and
// whether it may adopt an earlier build of a host that links it.
const (
	historyProviderModuleEnv  = "OMNIVIEW_HISTORY_PROVIDER"
	historyProviderDirEnv     = "OMNIVIEW_HISTORY_PROVIDER_DIR"
	historyProviderVersionEnv = "OMNIVIEW_HISTORY_PROVIDER_VERSION"
	historyProviderFile       = ".local/history-provider.env"

	// plainModfileName and linkedModfileName are the effective module files scripts/hostmod writes: without a history provider, and
	// with one (which has its overlay beside it under the same stem).
	plainModfileName  = "host.mod"
	linkedModfileName = "history-provider.mod"
)

// errHistoryProviderUnfingerprinted is why the graph does not adopt an earlier build of a host that links a provider it cannot vouch for.
var errHistoryProviderUnfingerprinted = errors.New("the history provider is a checkout, or a version that can move: its changes are not fingerprinted")

// pinnedVersion matches a version that never changes what it names: a semantic version, which a pseudo-version is, or a full commit hash.
var pinnedVersion = regexp.MustCompile(`^(v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?|[0-9a-f]{40}|[0-9a-f]{64})$`)

// historyProviderBuild says which history provider the environment names, for the fingerprint of the host (empty when none), and whether
// a host that links it may be adopted from an earlier build. A checkout may have changed since, and a version such as a branch may name
// another commit than it did: the graph fingerprints the files of the host and not those of the provider, so it builds again, and the Go
// build cache decides what that costs.
func historyProviderBuild(getenv func(string) string) (string, bool) {
	directory := strings.TrimSpace(getenv(historyProviderDirEnv))
	module := strings.TrimSpace(getenv(historyProviderModuleEnv))
	version := strings.TrimSpace(getenv(historyProviderVersionEnv))
	switch {
	case directory != "":
		return "checkout " + directory, false
	case module != "" || version != "":
		return module + "@" + version, pinnedVersion.MatchString(version)
	}
	return "", true
}

// historyProviderEnvironment is where the host this supervisor builds names its history provider.
func (s *workspaceSupervisor) historyProviderEnvironment() func(string) string {
	host, err := s.workspace.RepositoryPath("omniview")
	if err != nil {
		return os.Getenv
	}
	return historyProviderEnvironmentOf(host)
}

// historyProviderEnvironmentOf is where the host at the path names its history provider: the environment, and for a variable the environment does not set,
// the untracked file under the host. An empty variable is set: it keeps the file's out of the build. A file that cannot be read names nothing here, and
// scripts/hostmod, which reads it too, fails the build with the reason.
func historyProviderEnvironmentOf(host string) func(string) string {
	fromFile := readHistoryProviderFile(filepath.Join(host, filepath.FromSlash(historyProviderFile)))
	return func(key string) string {
		if value, set := os.LookupEnv(key); set {
			return value
		}
		return fromFile[key]
	}
}

// readHistoryProviderFile reads the KEY=value lines of the file for the three variables that name the provider, and for no other key. A line that is empty,
// a comment or another key is skipped, and a value may be quoted.
func readHistoryProviderFile(path string) map[string]string {
	values := make(map[string]string)
	raw, err := os.ReadFile(path)
	if err != nil {
		return values
	}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), "=")
		key = strings.TrimSpace(key)
		if !found || (key != historyProviderModuleEnv && key != historyProviderDirEnv && key != historyProviderVersionEnv) {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	return values
}
