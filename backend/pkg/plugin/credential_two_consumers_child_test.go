package plugin

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// Two consumers of one credential, on the real wire: two plugin processes of credentialModeSources, each with a slot that takes a canonical
// type, bound to one credential of the host, which neither of them owns. What the credential service says of it, to either, and tells the
// windows of it, is metadata.

// secondConsumer is the ID of the second plugin process of these tests.
const secondConsumer = "credbind-two"

const twoConsumersCanary = "canary-of-two-consumers-5c1e90"

// loadSecondConsumer installs a plugin like the one of the chain under an ID of its own, and loads it: a process of its own, which
// declares a slot of its own that takes the same canonical types.
func loadSecondConsumer(t *testing.T, pm *pluginManager) {
	t.Helper()
	installPluginFixture(t, pm, secondConsumer, []string{credential.PluginID, "resource"}, true)
	writePluginFixture(t, filepath.Join(pm.pluginsRoot.ResolvePath(secondConsumer), "bin"),
		pluginFixtureRunsTestBinary(credentialChildBinary, "TestCredentialBindChildProcess"))
	_, err := pm.LoadPlugin(secondConsumer, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pm.UnloadPlugin(secondConsumer) })
}

func TestOneCredentialOfTheHostIsReadByTwoConsumerProcessesAndTheUninstallOfOneLeavesTheCredentialAndTheOthersGrant(t *testing.T) {
	c := newBindingChain(t)
	loadSecondConsumer(t, c.pm)
	events, approver := &testRecordingEmitter{}, &answeringApprover{answer: nil}
	svc := NewCredentialService(c.pm, events, approver)
	ctx := c.hostContext()
	plugins := []string{credentialPluginID, secondConsumer}
	var seen []string
	see := func(name string, values ...any) {
		for _, value := range values {
			encoded, err := json.Marshal(value)
			require.NoError(t, err, name)
			seen = append(seen, fmt.Sprintf("%s: %v|%+v|%#v|%s", name, value, value, value, encoded))
		}
	}

	created, err := svc.CreateCredential(ctx, credentialPluginID, CreateCredentialRequest{
		Type: credential.TypeBearer, Label: "shared by two plugins", Material: materialOf(t, map[string]string{"token": twoConsumersCanary}),
	})
	require.NoError(t, err)
	see("created", created)
	id := string(created.ID)
	for _, plugin := range plugins {
		listed, listErr := svc.ListCredentials(ctx, plugin)
		require.NoError(t, listErr)
		require.Equal(t, []credentialhost.CredentialID{created.ID}, idsOf(listed), "the credential is listed for every plugin whose slot takes its type")
		see("listed "+plugin, listed, svc.GetCredentialDeclarations(plugin))
	}

	for _, plugin := range plugins {
		result, bindErr := svc.SetCredentialBinding(ctx, plugin, "conn-1", api, id, BindingApplyModeNextStart)
		require.NoError(t, bindErr, plugin)
		see("bound "+plugin, result)
		_, startErr := c.ctrl.StartConnection(ctx, plugin, "conn-1")
		require.NoError(t, startErr, plugin)
	}
	require.Len(t, approver.questions(), 2, "each plugin's first grant of the credential was put to a person, once")
	want := "ok:1:" + digestOf(twoConsumersCanary)
	for _, plugin := range plugins {
		status, checkErr := c.ctrl.CheckConnection(ctx, plugin, "conn-1")
		require.NoError(t, checkErr, plugin)
		require.Equal(t, want, status.Details, "%s is served the one credential on the wire", plugin)
	}

	// A bind of a credential whose type the plugin's slot does not take is refused, and asks nobody: it is the other plugin's own type.
	foreign, err := svc.CreateCredential(ctx, secondConsumer, CreateCredentialRequest{
		Type: tokenOf(secondConsumer), Label: "of the second", Material: materialOf(t, map[string]string{"token": twoConsumersCanary}),
	})
	require.NoError(t, err)
	asked := len(approver.questions())
	_, err = svc.SetCredentialBinding(ctx, credentialPluginID, "conn-2", api, string(foreign.ID), BindingApplyModeNextStart)
	requireRefusal(t, err, "CREDENTIAL_BINDING_TYPE_MISMATCH", "omniview:validation")
	see("refused", err)
	require.Len(t, approver.questions(), asked, "and nobody was asked")

	// The first plugin is uninstalled: its bindings go with it, the credential stays, and so does the grant of the other plugin, which is
	// served the credential as before.
	_, err = c.pm.UninstallPlugin(credentialPluginID)
	require.NoError(t, err)

	for _, plugin := range []string{secondConsumer} {
		listed, listErr := svc.ListCredentials(ctx, plugin)
		require.NoError(t, listErr)
		require.Contains(t, idsOf(listed), created.ID, "the credential outlives the plugin that was uninstalled")
		views, viewsErr := svc.ListCredentialBindings(ctx, plugin, "")
		require.NoError(t, viewsErr)
		require.Equal(t, []CredentialBindingView{{
			Plugin: plugin, Connection: "conn-1", Slot: api, Credential: created.ID, Exists: true, Status: CredentialReady, Damaged: false,
		}}, views, "and the other plugin's binding is as it was")
		see("after the uninstall", listed, views)
	}
	first, err := c.pm.CredentialBindings(ctx, credentialPluginID, "")
	require.NoError(t, err)
	require.Empty(t, first, "nothing of the uninstalled plugin's grant is left")
	status, err := c.ctrl.CheckConnection(ctx, secondConsumer, "conn-1")
	require.NoError(t, err)
	require.Equal(t, want, status.Details, "the other plugin is still served the credential")
	replaced, err := svc.ReplaceCredentialMaterial(ctx, secondConsumer, id, materialOf(t, map[string]string{"token": twoConsumersCanary + "-2"}))
	require.NoError(t, err)
	see("replaced", replaced)
	require.NoError(t, svc.DeleteCredential(ctx, secondConsumer, id))

	for _, told := range events.getEvents() {
		see("event "+told.event, told.data...)
	}
	for _, record := range c.cf.sink.Records() {
		seen = append(seen, fmt.Sprintf("log %s %v", record.Message, record.Fields))
	}
	for _, rendered := range seen {
		require.NotContains(t, rendered, twoConsumersCanary)
	}
	require.Contains(t, strings.Join(seen, "\n"), "shared by two plugins", "the label is metadata: the scan can see what is there")
}
