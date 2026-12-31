package resource

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/runs"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

func goesOn(status resourcev2.RunStatus) resourcev2.RunReport {
	return resourcev2.Going(resourcev2.Handle{Format: 1, Data: []byte("job-7f3a")}, status)
}

func runEnded(end resourcev2.RunEnd) resourcev2.RunReport { return resourcev2.Finished(end) }

// observes has the plugin start work at a create, and answer each look with report.
func (r *createRig) observes(report func() (resourcev2.RunReport, error)) {
	r.plug.set(func(p *createPlug) {
		p.create = func(context.Context, resourcev2.WriteRequest) (resourcev2.RunReport, error) {
			return goesOn(resourcev2.RunStatus{}), nil
		}
		p.observe = func(resourcev2.RunRef) (resourcev2.RunReport, error) { return report() }
	})
}

// reports answers each look with a report of its own: the SDK writes into the one that a handler gives it.
func reports(report resourcev2.RunReport) func() (resourcev2.RunReport, error) {
	return func() (resourcev2.RunReport, error) {
		if report.Cannot != nil {
			return resourcev2.RunReport{Cannot: new(*report.Cannot)}, nil
		}
		return report, nil
	}
}

// nextLook lets time go by until the plugin is looked at once more, and says how long that took. It gives up after ten minutes, ten times the longest wait.
func (r *createRig) nextLook() (time.Duration, bool) {
	r.t.Helper()
	was, waited := r.plug.seen(), time.Duration(0)
	for {
		// A look that runs now is given its time, else the clock would end it.
		for tries := 0; tries < 100 || r.clock.looking() && tries < 10_000; tries++ {
			if r.plug.seen() > was {
				return waited, true
			}
			time.Sleep(time.Millisecond)
		}
		if waited >= 10*time.Minute {
			return waited, false
		}
		next := r.clock.next()
		r.clock.advance(next)
		waited += next
	}
}

// lostBegin is a plugin whose answer to a begin is lost on its way.
type lostBegin struct{ *resourceplugin.Client }

func (l lostBegin) Write(ctx context.Context, request resourcev2.WriteRequest) (resourcev2.RunAnswer, error) {
	_, _ = l.Client.Write(ctx, request)
	return resourcev2.RunAnswer{}, errors.New("the connection was cut")
}

func (r *createRig) wrap(with func(*resourceplugin.Client) ResourceProvider) {
	r.ctrl.pluginsMu.Lock()
	defer r.ctrl.pluginsMu.Unlock()
	generation := r.ctrl.plugins[createPlugin]
	client, ok := generation.provider.(*resourceplugin.Client)
	require.True(r.t, ok)
	generation.provider = with(client)
}

func TestALookThatFindsARefusal(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.answers(func() error { return resourcev2.Refuse("INVALID_INPUT", "No such size.", nil) })
	r.wrap(func(client *resourceplugin.Client) ResourceProvider { return lostBegin{client} })
	call := r.call(pressOne, "db-1")
	run := r.made(call)
	r.becomes(run.ID, func(f runs.File) bool { return f.Outcome == "refused" })
	after := r.run(run.ID)
	require.Equal(t, "refused", after.Outcome)
	require.Equal(t, "none", after.Effect)
	require.Equal(t, "No such size.", after.Said)
	require.Equal(t, "refused", r.create(call).Status, "the press answers the refusal")
	require.Equal(t, 1, r.plug.sends())
}

func TestStopCheckingEndsAnOpenRun(t *testing.T) {
	for name, paused := range map[string]bool{"goes on": false, "paused": true} {
		t.Run(name, func(t *testing.T) {
			r := newCreateRig(t, byWrites)
			r.observes(reports(goesOn(resourcev2.RunStatus{})))
			run := r.made(r.call(pressOne, "db-1"))
			if paused {
				_, err := r.ctrl.StopConnection(testInvocationContext(), createPlugin, createConn)
				require.NoError(t, err)
				r.clock.advance(time.Minute)
				r.becomes(run.ID, func(f runs.File) bool { return f.Paused == resourcev2.PausedNotConnected })
			}
			require.Contains(t, r.run(run.ID).Can, "stopChecking")
			stopped := r.do(run.ID, "stopChecking")
			require.False(t, stopped.Open)
			require.Equal(t, "unknown", stopped.Outcome)
			require.Equal(t, "You stopped checking. It may have been created", stopped.Words)
			require.Equal(t, runs.EndedByPerson, r.file(run.ID).EndedBy)
			if paused {
				r.connect()
			}
			r.still()
			_, looked := r.nextLook()
			require.False(t, looked, "no look follows by itself")
			r.observes(reports(runEnded(resourcev2.RunEnd{Outcome: resourcev2.Succeeded, Effect: resourcev2.EffectAll})))
			require.Equal(t, "Created", r.do(run.ID, "check").Words)
		})
	}
}

// What was on its way when a person stopped it is dropped, but for its handle.
func TestAnAnswerOnItsWayDoesNotUndoStopChecking(t *testing.T) {
	r := newCreateRig(t, byWrites)
	looking := holdPlugin(t)
	r.observes(func() (resourcev2.RunReport, error) {
		looking.wait()
		return runEnded(resourcev2.RunEnd{Outcome: resourcev2.Succeeded, Effect: resourcev2.EffectAll}), nil
	})
	run := r.made(r.call(pressOne, "db-1"))
	_, looked := r.nextLook()
	require.True(t, looked)
	<-looking.reached
	r.do(run.ID, "stopChecking")
	looking.release()
	never(t, func() bool { return r.file(run.ID).Outcome == "succeeded" })
	// The next look by a person is after the dropped one.
	require.Eventually(t, func() bool { return r.do(run.ID, "check").Outcome == "succeeded" }, eventually, often)
}

func TestAMissingConnectionEndsNothing(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{})))
	run := r.made(r.call(pressOne, "db-1"))
	r.reboot()
	r.plug.set(func(p *createPlug) { p.listed = nil })
	_, err := r.ctrl.LoadConnections(testInvocationContext(), createPlugin)
	require.NoError(t, err)
	r.clock.advance(10 * time.Second)
	r.becomes(run.ID, func(f runs.File) bool { return f.Paused == resourcev2.PausedNotConnected })
	r.clock.advance(24 * time.Hour)
	require.True(t, r.file(run.ID).Open, "a pause never ends a run")
	require.NoError(t, r.ctrl.RunsRemoved(createPlugin, createConn)())
	f := r.becomes(run.ID, func(f runs.File) bool { return !f.Open })
	require.Equal(t, runs.EndedByRemoved, f.EndedBy)
	require.Equal(t, "Its connection was removed. It may have been created", r.run(run.ID).Words)
}

// A person's removal of the connection is what ends its runs.
func TestARemovedConnectionEndsItsRuns(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{})))
	run := r.made(r.call(pressOne, "db-1"))
	require.NoError(t, r.ctrl.RemoveConnection(testInvocationContext(), createPlugin, createConn))
	f := r.becomes(run.ID, func(f runs.File) bool { return !f.Open })
	require.Equal(t, runs.EndedByRemoved, f.EndedBy)
}

func TestTheHostJoinsLikeTheSDK(t *testing.T) {
	r := newCreateRig(t, byWrites, func(p *createPlug) {
		p.facts.Effects = []resourcev2.SideEffect{{ID: "snap", Does: "creates", Label: "Snapshot", Costs: resourcev2.Yes}}
	})
	snapshot := resourcev2.RunObject{Label: "Snapshot", Change: "created", Effect: "snap"}
	r.plug.set(func(p *createPlug) {
		p.create = func(context.Context, resourcev2.WriteRequest) (resourcev2.RunReport, error) {
			return runEnded(resourcev2.RunEnd{
				Outcome: resourcev2.Succeeded, Effect: resourcev2.EffectAll, Usable: true,
				RunFacts: resourcev2.RunFacts{Objects: []resourcev2.RunObject{snapshot}, Warnings: []string{"It is small."}},
			}), nil
		}
		// A plugin that was started again knows none of it.
		p.observe = func(resourcev2.RunRef) (resourcev2.RunReport, error) {
			return runEnded(resourcev2.RunEnd{Outcome: resourcev2.Failed, Effect: resourcev2.EffectNone, RunFacts: resourcev2.RunFacts{Complete: true}}), nil
		}
	})
	run := r.made(r.call(pressOne, "db-1"))
	require.Equal(t, "succeeded", run.Outcome)
	r.replug()
	r.connect()
	r.do(run.ID, "check")
	f := r.becomes(run.ID, func(f runs.File) bool { return f.Complete })
	require.Equal(t, "succeeded", f.Outcome)
	require.Equal(t, "all", f.Effect)
	require.True(t, f.Usable)
	require.Equal(t, []string{"It is small."}, f.Warnings)
	require.Equal(t, []string{"It is small."}, r.run(run.ID).Warnings, "a page reads them")
	require.Len(t, f.Objects, 1)
	require.Equal(t, "Snapshot", f.Objects[0].Label)
}

func TestAStartedConnectionWakesItsRuns(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{AgainMS: 3_600_000})))
	r.made(r.call(pressOne, "db-1"))
	_, err := r.ctrl.StopConnection(testInvocationContext(), createPlugin, createConn)
	require.NoError(t, err)
	was := r.plug.seen()
	r.connect()
	require.Eventually(t, func() bool { return r.plug.seen() > was }, eventually, often, "the clock did not move: the run would have waited for an hour")
}

func TestFourLooksInTwoMinutes(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(resourcev2.CannotTell()))
	run := r.made(r.call(pressOne, "db-1"))
	// Four quick looks, all by a person.
	for range 4 {
		require.True(t, r.do(run.ID, "check").Open)
	}
	require.GreaterOrEqual(t, r.plug.seen(), 4)
	// Two minutes alone, while the connection cannot be reached.
	quiet := newCreateRig(t, byWrites)
	quiet.observes(reports(resourcev2.CannotTell()))
	alone := quiet.made(quiet.call(pressOne, "db-1"))
	require.True(t, quiet.do(alone.ID, "check").Open)
	quiet.plug.set(func(p *createPlug) { p.placeErr = errors.New("gone") })
	cut := quiet.clock.Now()
	require.Eventually(t, func() bool {
		quiet.clock.advance(5 * time.Second)
		paused := quiet.file(alone.ID).Paused
		return paused != "" && paused != runs.PausedLooking && quiet.clock.Now().Sub(cut) > 3*time.Minute
	}, eventually, often)
	require.True(t, quiet.file(alone.ID).Open)
	// Both end it.
	began := r.clock.Now()
	for range 40 {
		if !r.file(run.ID).Open {
			break
		}
		r.nextLook()
	}
	require.GreaterOrEqual(t, r.clock.Now().Sub(began), 2*time.Minute)
	f := r.file(run.ID)
	require.Equal(t, "unknown", f.Outcome)
	require.Equal(t, runs.EndedByHost, f.EndedBy)
	// With final, one is enough.
	final := newCreateRig(t, byWrites)
	final.observes(reports(resourcev2.RunReport{Cannot: &resourcev2.CannotReport{Final: true}}))
	one := final.made(final.call(pressOne, "db-1"))
	require.Equal(t, "unknown", final.do(one.ID, "check").Outcome)
	require.Equal(t, runs.EndedByHost, final.file(one.ID).EndedBy)
}

func TestTheObserverStartsNoConnection(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{})))
	run := r.made(r.call(pressOne, "db-1"))
	started := r.plug.count(func(p *createPlug) int { return p.starts })
	r.reboot()
	_, looked := r.nextLook()
	require.False(t, looked)
	r.do(run.ID, "check")
	require.Equal(t, "Not connected. It may still be running", r.run(run.ID).Words)
	require.Equal(t, started, r.plug.count(func(p *createPlug) int { return p.starts }))
	require.False(t, r.ctrl.connectionStarted(createPlugin, createConn))
}

// laterConsent is a plugin of a later SDK, whose facts of a create have a member that this host does not know.
type laterConsent struct{ *resourceplugin.Client }

func (l laterConsent) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog, err := l.Client.Catalog(ctx, request)
	for i := range catalog.Types {
		for verb, fact := range catalog.Types[i].Writes {
			var document map[string]any
			if err = json.Unmarshal(fact.Consent, &document); err != nil {
				return catalog, err
			}
			document["later"] = "yes"
			raw, encodeErr := json.Marshal(document)
			if encodeErr != nil {
				return catalog, encodeErr
			}
			fact.Consent = raw
			catalog.Types[i].Writes[verb] = fact
		}
	}
	return catalog, err
}

func TestAConsentFactOfALaterPluginTakesTheCreateAway(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.plug.set(func(p *createPlug) { p.exists = true })
	call := r.call(pressOne, "db-1")
	r.wrap(func(client *resourceplugin.Client) ResourceProvider { return laterConsent{client} })
	answer := r.create(call)
	require.Equal(t, "refused", answer.Status)
	require.Contains(t, answer.Message, "This needs a newer Omniview.")
	require.Zero(t, r.plug.sends())
	require.Empty(t, r.questions())
	target := admittedReadTarget(t, r.ctrl, createPlugin, createConn, createType).Target
	record := canonicalTestRecord(target.Provider, target.Authority, createType, "db-1")
	record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "area", Value: "north"}}
	_, err := r.ctrl.Get(testInvocationContext(), createPlugin, HostGetRequest{TargetID: "one", Request: resourcev2.GetRequest{Route: target.Route, Reference: record.Reference, Representation: "native"}})
	require.NoError(t, err, "the rest of the type still works")
}

func TestAFoundRunOpensAgain(t *testing.T) {
	end := reports(runEnded(resourcev2.RunEnd{Outcome: resourcev2.Succeeded, Effect: resourcev2.EffectAll}))
	onward := reports(goesOn(resourcev2.RunStatus{}))
	unknown := reports(runEnded(resourcev2.RunEnd{Outcome: resourcev2.Unknown, Effect: resourcev2.EffectUnknown}))
	stopped := func(r *createRig, id string) { r.do(id, "stopChecking") }
	removed := func(r *createRig, _ string) { _ = r.ctrl.RunsRemoved(createPlugin, createConn)() }
	for _, test := range []struct {
		name  string
		first func() (resourcev2.RunReport, error)
		ends  func(*createRig, string)
		later func() (resourcev2.RunReport, error)
		open  bool
		words string
	}{
		{"by a person, goes on", onward, stopped, onward, true, "Found again. Creating db-1, 0 s"},
		{"by a person, ends", onward, stopped, end, false, "Created"},
		{"by a removal, goes on", onward, removed, onward, true, "Found again. Creating db-1, 0 s"},
		{"by final, goes on", reports(resourcev2.RunReport{Cannot: &resourcev2.CannotReport{Final: true}}), nil, onward, true, "Found again. Creating db-1, 0 s"},
		{"by the plugin, goes on", unknown, nil, onward, false, ""},
		{"by the plugin, ends", unknown, nil, end, false, "Created"},
		{"any other end, goes on", end, nil, onward, false, "Created"},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := newCreateRig(t, byWrites)
			r.observes(test.first)
			run := r.made(r.call(pressOne, "db-1"))
			if test.ends != nil {
				test.ends(r, run.ID)
			} else {
				r.do(run.ID, "check")
			}
			r.becomes(run.ID, func(f runs.File) bool { return !f.Open })
			r.observes(test.later)
			after := r.do(run.ID, "check")
			require.Equal(t, test.open, after.Open)
			if test.words != "" {
				require.Equal(t, test.words, after.Words)
			} else {
				require.Equal(t, "unknown", after.Outcome)
			}
		})
	}
}

func TestTheHandleIsNowhere(t *testing.T) {
	const handle = "job-7f3a"
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{Waits: []string{"the disk"}})))
	run := r.made(r.call(pressOne, "db-1"))
	require.Equal(t, handle, string(r.file(run.ID).Handle.Data), "the host has it")
	_, looked := r.nextLook()
	require.True(t, looked)
	list, err := r.lane("runs", map[string]any{"route": map[string]any{"connection": createConn}, "type": createType})
	require.NoError(t, err)
	r.mu.Lock()
	events := r.events
	r.mu.Unlock()
	for _, part := range []any{run, r.run(run.ID), list, r.do(run.ID, "check"), r.activity.Snapshot(), r.logs.Records(), events, r.questions()} {
		raw, encodeErr := json.Marshal(part)
		require.NoError(t, encodeErr)
		require.NotContains(t, string(raw), handle)
		require.NotContains(t, string(raw), "am9iLTdmM2") // In base64.
	}
}

// Each run is looked at with the account that it was sent to, and a connection that reaches another one is told as that.
func TestALookAtAnotherAccountIsAPause(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{})))
	run := r.made(r.call(pressOne, "db-1"))
	r.reboot()
	seen := r.plug.seen()
	r.plug.set(func(p *createPlug) { p.place = "account-2" })
	r.connect()
	r.becomes(run.ID, func(f runs.File) bool { return f.Paused == resourcev2.PausedAnotherPlace })
	require.Equal(t, seen, r.plug.seen())
	require.True(t, r.file(run.ID).Open)
}

// A begin that nobody answers for 30 s is looked for, and an answer that comes later still counts.
func TestASlowBeginIsLookedFor(t *testing.T) {
	r := newCreateRig(t, byWrites)
	working := holdPlugin(t)
	r.answers(func() error { working.wait(); return nil })
	answered := make(chan runs.View, 1)
	call := r.call(pressOne, "db-1")
	go func() { answered <- r.made(call) }()
	<-working.reached
	r.clock.advance(5 * time.Second)
	run := <-answered
	r.clock.advance(25 * time.Second)
	// A look follows at once, by which the plugin says that it still works.
	r.becomes(run.ID, func(f runs.File) bool { return f.Paused == "" && f.Heard-f.Began >= 30_000 })
	require.True(t, r.file(run.ID).Open)
	require.Equal(t, 1, r.plug.sends())
	working.release()
	require.Eventually(t, func() bool {
		if r.file(run.ID).Outcome == "succeeded" {
			return true
		}
		r.clock.advance(r.clock.next()) // The next look finds its end.
		return false
	}, eventually, 100*time.Millisecond)
}

// The first looks after a start are not all at once.
func TestAfterAStartTheLooksAreSpread(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{AgainMS: 3_600_000})))
	first, second := r.made(r.call(pressOne, "db-1")), r.made(r.call(pressTwo, "db-2"))
	r.reboot()
	require.Eventually(t, func() bool {
		if r.file(second.ID).Paused == resourcev2.PausedNotConnected {
			first, second = second, first
		}
		return r.file(first.ID).Paused == resourcev2.PausedNotConnected
	}, eventually, often)
	require.Equal(t, runs.PausedRestart, r.file(second.ID).Paused)
	r.clock.advance(4 * time.Second)
	never(t, func() bool { return r.file(second.ID).Paused != runs.PausedRestart })
	r.clock.advance(time.Second)
	r.becomes(second.ID, func(f runs.File) bool { return f.Paused == resourcev2.PausedNotConnected })
	r.connect()
	for _, id := range []string{first.ID, second.ID} {
		r.becomes(id, func(f runs.File) bool { return f.Paused == "" })
	}
}

// A person removes the plugin: nothing can look any more, and what a look needs is not kept.
func TestARemovedPluginEndsItsRuns(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{})))
	run := r.made(r.call(pressOne, "db-1"))
	require.NoError(t, r.ctrl.ForgetRuns(createPlugin))
	f := r.file(run.ID)
	require.False(t, f.Open)
	require.Equal(t, runs.EndedByRemoved, f.EndedBy)
	require.Nil(t, f.Handle)
	require.Equal(t, "Its connection was removed. It may have been created", r.run(run.ID).Words)
}
