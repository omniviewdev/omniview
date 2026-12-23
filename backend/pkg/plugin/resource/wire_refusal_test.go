package resource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A released plugin built for an older resource wire refuses the host's first question, its features, in one of two shapes: the SDK's class UNSUPPORTED, or gRPC's Unimplemented with no class. Either is the plugin needing
// an update, which the loader keeps as a typed incompatibility; a provider's other failures are not.
func TestARefusedResourceWireIsAPluginThatNeedsAnUpdate(t *testing.T) {
	for name, tc := range map[string]struct {
		err     error
		refused bool
	}{
		"UNSUPPORTED":   {err: &resource.ResourceOperationError{Code: "UNSUPPORTED", Message: "Unsupported operation"}, refused: true},
		"Unimplemented": {err: status.Error(codes.Unimplemented, "resource transport failed"), refused: true},
		"FORBIDDEN":     {err: &resource.ResourceOperationError{Code: "FORBIDDEN", Message: "feature negotiation denied"}, refused: false},
		"Unavailable":   {err: status.Error(codes.Unavailable, "resource transport failed"), refused: false},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			t.Cleanup(func() { require.NoError(t, ctrl.OnPluginShutdown("proof", defaultMeta())) })
			provider := &failingFeatureProvider{mockProvider: &mockProvider{}, fail: func() error { return tc.err }}
			backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})

			err := ctrl.OnPluginStart("proof", defaultMeta(), backend)

			require.Error(t, err)
			facts, refused := plugintypes.IncompatibilityOf(err)
			require.Equal(t, tc.refused, refused)
			if refused {
				assert.True(t, facts.ResourceWire)
				assert.Equal(t, plugintypes.IncompatibleSentence, err.Error(), "the plugin's own words reach no one")
			}
		})
	}
}
