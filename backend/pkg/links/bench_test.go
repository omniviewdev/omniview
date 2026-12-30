package links

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The shapes the index is measured at. The Large estate has 266,819 live resources (graph budgets); the first shape is the part of it that declares keys the way BenchmarkIngestWithKeys/estate does,
// with the conditions of the declarations (a quarter of it: nodes that refer to the instance they run on, service accounts that refer to a role, Ingresses with four keys and Services with two, a security
// group and a load balancer). A Service holds those keys only when it is of type LoadBalancer, and one of another type holds none, so the Services of the shape are the most that the conditions let the estate hold.
// The second shape is every resource of it, pods too, each referring to the repository and the digest of its image: one key for each distinct repository and one for each distinct digest, of a pod that runs one image.
const (
	largeResources = 266_819
	estateResource = largeResources / 4
)

// The relationships of the references that the declarations of a node and of a service account make, beside the one that the other tests use.
const (
	relRunsOn        = "runs_on"
	relAuthenticates = "authenticates_with"
)

type benchShape struct {
	name      string
	resources int
	pods      bool
	// unbounded lifts the limits of the index, to measure what the whole shape takes and not what the bounds let it hold.
	unbounded bool
}

func benchShapes() []benchShape {
	return []benchShape{
		{name: "estate", resources: estateResource, pods: false, unbounded: false},
		{name: "pods", resources: largeResources, pods: true, unbounded: false},
		{name: "pods-unbounded", resources: largeResources, pods: true, unbounded: true},
	}
}

// benchMembers makes the members of a shape, in lists of at most listPart, as the ingest tells them.
func benchMembers(shape benchShape, from, to int) []graphextract.KeyMember {
	members := make([]graphextract.KeyMember, 0, to-from)
	for i := from; i < to; i++ {
		var keys []graphhistory.Key
		switch {
		case shape.pods && i%4 != 0:
			keys = []graphhistory.Key{
				refers("oci.repository", fmt.Sprintf("registry.example/team/app-%d", i%400), relUses), refers("oci.digest", fmt.Sprintf("sha256:%064x", i%2000), relUses),
			}
		case i%8 == 0:
			keys = []graphhistory.Key{refers("aws.ec2.instance", fmt.Sprintf("i-%017x", i), relRunsOn)}
		case i%8 == 4:
			keys = []graphhistory.Key{refers("aws.arn", fmt.Sprintf("arn:aws:iam::111122223333:role/service-role-%d", i), relAuthenticates)}
		case i%8 == 2:
			keys = []graphhistory.Key{
				refers("aws.vpc.id", fmt.Sprintf("sg-%017x", i), relUses), refers("aws.vpc.id", fmt.Sprintf("sg-%017x", i+1), relUses),
				refers("aws.arn", fmt.Sprintf("arn:aws:acm:eu-west-1:111122223333:certificate/%032x", i), relUses),
				refers("aws.elb.dns", fmt.Sprintf("k8s-web-%d-0123456789.eu-west-1.elb.amazonaws.com", i), relUses),
			}
		default:
			keys = []graphhistory.Key{refers("aws.vpc.id", fmt.Sprintf("sg-%017x", i), relUses), refers("aws.elb.dns", fmt.Sprintf("k8s-svc-%d-0123456789.eu-west-1.elb.amazonaws.com", i), relUses)}
		}
		members = append(members, graphextract.KeyMember{Scope: fmt.Sprintf("namespace=ns-%d", i%300), Name: fmt.Sprintf("resource-%d", i), Keys: keys})
	}
	return members
}

// benchBuild lists a shape into one connection of a fresh index, as the ingest does: in parts of 512 members.
func benchBuild(shape benchShape) *Index {
	limits := DefaultLimits()
	if shape.unbounded {
		limits = open()
	}
	x := New(limits)
	source := from("estate", "resources", 1)
	x.Follow(source, nil)
	x.Begin(source, "")
	const part = 512
	for start := 0; start < shape.resources; start += part {
		x.Part(source, "", benchMembers(shape, start, min(start+part, shape.resources)))
	}
	x.End(source, true, epoch())
	return x
}

// BenchmarkLinksIndex measures the live key index: what it costs to hold the shapes (the memory of the process that its tables take, and what it says it holds, beside the 48 MiB of the budget), how
// long a cold list takes to enter it, and what a read of the hub costs it: the keys of a node and the lookup of each of them, and the same for 250 nodes, which is the read the link resolution
// budget of 15 ms is for. Memory is reported in the metrics `heap-B` (the process's heap after the build, less before, after a collection), `accounted-B` (what the index says it holds), `held`
// and `dropped` (resources held and left out for the bounds).
func BenchmarkLinksIndex(b *testing.B) {
	for _, shape := range benchShapes() {
		b.Run("build/"+shape.name, func(b *testing.B) {
			b.ReportAllocs()
			var x *Index
			var before, after runtime.MemStats
			for range b.N {
				runtime.GC()
				runtime.ReadMemStats(&before)
				x = benchBuild(shape)
				runtime.GC()
				runtime.ReadMemStats(&after)
			}
			state, _ := x.State("acme", "estate", "resources")
			b.ReportMetric(float64(after.HeapAlloc)-float64(before.HeapAlloc), "heap-B")
			b.ReportMetric(float64(x.total.Load()), "accounted-B")
			b.ReportMetric(float64(state.Resources), "held")
			b.ReportMetric(float64(state.Dropped), "dropped")
			runtime.KeepAlive(x)
		})
	}
	x := benchBuild(benchShapes()[0])
	nodes := benchMembers(benchShapes()[0], 0, 4096)
	read := func(b *testing.B, count int) {
		b.ReportAllocs()
		var keys []Key
		var found []Hit
		for i := range b.N {
			for j := range count {
				node := nodes[(i*count+j)%len(nodes)]
				var held bool
				keys, held = x.Keys(Resource{Plugin: "acme", Connection: "estate", Type: "resources", Scope: node.Scope, Name: node.Name}, keys[:0])
				if !held {
					continue
				}
				for _, key := range keys {
					found = x.Lookup(key.Digest, found[:0])
				}
			}
		}
	}
	b.Run("read/node", func(b *testing.B) { read(b, 1) })
	b.Run("read/nodes=250", func(b *testing.B) { read(b, 250) })
}
