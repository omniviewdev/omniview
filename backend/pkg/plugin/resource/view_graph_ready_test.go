package resource

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// declaresKeyedPods makes the catalog of a connection declare that its pods hold the key of a VPC, so that the ingest follows them for it.
func declaresKeyedPods(rig *graphArmRig, connection string) {
	provider := rig.provider.mockProvider
	read := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := read(ctx, request)
		if err == nil && request.Route.Connection == connection {
			catalog.Types = slices.Clone(catalog.Types)
			for i := range catalog.Types {
				if catalog.Types[i].Type == "pods" {
					catalog.Types[i].Keys = []link.KeyField{{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: ""}}
				}
			}
		}
		return catalog, err
	})
}

// vpc is an identifier that the form of the kind admits, so that the ingest reads it as a key.
const vpc = "vpc-0123456789abcdef0"

// busyUses makes the pod of the connection busy use a VPC.
func busyUses(rig *graphArmRig, value string) {
	rig.t.Helper()
	key := graphhistory.Key{Kind: link.KindAWSVPCID, Value: value, Relationship: "uses"}
	var pod graphhistory.Upsert
	pod.Name, pod.Incarnation, pod.Keys = "pod-busy", "uid-busy", []graphhistory.Key{key}
	rig.history.Advance(time.Minute)
	require.NoError(rig.t, rig.history.Update(graphhistory.Population{Environment: rig.sink.named("busy"), Type: "pods", Scope: ""}, []graphhistory.Upsert{pod}, nil))
	require.True(rig.t, rig.history.Drain(time.Minute))
	indexMember(rig, "busy", "pod-busy", "uid-busy", key)
}

// A connection that becomes ready, the first time or again, may hold what a view that is open is linked to: the view reads once more, though nothing it follows yet names the connection, and again when the connection's
// first listing has ended. The ingest lists the connection itself here.

func TestAConnectionThatBecomesReadyWakesTheViewsThatFollowLinks(t *testing.T) {
	for name, binding := range map[string]func(rig *graphArmRig) string{
		"what the rows of a list are linked to": func(rig *graphArmRig) string { return rig.linkedBinding() },
		"the neighbourhood of a resource":       func(rig *graphArmRig) string { return rig.podNeighbourhood("busy", "", "") },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				host := newHostWindowRealm()
				rig := newGraphArmRigOver(t, &host)
				rig.certifies = true
				rig.linkPods()
				busyUses(rig, vpc)
				declaresKeyedPods(rig, "waiting")
				reader := rig.hostReader(host)
				opened := rig.open(reader, binding(rig))
				rig.settle()

				rig.ingest.connectionReady("p1", "waiting")
				rig.settle()
				require.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-waiting", "nothing of it is listed yet")

				pods, nodes := rig.session(t, "waiting", "pods"), rig.session(t, "waiting", "nodes")
				ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
				ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-waiting", "uid-waiting", keyedBody(map[string]string{"groups": vpc}), nil))
				rig.settle()
				rig.settle()

				require.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-waiting")
			})
		})
	}
}

// However many connections become ready while a view is being read, it is read once more.
func TestAStormOfReadyConnectionsReadsAViewOnceAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.certifies = true
		rig.linkPods()
		reader := rig.hostReader(host)
		rig.open(reader, rig.linkedBinding())
		rig.settle()
		// What one read asks the host to admit.
		at := rig.reads(graphquery.OperationLinked)
		rig.arm.connectionReady()
		rig.settle()
		one := rig.reads(graphquery.OperationLinked) - at
		require.Positive(t, one)
		at += one

		release := rig.hold(graphquery.OperationLinked)
		for range 5 {
			rig.arm.connectionReady()
			synctest.Wait()
		}
		release()
		rig.settle()

		require.Equal(t, 2*one, rig.reads(graphquery.OperationLinked)-at, "the one in flight and the one owed")
	})
}

// A connection whose catalog is another may link what it did not: it is planned again, and the views read once more, though no type of it that makes keys is listed again.
func TestAConnectionWhoseCatalogChangedWakesTheViewsThatFollowLinks(t *testing.T) {
	// The catalog is read by a source session, or by any other read that the host keeps: both make the ingest plan again.
	for name, heard := range map[string]func(ingest *GraphIngest){
		"a source session read it": func(ingest *GraphIngest) {
			ingest.catalogObserved("p1", resourcev2.AccessRoute{Connection: "quiet"}, "r2")
		},
		"the host kept it": func(ingest *GraphIngest) { ingest.catalogKept("p1", "quiet") },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGraphArmRig(t)
				reader := rig.reader(11)
				rig.open(reader, rig.podNeighbourhood("busy", "", ""))
				rig.settle()
				reads := rig.reads(graphquery.OperationNeighbourhood)

				provider := rig.provider.mockProvider
				read := provider.currentCatalog()
				provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					catalog, err := read(ctx, request)
					if request.Route.Connection == "quiet" {
						catalog.Revision = "r2"
					}
					return catalog, err
				})
				heard(rig.ingest)
				rig.settle()

				require.Greater(t, rig.reads(graphquery.OperationNeighbourhood), reads)
			})
		})
	}
}

// A view whose answer no connection can change is not read again for one that becomes ready: the answer of an instant that has passed, and a read that follows no link.
func TestAViewThatNoNewConnectionCanChangeIsNotReadAgain(t *testing.T) {
	for name, c := range map[string]struct {
		operation string
		binding   func(rig *graphArmRig) string
	}{
		"a neighbourhood at an instant": {graphquery.OperationNeighbourhood, func(rig *graphArmRig) string {
			return rig.podNeighbourhood("busy", "", string(rig.history.Clock()))
		}},
		"a neighbourhood with links off": {graphquery.OperationNeighbourhood, func(rig *graphArmRig) string {
			return graphBindingText("neighbourhood", map[string]any{"target": rig.podTarget("busy"), "up": 1, "down": 1, "links": "off"})
		}},
		"what rows are linked to, with links off": {graphquery.OperationLinked, func(rig *graphArmRig) string {
			target := rig.podTarget("busy")
			root := *target.Reference
			root.Incarnation, target.Reference = nil, nil
			return graphBindingText("linked", map[string]any{"target": target, "roots": []any{root}, "types": []string{"pods"}, "links": "off"})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				host := newHostWindowRealm()
				rig := newGraphArmRigOver(t, &host)
				rig.certifies = true
				rig.linkPods()
				reader := rig.hostReader(host)
				opened := rig.open(reader, c.binding(rig))
				rig.settle()
				require.Equal(t, viewdata.KindAnswer, lastTold(reader, opened).Kind)
				reads := rig.reads(c.operation)

				rig.arm.connectionReady()
				rig.settle()

				require.Equal(t, reads, rig.reads(c.operation))
			})
		})
	}
}
