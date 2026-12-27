package checks_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// lending is a source that lends the widgets to the plugin "lender", whose reads of a list can be held up.
type lending struct {
	*memports.Inputs

	facts *eval.Facts
	mu    sync.Mutex
	taken bool
	held  chan struct{}
}

func (l *lending) Loan(_ checks.Connection, plugin, _ string) (*checks.Loan, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case plugin != "lender":
		return nil, true
	case l.taken:
		return nil, false
	}
	return &checks.Loan{Facts: l.facts, Checks: []string{"lender/widget.failed"}, Subject: func(s checks.Subject) checks.Subject { return s }}, true
}

// lists drops the lists of a new observation, as a source whose list is still to come: its changes arrive all the same.
type lists struct{ checks.InputSink }

func (lists) Snapshot(string, []checks.Subject) {}

func (l *lending) Observe(ctx context.Context, connection checks.Connection, wants []checks.Want, sink checks.InputSink) (func(), error) {
	l.mu.Lock()
	if l.held != nil {
		sink = lists{sink}
	}
	l.mu.Unlock()
	return l.Inputs.Observe(ctx, connection, wants, sink)
}

func (l *lending) Subjects(ctx context.Context, connection checks.Connection, typ string, visit func([]checks.Subject) bool) error {
	l.mu.Lock()
	held := l.held
	l.mu.Unlock()
	if held != nil {
		<-held
	}
	return l.Inputs.Subjects(ctx, connection, typ, visit)
}

func (l *lending) set(change func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	change()
}

// A check that a loan gives back has judged nothing until its pass ends, also where a change of one object reaches it
// before that pass begins to read.
func TestACheckThatIsLentAgainIsFirstUntilItsPassEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		facts, err := eval.NewFacts(resourcev2.ResourceType{Type: widgetType, Facts: []resourcev2.FactField{{Name: "status", Kind: resourcev2.FactKindString}}})
		if err != nil {
			t.Fatal(err)
		}
		source := &lending{Inputs: memports.NewInputs(), facts: facts}
		engine := checks.New(t.Context(), checks.Ports{
			Inputs: source, Settings: memports.NewSettings(), Clock: memports.NewClock(rigEpoch()), Sink: new(memports.Sink), Redactor: memports.NewRedactor(),
		}, checks.Options{})
		defer func() { _ = engine.Close() }()
		settle := func() {
			engine.Flush()
			synctest.Wait()
			engine.Flush()
		}
		load := func(plugin string, one check.Check) {
			if errs := engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{one}}}); len(errs) != 0 {
				t.Fatalf("load errors: %v", errs)
			}
			synctest.Wait()
		}
		lent := widgetCheck()
		lent.ID = "lender/widget.failed"
		load(demo, widgetCheck())
		load("lender", lent)
		source.Replace(connA(), widgetType, object("w1", "failed"))
		if err = engine.Observe(connA()); err != nil {
			t.Fatal(err)
		}
		settle()
		first := func() (bool, bool) {
			rows := engine.Coverage("conn-a").Rows
			i := slices.IndexFunc(rows, func(row checks.CoverageRow) bool { return row.Check == lent.ID })
			return i >= 0, i >= 0 && rows[i].First
		}
		relend := func(taken bool) {
			source.set(func() { source.taken = taken })
			engine.Relend("conn-a", []checks.Relent{{Type: widgetType, Plugin: "lender", Forget: taken}})
			synctest.Wait()
		}
		if there, judging := first(); !there || judging {
			t.Fatal("the lent check did not judge the widgets", there, judging)
		}
		relend(true)

		// A pass of the host's own check is under way, so the one of the check that is lent again waits for it.
		held := make(chan struct{})
		release := sync.OnceFunc(func() { close(held) })
		defer release()
		source.set(func() { source.held = held })
		changed := widgetCheck()
		changed.Version, changed.Message = "1.0.1", "the widget failed"
		load(demo, changed)
		relend(false)
		source.Put(connA(), widgetType, object("w2", "failed"))
		synctest.Wait()
		if there, judging := first(); !there || !judging {
			t.Fatal("one change reads as the whole pass", there, judging)
		}

		source.set(func() { source.held = nil })
		release()
		settle()
		if there, judging := first(); !there || judging {
			t.Fatal("the pass ended", there, judging)
		}
	})
}
