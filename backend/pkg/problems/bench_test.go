package problems

import (
	"runtime"
	"strconv"
	"testing"
	"time"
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

// What 20,000 open records of one source hold of the heap, the list's arranging of them included.
func BenchmarkRegistryMemory(b *testing.B) {
	const open = 20_000
	var before, after runtime.MemStats
	var held uint64
	for b.Loop() {
		runtime.GC()
		runtime.ReadMemStats(&before)
		r := New(nil)
		records := make([]Record, open)
		for i := range records {
			records[i] = record("k" + strconv.Itoa(i))
		}
		r.Publish(checks, records, nil)
		r.Snapshot()
		runtime.GC()
		runtime.ReadMemStats(&after)
		held = after.HeapAlloc - min(before.HeapAlloc, after.HeapAlloc)
		r.Close()
	}
	b.ReportMetric(float64(held)/open, "B/record")
	b.ReportMetric(float64(held)/(1<<20), "MiB")
}
