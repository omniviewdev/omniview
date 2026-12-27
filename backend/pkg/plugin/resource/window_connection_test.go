package resource

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A profile that the host keeps over a connection is listed as the connection is now, without what it was called before.
func TestAListedProfileOfAHostOverrideSaysNoFormerID(t *testing.T) {
	signed := profileTestConnection("route", "A")
	signed.FormerIDs = types.FormerIDs{"canary-former"}
	state := emptyDesiredConnections()
	state.Profiles = []desiredConnectionProfile{{Source: "override", Configuration: profileConfig(signed)}}
	for _, listed := range [][]ConnectionProfile{
		listConnectionProfiles(claimsOfFormerIDs([]types.Connection{signed}, true), state, []types.Connection{signed}, nil),
		listConnectionProfiles(claimsOfFormerIDs([]types.Connection{signed}, true), emptyDesiredConnections(), []types.Connection{signed}, nil),
	} {
		encoded, err := json.Marshal(listed)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		require.NotContains(t, string(encoded), "canary")
	}
}

// A profile's name, a role's ARN and the keys of what a connection reaches are not a page's to read: no answer to a
// window says how a connection signs in, what its keys are, nor what it was called before. The plugin's own contexts,
// which the host builds from GetConnection, keep all of them.
func TestNoAnswerToAWindowSaysHowAConnectionSignsIn(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	signed := profileTestConnection("route", "A")
	signed.SignIn = link.SignIns{{Kind: link.KindAWSProfile, Value: "canary@0011223344556677"}}
	signed.FormerIDs = types.FormerIDs{"canary-former"}
	signed.Keys = []link.ConnectionKey{{Kind: link.KindAWSProfile, Value: "canary-key@0011223344556677"}}
	provider := connectionOverlayTestProvider(signed)
	answered := func(context.Context, string) (types.ConnectionStatus, error) {
		connection := signed
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &connection}, nil
	}
	provider.StartConnectionFunc, provider.CheckConnectionFunc = answered, answered
	provider.GetConnectionFunc = func(context.Context, string) (types.Connection, error) { return signed, nil }
	provider.StopConnectionFunc = provider.GetConnectionFunc
	registerMockPlugin(ctrl, "plugin", provider)
	ctx := testInvocationContext()
	wrapper := &ServiceWrapper{Ctrl: ctrl}

	_, err := ctrl.replayConnectionProfiles(ctx, "plugin", []types.Connection{signed})
	require.NoError(t, err)

	answers := map[string]any{}
	answer := func(name string, value any, err error) {
		require.NoError(t, err, name)
		answers[name] = value
	}
	loaded, err := wrapper.LoadConnections(ctx, "plugin")
	answer("load", loaded, err)
	require.Len(t, loaded, 1)
	require.NoError(t, wrapper.RenameConnection(ctx, "plugin", "route", "Named"))
	listed, err := wrapper.ListConnections(ctx, "plugin")
	answer("list", listed, err)
	require.Len(t, listed, 1)
	all, err := wrapper.ListAllConnections(ctx)
	answer("list all", all, err)
	got, err := wrapper.GetConnection(ctx, "plugin", "route")
	answer("get", got, err)
	started, err := wrapper.StartConnection(ctx, "plugin", "route")
	answer("start", started, err)
	require.NotNil(t, started.Connection)
	checked, err := wrapper.CheckConnection(ctx, "plugin", "route")
	answer("check", checked, err)
	states, err := wrapper.GetAllConnectionStates(ctx)
	answer("states", states, err)
	profiles, err := wrapper.ListConnectionProfiles(ctx, "plugin")
	answer("profiles", profiles, err)
	require.NotEmpty(t, profiles)
	stopped, err := wrapper.StopConnection(ctx, "plugin", "route")
	answer("stop", stopped, err)
	synced := emitter.EventsWithKey("plugin/connection/sync")
	require.NotEmpty(t, synced)
	answers["sync events"] = synced

	for name, value := range answers {
		encoded, marshalErr := json.Marshal(value)
		require.NoError(t, marshalErr, name)
		assert.NotContains(t, string(encoded), "canary", name)
	}
	kept, err := ctrl.GetConnection(ctx, "plugin", "route")
	require.NoError(t, err)
	require.Equal(t, signed.SignIn, kept.SignIn)
	require.Equal(t, signed.FormerIDs, kept.FormerIDs)
	require.Equal(t, signed.Keys, kept.Keys)
}
