package resource

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// BenchmarkLinkedResources times the read a destructive question makes of one target that has 100 declared neighbours and 8 links by keys: 100 things run on a machine, which refers to 8
// networks that 8 claims of another connection hold. The history is the in-memory reference, so what it times is the hub and the host above a provider, not a provider.
func BenchmarkLinkedResources(b *testing.B) {
	const neighbours, linked = 100, 8
	index := links.New(links.DefaultLimits())
	b.Cleanup(index.Close)
	host := newHostWindowRealm()
	rig := newGraphArmRigSetup(b, &host, func(ingest *GraphIngest) {
		ingest.SetLinks(index)
		provider, ok := ingest.ctrl.plugins["p1"].provider.(*ingestProvider)
		require.True(b, ok)
		declared := provider.currentCatalog()
		provider.mu.Lock()
		runsOn := provider.declarations["pods"]
		onMachine := []resourcev2.RelationshipDescriptor{ingestDeclared(resourcev2.RelRunsOn, "machines", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))}
		provider.declarations["things"], provider.declarations["claims"] = onMachine, runsOn
		provider.mu.Unlock()
		keys := map[string][]link.KeyField{
			"machines": {{Kind: link.KindAWSVPCID, Path: "spec.uses", Split: ",", Relationship: "uses"}},
			"claims":   {{Kind: link.KindAWSVPCID, Path: "spec.vpc"}},
		}
		provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := declared(ctx, request)
			for _, typ := range []string{"machines", "things", "claims"} {
				added := catalog.Types[0]
				added.Type, added.DisplayName, added.Keys = typ, typ, keys[typ]
				catalog.Types = append(catalog.Types, added)
			}
			return catalog, err
		})
	})

	list := func(connection, typ string, count int, observe func(open scriptedSourceOpen, i int) resourcev2.SourceObservation) {
		open := rig.session(b, connection, typ)
		observations := make([]resourcev2.SourceObservation, count)
		for i := range observations {
			observations[i] = observe(open, i)
		}
		ingestSnapshot(open, resourcev2.EnumerationExhausted, observations...)
	}
	vpcs := make([]string, linked)
	for i := range vpcs {
		vpcs[i] = fmt.Sprintf("vpc-%08d", i)
	}
	list("busy", "machines", 1, func(open scriptedSourceOpen, _ int) resourcev2.SourceObservation {
		return ingestObservation(open, "machine", "uid-machine", keyedBody(map[string]string{"uses": strings.Join(vpcs, ",")}), nil)
	})
	list("busy", "things", neighbours, func(open scriptedSourceOpen, i int) resourcev2.SourceObservation {
		return ingestObservation(open, fmt.Sprintf("thing-%d", i), fmt.Sprintf("uid-thing-%d", i), ingestNodeName("machine"), nil)
	})
	list("busy", "claims", 0, nil)
	list("quiet", "machines", 0, nil)
	list("quiet", "things", 0, nil)
	list("quiet", "claims", linked, func(open scriptedSourceOpen, i int) resourcev2.SourceObservation {
		return ingestObservation(open, fmt.Sprintf("claim-%d", i), fmt.Sprintf("uid-claim-%d", i), keyedBody(map[string]string{"vpc": vpcs[i]}), nil)
	})

	reader := rig.hostReader(host)
	asked := linkReader(rig, &host)
	reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "p1", Authority: "a", Type: "machines", Scope: []resourcev2.ScopeEntry{}, ID: "machine"}}
	route := resourcev2.AccessRoute{Connection: "busy"}
	require.Eventually(b, func() bool {
		evidence, _ := asked.LinkedResources(reader.ctx, "p1", route, reference)
		return len(evidence.Items) == linked && !evidence.Partial
	}, 10*time.Second, time.Millisecond, "the history takes the listings")

	b.ReportAllocs()
	for b.Loop() {
		if evidence, _ := asked.LinkedResources(reader.ctx, "p1", route, reference); len(evidence.Items) != linked {
			b.Fatalf("read %d links", len(evidence.Items))
		}
	}
}
