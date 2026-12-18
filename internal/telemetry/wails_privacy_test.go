package telemetry

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/reveal"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	hostregistry "github.com/omniviewdev/omniview/telemetry"
)

func TestCatalogBindingIsTheGeneratedCatalogue(t *testing.T) {
	generated, err := os.ReadFile(filepath.Join("..", "..", "telemetry", "gen", "CATALOG.md"))
	require.NoError(t, err)
	binding := NewTelemetryBinding(&Service{})
	require.Equal(t, string(generated), binding.Catalog())
	require.Equal(t, hostregistry.Catalog(), binding.Catalog())
}

// revealed records what the file manager would have been asked to show: the target of the platform's program, or the file URI
// sent over D-Bus.
type revealed struct{ targets []string }

func (r *revealed) revealer() *reveal.Revealer {
	return reveal.NewWith(func(command reveal.Command) error {
		for _, arg := range command.Args {
			r.targets = append(r.targets, filepath.Clean(trimSelect(arg)))
		}
		return nil
	}, func(uris []string) error {
		for _, uri := range uris {
			parsed, err := url.Parse(uri)
			if err != nil {
				return err
			}
			r.targets = append(r.targets, filepath.Clean(parsed.Path))
		}
		return nil
	})
}

func trimSelect(arg string) string {
	const prefix = "/select,"
	if len(arg) > len(prefix) && arg[:len(prefix)] == prefix {
		return arg[len(prefix):]
	}
	return arg
}

func TestOpenDiagnosticsFolderShowsTheHubDirAndMakesIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "telemetry")
	svc := &Service{}
	svc.SetHubDir(dir)
	binding := NewTelemetryBinding(svc)
	shown := &revealed{}
	binding.revealer = shown.revealer()

	require.NoError(t, binding.OpenDiagnosticsFolder())

	info, err := os.Stat(dir)
	require.NoError(t, err)
	require.True(t, info.IsDir())
	if runtime.GOOS != "windows" {
		require.Equal(t, os.FileMode(diagnosticsDirMode), info.Mode().Perm())
	}
	require.Contains(t, shown.targets, filepath.Clean(dir), "the folder shown is the hub dir")

	// A folder that is already there is shown as it is.
	marker := filepath.Join(dir, "store")
	require.NoError(t, os.Mkdir(marker, 0o700))
	require.NoError(t, binding.OpenDiagnosticsFolder())
	_, err = os.Stat(marker)
	require.NoError(t, err)
}

func TestOpenDiagnosticsFolderWithoutAHubShowsNothing(t *testing.T) {
	binding := NewTelemetryBinding(&Service{})
	shown := &revealed{}
	binding.revealer = shown.revealer()
	require.ErrorIs(t, binding.OpenDiagnosticsFolder(), errNoDiagnosticsFolder)
	require.Empty(t, shown.targets)
}

func TestOpenDiagnosticsFolderSaysWhyItWasNotShown(t *testing.T) {
	svc := &Service{}
	svc.SetHubDir(filepath.Join(t.TempDir(), "telemetry"))
	binding := NewTelemetryBinding(svc)
	binding.revealer = reveal.NewServerWith(func(reveal.Command) error { return nil }, nil)
	require.ErrorContains(t, binding.OpenDiagnosticsFolder(), "server-mode")

	binding.revealer = reveal.NewWith(func(reveal.Command) error { return errors.New("no program") }, nil)
	require.ErrorContains(t, binding.OpenDiagnosticsFolder(), "not shown")
}

func TestOpenDiagnosticsFolderFailsWhenTheFolderCannotBeMade(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(parent, nil, 0o600))
	svc := &Service{}
	svc.SetHubDir(filepath.Join(parent, "telemetry"))
	binding := NewTelemetryBinding(svc)
	shown := &revealed{}
	binding.revealer = shown.revealer()
	require.ErrorContains(t, binding.OpenDiagnosticsFolder(), "could not be made")
	require.Empty(t, shown.targets)
}

func TestSentBindingReturnsTheLastWeekOfTheLedger(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "telemetry")
	svc := &Service{}
	svc.SetHubDir(dir)
	binding := NewTelemetryBinding(svc)

	got, err := binding.Sent()
	require.NoError(t, err)
	require.Empty(t, got, "nothing sent yet")

	l := sent.New(filepath.Join(dir, SentDirName))
	now := time.Now()
	require.NoError(t, l.Append(sent.SignalTraces, now.AddDate(0, 0, -9), []byte(`{"old":true}`)))
	require.NoError(t, l.Append(sent.SignalLogs, now, []byte(`{"resourceLogs":[]}`)))
	got, err = binding.Sent()
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(got), "\n")
	require.Len(t, lines, 1)
	require.Contains(t, lines[0], `"signal":"logs"`)

	_, err = NewTelemetryBinding(&Service{}).Sent()
	require.ErrorIs(t, err, errNoDiagnosticsFolder)
}
