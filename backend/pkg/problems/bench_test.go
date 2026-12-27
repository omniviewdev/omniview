package problems

import (
	"crypto/sha256"
	"encoding/hex"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// One change among 20,000 records of a source.
func BenchmarkPublishOneChange(b *testing.B) {
	r := New(nil)
	defer r.Close()
	records := make([]Record, 20_000)
	for i := range records {
		records[i] = record("k" + strconv.Itoa(i))
	}
	r.Publish(checks, records, nil)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		records[0].Title = strconv.Itoa(i)
		r.Publish(checks, records, nil)
	}
}

// 10,000 problems, each under a cause of its own, recover together: what it costs when their records leave the list and
// the links that were held for them go.
func BenchmarkAllThatIsLinkedRecovers(b *testing.B) {
	const linked = 10_000
	records := make([]Record, 0, 2*linked)
	links := make([]Link, linked)
	for i := range linked {
		under, over := record("s"+strconv.Itoa(i)), record("h"+strconv.Itoa(i))
		records = append(records, under, over)
		links[i] = Link{To: Ref{checks, under.Key}, From: Ref{checks, over.Key}, Thing: nil, Kind: LinkCauses, Weak: false, Reason: ""}
	}
	for b.Loop() {
		b.StopTimer()
		at := time.Unix(0, 0)
		r := New(nil)
		r.now = func() time.Time { return at }
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		r.Publish(checks, nil, nil)
		r.Link(checks, nil, nil)
		at = at.Add(2 * cooldown)
		b.StartTimer()
		r.Wake()
		b.StopTimer()
		if left := len(r.Snapshot().Records); left != 0 {
			b.Fatal("still listed:", left)
		}
		r.Close()
		b.StartTimer()
	}
}

// heldBy is the heap that a list of 20,000 open records of one source holds, the records that make gives it, with what
// the list arranged of them.
func heldBy(make20k func(i int) Record) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	r := New(nil)
	defer r.Close()
	func() {
		records := make([]Record, openRecords)
		for i := range records {
			records[i] = make20k(i)
		}
		r.Publish(checks, records, nil)
		r.Snapshot()
	}()
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(r)
	return after.HeapAlloc - min(before.HeapAlloc, after.HeapAlloc)
}

const openRecords = 20_000

func bare(i int) Record { return record("k" + strconv.Itoa(i)) }

// likeAFinding is a record with what one of a check's finding says.
func likeAFinding(i int) Record {
	id := "pod-" + strconv.Itoa(i)
	sum := sha256.Sum256([]byte(id))
	digest := hex.EncodeToString(sum[:])
	uid := digest[:36]
	return Record{
		Key: "finding:" + digest, Severity: severity.Warning, Category: "reliability", Class: "workloads.pod.restarts",
		Label: "Pod reports more than five container restarts in total", Title: "The container app restarted " + strconv.Itoa(i%97) + " times.",
		SourceName: "Kubernetes", TargetName: id, ConnectionName: "production-east", TypeNames: [3]string{"Pod", "po", ""},
		Labels:         map[string]string{"check": "kubernetes/pod.restarts", "type": "core::v1::Pod", "scope.namespace": "shop"},
		EvidenceDigest: digest,
		Subject: Subject{
			Kind: SubjectResource, Plugin: "kubernetes", Connection: "production-east",
			AddressKey: "kubernetes/cluster-one/core::v1::Pod/shop/" + id,
			Reference: &resourcev2.ResourceReference{
				Address:     resourcev2.ResourceAddress{Provider: "kubernetes", Authority: "cluster-one", Type: "core::v1::Pod", ID: id},
				Incarnation: &uid,
			},
		},
	}
}

func BenchmarkRegistryMemory(b *testing.B) {
	for name, make20k := range map[string]func(int) Record{"bare": bare, "like-a-finding": likeAFinding} {
		b.Run(name, func(b *testing.B) {
			var held uint64
			for b.Loop() {
				held = heldBy(make20k)
			}
			b.ReportMetric(float64(held)/openRecords, "B/record")
			b.ReportMetric(float64(held)/(1<<20), "MiB")
		})
	}
}

// The list's bound of memory, held for records that say little: a record that is shown as it was said is held once.
func TestTwentyThousandBareOpenRecordsAreHeldWithinTheBound(t *testing.T) {
	require.Less(t, heldBy(bare), uint64(32<<20))
}
