package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// A plugin that is not running with credential support, because it is stopped or because its current version declares none, has no
// credential made or replaced and no binding set or cleared through the service, a clear as little as a set. Each is refused with one
// code, one title and one sentence, whichever of the two the plugin is: the sentence says what cannot be done until the plugin runs with
// credential support and that uninstalling the plugin removes what it holds, and tells no one to start a plugin that no start would
// help. Nothing is written and no window is told. What needs nothing of what the plugin declares goes on, the bindings change again once
// the plugin runs with credential support, and an uninstall removes the credentials and the bindings, as the sentence says.
func TestAPluginThatIsNotRunningWithCredentialSupportIsRefusedAlikeWhetherItIsStoppedOrDeclaresNoneAndAnUninstallRemovesWhatItHolds(t *testing.T) {
	f := newBindingFixture(t)
	ctx := t.Context()
	const conn = "conn-1"
	stopped, declaresNone := bindingPluginA, bindingPluginB
	f.install(stopped, bindingInventory(stopped))
	held := f.createToken(stopped, "secret-1")
	f.set(stopped, conn, api, held)
	require.NoError(t, f.pm.UnloadPlugin(stopped))
	f.fakes[declaresNone] = &credentialClientFake{inventory: bindingInventory(declaresNone)}
	installPluginFixture(t, f.pm, declaresNone, nil, true)
	f.load(declaresNone)
	events := &testRecordingEmitter{}
	svc := NewCredentialService(f.pm, events, &answeringApprover{answer: nil})
	replacement := materialOf(t, map[string]string{"token": "secret-2"})

	type call struct {
		name string
		run  func() error
	}
	callsOf := func(plugin string) []call {
		return []call{
			{"create", func() error {
				_, err := svc.CreateCredential(ctx, plugin, CreateCredentialRequest{Type: tokenOf(plugin), Label: "late", Material: replacement})
				return err
			}},
			{"set", func() error {
				_, err := svc.SetCredentialBinding(ctx, plugin, "conn-2", api, string(held), BindingApplyModeNow)
				return err
			}},
			{"clear", func() error {
				_, err := svc.ClearCredentialBinding(ctx, plugin, conn, api, BindingApplyModeNow)
				return err
			}},
		}
	}
	// A credential can be replaced only where one is held.
	calls := map[string][]call{
		stopped: append(callsOf(stopped), call{"replace", func() error {
			_, err := svc.ReplaceCredentialMaterial(ctx, stopped, string(held), replacement)
			return err
		}}),
		declaresNone: callsOf(declaresNone),
	}
	var first *apperror.AppError
	for _, plugin := range []string{stopped, declaresNone} {
		for _, refused := range calls[plugin] {
			failure := asAppError(t, refused.run())
			require.Equal(t, "CREDENTIAL_PLUGIN_NOT_BOUND", failure.Code, "%s of %s", refused.name, plugin)
			require.Equal(t, apperror.TypePluginNotLoaded, failure.Type, "%s of %s", refused.name, plugin)
			if first == nil {
				first = failure
			}
			require.Equal(t, first.Title, failure.Title, "%s of %s is told in the one title", refused.name, plugin)
			require.Equal(t, first.Detail, failure.Detail, "%s of %s is told in the one sentence", refused.name, plugin)
		}
	}
	require.Contains(t, first.Detail, "Uninstalling the plugin removes them")
	require.Empty(t, events.getEvents(), "nothing was changed, so no window is told")
	require.Equal(t, []CredentialBinding{{Plugin: stopped, Connection: conn, Slot: api, Credential: held}}, f.listed(stopped, ""),
		"the binding that the stopped plugin had is as it was")
	require.Empty(t, f.listed(declaresNone, ""), "and the plugin that declares none has none")
	require.Len(t, f.summaries(stopped), 1, "the credential was neither replaced nor added to")

	listed, err := svc.ListCredentials(ctx, stopped)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, uint64(1), listed[0].Revision, "the refused replacement did not reach it")
	renamed, err := svc.RenameCredential(ctx, stopped, string(held), "renamed")
	require.NoError(t, err, "what needs nothing of what the plugin declares goes on")
	require.Equal(t, "renamed", renamed.Label)

	f.load(stopped)
	result, err := svc.ClearCredentialBinding(ctx, stopped, conn, api, BindingApplyModeNextStart)
	require.NoError(t, err, "a clear is made once the plugin runs with credential support")
	require.Equal(t, CredentialBindingResult{Result: BindingResultNextStart}, result)
	require.Empty(t, f.listed(stopped, ""))

	f.set(stopped, conn, api, held)
	_, err = f.pm.UninstallPlugin(stopped)
	require.NoError(t, err)
	listed, err = svc.ListCredentials(ctx, stopped)
	require.NoError(t, err)
	require.Len(t, listed, 1, "a credential is the host's: uninstalling the plugin that declared its type leaves it, listed under that plugin")
	views, err := svc.ListCredentialBindings(ctx, stopped, "")
	require.NoError(t, err)
	require.Empty(t, views, "and its bindings")
}
