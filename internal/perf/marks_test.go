package perf

import (
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestTableKeepsOrderAndFirst(t *testing.T) {
	var tb table
	base := time.Unix(1000, 0)
	tb.mark("a", base)
	tb.mark("b", base.Add(time.Second))
	tb.mark("a", base.Add(2*time.Second))

	got := tb.snapshot()
	if len(got) != 3 || got[0].Name != "a" || got[1].Name != "b" || got[2].Name != "a" {
		t.Fatalf("snapshot = %v", got)
	}
	at, ok := tb.first("a")
	if !ok || !at.Equal(base) {
		t.Fatalf("first(a) = %v, %v; want %v", at, ok, base)
	}
	if _, found := tb.first("missing"); found {
		t.Fatal("first(missing) found a mark")
	}
}

func TestTableDropsPastCapacity(t *testing.T) {
	var tb table
	for i := range Capacity + 5 {
		tb.mark(strconv.Itoa(i), time.Time{})
	}
	if n := len(tb.snapshot()); n != Capacity {
		t.Fatalf("snapshot has %d marks, want %d", n, Capacity)
	}
	if d := tb.dropped.Load(); d != 5 {
		t.Fatalf("dropped = %d, want 5", d)
	}
}

func TestTableConcurrentMarks(t *testing.T) {
	var tb table
	var wg sync.WaitGroup
	for range Capacity {
		wg.Go(func() { tb.mark("m", time.Now()) })
		wg.Go(func() { _ = tb.snapshot() })
	}
	wg.Wait()
	if n := len(tb.snapshot()); n != Capacity {
		t.Fatalf("snapshot has %d marks, want %d", n, Capacity)
	}
}

func TestMarkDoesNotAllocate(t *testing.T) {
	var tb table
	allocs := testing.AllocsPerRun(Capacity/2, func() { tb.mark("host.window.shown", time.Now()) })
	if allocs != 0 {
		t.Fatalf("mark allocates %v times", allocs)
	}
}

func BenchmarkMark(b *testing.B) {
	b.ReportAllocs()
	var tb table
	for b.Loop() {
		// Keep writing into the table: reset the cursor so each mark takes a real slot.
		tb.next.Store(0)
		tb.mark("host.window.shown", time.Now())
	}
}

func TestProcessStartIsBeforeNow(t *testing.T) {
	start, err := ProcessStart()
	if err != nil {
		t.Skipf("process start unavailable: %v", err)
	}
	now := time.Now()
	if start.After(now) || now.Sub(start) > time.Hour {
		t.Fatalf("process start %v is not shortly before now %v", start, now)
	}
}
