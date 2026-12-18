package telemetry

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/capture"
)

func TestSlownessBindingWithoutAServiceRefusesAndReportsIdle(t *testing.T) {
	b := NewTelemetryBinding(nil)
	_, err := b.TakeSlownessRetro()
	require.ErrorIs(t, err, errNoSlowness)
	_, err = b.StartSlownessRecording("kubernetes")
	require.ErrorIs(t, err, errNoSlowness)
	_, err = b.StopSlownessRecording()
	require.ErrorIs(t, err, errNoSlowness)
	require.Equal(t, capture.StateIdle, b.SlownessStatus().State)
}

func TestSlownessBindingDrivesTheService(t *testing.T) {
	b := NewTelemetryBinding(nil)
	svc := capture.New(capture.Options{Window: 50e6})
	t.Cleanup(svc.Close)
	WireSlowness(b, svc)

	st, err := b.TakeSlownessRetro()
	require.NoError(t, err)
	require.Equal(t, capture.StateDone, st.State)
	require.Equal(t, st, b.SlownessStatus())

	st, err = b.StartSlownessRecording("")
	require.NoError(t, err)
	require.Equal(t, capture.StateRecording, st.State)
	st, err = b.StopSlownessRecording()
	require.NoError(t, err)
	require.Equal(t, capture.StateDone, st.State)
	require.Equal(t, "record", st.Mode)
}
