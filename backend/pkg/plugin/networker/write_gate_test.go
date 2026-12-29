package networker

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/backend/pkg/writegate/writegatetest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/networker"
)

// The gate asks for the connection, so a forward that names its resource by no reference is held to it as any other.
func TestAProtectedConnectionStartsNoForward(t *testing.T) {
	reference := &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "p", Authority: "a", Type: "pod", ID: "pod", Scope: []resourcev2.ScopeEntry{}}}
	for caller, scope := range map[string]*invocation.Scope{
		"a window": invocation.NewScope(invocation.KindWindow), "an agent": invocation.ForAgent("session"),
		"an automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "p", "c")), "a plugin": invocation.NewScope(invocation.KindPlugin),
	} {
		for name, target := range map[string]networker.PortForwardSessionOptions{
			"of a resource": {
				ConnectionType: networker.PortForwardConnectionTypeResource,
				Connection:     networker.PortForwardResourceConnection{Reference: reference, Route: &resourcev2.AccessRoute{Connection: "c"}},
			},
			"without a reference": {
				ConnectionType: networker.PortForwardConnectionTypeResource,
				Connection:     networker.PortForwardResourceConnection{ResourceID: "pod"},
			},
			"to an address": {ConnectionType: networker.PortForwardConnectionTypeStatic, Connection: networker.PortForwardStaticConnection{Address: "db:5432"}},
		} {
			t.Run(caller+", "+name, func(t *testing.T) {
				c, provider, _ := watched(t)
				c.SetReferenceAdmitter(func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
					return ctx, nil
				}, func(context.Context) error { return nil })
				port := &writegatetest.Port{Owner: "p", Connection: "c"}
				c.gate.Use(port)
				_, err := c.StartResourcePortForwardingSession(scope.Context(t.Context()), "p", "c", target)
				writegatetest.RequireTold(t, err)
				require.Empty(t, provider.started)
				require.Equal(t, []writegate.Ask{{Owner: "p", Connection: "c", Effect: writegate.Session}}, port.Asked())
			})
		}
	}
}

// A forward that ended stays listed where its connection became protected meanwhile, and is not started again.
func TestAForwardIsNotStartedAgainOnAProtectedConnection(t *testing.T) {
	c, provider, _ := watched(t)
	c.gate.Use(&writegatetest.Port{Owner: "p", Connection: "c", After: 1})
	id := start(t, c)
	provider.set(func() { provider.states[id] = networker.SessionStateFailed })
	_, err := c.RestartPortForwardSession(t.Context(), id, 0)
	writegatetest.RequireTold(t, err)
	require.Len(t, provider.started, 1)
	require.True(t, c.holds(id))
}

// Older plugins name the resource of a forward by no reference. The forward starts as before, and is counted.
func TestAForwardWithoutAReferenceIsCountedAndStarts(t *testing.T) {
	counted := writegatetest.Unreferenced(t)
	c, provider, _ := watched(t)
	_, err := c.StartResourcePortForwardingSession(t.Context(), "p", "c", networker.PortForwardSessionOptions{
		ConnectionType: networker.PortForwardConnectionTypeResource, Connection: networker.PortForwardResourceConnection{ResourceID: "pod"},
	})
	require.NoError(t, err)
	require.Len(t, provider.started, 1)
	require.EqualValues(t, 1, counted())
}

// A forward to an address can have no reference, so it says nothing of the plugins that still send none.
func TestAForwardToAnAddressIsNotCounted(t *testing.T) {
	counted := writegatetest.Unreferenced(t)
	c, provider, _ := watched(t)
	_, err := c.StartResourcePortForwardingSession(t.Context(), "p", "c", networker.PortForwardSessionOptions{
		ConnectionType: networker.PortForwardConnectionTypeStatic, Connection: networker.PortForwardStaticConnection{Address: "db:5432"},
	})
	require.NoError(t, err)
	require.Len(t, provider.started, 1)
	require.Zero(t, counted())
}

func TestAForwardGivenUpWhileTheGateIsAskedIsNotStarted(t *testing.T) {
	c, provider, _ := watched(t)
	ctx, cancel := context.WithCancel(t.Context())
	c.gate.Use(&writegatetest.Port{During: cancel})
	_, err := c.StartResourcePortForwardingSession(ctx, "p", "c", networker.PortForwardSessionOptions{})
	require.Error(t, err)
	require.Empty(t, provider.started)
}

// The connection goes elsewhere while the gate is asked, which can take as long as a person takes: nothing is started on what is there now.
func TestAForwardWhoseConnectionMovedWhileTheGateWasAskedIsNotStarted(t *testing.T) {
	c, provider, _ := watched(t)
	reference := &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "p", Type: "pod", ID: "a"}}
	isCurrent := true
	c.SetReferenceAdmitter(func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, admitted resourcev2.ResourceReference) (context.Context, error) {
		return resource.WithAdmittedReference(ctx, resource.AdmittedReference{Reference: admitted}), nil
	}, func(context.Context) error {
		if isCurrent {
			return nil
		}
		return resourcev2.NewError("RESET_REQUIRED", "moved")
	})
	c.gate.Use(&writegatetest.Port{During: func() { isCurrent = false }})
	_, err := c.StartResourcePortForwardingSession(t.Context(), "p", "c", networker.PortForwardSessionOptions{
		ConnectionType: networker.PortForwardConnectionTypeResource,
		Connection:     networker.PortForwardResourceConnection{Reference: reference, Route: &resourcev2.AccessRoute{Connection: "c"}},
	})
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	require.Empty(t, provider.started)
}

// Neither is one that names its resource by no reference, for which nothing else says that the connection moved.
func TestAForwardWithoutAReferenceIsNotStartedOnAConnectionThatMovedWhileTheGateWasAsked(t *testing.T) {
	c, provider, _ := watched(t)
	c.gate.Use(&writegatetest.Port{During: func() { require.NoError(t, c.CloseSessionsOf("p", "c")) }})
	_, err := c.StartResourcePortForwardingSession(t.Context(), "p", "c", networker.PortForwardSessionOptions{
		ConnectionType: networker.PortForwardConnectionTypeResource, Connection: networker.PortForwardResourceConnection{ResourceID: "pod"},
	})
	require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
	require.Empty(t, provider.started)
}

// The host notes a move first, and closes the sessions of the connection afterwards.
func TestAForwardWithoutAReferenceIsNotStartedOnAConnectionKnownToHaveMovedBeforeItsForwardsAreClosed(t *testing.T) {
	c, provider, _ := watched(t)
	moved := ""
	c.gate.Follow(func(string, string) (any, string) { return nil, moved })
	c.gate.Use(&writegatetest.Port{During: func() { moved = "North now points at another cluster." }})
	_, err := c.StartResourcePortForwardingSession(t.Context(), "p", "c", networker.PortForwardSessionOptions{
		ConnectionType: networker.PortForwardConnectionTypeResource, Connection: networker.PortForwardResourceConnection{ResourceID: "pod"},
	})
	require.ErrorContains(t, err, "North now points at another cluster.")
	require.Empty(t, provider.started)
}
