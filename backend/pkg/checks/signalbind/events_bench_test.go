package signalbind

import (
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// eventsOf is a store of count events, ten of each object, with messages of 100 bytes.
func eventsOf(b *testing.B, count int, now time.Time) (eventStore, checks.Subject) {
	b.Helper()
	store := newEventStore()
	var first checks.Subject
	var key string
	for i := range count {
		if i%10 == 0 {
			var object checks.Subject
			object.Reference.Address = resourcev2.ResourceAddress{Provider: "fixture-plugin", Type: "widgets", ID: "object-" + strconv.Itoa(i)}
			var ok bool
			if key, ok = matchKey(object.Reference.Address); !ok {
				b.Fatal("an object with no key")
			}
			if i == 0 {
				first = object
			}
		}
		store.put(&storedEvent{
			id: eventID{signal: "events", id: "event-" + strconv.Itoa(i)}, about: eventSubject{key: key, incarnation: nil},
			at: now.Add(-time.Minute).UnixMicro(), place: 0,
			value: check.EventValue{
				At: now.Add(-time.Minute), Reason: "BackOff", Severity: severity.Warning, Count: 5,
				Message: strconv.Itoa(i) + string(make([]byte, 100)),
			},
		})
	}
	return store, first
}

// A binding read of the events of one object, among 10,000 of the connection.
func BenchmarkBindingReadOfEvents(b *testing.B) {
	now := time.Now()
	store, subject := eventsOf(b, 10_000, now)
	held := &watch{store: store, listed: true, sessions: map[string]*session{"events": {ready: true}}}
	declared := &check.Events{Reasons: []string{"BackOff"}, Window: "15m"}
	if got := held.answer(&subject, declared, 15*time.Minute, now); got.Reason != "" || len(got.Events) != 10 {
		b.Fatalf("%d events, reason %q", len(got.Events), got.Reason)
	}
	b.ReportAllocs()
	for b.Loop() {
		held.answer(&subject, declared, 15*time.Minute, now)
	}
}

// The heap that 10,000 stored events take.
func BenchmarkStoredEvents(b *testing.B) {
	var held float64
	for b.Loop() {
		before := allocated()
		store, _ := eventsOf(b, 10_000, time.Now())
		held = float64(allocated() - before)
		runtime.KeepAlive(store)
	}
	b.ReportMetric(held, "B/10000events")
}

func allocated() int64 {
	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return int64(stats.HeapAlloc)
}
