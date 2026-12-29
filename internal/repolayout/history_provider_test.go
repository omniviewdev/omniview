package repolayout

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// inRepository runs git over the whole repository: from the directory of this package it would list and search only that.
func inRepository(arguments ...string) *exec.Cmd {
	command := exec.Command("git", arguments...)
	command.Dir = repositoryRoot()
	return command
}

// The history provider is named by the environment of a build, and by nothing that this repository tracks (docs/development-native-toolchain.md):
// a tracked file that set the variables would link a provider into every build of every clone, and a tracked file at the place where the link
// adds one to the root package would be dropped by a build that links a provider. Only the build tooling that reads the variables, and the
// documentation that explains them, name them.
func TestNoTrackedFileNamesTheHistoryProviderOrHoldsTheFileOfItsLink(t *testing.T) {
	// The files that may name the variables.
	named := []string{
		".github/workflows/desktop-build.yml",
		"docs/development-native-toolchain.md",
		"internal/devworkspace/history_provider.go",
		"internal/devworkspace/sdk_published_hostbuild_test.go",
		"internal/repolayout/history_provider_test.go",
		"scripts/hostmod/main.go",
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	if inside, err := inRepository("rev-parse", "--is-inside-work-tree").Output(); err != nil || strings.TrimSpace(string(inside)) != "true" {
		t.Skip("this is not a git checkout")
	}

	tracked, err := inRepository("ls-files", "-z").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range strings.Split(string(tracked), "\x00") {
		if name == "history_provider_link.go" || strings.HasSuffix(name, "/history_provider_link.go") {
			t.Errorf("%s is tracked: it is the file that the link of a history provider adds to the root package, and a build that links one drops it", name)
		}
	}

	// The prefix is the three names of the variables.
	found, err := inRepository("grep", "-z", "-lIF", "-e", "OMNIVIEW_HISTORY_PROVIDER").Output()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		t.Fatal(err)
	}
	naming := strings.Split(strings.TrimRight(string(found), "\x00"), "\x00")
	// A search that did not look at the repository would find nothing, and pass.
	for _, name := range named {
		if !slices.Contains(naming, name) {
			t.Errorf("%s no longer names the variables of the history provider: take it off the list", name)
		}
	}
	for _, name := range naming {
		if name != "" && !slices.Contains(named, name) {
			t.Errorf("%s names the variables of the history provider: only the build tooling and its documentation do (the list at the top of this test)", name)
		}
	}
}
