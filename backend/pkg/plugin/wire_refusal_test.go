package plugin

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// refusingStartController is a resource controller whose start answers what the real one answers for a plugin of another resource wire (resource/wire_refusal_test.go).
type refusingStartController struct {
	archiveDeadRuntimeShutdownController
}

func (*refusingStartController) OnPluginStart(string, config.PluginMeta, plugintypes.PluginBackend) error {
	return &plugintypes.IncompatibleError{Incompatibility: plugintypes.Incompatibility{
		PluginProtocol: plugintypes.CurrentProtocolVersion, Accepted: plugintypes.AcceptedProtocols(), ResourceWire: true,
	}}
}

// A load that ends in a refused resource wire is the state of a plugin that needs an update: the record keeps the host's one sentence and the typed fact, and the window is told the cause.
func TestALoadThatMeetsARefusedResourceWireKeepsOneSentenceAndTheTypedFact(t *testing.T) {
	pm := newTestManager(t)
	recorder := &testRecordingEmitter{}
	pm.emitter = recorder
	installPluginFixture(t, pm, "acme", []string{"resource"}, true)
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": struct{}{}}}), nil
	}
	pm.connfullControllers[capability.Resource] = &refusingStartController{}

	_, err := pm.LoadPlugin("acme", nil)

	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, http.StatusUnprocessableEntity, refused.Status)
	assert.Equal(t, plugintypes.IncompatibleSentence, refused.Detail)
	record := pm.records["acme"]
	require.NotNil(t, record.Incompatible)
	assert.True(t, record.Incompatible.ResourceWire)
	assert.Equal(t, plugintypes.IncompatibleSentence, record.LastError)
	assert.Equal(t, []string{"incompatible"}, causesOf(toldUnloaded(t, recorder.getEvents())))
}
