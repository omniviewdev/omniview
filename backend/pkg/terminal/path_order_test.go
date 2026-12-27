//go:build !windows

package terminal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/internal/testexec"
)

// On macOS the login profile runs path_helper, which moves the user's directories behind the system's. The shell
// integration puts the launch PATH's user entries back in front, once, after the system's profile and before the
// user's own files (#698 item 11). Linux has no path_helper: these tests give the shell a fake system (a root with
// etc/paths, etc/paths.d, an etc/profile that runs a fake path_helper) and run a real bash or zsh on a pty.

// fakeSystem makes the root, points the host at it for the test, and returns the real PATH the tools need.
func fakeSystem(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	realPath := os.Getenv("PATH")
	write := func(rel, text string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o700))
		require.NoError(t, testexec.WriteFile(filepath.Join(root, rel), []byte(text), 0o700))
	}
	// The directories of the real PATH are "system" ones, so that only the fake ones are the user's.
	write("etc/paths", "/sys/bin\n"+strings.ReplaceAll(realPath, ":", "\n")+"\n")
	write("etc/paths.d/10-extra", "/sys/extra\n")
	// The fake path_helper does what the real one does with the PATH: the system's entries first, then the others in
	// their order, each once.
	write("usr/libexec/path_helper", `#!/bin/sh
out=
for f in "$ROOT/etc/paths" "$ROOT/etc/paths.d/"*; do
  while IFS= read -r line; do case ":$out:" in *":$line:"*) ;; *) out=$out:$line ;; esac; done < "$f"
done
old=$PATH
while [ -n "$old" ]; do
  e=${old%%:*}
  case "$old" in *:*) old=${old#*:} ;; *) old= ;; esac
  case ":$out:" in *":$e:"*) ;; *) out=$out:$e ;; esac
done
echo "PATH=\"${out#:}\"; export PATH;"
`)
	write("etc/profile", "eval \"$(ROOT="+root+" "+root+"/usr/libexec/path_helper -s)\"\n")
	old := systemRoot
	systemRoot = root
	t.Cleanup(func() { systemRoot = old })
	return realPath
}

func TestUserPathEntriesAreTheLaunchPathsThatAreNotTheSystems(t *testing.T) {
	fakeSystem(t)
	assert.Equal(t, "/u/one:/u/two", userPathEntries("/u/one::/u/two:/u/one:/sys/bin:/u/fallback:."), "the entries before the first system one, in launch order, once")
	assert.Equal(t, "/u/one", userPathEntries("/u/one:/sys/extra:/u/two"), "/etc/paths.d counts as the system's")
	assert.Empty(t, userPathEntries("/u/one:/opt/x/bin:."), "no system entry in the launch PATH: nothing is handed back")
	assert.Empty(t, userPathEntries("bin:/u/one"), "no system entry: nothing, a relative entry included")
	assert.Equal(t, "/u/one", userPathEntries(".::bin:./rel:/u/one:/sys/bin"), "never ., an empty or a relative entry, even in front of a system one")
	assert.Equal(t, "/u/one", userPathEntries("/u/one:/sys/bin:/u/appended:."), "an entry the user placed behind the system's stays behind")
	assert.Empty(t, userPathEntries("/sys/bin:/sys/extra"))
	assert.Empty(t, userPathEntries("/u/bad\nline"), "an entry with a line break cannot be carried")
	systemRoot = t.TempDir()
	assert.Empty(t, userPathEntries("/u/one"), "no /etc/paths: no path_helper: nothing to put back")
}

// startedPath is the PATH of the shell at its first prompt, after every file of the user's has run.
func startedPath(t *testing.T, f *integrationFixture) string {
	t.Helper()
	info := f.started()
	require.Equal(t, IntegrationOn, info.Integration.State)
	f.run(info.ID, "echo \"$PATH\" > $HOME/path.seen")
	return strings.TrimSpace(f.fileOf("path.seen"))
}

func TestBashPutsTheLaunchPathsUserEntriesBackInFrontAfterPathHelper(t *testing.T) {
	realPath := fakeSystem(t)
	launch := "/u/one:/u/two:" + realPath
	f := bashFixture(t, "echo \"$PATH\" > $HOME/path.seen\n", "PATH="+launch)
	assert.True(t, strings.HasPrefix(startedPath(t, f), "/u/one:/u/two:"), "the user's entries are in front of the system's")
}

func TestBashAUsersOwnPathStillWinsOverWhatTheIntegrationPutBack(t *testing.T) {
	realPath := fakeSystem(t)
	launch := "/u/one:/u/two:" + realPath
	f := bashFixture(t, "PATH=/rc/first:$PATH\necho \"$PATH\" > $HOME/path.seen\n", "PATH="+launch)
	assert.True(t, strings.HasPrefix(startedPath(t, f), "/rc/first:/u/one:/u/two:"), "the user's file ran after: its own order stands")
}

func TestBashAnEntryTheProfileDroppedIsNotPutBack(t *testing.T) {
	realPath := fakeSystem(t)
	require.NoError(t, os.WriteFile(filepath.Join(systemRoot, "etc", "profile"), []byte("PATH=${PATH#/u/one:}\n"), 0o600))
	launch := "/u/one:/u/two:" + realPath
	f := bashFixture(t, "echo \"$PATH\" > $HOME/path.seen\n", "PATH="+launch)
	got := startedPath(t, f)
	assert.True(t, strings.HasPrefix(got, "/u/two:"), "only what the profile moved is put back: %s", got)
	assert.NotContains(t, got, "/u/one", "only what the profile moved is put back: %s", got)
}

func TestTheUserPathVariableIsNotLeftInTheShell(t *testing.T) {
	realPath := fakeSystem(t)
	launch := "/u/one:" + realPath
	f := bashFixture(t, "", "PATH="+launch)
	info := f.started()
	f.run(info.ID, "echo \"${OMNIVIEW_USER_PATH-unset}\" > $HOME/var.seen")
	assert.Equal(t, "unset\n", f.fileOf("var.seen"), "the variable is not left (bash)")
}

func TestZshPutsTheLaunchPathsUserEntriesBackInFrontAfterPathHelper(t *testing.T) {
	realPath := fakeSystem(t)
	launch := "/u/one:/u/two:" + realPath
	f := newIntegrationFixture(t, "zsh", integrationShell(t, "zsh"), "PATH="+launch)
	// /etc/zprofile is zsh's own and cannot be faked: the fake path_helper runs from the user's .zshenv, which also
	// runs before the shim's .zprofile, as /etc/zprofile does.
	require.NoError(t, os.WriteFile(filepath.Join(f.home, ".zshenv"), []byte("eval \"$(ROOT="+systemRoot+" "+systemRoot+"/usr/libexec/path_helper -s)\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.home, ".zprofile"), []byte("echo \"$PATH\" > $HOME/path.seen\n"), 0o600))
	assert.True(t, strings.HasPrefix(startedPath(t, f), "/u/one:/u/two:"), "zsh: the user's entries are in front")
}

func TestZshAUsersOwnPathStillWinsOverWhatTheIntegrationPutBack(t *testing.T) {
	realPath := fakeSystem(t)
	launch := "/u/one:/u/two:" + realPath
	f := newIntegrationFixture(t, "zsh", integrationShell(t, "zsh"), "PATH="+launch)
	require.NoError(t, os.WriteFile(filepath.Join(f.home, ".zshenv"), []byte("eval \"$(ROOT="+systemRoot+" "+systemRoot+"/usr/libexec/path_helper -s)\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.home, ".zprofile"), []byte("PATH=/rc/first:$PATH\necho \"$PATH\" > $HOME/path.seen\n"), 0o600))
	assert.True(t, strings.HasPrefix(startedPath(t, f), "/rc/first:/u/one:/u/two:"), "zsh: the user's file ran after: its own order stands")
}

func TestBashAnEntryTheUserPlacedBehindTheSystemsStaysBehindAndDotNeverShadowsIt(t *testing.T) {
	realPath := fakeSystem(t)
	for name, tail := range map[string]string{"appended": ":/u/fallback", "dot": ":/u/fallback:.", "relative": ":/u/fallback:bin:./rel"} {
		t.Run(name, func(t *testing.T) {
			f := bashFixture(t, "", "PATH=/u/one:"+realPath+tail)
			got := startedPath(t, f)
			assert.True(t, strings.HasPrefix(got, "/u/one:"), got)
			assert.True(t, strings.HasSuffix(got, tail), "behind the system's, as path_helper left it: %s", got)
		})
	}
}

func TestBashARepeatedEntryAfterThePathHelperIsInFrontOnce(t *testing.T) {
	realPath := fakeSystem(t)
	require.NoError(t, os.WriteFile(filepath.Join(systemRoot, "etc", "profile"),
		[]byte("eval \"$(ROOT="+systemRoot+" "+systemRoot+"/usr/libexec/path_helper -s)\"\nPATH=$PATH:/u/one:/u/two:/u/one\n"), 0o600))
	f := bashFixture(t, "", "PATH=/u/one:/u/two:"+realPath)
	got := startedPath(t, f)
	assert.True(t, strings.HasPrefix(got, "/u/one:/u/two:"), got)
	assert.Equal(t, 1, strings.Count(":"+got+":", ":/u/one:"), "once: %s", got)
	assert.Equal(t, 1, strings.Count(":"+got+":", ":/u/two:"), "once: %s", got)
}

func TestZshTheUserPathVariableIsNotLeftInTheShell(t *testing.T) {
	realPath := fakeSystem(t)
	f := newIntegrationFixture(t, "zsh", integrationShell(t, "zsh"), "PATH=/u/one:"+realPath)
	info := f.started()
	f.run(info.ID, "echo \"${OMNIVIEW_USER_PATH-unset}\" > $HOME/var.seen")
	assert.Equal(t, "unset\n", f.fileOf("var.seen"), "the variable is not left (zsh)")
}

func TestZshTheOrderTheUsersZshenvGaveIsKept(t *testing.T) {
	realPath := fakeSystem(t)
	f := newIntegrationFixture(t, "zsh", integrationShell(t, "zsh"), "PATH=/u/one:/u/two:"+realPath)
	require.NoError(t, os.WriteFile(filepath.Join(f.home, ".zshenv"), []byte("path=(/u/two $path)\neval \"$(ROOT="+systemRoot+" "+systemRoot+"/usr/libexec/path_helper -s)\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.home, ".zprofile"), []byte("echo \"$PATH\" > $HOME/path.seen\n"), 0o600))
	assert.True(t, strings.HasPrefix(startedPath(t, f), "/u/two:/u/one:"), "zsh: the .zshenv order is kept")
}

func TestZshARepeatedEntryAfterThePathHelperIsInFrontOnce(t *testing.T) {
	realPath := fakeSystem(t)
	f := newIntegrationFixture(t, "zsh", integrationShell(t, "zsh"), "PATH=/u/one:/u/two:"+realPath)
	require.NoError(t, os.WriteFile(filepath.Join(f.home, ".zshenv"),
		[]byte("eval \"$(ROOT="+systemRoot+" "+systemRoot+"/usr/libexec/path_helper -s)\"\nPATH=$PATH:/u/one:/u/two:/u/one\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.home, ".zprofile"), []byte("echo \"$PATH\" > $HOME/path.seen\n"), 0o600))
	got := startedPath(t, f)
	assert.True(t, strings.HasPrefix(got, "/u/one:/u/two:"), got)
	assert.Equal(t, 1, strings.Count(":"+got+":", ":/u/one:"), "once: %s", got)
	assert.Equal(t, 1, strings.Count(":"+got+":", ":/u/two:"), "once: %s", got)
}

// A .zshenv that turns the global startup files off (unsetopt GLOBAL_RCS) keeps /etc/zprofile, and with it path_helper,
// from running: nothing was moved, and the PATH the user's .zshenv chose is not changed.
func TestZshAUsersZshenvThatSkipsTheGlobalFilesKeepsItsPath(t *testing.T) {
	realPath := fakeSystem(t)
	f := newIntegrationFixture(t, "zsh", integrationShell(t, "zsh"), "PATH=/u/one:/u/two:"+realPath)
	require.NoError(t, os.WriteFile(filepath.Join(f.home, ".zshenv"), []byte("unsetopt GLOBAL_RCS\nPATH=/chosen:$PATH\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.home, ".zprofile"), []byte("echo \"$PATH\" > $HOME/path.seen\n"), 0o600))
	assert.True(t, strings.HasPrefix(startedPath(t, f), "/chosen:/u/one:/u/two:"), "zsh: the path the .zshenv chose stands, no path_helper ran")
}
