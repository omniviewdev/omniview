package graphquery

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// The benchmarks of the reads that follow links, over one world: the deployment of 150 pods, each of which refers to one of 64 serials that the 64 widgets of another plugin hold. Run them with
//
//	go test -run '^$' -bench 'BenchmarkNeighbourhoodLinks|BenchmarkChangesLinks' -benchmem ./backend/pkg/graphquery/
const (
	linksBenchPods    = 150
	linksBenchWidgets = 64
)

// newLinksBench lays out the world of the benchmarks of links: the deployment d0, its 150 pods p000 to p149 of one plugin, and 64 widgets w00 to w63 of another that hold the serials the pods refer to. The pods are
// recorded, and each of them is recorded again with the relationship that d0 owns it. The widgets are live only, so that the hub joins every pod's key against the live index, unless recorded is set, in which case the
// history records them and joins the keys itself.
func newLinksBench(b *testing.B, recorded bool) (*hubWorld, *linktest.Resource) {
	b.Helper()
	resources := []linktest.Resource{{ID: "d0", Plugin: "acme", Environment: acmeEnv, Type: "deployments", Name: "d0"}}
	for i := range linksBenchPods {
		name := fmt.Sprintf("p%03d", i)
		resources = append(resources, linktest.Resource{
			ID: name, Plugin: "acme", Environment: acmeEnv, Type: "pods", Name: name, Keys: []linktest.Key{keyOf(serialKind, fmt.Sprintf("sn-%02d", i%linksBenchWidgets), "uses")},
		})
	}
	for i := range linksBenchWidgets {
		name := fmt.Sprintf("w%02d", i)
		resources = append(resources, linktest.Resource{
			ID: name, Plugin: "globex", Environment: globexEnv, Type: "widgets", Name: name, Keys: []linktest.Key{keyOf(serialKind, fmt.Sprintf("sn-%02d", i), "")}, Live: !recorded,
		})
	}
	w := newHubWorld(b, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
	deployment := graphhistory.Ref{Environment: w.envs[acmeEnv], Type: "deployments", Scope: "", Name: "d0"}
	upserts := make([]graphhistory.Upsert, 0, linksBenchPods)
	for i := range linksBenchPods {
		r := w.byID(fmt.Sprintf("p%03d", i))
		upserts = append(upserts, graphhistory.Upsert{
			Name: r.Name, Keys: w.keysOf(r), EdgeOrigins: []string{"bench"},
			Edges: []graphhistory.Edge{{Relationship: "owns", Sense: graphhistory.SenseInverse, Label: "", Target: deployment, Origin: "bench"}},
		})
	}
	require.NoError(b, w.ref.Update(graphhistory.Population{Environment: w.envs[acmeEnv], Type: "pods", Scope: ""}, upserts, nil))
	return w, w.byID("d0")
}

// BenchmarkNeighbourhoodLinks reads the neighbourhood of the deployment, the pods of which refer to serials that the widgets hold and which are live only: the hub joins every pod's key against the live index, filters the
// 64 widgets by the reach of the call, and makes a link for each pod and a node for each widget. The 250 nodes of the answer are the most a neighbourhood holds. "without" is the same read with links off; "with" is the
// read the hub makes by default once a plugin declares a key.
func BenchmarkNeighbourhoodLinks(b *testing.B) {
	w, root := newLinksBench(b, false)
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
				if len(hood.Nodes) < linksBenchPods {
					b.Fatalf("the neighbourhood holds %d nodes", len(hood.Nodes))
				}
			}
		})
	}
}

// BenchmarkChangesLinks reads the changes of the same world, from the start of the history, two steps down from the deployment so that the links of its pods are in the window, in the page of the most entries that a
// page holds: the nodes that were recorded, the edges that the deployment owns them by and, with links, the links that keys made. "live" is the world of the neighbourhood, whose widgets are live only: a window of the
// history has no live end, so the read that follows links makes no link and names the type of the widgets in its coverage, which is what the read costs when it joins nothing. "recorded" has the widgets recorded: the
// history joins the 150 pods to the widgets that hold their serials, and the read that follows links also returns the 64 nodes and the 150 links. Each leaf reports the p95 of one read beside the mean, and how many
// entries the page holds.
func BenchmarkChangesLinks(b *testing.B) {
	for _, recorded := range []bool{false, true} {
		world, links, left := "live", 0, 1
		if recorded {
			world, links, left = "recorded", linksBenchPods, 0
		}
		b.Run(world, func(b *testing.B) {
			w, root := newLinksBench(b, recorded)
			principal, ctx := w.callerFor(OperationChanges, invocation.NewScope(invocation.KindWindow), root)
			reader := changesBench{w: w, root: root, principal: principal, ctx: ctx}
			b.Run("without", func(b *testing.B) { reader.measure(b, LinksOff, 0, 0) })
			b.Run("with", func(b *testing.B) { reader.measure(b, LinksStrong, links, left) })
		})
	}
}

// changesBench is the caller of the benchmarks of the changes of the deployment of a world.
type changesBench struct {
	w         *hubWorld
	root      *linktest.Resource
	principal invocation.Principal
	ctx       context.Context
}

// measure reads the page of the changes in a mode, holds it to the links it makes and the types it leaves out, so that a benchmark cannot time a world other than the one it says, and times the read.
func (c changesBench) measure(b *testing.B, mode LinkMode, wantLinks, wantLeft int) {
	b.Helper()
	request := ChangesRequest{Target: c.w.target(c.root), Up: 1, Down: 2, Links: mode, Limit: MaxChangeEntries}
	read := func() Changes {
		changes, err := c.w.hub.Changes(c.ctx, c.principal, request)
		if err != nil {
			b.Fatal(err)
		}
		return changes
	}
	page := read()
	links := 0
	for i := range page.Edges {
		if page.Edges[i].Origin == OriginKeys {
			links++
		}
	}
	if links != wantLinks || page.Next != "" || len(page.Coverage.Left) != wantLeft {
		b.Fatalf("the page holds %d links of the %d expected, a next page %q, and %d types left out of the %d expected", links, wantLinks, page.Next, len(page.Coverage.Left), wantLeft)
	}
	measure(b, func() { read() })
	b.ReportMetric(float64(len(page.Nodes)+len(page.Edges)), "entries/op")
}
