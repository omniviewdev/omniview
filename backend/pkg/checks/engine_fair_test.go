package checks_test

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// orderRedactor records the connection of every value it is asked about, which is the order of the evaluations that fired, and
// holds the first one until the test lets it go.
type orderRedactor struct {
	mu      sync.Mutex
	order   []string
	gate    chan struct{}
	started bool
}

func (o *orderRedactor) Redact(_ context.Context, subject *checks.Subject, _ string, value json.RawMessage) (json.RawMessage, error) {
	o.mu.Lock()
	first := !o.started
	o.started = true
	o.order = append(o.order, subject.Connection)
	o.mu.Unlock()
	if first {
		<-o.gate
	}
	return value, nil
}

// A connection with many objects to judge does not keep one with a few waiting: with one worker, and turns of two
// evaluations, the small list is done after a few turns of the big one.
func TestFairShareAcrossConnections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recorder := &orderRedactor{gate: make(chan struct{})}
		inputs, settings, sink := memports.NewInputs(), memports.NewSettings(), new(memports.Sink)
		engine := checks.New(t.Context(), checks.Ports{
			Inputs: inputs, Settings: settings, Clock: memports.NewClock(rigEpoch()), Sink: sink, Redactor: recorder,
		}, checks.Options{Workers: 1, Turn: 2})
		t.Cleanup(func() { _ = engine.Close() })

		c := widgetCheck()
		c.Evidence = map[string]string{"status": "self.facts.status"}
		if errs := engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{c}}}); len(errs) != 0 {
			t.Fatal(errs)
		}
		for _, connection := range []checks.Connection{connA(), connB()} {
			if err := engine.Observe(connection); err != nil {
				t.Fatal(err)
			}
		}
		var done sync.WaitGroup
		feed := func(connection checks.Connection, n int) {
			done.Add(1)
			go func() {
				defer done.Done()
				inputs.Replace(connection, widgetType, objects("w", n, failAll)...)
			}()
			synctest.Wait()
		}
		// The big list takes the worker for its first turn, and stops there. The small one waits for it.
		feed(connA(), 20)
		feed(connB(), 4)
		close(recorder.gate)
		done.Wait()
		engine.Flush()

		recorder.mu.Lock()
		order := slices.Clone(recorder.order)
		recorder.mu.Unlock()
		if len(order) != 24 {
			t.Fatalf("evaluations that fired = %d, want 24", len(order))
		}
		position := 0
		for i, connection := range order {
			if connection == "conn-b" {
				position = i
			}
		}
		// A turn is two evaluations and the connections alternate: the 4 of the small one are done by the 8th.
		if position > 7 {
			t.Fatalf("the last evaluation of the small connection is the %dth of %d, want it among the first 8: %v", position+1, len(order), order)
		}
	})
}
