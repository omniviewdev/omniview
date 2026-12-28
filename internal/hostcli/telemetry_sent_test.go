package hostcli

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/sent"
)

func TestTelemetrySentPrintsTheLedgerWithoutTheApp(t *testing.T) {
	root := t.TempDir()
	l := sent.New(filepath.Join(root, "telemetry", "sent"))
	now := time.Now()
	require.NoError(t, l.Append(sent.SignalTraces, now.AddDate(0, 0, -10), []byte(`{"resourceSpans":[]}`)))
	require.NoError(t, l.Append(sent.SignalTraces, now.Add(-time.Hour), []byte(`{"resourceSpans":[{"x":1}]}`)))
	require.NoError(t, l.Append(sent.SignalLogs, now, []byte(`{"resourceLogs":[]}`)))
	stateRoot := func() (string, error) { return root, nil }

	var out, errOut bytes.Buffer
	handled, exit := TelemetrySent([]string{"telemetry", "sent", "--since", "7d"}, &out, &errOut, stateRoot)
	require.True(t, handled)
	require.Equal(t, 0, exit, errOut.String())
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 2)
	require.Contains(t, lines[0], `"signal":"traces"`)
	require.Contains(t, lines[1], `"signal":"logs"`)

	out.Reset()
	handled, exit = TelemetrySent([]string{"telemetry", "sent", "--signal", "logs"}, &out, &errOut, stateRoot)
	require.True(t, handled)
	require.Equal(t, 0, exit)
	require.Len(t, strings.Split(strings.TrimSpace(out.String()), "\n"), 1)

	// Nothing sent: no output and success.
	out.Reset()
	handled, exit = TelemetrySent([]string{"telemetry", "sent"}, &out, &errOut, func() (string, error) { return t.TempDir(), nil })
	require.True(t, handled)
	require.Equal(t, 0, exit)
	require.Empty(t, out.String())
}

func TestTelemetrySentUsageAndFailures(t *testing.T) {
	stateRoot := func() (string, error) { return t.TempDir(), nil }
	for _, args := range [][]string{
		{"telemetry"},
		{"telemetry", "other"},
		{"telemetry", "sent", "--since", "soon"},
		{"telemetry", "sent", "--signal", "spans"},
		{"telemetry", "sent", "extra"},
		{"telemetry", "sent", "--nope"},
	} {
		var out, errOut bytes.Buffer
		handled, exit := TelemetrySent(args, &out, &errOut, stateRoot)
		require.True(t, handled, "%q", args)
		require.Equal(t, telemetrySentUsage, exit, "%q", args)
		require.Empty(t, out.String())
		require.NotEmpty(t, errOut.String())
	}
	var out, errOut bytes.Buffer
	handled, exit := TelemetrySent([]string{"telemetry", "sent"}, &out, &errOut, func() (string, error) { return "", errors.New("no profile") })
	require.True(t, handled)
	require.Equal(t, telemetrySentFailed, exit)

	for _, args := range [][]string{nil, {"--telemetry-catalog"}, {"x", "telemetry"}} {
		got, _ := TelemetrySent(args, &out, &errOut, stateRoot)
		require.False(t, got, "%q", args)
	}
}
