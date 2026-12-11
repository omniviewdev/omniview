package resource

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestEvidenceOwnerNeedsThisWindowsCurrentObservation(t *testing.T) {
	var catalogBlocked atomic.Bool
	ctrl, events, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
		catalog := p.CatalogFunc
		p.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if catalogBlocked.Load() {
				return resourcev2.Catalog{}, resourcev2.NewError("UNAVAILABLE", "catalog deliberately unavailable")
			}
			return catalog(ctx, req)
		}
	})
	ctx := invocation.NewScope(invocation.TrustedUI).Context(context.Background())
	proof, view, stream := openRootFixture(ctx, t, ctrl, events, provider, target, "ifSupported", "uid")
	address := proof.Reference.Address
	ref := &audit.ResourceRef{Provider: address.Provider, Authority: address.Authority, Type: address.Type, Id: address.ID, Incarnation: *proof.Reference.Incarnation}
	if len(address.Scope) == 1 {
		ref.Scope = address.Scope[0].Value
	}
	route := evidence.Route{PluginID: "p1", ConnectionID: target.Target.Route.Connection}
	admit := func(ctx context.Context) context.Context {
		a, err := ctrl.boundary.Admit(ctx, evidence.ReadOperation, invocation.Target{Provider: route.PluginID, Connection: route.ConnectionID})
		require.NoError(t, err)
		return a
	}
	caller := admit(ctx)
	lease, err := ctrl.ResolveEvidenceOwner(caller, route)
	require.NoError(t, err)
	require.False(t, lease.ObservationCurrent(), "route admission alone is not observation admission")
	require.True(t, lease.AdmitTarget(caller, ref))
	catalogBlocked.Store(true)
	require.True(t, lease.ObservationCurrent(), "the final settings fence must not call the provider")
	catalogBlocked.Store(false)
	other := admit(invocation.NewScope(invocation.TrustedUI).Context(context.Background()))
	require.False(t, lease.AdmitTarget(other, ref))
	otherLease, err := ctrl.ResolveEvidenceOwner(other, route)
	require.NoError(t, err)
	require.False(t, otherLease.AdmitTarget(other, ref), "catalog visibility alone cannot disclose evidence")
	_, err = ctrl.ResolveEvidenceOwner(admit(invocation.HostContext(context.Background())), route)
	require.Error(t, err)
	sourceSend(stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "lost source"}})
	waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool {
		return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.State == "failed"
	})
	require.False(t, lease.ObservationCurrent(), "the original observation's source retired")
	require.False(t, lease.AdmitTarget(caller, ref), "never release a result after observation retirement")
}

func TestEvidenceOwnerRejectsReinsertedIdenticalMember(t *testing.T) {
	for _, order := range []string{"same frame", "separate frames"} {
		t.Run(order, func(t *testing.T) {
			ctrl, events, provider, target := sourceTestFixture(t)
			ctx := invocation.NewScope(invocation.TrustedUI).Context(context.Background())
			proof, view, stream := openRootFixture(ctx, t, ctrl, events, provider, target, "ifSupported", "uid")
			address := proof.Reference.Address
			ref := &audit.ResourceRef{Provider: address.Provider, Authority: address.Authority, Type: address.Type, Id: address.ID, Incarnation: *proof.Reference.Incarnation}
			if len(address.Scope) == 1 {
				ref.Scope = address.Scope[0].Value
			}
			route := evidence.Route{PluginID: "p1", ConnectionID: target.Target.Route.Connection}
			caller, err := ctrl.boundary.Admit(ctx, evidence.ReadOperation, invocation.Target{Provider: route.PluginID, Connection: route.ConnectionID})
			require.NoError(t, err)
			lease, err := ctrl.ResolveEvidenceOwner(caller, route)
			require.NoError(t, err)
			require.True(t, lease.AdmitTarget(caller, ref))
			remove := resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &proof.Reference}
			record := sourceTestRecord(target.Target, address.ID, ref.GetIncarnation())
			add := resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}}
			send := func(changes ...resourcev2.SourceChange) {
				sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: changes}})
			}
			if order == "same frame" {
				send(remove, add)
			} else {
				send(remove)
				waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool { return len(e.Removes) != 0 })
				send(add)
			}
			waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool {
				return len(e.Upserts) != 0 || (e.Status != nil && (e.Status.State == "failed" || e.Status.State == "resetRequired"))
			})
			require.False(t, lease.ObservationCurrent(), "a new row cannot satisfy the original receipt")
			require.False(t, lease.AdmitTarget(caller, ref), "same name, uid and source generation cannot revive native consent")
		})
	}
}
