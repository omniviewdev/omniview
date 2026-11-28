//go:build linux

package exec

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/reveal"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
)

// THE REVEAL AT THE EXEC LANE (issue #696 step 5): the call is bound to a capability like the channel's other calls, shows a file only when the host resolves it for that terminal, and
// asks the file manager for nothing else.

type shownLog struct {
	mu   sync.Mutex
	uris [][]string
	runs []reveal.Command
}

func (s *shownLog) show(uris []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uris = append(s.uris, uris)
	return nil
}

func (s *shownLog) run(c reveal.Command) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs = append(s.runs, c)
	return nil
}

func (s *shownLog) asked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.uris) + len(s.runs)
}

func (fx *terminalFixture) withShown() *shownLog {
	log := &shownLog{}
	fx.ctrl.revealer = reveal.NewWith(log.run, log.show)
	return log
}

func TestAFileTheHostResolvedIsRevealedAndNothingElseIs(t *testing.T) {
	here := realTemp(t, "src/a.go", "docs/readme.md")
	outside := realTemp(t, "secret.txt")
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(here, "out-link")))
	require.NoError(t, os.Symlink("src/a.go", filepath.Join(here, "in-link")))
	fx := newTerminalFixture(t)
	shown := fx.withShown()
	info := fx.openChannelIn(here)
	reveal := func(rowDirectory, path string) terminal.RevealResult {
		got, err := fx.wrapper.ChannelTerminalRevealFile(info.Cap, rowDirectory, path)
		require.NoError(t, err)
		return got
	}

	// the control: the real path of a file of the terminal's directory, as ResolveLink answers it
	resolved, err := fx.wrapper.ChannelTerminalResolveLink(info.Cap, "", "src/a.go:12:3")
	require.NoError(t, err)
	require.Equal(t, terminal.LinkFile, resolved.Kind)
	assert.Equal(t, terminal.RevealResult{Revealed: true}, reveal("", resolved.Path))
	require.Equal(t, 1, shown.asked())
	assert.Equal(t, [][]string{{"file://" + filepath.Join(here, "src/a.go")}}, shown.uris, "the file manager is asked to show that file, as a URI")
	assert.Equal(t, terminal.RevealResult{Revealed: true}, reveal("", filepath.Join(here, "docs")), "a directory is shown too")
	before := shown.asked()

	for name, c := range map[string]struct {
		row, path string
		want      terminal.RevealReason
	}{
		"a file outside every root":           {"", filepath.Join(outside, "secret.txt"), terminal.RevealReason(terminal.LinkOutside)},
		"/etc/shadow":                         {"", "/etc/shadow", terminal.RevealReason(terminal.LinkOutside)},
		"/etc/passwd":                         {"", "/etc/passwd", terminal.RevealReason(terminal.LinkOutside)},
		"under /dev":                          {"", "/dev/null", terminal.RevealReason(terminal.LinkDenied)},
		"under /proc":                         {"", "/proc/self/environ", terminal.RevealReason(terminal.LinkDenied)},
		"a link out of the roots":             {"", filepath.Join(here, "out-link"), terminal.RevealReason(terminal.LinkOutside)},
		"a link inside, not the real path":    {"", filepath.Join(here, "in-link"), terminal.RevealMismatch},
		"a relative path":                     {"", "src/a.go", terminal.RevealMismatch},
		"a path with a position":              {"", filepath.Join(here, "src/a.go") + ":12:3", terminal.RevealMismatch},
		"a path that is not there":            {"", filepath.Join(here, "src/missing.go"), terminal.RevealReason(terminal.LinkNotFound)},
		"a path that climbs out with ..":      {"", here + "/src/../../x", terminal.RevealReason(terminal.LinkOutside)},
		"a path with .. that stays inside":    {"", here + "/src/../docs", terminal.RevealMismatch},
		"a directory the shell did not prove": {outside, filepath.Join(outside, "secret.txt"), terminal.RevealReason(terminal.LinkUnvouched)},
		"a url":                               {"", "http://example.com/a", terminal.RevealReason(terminal.LinkURL)},
		"an empty path":                       {"", "", terminal.RevealReason(terminal.LinkInvalid)},
		"a path with an escape":               {"", filepath.Join(here, "a\x1bb"), terminal.RevealReason(terminal.LinkInvalid)},
		"a path of 100 KB":                    {"", "/" + strings.Repeat("a", 100*1024), terminal.RevealReason(terminal.LinkTooLong)},
		"an option":                           {"", "-rf", terminal.RevealReason(terminal.LinkNotFound)},
	} {
		assert.Equal(t, terminal.RevealResult{Revealed: false, Reason: c.want}, reveal(c.row, c.path), name)
	}
	assert.Equal(t, before, shown.asked(), "no refusal asks the file manager for anything")
}

func TestACapabilityThatOpensNothingRevealsNothing(t *testing.T) {
	here := realTemp(t, "a.go")
	fx := newTerminalFixture(t)
	shown := fx.withShown()
	info := fx.openChannelIn(here)
	for _, wrong := range []string{"", "x", info.ID, info.Cap + "A", info.Cap[1:]} {
		_, err := fx.wrapper.ChannelTerminalRevealFile(wrong, "", filepath.Join(here, "a.go"))
		require.Error(t, err, "%q", wrong)
		assert.Equal(t, terminal.ChannelNotFound().Error(), err.Error())
	}
	assert.Zero(t, shown.asked())
	got, err := fx.wrapper.ChannelTerminalRevealFile(info.Cap, "", filepath.Join(here, "a.go"))
	require.NoError(t, err)
	assert.True(t, got.Revealed, "the control")
}

func TestAServerRevealsNothingAndTheReasonIsTyped(t *testing.T) {
	here := realTemp(t, "a.go")
	fx := newTerminalFixture(t)
	log := &shownLog{}
	fx.ctrl.revealer = reveal.NewServerWith(log.run, log.show)
	info := fx.openChannelIn(here)
	got, err := fx.wrapper.ChannelTerminalRevealFile(info.Cap, "", filepath.Join(here, "a.go"))
	require.NoError(t, err)
	assert.Equal(t, terminal.RevealResult{Revealed: false, Reason: terminal.RevealServerMode}, got)
	assert.Zero(t, log.asked())
}

// A secret in a file name is in no log line, span or error: it is in the file manager's request and nowhere else.
func TestASecretInAFileNameAppearsInNoLogLineSpanOrErrorOfAReveal(t *testing.T) {
	const secret = "s3cr3t-REVEAL-CANARY-5d1e"
	here := realTemp(t, "dir-"+secret+"/file-"+secret+".go")
	spans := captureSpans(t)
	sink := &logtest.RecordingSink{}
	logger := logging.New(logging.Config{Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug)})
	fx := newTerminalFixtureLogged(t, logger)
	shown := fx.withShown()
	info := fx.openChannelIn(here)

	var seen []string
	for _, path := range []string{filepath.Join(here, "dir-"+secret, "file-"+secret+".go"), "/etc/" + secret, filepath.Join(here, "dir-"+secret, "nope-"+secret)} {
		got, err := fx.wrapper.ChannelTerminalRevealFile(info.Cap, "", path)
		require.NoError(t, err)
		encoded := string(got.Reason)
		seen = append(seen, "an answer: "+encoded)
	}
	_, err := fx.wrapper.ChannelTerminalRevealFile("wrong-"+secret, "/"+secret, "/"+secret)
	require.Error(t, err)
	seen = append(seen, "an error: "+err.Error())
	for _, record := range sink.Records() {
		seen = append(seen, fmt.Sprint("a log line: ", record.Message, record.Fields))
	}
	var revealSpans int
	for _, span := range spans.GetSpans() {
		if span.Name == "exec.ChannelTerminalRevealFile" {
			revealSpans++
		}
		seen = append(seen, fmt.Sprint("a span: ", span.Name, span.Attributes, span.Status, span.Events, span.Links))
	}
	require.Equal(t, 4, revealSpans, "the control: the spans of the calls were recorded, so the test heard them")
	require.Equal(t, 1, shown.asked(), "the control: the file was shown, and the secret is in that request")
	assert.Contains(t, shown.uris[0][0], secret)
	for _, line := range seen {
		assert.NotContains(t, line, secret, "the secret is in %.200s", line)
	}
}

// A capability is a terminal's own: a file that only another terminal resolves is not revealed through it, and is through that other terminal's capability.
func TestACapabilityRevealsOnlyWhatItsOwnTerminalResolves(t *testing.T) {
	inA := realTemp(t, "only-a.go")
	inB := realTemp(t, "only-b.go")
	fx := newTerminalFixture(t)
	shown := fx.withShown()
	a := fx.openChannelIn(inA)
	b := fx.openChannelIn(inB)
	asB, err := fx.wrapper.ChannelTerminalRevealFile(a.Cap, "", filepath.Join(inB, "only-b.go"))
	require.NoError(t, err)
	assert.Equal(t, terminal.RevealResult{Revealed: false, Reason: terminal.RevealReason(terminal.LinkOutside)}, asB, "terminal A's capability does not reveal what only terminal B resolves")
	assert.Zero(t, shown.asked(), "nothing was asked of the file manager")
	// the controls: each capability reveals its own, and only its own
	own, err := fx.wrapper.ChannelTerminalRevealFile(b.Cap, "", filepath.Join(inB, "only-b.go"))
	require.NoError(t, err)
	assert.Equal(t, terminal.RevealResult{Revealed: true}, own)
	ownA, err := fx.wrapper.ChannelTerminalRevealFile(a.Cap, "", filepath.Join(inA, "only-a.go"))
	require.NoError(t, err)
	assert.Equal(t, terminal.RevealResult{Revealed: true}, ownA)
	assert.Equal(t, 2, shown.asked())
	crossed, err := fx.wrapper.ChannelTerminalRevealFile(b.Cap, "", filepath.Join(inA, "only-a.go"))
	require.NoError(t, err)
	assert.Equal(t, terminal.RevealResult{Revealed: false, Reason: terminal.RevealReason(terminal.LinkOutside)}, crossed)
}
