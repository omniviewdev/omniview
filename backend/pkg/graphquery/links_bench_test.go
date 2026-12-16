package graphquery

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// BenchmarkNeighbourhoodLinks reads the neighbourhood of one deployment of 150 pods, each of which refers to one of 64 serials that the 64 widgets of another plugin hold, and which are live
// only: the hub joins every pod's key against the live index, filters the 64 widgets by the reach of the call, and makes a link for each pod and a node for each widget. The 250 nodes of the
// answer are the most a neighbourhood holds. "without" is the same read with links off; "with" is the read the hub makes by default once a plugin declares a key.
func BenchmarkNeighbourhoodLinks(b *testing.B) {
	const pods, widgets = 150, 64
	resources := []linktest.Resource{{ID: "d0", Plugin: "acme", Environment: acmeEnv, Type: "deployments", Name: "d0"}}
	for i := range pods {
		name := fmt.Sprintf("p%03d", i)
		resources = append(resources, linktest.Resource{
			ID: name, Plugin: "acme", Environment: acmeEnv, Type: "pods", Name: name, Keys: []linktest.Key{keyOf(serialKind, fmt.Sprintf("sn-%02d", i%widgets), "uses")},
		})
	}
	for i := range widgets {
		name := fmt.Sprintf("w%02d", i)
		resources = append(resources, linktest.Resource{
			ID: name, Plugin: "globex", Environment: globexEnv, Type: "widgets", Name: name, Keys: []linktest.Key{keyOf(serialKind, fmt.Sprintf("sn-%02d", i), "")}, Live: true,
		})
	}
	w := newHubWorld(b, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
	deployment := graphhistory.Ref{Environment: w.envs[acmeEnv], Type: "deployments", Scope: "", Name: "d0"}
	upserts := make([]graphhistory.Upsert, 0, pods)
	for i := range pods {
		r := w.byID(fmt.Sprintf("p%03d", i))
		upserts = append(upserts, graphhistory.Upsert{
			Name: r.Name, Keys: w.keysOf(r), EdgeOrigins: []string{"bench"},
			Edges: []graphhistory.Edge{{Relationship: "owns", Sense: graphhistory.SenseInverse, Label: "", Target: deployment, Origin: "bench"}},
		})
	}
	require.NoError(b, w.ref.Update(graphhistory.Population{Environment: w.envs[acmeEnv], Type: "pods", Scope: ""}, upserts, nil))
	root := w.byID("d0")
	principal, ctx := w.caller(invocation.NewScope(invocation.KindWindow), root)
	for _, mode := range []LinkMode{LinksOff, LinksStrong} {
		name := "with"
		if mode == LinksOff {
			name = "without"
		}
		b.Run(name, func(b *testing.B) {
			request := NeighbourhoodRequest{Target: w.target(root), Up: 1, Down: 1, Links: mode}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				hood, err := w.hub.Neighbourhood(ctx, principal, request)
				if err != nil {
					b.Fatal(err)
				}
				if len(hood.Nodes) < 150 {
					b.Fatalf("the neighbourhood holds %d nodes", len(hood.Nodes))
				}
			}
		})
	}
}
