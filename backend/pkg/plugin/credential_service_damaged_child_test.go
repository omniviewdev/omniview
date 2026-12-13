package plugin

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
)

// A user is shown a damaged record of one connection's bindings as damaged, the connection's start is refused for it with a class of
// its own and the plugin's other connections start as before, and clearing the connection's binding removes the record: the
// connection is then bound to nothing, as any is, and starts as such. Nothing of it is a store that cannot be read: the store status
// says that it can.
func TestAUserGetsOutOfADamagedRecordOfBindingsThroughTheService(t *testing.T) {
	// A plugin that falls back to what it finds itself, so that a connection bound to nothing starts, and a damaged record is the only
	// reason for a start not to.
	first := newLoadedBindingChain(t, true)
	id := first.enter("secret-1")
	first.set("conn-1", id)
	first.set("conn-2", id)
	c := serviceOver(first.restart())
	damage := damagingOverChain(c.bindingChain)
	damage.mark(bindingRecordID(credentialPluginID, "conn-2"))
	ctx := t.Context()
	plugin := credentialPluginID

	var refused *apperror.AppError
	require.ErrorAs(t, c.start("conn-2"), &refused)
	require.Equal(t, "CREDENTIAL_RECORD_DAMAGED", refused.Code)
	require.Equal(t, apperror.TypeCredentialStoreUnavailable, refused.Type)
	require.Equal(t, 424, refused.Status)
	require.Equal(t, "Credential damaged", refused.Title)
	require.NoError(t, c.start("conn-1"), "another connection of the plugin starts on what it is bound to")
	require.NoError(t, c.start("conn-3"), "and one that is bound to nothing starts as it did")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"))
	require.Equal(t, "ambient", c.check("conn-3"))
	require.Equal(t, []string{"conn-1=ok", "conn-3=ambient"}, c.plugin(),
		"the connection with the damaged record has no client: it was not started as one that is bound to nothing")
	require.True(t, c.svc.GetCredentialStoreStatus(ctx).Usable, "the store can be used: one record of it is damaged")

	views, err := c.svc.ListCredentialBindings(ctx, plugin, "conn-2")
	require.NoError(t, err)
	require.Equal(t, []CredentialBindingView{{Plugin: plugin, Connection: "conn-2", Damaged: true}}, views)
	views, err = c.svc.ListCredentialBindings(ctx, plugin, "")
	require.NoError(t, err)
	require.Equal(t, []CredentialBindingView{
		{Plugin: plugin, Damaged: true},
		{Plugin: plugin, Connection: "conn-1", Slot: api, Credential: id, Exists: true, Status: CredentialReady},
	}, views, "all of them, the damaged one with no connection: its record names it by a digest")

	result, err := c.svc.ClearCredentialBinding(ctx, plugin, "conn-2", api, BindingApplyModeNextStart)
	require.NoError(t, err)
	require.Equal(t, CredentialBindingResult{Result: BindingResultNextStart}, result)
	require.Equal(t, []any{CredentialBindingChangedPayload{PluginID: plugin, ConnectionID: "conn-2", Slot: api, Change: BindingChangeCleared}},
		c.told(EventCredentialBindingChanged))
	views, err = c.svc.ListCredentialBindings(ctx, plugin, "conn-2")
	require.NoError(t, err)
	require.Empty(t, views)
	require.NoError(t, c.start("conn-2"), "the connection is bound to nothing now, and starts as such")
	require.Equal(t, "ambient", c.check("conn-2"))
}

// A user is shown a damaged credential by its id and its status, is refused the start of the connections bound to it with the class of
// a damaged record while the others start, cannot bind or change it, and deletes it: the connections that were bound to it are then
// refused as any whose credential is gone is, until their slot is cleared or bound to another.
func TestAUserGetsOutOfADamagedCredentialThroughTheService(t *testing.T) {
	c := newServiceChain(t)
	ctx := t.Context()
	plugin := credentialPluginID
	good, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "good token", "secret-good"))
	require.NoError(t, err)
	bad, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "bad token", "secret-bad"))
	require.NoError(t, err)
	for connection, credential := range map[string]credentialhost.CredentialID{"conn-1": good.ID, "conn-2": bad.ID} {
		_, err = c.svc.SetCredentialBinding(ctx, plugin, connection, api, string(credential), BindingApplyModeNextStart)
		require.NoError(t, err)
	}
	damage := damagingOverChain(c.bindingChain)
	damage.mark(string(bad.ID))

	listed, err := c.svc.ListCredentials(ctx, plugin)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	require.Equal(t, CredentialInfo{ID: bad.ID, Plugin: plugin, Status: CredentialDamaged}, listed[0],
		"its id and that it is damaged: nothing else is known of it")
	require.Equal(t, good, listed[1])
	views, err := c.svc.ListCredentialBindings(ctx, plugin, "conn-2")
	require.NoError(t, err)
	require.Equal(t, []CredentialBindingView{{Plugin: plugin, Connection: "conn-2", Slot: api, Credential: bad.ID, Exists: true, Status: CredentialDamaged}},
		views, "the credential is there, and it is damaged: not a binding to one that is gone")

	var refused *apperror.AppError
	require.ErrorAs(t, c.start("conn-2"), &refused)
	require.Equal(t, "CREDENTIAL_RECORD_DAMAGED", refused.Code)
	require.NoError(t, c.start("conn-1"), "a connection bound to the other credential starts")
	require.Equal(t, "ok:1:"+digestOf("secret-good"), c.check("conn-1"))

	_, err = c.svc.ReplaceCredentialMaterial(ctx, plugin, string(bad.ID), materialOf(t, map[string]string{"token": "secret-new"}))
	require.Equal(t, "CREDENTIAL_RECORD_UNREADABLE", asAppError(t, err).Code)
	_, err = c.svc.RenameCredential(ctx, plugin, string(bad.ID), "renamed")
	require.Equal(t, "CREDENTIAL_RECORD_UNREADABLE", asAppError(t, err).Code)
	_, err = c.svc.SetCredentialBinding(ctx, plugin, "conn-3", api, string(bad.ID), BindingApplyModeNextStart)
	require.Equal(t, "CREDENTIAL_RECORD_UNREADABLE", asAppError(t, err).Code)

	require.NoError(t, c.svc.DeleteCredential(ctx, plugin, string(bad.ID)))
	told := c.told(EventCredentialChanged)
	require.Equal(t, CredentialChangedPayload{PluginID: plugin, CredentialID: bad.ID, Change: CredentialChangeDeleted}, told[len(told)-1])
	listed, err = c.svc.ListCredentials(ctx, plugin)
	require.NoError(t, err)
	require.Equal(t, []CredentialInfo{good}, listed)
	views, err = c.svc.ListCredentialBindings(ctx, plugin, "conn-2")
	require.NoError(t, err)
	require.Equal(t, []CredentialBindingView{{Plugin: plugin, Connection: "conn-2", Slot: api, Credential: bad.ID, Exists: false}}, views)
	requireCode(t, "CREDENTIAL_UNUSABLE", c.start("conn-2"))
	_, err = c.svc.ClearCredentialBinding(ctx, plugin, "conn-2", api, BindingApplyModeNextStart)
	require.NoError(t, err)
}

// A plugin's report that a target rejected a credential is told to the windows as a change of where its lease stands, and the credential is
// listed as needing attention for that plugin until its material is replaced; a report of a credential that needs attention already is told
// to nobody.
func TestAPluginsRejectionOfACredentialIsToldToTheWindowsAndListsTheCredentialAsNeedingAttention(t *testing.T) {
	c := newServiceChain(t)
	ctx := t.Context()
	plugin := credentialPluginID
	created, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "work token", "secret-1"))
	require.NoError(t, err)
	stored := c.pm.StoredCredentials()
	who := credentialhost.Requester{Plugin: plugin, Connection: "conn-1", Slot: api}
	lease, err := stored.Lease(ctx, who, created.ID)
	require.NoError(t, err)
	handle, revision := bytes.Clone(lease.Handle), lease.Revision
	stored.Release(lease)
	before := len(c.told(EventCredentialLeaseChanged))

	require.NoError(t, stored.Reject(ctx, who, created.ID, handle, revision))

	told := c.told(EventCredentialLeaseChanged)
	require.Len(t, told, before+1)
	require.Equal(t, CredentialLeaseChangedPayload{PluginID: plugin, CredentialID: created.ID}, told[before])
	listed, err := c.svc.ListCredentials(ctx, plugin)
	require.NoError(t, err)
	require.Equal(t, CredentialNeedsAttention, listed[0].Status)

	require.NoError(t, stored.Reject(ctx, who, created.ID, handle, revision), "a rejection of a credential that needs attention already is dropped")
	require.Len(t, c.told(EventCredentialLeaseChanged), before+1, "and is told to nobody")
	replaced, err := c.svc.ReplaceCredentialMaterial(ctx, plugin, string(created.ID), materialOf(t, map[string]string{"token": "secret-2"}))
	require.NoError(t, err)
	require.Equal(t, CredentialReady, replaced.Status, "a replacement of the material makes it ready again")
}

// A connection that stopped between the change that asked for a restart and the restart is told as one that stopped meanwhile, and one
// that was not running when the change was asked is not.
func TestTheServiceSaysThatAConnectionStoppedMeanwhileWhenAStopCameBetweenTheChangeAndItsRestart(t *testing.T) {
	c := newServiceChain(t)
	ctx := t.Context()
	plugin := credentialPluginID
	one, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "one", "secret-1"))
	require.NoError(t, err)
	two, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "two", "secret-2"))
	require.NoError(t, err)
	_, err = c.svc.SetCredentialBinding(ctx, plugin, "conn-1", api, string(one.ID), BindingApplyModeNextStart)
	require.NoError(t, err)
	require.NoError(t, c.start("conn-1"))
	c.pm.credentialBinds.changes = &stoppingAfterTheChange{
		connectionCredentialChanges: c.pm.credentialBinds.changes,
		after:                       func() { require.NoError(t, c.stop("conn-1")) },
	}

	result, err := c.svc.SetCredentialBinding(ctx, plugin, "conn-1", api, string(two.ID), BindingApplyModeNow)
	require.NoError(t, err)
	require.Equal(t, CredentialBindingResult{Result: BindingResultNextStart, StoppedMeanwhile: true}, result)

	result, err = c.svc.SetCredentialBinding(ctx, plugin, "conn-2", api, string(two.ID), BindingApplyModeNow)
	require.NoError(t, err)
	require.Equal(t, CredentialBindingResult{Result: BindingResultNextStart}, result, "a connection that was not running was not stopped meanwhile")
}
