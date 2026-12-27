package plugin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/connshare"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	hostresource "github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	v2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type lendingController struct{ sharingBrokerController }

func (lendingController) BorrowableConnections(string) []hostresource.BorrowableConnection {
	return []hostresource.BorrowableConnection{{ID: "cluster", Name: "Cluster", Started: true}, {ID: "idle", Name: "Idle"}}
}

// A window's loan is of a plugin that asked for the owner's connections, of a grant that covers a write when the action writes,
// and of a started connection of that owner.
func TestAWindowBorrowsOnlyWhatTheGrantAllowsOfAStartedConnection(t *testing.T) {
	pm := newTestManager(t)
	pm.sharing = &sharingState{resources: lendingController{}, processes: map[string]*sharingProcess{
		"guest": {service: connshare.New("guest", lendingController{}, nil), stop: func() {}},
	}}
	running := func(meta config.PluginMeta) {
		record := newLoadRecord(meta.ID, meta, nil)
		record.Phase, record.StateMachine = lifecycle.PhaseRunning, nil
		pm.records[meta.ID] = record
	}
	export := &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog", "get", "update"}, ResourceTypes: []string{"widgets"}}}
	running(config.PluginMeta{ID: "owner", Name: "Widgets", Exports: export})
	running(config.PluginMeta{ID: "stranger", Exports: export})
	guest := config.PluginMeta{ID: "guest", Name: "Acme", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{
		{Plugin: "owner", Operations: []string{"catalog", "get"}, ResourceTypes: []string{"widgets"}},
	}}}
	running(guest)
	reads := sdkaction.Descriptor{ID: "peek", Effect: sdkaction.EffectRead, ConnectionOwner: "owner"}
	writes := sdkaction.Descriptor{ID: "mark", Effect: sdkaction.EffectWrite, ConnectionOwner: "owner"}

	loan, err := pm.Borrow(t.Context(), "guest", reads, "cluster", nil)
	require.NoError(t, err)
	require.Equal(t, "Acme", loan.PluginName)
	require.Equal(t, "Widgets", loan.OwnerName)
	require.NoError(t, loan.Check())
	_, pinned := connshare.OwnerPin(loan.Context)
	require.True(t, pinned, "the grant is made on the connection the person is asked about")

	refused := func(code string, consumer string, descriptor sdkaction.Descriptor, connection string) {
		t.Helper()
		_, refusal := pm.Borrow(t.Context(), consumer, descriptor, connection, nil)
		require.Equal(t, code, v2.ErrorCode(refusal))
	}
	refused("GRANT_DENIED", "guest", writes, "cluster")
	refused("GRANT_DENIED", "guest", sdkaction.Descriptor{ID: "peek", Effect: sdkaction.EffectRead, ConnectionOwner: "stranger"}, "cluster")
	refused("CONNECTION_NOT_STARTED", "guest", reads, "idle")
	refused("CONNECTION_NOT_STARTED", "guest", reads, "another")
	refused("OWNER_UNAVAILABLE", "guest", sdkaction.Descriptor{ID: "peek", ConnectionOwner: "absent"}, "cluster")

	// A type that the owner does not export refuses the whole requirement, and with it every run that borrows.
	guest.Requires.Connections[0].ResourceTypes = []string{"cogs"}
	running(guest)
	refused("GRANT_DENIED", "guest", reads, "cluster")
	guest.Requires.Connections[0].ResourceTypes = []string{"widgets"}
	running(guest)

	// The connection is restarted: the loan ends, and with it the question.
	pm.retireConnectionRoute("owner", "cluster")
	require.ErrorIs(t, loan.Context.Err(), context.Canceled)

	guest.Requires.Connections[0].Operations = []string{"catalog", "update"}
	running(guest)
	loan, err = pm.Borrow(t.Context(), "guest", writes, "cluster", nil)
	require.NoError(t, err)

	// The grant ends: the owner no longer exports the type. The loan says so as the call's grant would be made.
	running(config.PluginMeta{ID: "owner", Name: "Widgets"})
	require.Equal(t, "GRANT_DENIED", v2.ErrorCode(loan.Check()))
	refused("GRANT_DENIED", "guest", reads, "cluster")
}
