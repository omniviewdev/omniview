package access_test

import (
	"fmt"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// benchTypes is how many types each connection of the benchmark observes.
const benchTypes = 12

// benchmarkEstate is n connections of one plugin that each observe benchTypes types, in one cluster for every clusters
// connections, and a call of a window that names them all.
func benchmarkEstate(n, clusters int) (*accesstest.Sources, []invocation.Target) {
	types := typesOf(benchTypes)
	connections := make([]accesstest.Connection, n)
	named := make([]invocation.Target, n)
	for i := range connections {
		name := fmt.Sprintf("c%03d", i)
		connections[i] = accesstest.Observing("p1", name, graphhistory.Environment(fmt.Sprintf("env-%03d", i%clusters)), types...)
		named[i] = target("p1", name)
	}
	return accesstest.NewSources(connections...), named
}

// BenchmarkReach times the one call that decides what a window may read, over connections that each observe 12 types and
// the host's fake of what they observe: one cluster for every connection, and for the last leaf five clusters that ten
// connections each share. A call reads at most 32 connections, so the leaf of 50 targets reads 32 and lists 18 as capped,
// and the leaf of 32 is the most a call can read. The nightly rows of the package are these leaves.
func BenchmarkReach(b *testing.B) {
	for _, tc := range []struct {
		name                  string
		connections, clusters int
	}{
		{"targets=1", 1, 1},
		{"targets=10", 10, 10},
		{"targets=32", access.MaxConnections, access.MaxConnections},
		{"targets=50", 50, 50},
		{"targets=50/clusters=5", 50, 5},
	} {
		b.Run(tc.name, func(b *testing.B) {
			sources, named := benchmarkEstate(tc.connections, tc.clusters)
			policy := access.New(sources)
			caller := window()
			ctx := b.Context()
			b.ReportAllocs()
			for b.Loop() {
				if _, err := policy.Reach(ctx, caller, named); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
