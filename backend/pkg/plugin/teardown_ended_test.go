package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// unreapedBackend is a plugin process that is gone and that the host has not reaped: it answers no probe.
type unreapedBackend struct{ capDetectingBackend }

func (*unreapedBackend) Healthy() bool { return false }

// A crashed plugin is turned off also while its process is not reaped yet: what it held of the process cannot be closed,
// and the process answers nothing. A process that answers and refuses to stop is still a failure.
func TestACrashedPluginThatIsNotReapedIsTurnedOff(t *testing.T) {
	for _, tc := range []struct {
		name    string
		phase   lifecycle.PluginPhase
		backend plugintypes.PluginBackend
		refused bool
	}{
		{"before the crash is noticed", lifecycle.PhaseRunning, &unreapedBackend{}, false},
		{"while the host recovers it", lifecycle.PhaseRecovering, &unreapedBackend{}, false},
		{"a process that answers", lifecycle.PhaseRunning, &capDetectingBackend{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pm := newTestManager(t)
			// What a provider's close answers once its connection is gone.
			gone := status.Error(codes.Unavailable, "resource transport failed")
			pm.connlessControllers[capability.Resource] = &lifecycleFailureController{stop: gone, shutdown: gone}
			pm.records["acme"] = &plugintypes.PluginRecord{
				ID: "acme", Enabled: true, Phase: tc.phase, Backend: tc.backend,
				Metadata: config.PluginMeta{ID: "acme", Capabilities: []string{"resource"}}, Capabilities: []capability.Capability{capability.Resource},
			}

			info, err := pm.SetPluginEnabled("acme", false)

			require.False(t, info.Enabled)
			if tc.refused {
				require.ErrorIs(t, err, gone)
				return
			}
			require.NoError(t, err)
			require.Equal(t, lifecycle.PhaseInstalled, pm.records["acme"].Phase)
		})
	}
}
