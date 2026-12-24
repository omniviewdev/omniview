package checks_test

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// heldInputs is memports.Inputs, except that a scan that lists a type waits after it read the first batch until the test lets
// it go on. It is a source whose objects change after the engine listed them and before the engine judged the list.
type heldInputs struct {
	*memports.Inputs
	listed  chan struct{}
	proceed chan struct{}
}

func (h *heldInputs) Subjects(ctx context.Context, connection checks.Connection, typ string, visit func([]checks.Subject) bool) error {
	return h.Inputs.Subjects(ctx, connection, typ, func(batch []checks.Subject) bool {
		select {
		case h.listed <- struct{}{}:
		default:
		}
		<-h.proceed
		return visit(batch)
	})
}

// A check that is new to a connection, or that a person changed, judges an object that changed after the engine listed the
// objects for it and before it judged the list, even when the change is not one the check reads. The scan skips the object, as
// what it listed is no longer what the engine holds, and the change is what judges it.
func TestChangedObjectIsJudgedByARunThatIsScanning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBareRig(t)
		if err := r.engine.Close(); err != nil {
			t.Fatal(err)
		}
		held := &heldInputs{Inputs: r.inputs, listed: make(chan struct{}, 1), proceed: make(chan struct{})}
		r.engine = checks.New(t.Context(), checks.Ports{
			Inputs: held, Settings: r.settings, Clock: r.clock, Sink: r.sink, Redactor: r.redactor,
		}, checks.Options{})
		defer func() { _ = r.engine.Close() }()
		body := widgetCheck()
		body.ID, body.Needs, body.When = demo+"/widget.body", []check.Need{check.NeedBody}, `self.body.state == "bad"`
		r.load(t, body)
		member := object("w-1", "ok")
		member.Body, member.BodyRevision = bodyOf("bad"), "bad0"
		r.inputs.Put(connA(), widgetType, member)
		r.observe(t, connA())
		if got := r.live("conn-a"); len(got) != 1 {
			t.Fatalf("live findings %v, want the one of the object", got)
		}

		r.settings.SetSeverity("conn-a", body.ID, severity.Error)
		<-held.listed
		member = object("w-1", "failed")
		member.Body, member.BodyRevision = bodyOf("bad"), "bad0"
		r.inputs.Put(connA(), widgetType, member)
		close(held.proceed)
		r.settle()

		var found int
		for f := range r.engine.Findings(checks.Query{Connection: "conn-a", Check: "", Subject: "", ID: "", State: "", MinSeverity: ""}).All() {
			found++
			if f.Severity != severity.Error || f.Declared != severity.Warning {
				t.Fatalf("finding of %s has severity %q (declared %q), want the one the person gave: error over warning", f.Key, f.Severity, f.Declared)
			}
		}
		if found != 1 {
			t.Fatalf("%d findings, want 1", found)
		}
	})
}
