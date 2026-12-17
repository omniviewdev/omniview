package resource

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Either end of a relationship can finish listing first. A change while its sibling is
// still opening belongs to the first projection, not to a retired traversal frontier.
func TestGraphLiveProjectsCurrentListingsAfterColdStart(t *testing.T) {
	for _, first := range []string{"native::Pod", "native::Peer"} {
		t.Run(first, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				provider := demandOwnershipTestProvider()
				provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
					declarations, err := demandFieldRelationships(ctx, route, "native::Pod")
					if typ == "native::Peer" {
						declarations[0].TargetType = "native::Pod"
					}
					return declarations, err
				}
				registerMockPlugin(ctrl, "p1", provider)
				target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod").Target
				root := demandRecord(t, target, "pod", "peer")
				request := graphquery.LiveRequest{
					Operation: graphquery.OperationNeighbourhood, Up: 1, Down: 1, MaxNodes: graphquery.MaxNeighbourhoodNodes,
					Target: graphquery.Target{PluginID: "p1", Route: target.Route, Reference: &root.Reference},
				}
				var answer graphquery.LiveNeighbourhood
				var err error
				go func() { answer, err = NewGraphLive(ctrl, nil).Neighbourhood(testInvocationContext(), request) }()
				a := sourceNextOpen(t, provider.scriptedSourceProvider)
				b := sourceNextOpen(t, provider.scriptedSourceProvider)
				if a.request.Target.Type != first {
					a, b = b, a
				}
				from, to := "pod", "peer"
				if first == "native::Peer" {
					from, to = to, from
				}
				demandSnapshot(a, demandRecord(t, a.request.Target, from, "obsolete"))
				synctest.Wait()
				update := resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(demandRecord(t, a.request.Target, from, to))}
				sourceSend(a.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &update}}}})
				synctest.Wait()
				demandSnapshot(b, demandRecord(t, b.request.Target, to, from))
				synctest.Wait()
				require.NoError(t, err)
				require.Len(t, answer.Nodes, 2)
				require.Equal(t, "peer", answer.Nodes[1].Resource.Reference.Address.ID)
				require.Len(t, answer.Edges, 2)
			})
		})
	}
}
