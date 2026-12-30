package hostcli

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	hostregistry "github.com/omniviewdev/omniview/telemetry"
)

func TestTelemetryCatalogFlagPrintsTheCatalogue(t *testing.T) {
	var out, errOut bytes.Buffer
	handled, exit := TelemetryCatalog([]string{"--telemetry-catalog"}, &out, &errOut)
	require.True(t, handled)
	require.Equal(t, 0, exit)
	require.Equal(t, hostregistry.Catalog(), out.String())
	require.Empty(t, errOut.String())
}

func TestTelemetryCatalogFlagLeavesOtherRunsAlone(t *testing.T) {
	for _, args := range [][]string{nil, {}, {"--remove-native-profile"}, {"--telemetry-catalogue"}, {"x", "--telemetry-catalog"}} {
		var out, errOut bytes.Buffer
		handled, exit := TelemetryCatalog(args, &out, &errOut)
		require.False(t, handled, "%q", args)
		require.Equal(t, 0, exit)
		require.Empty(t, out.String())
		require.Empty(t, errOut.String())
	}
}

func TestTelemetryCatalogFlagTakesNoArguments(t *testing.T) {
	var out, errOut bytes.Buffer
	handled, exit := TelemetryCatalog([]string{"--telemetry-catalog", "extra"}, &out, &errOut)
	require.True(t, handled)
	require.Equal(t, 2, exit)
	require.Empty(t, out.String())
	require.Contains(t, errOut.String(), "usage")
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestTelemetryCatalogFlagFailsWhenStdoutFails(t *testing.T) {
	var errOut bytes.Buffer
	handled, exit := TelemetryCatalog([]string{"--telemetry-catalog"}, failingWriter{}, &errOut)
	require.True(t, handled)
	require.Equal(t, 1, exit)
	require.Contains(t, errOut.String(), "cannot print the telemetry catalogue")
}
