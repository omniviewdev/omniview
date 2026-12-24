package resource

import (
	"context"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The budgets of the host's checks (docs/checks/BASELINE.md, "C3"). Their figures are taken in the 2-CPU container.

const benchObjects = 10_000

// opened counts the findings that open, and says when there are as many as were asked for.
type opened struct {
	left int
	all  chan struct{}
}

func (o *opened) Transition(_ context.Context, transition checks.Transition) {
	if transition.Kind == checks.TransitionOpened {
		if o.left--; o.left == 0 {
			close(o.all)
		}
	}
}
func (*opened) Quarantined(context.Context, checks.Quarantine) {}
func (*opened) Released(context.Context, checks.Release)       {}

// connected connects a rig with one check on pods, lists objects of which every second one fires it, and waits for
// their findings: one check holds no more than checks.MaxOpenFindings of a connection.
func connected(b *testing.B, objects int, body func(i int) map[string]resourcev2.Value, when string) *checkRig {
	b.Helper()
	sink := &opened{left: (objects + 1) / 2, all: make(chan struct{})}
	rig := newCheckRigWith(b, nil, sink)
	if body == nil {
		loadIngestCheck(b, rig.host.Engine(), "p1", "p1", "pods")
	} else {
		schemaOf(rig.provider, `{"type":"object","properties":{"spec":{"type":"object","properties":{
			"mode":{"type":"string"},"token":{"type":"string","writeOnly":true},"text":{"type":"string"}}}}}`)
		loadChecks(b, rig, bodyCheck("bench", when, nil))
	}
	b.StartTimer()
	_, err := rig.ctrl.StartConnection(testInvocationContext(), "p1", checkRigConnection)
	require.NoError(b, err)
	open := rig.open(b, "pods")
	observations := make([]resourcev2.SourceObservation, objects)
	for i := range observations {
		var member map[string]resourcev2.Value
		if body != nil {
			member = body(i)
		}
		id := strconv.Itoa(i)
		phase := "Pending"
		if i%2 == 0 {
			phase = "Running"
		}
		observations[i] = ingestObservationFacts(open, id, "uid-"+id, member, nil,
			map[string]resourcev2.FactValue{"phase": resourcev2.StringFact(phase)})
	}
	sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode}})
	for batch := range slices.Chunk(observations, resourcev2.MaxSourceBatchItems) {
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: batch}})
	}
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	<-sink.all
	b.StopTimer()
	return rig
}

func benchBody(text int) func(int) map[string]resourcev2.Value {
	filler := strings.Repeat("x", text)
	return func(i int) map[string]resourcev2.Value {
		of := func(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }
		mode := "fine"
		if i%2 == 0 {
			mode = "broken"
		}
		return map[string]resourcev2.Value{"spec": {Kind: "map", Map: map[string]resourcev2.Value{
			"mode": of(mode), "token": of("secret"), "text": of(filler),
		}}}
	}
}

// BenchmarkFirstFindings is from connect to the last finding of 10,000 objects.
func BenchmarkFirstFindings(b *testing.B) {
	b.StopTimer()
	for range b.N {
		connected(b, benchObjects, nil, "")
	}
}

// BenchmarkFollowerMemory reports the heap that 10,000 followed objects and their findings hold.
func BenchmarkFollowerMemory(b *testing.B) {
	for name, body := range map[string]func(int) map[string]resourcev2.Value{"facts": nil, "bodies": benchBody(1 << 10)} {
		b.Run(name, func(b *testing.B) {
			b.StopTimer()
			var held float64
			for range b.N {
				var before, after runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&before)
				rig := connected(b, benchObjects, body, `self.body.spec.mode == "broken"`)
				runtime.GC()
				runtime.ReadMemStats(&after)
				held = float64(after.HeapAlloc) - float64(before.HeapAlloc)
				runtime.KeepAlive(rig)
			}
			b.ReportMetric(held, "heap-B")
		})
	}
}

// BenchmarkBodyEvaluation is what a check pays to read a body of 20 KiB: decoded, admitted and withheld.
func BenchmarkBodyEvaluation(b *testing.B) {
	b.StopTimer()
	rig := connected(b, 1, benchBody(20<<10), `self.body.spec.mode == "broken"`)
	f, _ := rig.host.follower(checkRigKey(), "pods")
	f.mu.Lock()
	var member sourceMember
	for _, row := range f.rows {
		member = row.held
	}
	read := f.schema.reader(member, f.admissions)
	f.mu.Unlock()
	require.NotNil(b, read)
	b.ReportAllocs()
	b.ResetTimer()
	b.StartTimer()
	for range b.N {
		if _, err := read(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}
