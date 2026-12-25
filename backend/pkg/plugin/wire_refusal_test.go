package plugin

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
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
		PluginProtocol: plugintypes.CurrentProtocolVersion, Accepted: plugintypes.AcceptedProtocols(), Wire: true,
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
	assert.True(t, record.Incompatible.Wire)
	assert.Equal(t, plugintypes.IncompatibleSentence, record.LastError)
	assert.Equal(t, []string{"incompatible"}, causesOf(toldUnloaded(t, recorder.getEvents())))
}

// idRefusingController refuses the resource wire of the plugins named, and starts every other.
type idRefusingController struct {
	archiveDeadRuntimeShutdownController
	refused map[string]bool
}

func (c *idRefusingController) OnPluginStart(id string, _ config.PluginMeta, _ plugintypes.PluginBackend) error {
	if !c.refused[id] {
		return nil
	}
	return &plugintypes.IncompatibleError{Incompatibility: plugintypes.Incompatibility{
		PluginProtocol: plugintypes.CurrentProtocolVersion, Accepted: plugintypes.AcceptedProtocols(), Wire: true,
	}}
}

func refusingManager(t *testing.T, refused map[string]bool, ids ...string) *pluginManager {
	t.Helper()
	pm := newTestManager(t)
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": struct{}{}}}), nil
	}
	pm.connfullControllers[capability.Resource] = &idRefusingController{refused: refused}
	for _, id := range ids {
		installPluginFixture(t, pm, id, []string{"resource"}, true)
	}
	return pm
}

func TestAPluginThatReadsThroughOneThatNeedsAnUpdateWaitsForIt(t *testing.T) {
	pm := refusingManager(t, map[string]bool{"owner": true}, "owner")

	err := pm.startRequiredOwner(config.PluginMeta{ID: "borrower"}, "owner", &LoadPluginOptions{dependencyOwner: true})

	facts, refused := plugintypes.IncompatibilityOf(err)
	require.True(t, refused)
	assert.Equal(t, "owner", facts.WaitsFor)
	assert.Equal(t, "Waits for owner, which needs an update.", err.Error())
}

func TestAPluginThatWaitedIsStartedOnceItsOwnerRuns(t *testing.T) {
	pm := refusingManager(t, map[string]bool{"borrower": true}, "owner", "borrower")
	waiting := &plugintypes.PluginRecord{
		ID: "borrower", Enabled: true, Phase: lifecycle.PhaseFailed,
		Incompatible: &plugintypes.Incompatibility{WaitsFor: "owner"},
	}
	pm.records["borrower"] = waiting

	_, err := pm.LoadPlugin("owner", nil)

	require.NoError(t, err)
	pm.borrowerStarts.Wait()
	now := pm.records["borrower"]
	require.NotNil(t, now.Incompatible)
	assert.Empty(t, now.Incompatible.WaitsFor, "its owner runs: what it says now is its own")
	assert.True(t, now.Incompatible.Wire)
}

// The registry cannot tell that a release will be refused, so the install is where a person learns it.
func TestAnInstallThatMeetsARefusedResourceWireSaysWhy(t *testing.T) {
	pm := refusingManager(t, map[string]bool{cutPlugin: true})

	_, err := pm.InstallPluginFromPath(cutArchive(t, "1.0.0"))

	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, apperror.TypePluginIncompatible, refused.Type)
	assert.Equal(t, "Plugin not installed", refused.Title)
	assert.Equal(t, plugintypes.IncompatibleSentence+" Nothing was installed.", refused.Detail)
}

// An owner is started for its borrowers without its connections.
func (c *idRefusingController) OnPluginStartWithoutAutoConnect(id string, meta config.PluginMeta, backend plugintypes.PluginBackend) error {
	return c.OnPluginStart(id, meta, backend)
}
