package reveal

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type launched struct{ commands []Command }

func (l *launched) run(c Command) error { l.commands = append(l.commands, c); return nil }

// forPlatform is a revealer for a platform, with a launcher that records what it was asked to start and a D-Bus that answers as stated.
func forPlatform(goos string, dbus func([]string) error) (*Revealer, *launched) {
	l := &launched{}
	return &Revealer{goos: goos, launch: l.run, showItems: dbus, serverMode: false}, l
}

func shown(into *[][]string) func([]string) error {
	return func(uris []string) error { *into = append(*into, uris); return nil }
}

func TestMacRevealsWithOpenDashR(t *testing.T) {
	r, l := forPlatform("darwin", nil)
	got := r.Reveal("/Users/me/my project/src/a.go")
	assert.Equal(t, Result{Revealed: true}, got)
	require.Len(t, l.commands, 1)
	assert.Equal(t, Command{Name: "open", Args: []string{"-R", "/Users/me/my project/src/a.go"}}, l.commands[0])
}

func TestWindowsRevealsWithExplorerSelectAndTheNameIsQuotedOnce(t *testing.T) {
	r, l := forPlatform("windows", nil)
	got := r.Reveal(`C:\Users\me\my project\a.go`)
	assert.Equal(t, Result{Revealed: true}, got)
	require.Len(t, l.commands, 1)
	assert.Equal(t, "explorer.exe", l.commands[0].Name)
	assert.Equal(t, []string{`/select,C:\Users\me\my project\a.go`}, l.commands[0].Args)
	assert.Equal(t, `explorer.exe /select,"C:\Users\me\my project\a.go"`, l.commands[0].CmdLine)
	// a quote in the name would end the quoting: refused, and nothing is started
	l.commands = nil
	assert.Equal(t, Result{Reason: ReasonInvalid}, r.Reveal(`C:\a"b\c.go`))
	assert.Empty(t, l.commands)
	// a relative path and a drive-relative one are not paths of a file manager's reading
	assert.Equal(t, Result{Reason: ReasonInvalid}, r.Reveal(`..\a.go`))
	assert.Equal(t, Result{Reason: ReasonInvalid}, r.Reveal(`C:a.go`))
}

func TestLinuxShowsTheItemThroughTheFileManagerOverDBusAsAFileURI(t *testing.T) {
	var calls [][]string
	r, l := forPlatform("linux", shown(&calls))
	got := r.Reveal("/home/me/my project/résumé #1.go")
	assert.Equal(t, Result{Revealed: true}, got)
	assert.Equal(t, [][]string{{"file:///home/me/my%20project/r%C3%A9sum%C3%A9%20%231.go"}}, calls)
	assert.Empty(t, l.commands, "no program is started when the file manager answers")
}

// With no file manager on D-Bus the PARENT directory is opened, and the file itself never is.
func TestLinuxWithoutAFileManagerOpensTheParentDirectoryAndNeverTheFile(t *testing.T) {
	r, l := forPlatform("linux", func([]string) error { return errNoFileManager })
	got := r.Reveal("/home/me/proj/run.sh")
	assert.Equal(t, Result{Revealed: true}, got)
	require.Len(t, l.commands, 1)
	assert.Equal(t, Command{Name: "xdg-open", Args: []string{"/home/me/proj"}}, l.commands[0])
	for _, c := range l.commands {
		assert.NotContains(t, c.Args, "/home/me/proj/run.sh", "the file is never handed to a program that opens it")
	}
	// a failure of D-Bus that is not "no file manager" is a failure, with no fallback
	r, l = forPlatform("linux", func([]string) error { return errors.New("the bus broke") })
	assert.Equal(t, Result{Reason: ReasonFailed}, r.Reveal("/home/me/proj/run.sh"))
	assert.Empty(t, l.commands)
	// and a file at the root falls back to the root
	r, l = forPlatform("linux", func([]string) error { return errNoFileManager })
	assert.Equal(t, Result{Revealed: true}, r.Reveal("/x"))
	require.Len(t, l.commands, 1)
	assert.Equal(t, []string{"/"}, l.commands[0].Args)
}

// A path never reaches a program as an option, nor through a shell: it is one element of the arguments, and a relative one (`-rf`) is refused.
func TestAPathThatLooksLikeAnOptionIsNeverAnArgumentInjection(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		r, l := forPlatform(goos, func([]string) error { return errNoFileManager })
		for _, bad := range []string{"-rf", "--help", "-R", "-a/b", "", "a/b", "./x"} {
			assert.Equal(t, Result{Reason: ReasonInvalid}, r.Reveal(bad), "%s %q", goos, bad)
		}
		assert.Empty(t, l.commands, goos)
	}
	// an absolute path whose name starts with a dash is one argument after the option, and arrives whole
	r, l := forPlatform("darwin", nil)
	assert.Equal(t, Result{Revealed: true}, r.Reveal("/tmp/--help; touch pwned"))
	require.Len(t, l.commands, 1)
	assert.Equal(t, []string{"-R", "/tmp/--help; touch pwned"}, l.commands[0].Args)
	r, l = forPlatform("linux", func([]string) error { return errNoFileManager })
	assert.Equal(t, Result{Revealed: true}, r.Reveal("/tmp/-rf/$(touch x)/f"))
	require.Len(t, l.commands, 1)
	assert.Equal(t, []string{"/tmp/-rf/$(touch x)"}, l.commands[0].Args)
}

func TestAControlCharacterOrANulIsRefusedBeforeAnythingIsStarted(t *testing.T) {
	r, l := forPlatform("darwin", nil)
	for _, bad := range []string{"/a\x00b", "/a\nb", "/a\x1bb", "/a\tb", "/a\x7fb", "/\xff"} {
		assert.Equal(t, Result{Reason: ReasonInvalid}, r.Reveal(bad), "%q", bad)
	}
	assert.Empty(t, l.commands)
	assert.Equal(t, Result{Reason: ReasonInvalid}, r.Reveal("/"+strings.Repeat("a", 5000)), "a path over 4,096 bytes")
	assert.Equal(t, Result{Revealed: true}, r.Reveal("/a b"), "the control")
}

func TestAServerHasNoDesktopToRevealOnAndStartsNothing(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		r, l := forPlatform(goos, func([]string) error { t.Fatal("D-Bus asked"); return nil })
		r.serverMode = true
		path := map[string]string{"darwin": "/a/b", "linux": "/a/b", "windows": `C:\a\b`}[goos]
		assert.Equal(t, Result{Reason: ReasonServerMode}, r.Reveal(path), goos)
		assert.Empty(t, l.commands, goos)
	}
}

func TestAPlatformWithNoWayAndAFailedStartAreTyped(t *testing.T) {
	r, l := forPlatform("plan9", nil)
	assert.Equal(t, Result{Reason: ReasonUnsupported}, r.Reveal("/a"))
	assert.Empty(t, l.commands)
	failing := &Revealer{goos: "darwin", launch: func(Command) error { return errors.New("exec: open: not found: /secret/path") }}
	got := failing.Reveal("/secret/path")
	assert.Equal(t, Result{Reason: ReasonFailed}, got)
}
