package checks_test

import (
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// A healthy object costs no read of a binding and is not left unjudged where the binding cannot be read: the condition
// is false whatever the events hold. One that fails still needs them, and is unknown while they cannot be read.
func TestHealthyObjectsReadNoBindingAndAreJudged(t *testing.T) {
	const healthy = 2000
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		refused := busyCheck()
		refused.When = `self.facts.status == "failed" && load.value > 1.0`
		r.load(t, refused)
		r.observe(t, connA())
		list := objects("widget", healthy, func(int) bool { return false })
		r.inputs.Put(connA(), widgetType, list...)
		r.settle()

		// Asked empties what it returns.
		if asked := len(port.Asked()); asked != 0 {
			t.Errorf("%d healthy objects: %d reads", healthy, asked)
		}
		wantUnavailable(t, r, healthy, 0)

		r.inputs.Put(connA(), widgetType, object("sick", "failed"))
		r.settle()
		if asked := len(port.Asked()); asked != 1 {
			t.Errorf("one object that fails: %d reads", asked)
		}
		wantUnavailable(t, r, healthy+1, 1)
	})
}

// wantUnavailable holds the one row of the coverage to so many evaluations, of which so many could not read.
func wantUnavailable(t *testing.T, r *rig, evaluated, unavailable uint64) {
	t.Helper()
	rows := r.engine.Coverage(connA().ID).Rows
	if len(rows) != 1 || rows[0].Evaluated != evaluated || rows[0].Unknown[check.ReasonUnavailable] != unavailable {
		t.Errorf("coverage %+v, want %d evaluated and %d unavailable", rows, evaluated, unavailable)
	}
}
