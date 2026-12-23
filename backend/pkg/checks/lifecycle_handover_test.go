package checks_test

import (
	"context"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// unjoined is a source whose second observation joins the widgets and not yet the gadgets, and whose gadgets lose their
// place meanwhile: only the observation that was there hears it.
type unjoined struct {
	*memports.Inputs
	sinks []checks.InputSink
}

func (u *unjoined) Observe(
	ctx context.Context, connection checks.Connection, wants []checks.Want, sink checks.InputSink,
) (func(), error) {
	u.sinks = append(u.sinks, sink)
	if len(u.sinks) == 1 {
		return u.Inputs.Observe(ctx, connection, wants, sink)
	}
	stop, err := u.Inputs.Observe(ctx, connection, wants, without{sink, gadgetType})
	u.sinks[0].Reset(gadgetType)
	return stop, err
}

// without passes on everything but the lists of one type.
type without struct {
	checks.InputSink
	typ string
}

func (w without) Snapshot(typ string, subjects []checks.Subject) {
	if typ != w.typ {
		w.InputSink.Snapshot(typ, subjects)
	}
}

// One type's replay hands over that type alone: what happens to another before the new observation joins it is heard
// from the one that was there.
func TestAResetBeforeATypeIsJoinedIsHeard(t *testing.T) {
	inputs := &unjoined{Inputs: memports.NewInputs()}
	engine := newEngineOver(t, inputs)
	inputs.Replace(connA(), widgetType, object("w", "failed"))
	inputs.Replace(connA(), gadgetType, object("g", "failed"))
	loadInto(t, engine, widgetCheck(), gadgetCheck())
	if err := engine.Observe(connA()); err != nil {
		t.Fatal(err)
	}
	body := widgetCheck()
	body.ID = demo + "/widget.body"
	body.Needs = []check.Need{check.NeedBody}
	loadInto(t, engine, widgetCheck(), gadgetCheck(), body)
	if len(inputs.sinks) != 2 {
		t.Fatalf("%d observations", len(inputs.sinks))
	}
	for f := range engine.Findings(checks.Query{}).All() {
		if f.Type == gadgetType && !f.IsStale() {
			t.Fatalf("%s is confirmed although its source lost its place", findingLine(f))
		}
	}
}

// armedSettings gives a suppression from the moment it is armed, so that the next reconcile hands it to the store.
type armedSettings struct {
	*memports.Settings
	armed bool
}

func (s *armedSettings) Suppressions(context.Context, string) ([]checks.Suppression, error) {
	if !s.armed {
		return nil, nil
	}
	return []checks.Suppression{{ID: "s", Scope: checks.SuppressByCheck, Check: "none"}}, nil
}

// hookedClock runs a step the next time the engine asks for the time: the step of a reconcile that hands the store its
// suppressions, after the runs are published.
type hookedClock struct {
	*memports.Clock
	hook func()
}

func (c *hookedClock) Now() time.Time {
	if hook := c.hook; hook != nil {
		c.hook = nil
		hook()
	}
	return c.Clock.Now()
}

// An object that an event brings to a check as it joins is counted, however soon the event comes.
func TestAnEventThatMeetsAJoiningCheckIsCounted(t *testing.T) {
	inputs := memports.NewInputs()
	settings := &armedSettings{Settings: memports.NewSettings()}
	clock := &hookedClock{Clock: memports.NewClock(rigEpoch())}
	engine := checks.New(t.Context(), checks.Ports{
		Inputs: inputs, Settings: settings, Clock: clock, Sink: nil, Redactor: memports.NewRedactor(),
	}, checks.Options{})
	t.Cleanup(func() { _ = engine.Close() })
	inputs.Replace(connA(), widgetType, object("w1", "ok"))
	loadInto(t, engine, widgetCheck())
	if err := engine.Observe(connA()); err != nil {
		t.Fatal(err)
	}
	engine.Flush()

	joining := widgetCheck()
	joining.ID = demo + "/widget.joining"
	settings.armed = true
	clock.hook = func() { inputs.Put(connA(), widgetType, object("w2", "failed")) }
	loadInto(t, engine, widgetCheck(), joining)
	if clock.hook != nil {
		t.Fatal("the step did not run")
	}
	for _, row := range engine.Coverage("conn-a").Rows {
		if row.Check == joining.ID && (row.Evaluated != 2 || row.Fired != 1) {
			t.Fatalf("%d evaluated and %d fired, want both objects and the one that fails", row.Evaluated, row.Fired)
		}
	}
}
