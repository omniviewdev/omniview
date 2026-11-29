//go:build !windows

package terminal

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// On macOS the login profile (/etc/profile for bash, /etc/zprofile for zsh) runs /usr/libexec/path_helper, which
// puts the entries of /etc/paths and /etc/paths.d first and every other entry of the PATH behind them. A host that
// was started from a terminal whose PATH has the user's directories in front therefore gets them moved behind the
// system's. VS Code's integrated terminal (terminal.integrated.inheritEnv) puts them back in front; so does the
// shell integration here, once, after the system's profile and before the user's own files: what the user's files
// then do to the PATH is theirs and stands.

const (
	// userPathVariable carries the entries to put back in front to the integration scripts, which read it at the top
	// and remove it from the environment before any file of the user's runs.
	userPathVariable = "OMNIVIEW_USER_PATH"
)

// systemRoot is the root the system's path files and profile are read from; a test points it at a fake one.
var systemRoot = "/" //nolint:gochecknoglobals // Set only by a test, never while a shell starts in parallel with it.

// systemPathsFile is /etc/paths under the root. Where it does not exist the system has no path_helper to reorder
// anything (Linux), and the integration puts nothing back.
func systemPathsFile() string { return filepath.Join(systemRoot, "etc", "paths") }

// systemProfile is the /etc/profile that the bash integration runs in place of bash's login.
func systemProfile() string { return filepath.Join(systemRoot, "etc", "profile") }

// userPathEntries is the launch PATH's absolute entries that stand in front of its first system entry (a line of
// /etc/paths or of a file of /etc/paths.d), in launch order, once each, as one colon-separated value: the ones
// path_helper moves behind the system's. What the user placed behind a system entry (a fallback) stays where
// path_helper and the profile put it. Never handed back: ".", an empty entry or any relative entry (they would shadow
// the system's programs; a user who wants one in front sets it in their rc), and an entry the integration channel
// cannot carry (a line break). It is empty when the system has no /etc/paths and when the launch PATH holds no
// system entry at all (then nothing says where the user's end and the system's begin).
func userPathEntries(launchPath string) string {
	system, ok := systemPathEntries()
	if !ok {
		return ""
	}
	var user []string
	for entry := range strings.SplitSeq(launchPath, ":") {
		if slices.Contains(system, entry) {
			return strings.Join(user, ":")
		}
		if !strings.HasPrefix(entry, "/") || strings.ContainsAny(entry, "\n\r") || slices.Contains(user, entry) {
			continue
		}
		user = append(user, entry)
	}
	return ""
}

// systemPathEntries is what path_helper puts first: /etc/paths, then the files of /etc/paths.d in name order, a
// directory per line. ok is false when /etc/paths cannot be read.
func systemPathEntries() ([]string, bool) {
	data, err := os.ReadFile(systemPathsFile())
	if err != nil {
		return nil, false
	}
	entries := pathLines(data)
	files, _ := filepath.Glob(filepath.Join(systemRoot, "etc", "paths.d", "*"))
	slices.Sort(files)
	for _, file := range files {
		if data, err = os.ReadFile(file); err == nil {
			entries = append(entries, pathLines(data)...)
		}
	}
	return entries, true
}

func pathLines(data []byte) []string {
	var lines []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
