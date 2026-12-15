package resource

import (
	"fmt"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Measures one window's entire store, not just the engine or the admission
// budget. No source bodies, renderer or provider are present in this process.
// Use -benchtime=1x -count=3. Each sample owns a fresh store and includes the
// canonical references, handles, expiry nodes, accounting maps and postings.
func BenchmarkObservedSearchWindowFootprint(b *testing.B) {
	for _, connections := range []int{1, 8} {
		b.Run(fmt.Sprintf("connections-%d", connections), func(b *testing.B) {
			var retained, charged, rows int64
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				runtime.GC()
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				b.StartTimer()
				st := new(observedSearchStore)
				actor := st.attach(invocation.NewScope(invocation.KindWindow).Principal())
				now := time.Now()
				for c := range connections {
					connection := "route-" + strconv.Itoa(c)
					key := observedSearchScopeKey{pluginID: "example", connectionID: connection, provider: "example", authority: connection, resourceKey: "workload", kindName: "Workload", operation: "resource.Enumerate"}
					scope := actor.scopeLocked(now, key)
					proof := observedSearchEvidence{scope: scope, representation: "default"}
					for n := range maxObservedSearchActorRows / connections {
						name := "web-controller-" + strconv.Itoa(n)
						ref := resourcev2.ResourceReference{Incarnation: new(connection + "-" + name)}
						ref.Address.Provider, ref.Address.Type, ref.Address.ID = key.provider, key.resourceKey, name
						ref.Address.Authority = connection
						address, err := registry.CanonicalAddressKey(ref.Address)
						if err != nil {
							b.Fatal(err)
						}
						proof.name = name
						st.upsertLocked(actor, proof, now, false, address, ref)
					}
				}
				b.StopTimer()
				runtime.GC()
				runtime.ReadMemStats(&after)
				retained += int64(after.HeapAlloc) - int64(before.HeapAlloc)
				charged += int64(st.cost)
				rows += int64(len(actor.byHandle))
				runtime.KeepAlive(st)
			}
			b.ReportMetric(float64(retained)/float64(b.N), "retained-B/window")
			b.ReportMetric(float64(charged)/float64(b.N), "charged-B/window")
			b.ReportMetric(float64(rows)/float64(b.N), "rows/window")
		})
	}
}
