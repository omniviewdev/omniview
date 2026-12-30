package agentcontext

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/agentout/agentouttest"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func valueOf(number float64) *float64 { return &number }

// factsOf is one of everything that a source can say, and canary in every text of it.
func factsOf(canary string) SignalFacts {
	return SignalFacts{
		Values: []SignalValue{
			{Plugin: "fixture-plugin", Connection: "c1", ID: "cpu.usage", Name: "CPU " + canary, Unit: "cores", Value: valueOf(0.25), ObservedAt: stamp().Add(-12 * time.Second)},
			{Plugin: "fixture-plugin", Connection: "c1", ID: "old", Value: valueOf(1), ObservedAt: stamp().Add(-2 * time.Hour)},
			{Plugin: "fixture-plugin", Connection: "c1", ID: "undated", Value: valueOf(2)},
			{Plugin: "fixture-plugin", Connection: "c1", ID: "empty"},
			{Plugin: "fixture-plugin", Connection: "c1", ID: "refused", NotRead: "unsupported"},
		},
		More: 3,
		Events: []SignalEvent{{
			Plugin: "fixture-plugin", At: stamp().Add(-90 * time.Second), Severity: severity.Warning, Reason: "BackOff " + canary,
			Message: "restarting " + canary, Count: 4,
		}},
		MoreEvents: 1, EventsAsked: true,
	}
}

// saying has the rig's sources answer facts.
func (r *rig) saying(facts SignalFacts) {
	r.host.mu.Lock()
	defer r.host.mu.Unlock()
	r.host.facts = func(context.Context, SignalRequest) SignalFacts { return facts }
}

func (r *rig) signalRequests() []SignalRequest {
	r.host.mu.Lock()
	defer r.host.mu.Unlock()
	return append([]SignalRequest(nil), r.host.requests...)
}

func TestASubjectSaysItsSignals(t *testing.T) {
	r := newRig(t)
	r.publish(t, "main", detailOf("widgets", "x"))
	r.saying(factsOf("x"))

	body, tree := r.read(t, newGate())

	signals, err := json.Marshal(at(tree, "subject")["signals"])
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"values":[
			{"signal":"cpu.usage","source":"Lab","name":"CPU x","unit":"cores","value":0.25,"age":"12s"},
			{"signal":"old","source":"Lab","value":1,"age":"2h0m0s"},
			{"signal":"undated","source":"Lab","value":2,"age":"not known"},
			{"signal":"empty","source":"Lab","state":"no data"},
			{"signal":"refused","source":"Lab","state":"not read","why":"unsupported"}
		],
		"moreSignals":3,
		"events":[{"at":"2026-03-01T09:58:30Z","age":"1m30s","severity":"warning","reason":"BackOff x","message":"restarting x","count":4}],
		"moreEvents":1
	}`, string(signals))
	assert.Equal(t, body, string(agentout.RedactJSON([]byte(body))), "no member name reads as a secret")

	asked := r.signalRequests()
	require.Len(t, asked, 1)
	assert.Equal(t, "fixture-plugin", asked[0].Plugin)
	assert.Equal(t, "c1", asked[0].Subject.Route.Connection)
	assert.Equal(t, "id-x", asked[0].Subject.Reference.Address.ID)
	require.NotNil(t, asked[0].Subject.Part, "the part that the page points at")
}

func TestEventsNoneNoDataAndNotReadAreDifferentAndNoSignalSaysNothing(t *testing.T) {
	for _, item := range []struct {
		name  string
		facts SignalFacts
		want  string
	}{
		{"no signal", SignalFacts{}, "null"},
		{"no warning", SignalFacts{EventsAsked: true}, `{"eventsState":"none"}`},
		{"no warning in part", SignalFacts{EventsAsked: true, EventsPartial: true}, `{"eventsState":"none","eventsPartial":true}`},
		{"no data", SignalFacts{EventsAsked: true, EventsNoData: true}, `{"eventsState":"no data"}`},
		{"not read", SignalFacts{EventsAsked: true, EventsNotRead: "deadline"}, `{"eventsState":"not read: deadline"}`},
		{"nothing read", SignalFacts{NotRead: "unavailable"}, `{"notRead":"unavailable"}`},
		{"a source that could not say", SignalFacts{SourcesNotRead: 1}, `{"sourcesNotRead":1}`},
	} {
		r := newRig(t)
		r.publish(t, "main", detailOf("widgets", "x"))
		r.saying(item.facts)

		_, tree := r.read(t, newGate())

		signals, err := json.Marshal(at(tree, "subject")["signals"])
		require.NoError(t, err)
		assert.JSONEq(t, item.want, string(signals), item.name)
	}
}

// Each of these leaves no trace of a signal, and the sources are not asked.
func TestNoSignalsAreAskedOfWhatMayNotBeRead(t *testing.T) {
	for name, deny := range map[string]func(*fakeGate){
		"telemetry off":      func(g *fakeGate) { g.untold["fixture-plugin/c1"] = true },
		"connection blocked": func(g *fakeGate) { g.unseen["fixture-plugin/c1"] = true },
		"resources not read": func(g *fakeGate) { g.unread["fixture-plugin/c1"] = true },
		"plugin off":         func(g *fakeGate) { g.off["fixture-plugin"] = true },
		"sharing off":        func(g *fakeGate) { g.sharing = SharingOff },
	} {
		r := newRig(t)
		r.publish(t, "main", detailOf("widgets", "x"))
		r.saying(factsOf("canary"))
		gate := newGate()
		deny(gate)

		body, _ := r.read(t, gate)

		assert.NotContains(t, body, "signals", name)
		assert.NotContains(t, body, "canary", name)
		assert.Empty(t, r.signalRequests(), name)
	}
	for _, typ := range []string{"gadgets", "sprockets", "undeclared"} {
		r := newRig(t)
		r.publish(t, "main", detailOf(typ, "x"))
		r.saying(factsOf("canary"))

		body, _ := r.read(t, newGate())

		assert.NotContains(t, body, "signals", typ)
		assert.NotContains(t, body, "canary", typ)
		assert.Empty(t, r.signalRequests(), typ)
	}
}

// What a source may be shown of is the telemetry of its own connection, not of the resource's.
func TestEverySourceIsAskedOfItsOwnTelemetry(t *testing.T) {
	r := newRig(t)
	r.publish(t, "main", detailOf("widgets", "x"))
	gate := newGate()
	gate.untold["other-plugin/c1"] = true
	gate.off["switched-off"] = true

	r.read(t, gate)

	asked := r.signalRequests()
	require.Len(t, asked, 1)
	assert.True(t, asked[0].Source("fixture-plugin", "c1"))
	assert.True(t, asked[0].Source("other-plugin", "lent"))
	assert.False(t, asked[0].Source("other-plugin", "c1"))
	assert.False(t, asked[0].Source("switched-off", "c1"))
}

func TestOnlyTheSubjectAndTheFocusSayTheirSignalsAndAWatchReadsNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		record := detailOf("widgets", "x")
		record["focus"] = subjectOf("c1", "widgets", "focused", "")
		record["selection"] = members{"count": 2, "subjects": []any{subjectOf("c1", "widgets", "picked", "")}}
		r.saying(factsOf("x"))
		told := 0
		cancel, err := r.view.Watch(newGate(), "", func() { told++ })
		require.NoError(t, err)
		defer cancel()

		r.publish(t, "main", record)
		synctest.Wait()

		assert.Equal(t, 1, told)
		assert.Empty(t, r.signalRequests(), "neither a publish nor a watch reads a signal")

		_, tree := r.read(t, newGate())

		assert.Len(t, r.signalRequests(), 2)
		assert.Contains(t, at(tree, "focus"), "signals")
		picked, ok := entries(t, tree, "selection", "subjects")[0].(members)
		require.True(t, ok)
		assert.NotContains(t, picked, "signals")
		r.view.Close()
	})
}

func TestTheWordsOfAPluginInSignalsNeedItsContent(t *testing.T) {
	r := newRig(t)
	r.publish(t, "main", detailOf("widgets", "x"))
	r.saying(factsOf("canary"))
	gate := newGate()
	gate.content["fixture-plugin"] = true

	body, _ := r.read(t, gate)

	assert.NotContains(t, body, "canary")
	assert.Contains(t, body, `"signal":"cpu.usage","source":"Lab","unit":"cores","value":0.25`)
	assert.Contains(t, body, `"severity":"warning","count":4`)
}

func TestAPluginThatIsOffForAgentsSaysNothingThroughALentSignal(t *testing.T) {
	r := newRig(t)
	r.publish(t, "main", detailOf("widgets", "x"))
	facts := factsOf("canary")
	facts.Values, facts.Events = facts.Values[:1], nil
	facts.Values[0].By = "lender-plugin"
	r.saying(facts)
	gate := newGate()

	on, _ := r.read(t, gate)
	gate.off["lender-plugin"] = true
	off, _ := r.read(t, gate)

	assert.Contains(t, on, `"by":"lender-plugin"`)
	assert.NotContains(t, off, "lender-plugin")
	assert.NotContains(t, off, "cpu.usage")
}

func TestTheNameOfALentSignalNeedsTheContentOfThePluginThatDefinesIt(t *testing.T) {
	r := newRig(t)
	r.publish(t, "main", detailOf("widgets", "x"))
	facts := factsOf("canary")
	facts.Values, facts.Events = facts.Values[:1], nil
	facts.Values[0].By = "lender-plugin"
	r.saying(facts)
	gate := newGate()

	with, _ := r.read(t, gate)
	gate.content["lender-plugin"] = true
	without, _ := r.read(t, gate)

	assert.Contains(t, with, "canary")
	assert.NotContains(t, without, "canary")
	assert.Contains(t, without, `"signal":"cpu.usage"`)
}

func TestTheTextsOfEventsAreRedactedAndCut(t *testing.T) {
	blob := agentouttest.HelmRelease(strings.Repeat("password: hunter2\n", 8))
	r := newRig(t)
	r.publish(t, "main", detailOf("widgets", "x"))
	r.saying(SignalFacts{EventsAsked: true, Events: []SignalEvent{
		{Plugin: "fixture-plugin", Severity: severity.Error, Message: "release " + blob},
		{Plugin: "fixture-plugin", Severity: severity.Error, Reason: "two\nlines", Message: "password=hunter2-canary " + strings.Repeat("word ", 4000)},
	}})

	body, tree := r.read(t, newGate())

	assert.NotContains(t, body, blob[:40])
	assert.NotContains(t, body, "hunter2")
	event, ok := entries(t, tree, "subject", "signals", "events")[1].(members)
	require.True(t, ok)
	assert.Equal(t, "two lines", event["reason"])
	message, ok := event["message"].(string)
	require.True(t, ok)
	assert.LessOrEqual(t, len(message), maxEventBytes)
	assert.Greater(t, len(message), maxEventBytes-8, "a long message is cut, not left out")
	assert.Equal(t, "not known", event["age"])
}

func TestTheTextOfAnEventStaysInsideTheEnvelope(t *testing.T) {
	for _, item := range agentouttest.Corpus() {
		r := newRig(t)
		r.publish(t, "main", detailOf("widgets", "x"))
		r.saying(SignalFacts{EventsAsked: true, Events: []SignalEvent{
			{Plugin: "fixture-plugin", Severity: severity.Error, Reason: item.Text, Message: item.Text},
		}})

		body, _ := r.read(t, newGate())
		text := Quoted([]byte(body))

		require.LessOrEqual(t, len(body), maxAnswerBytes, item.Name)
		assert.Equal(t, 1, strings.Count(strings.ToLower(text), "<omniview"), item.Name)
		assert.Equal(t, 1, strings.Count(strings.ToLower(text), "</omniview"), item.Name)
		assert.NotContains(t, body, "\n", item.Name)
		assert.Equal(t, body, string(agentout.RedactJSON([]byte(body))), item.Name)
	}
}

// Over the room of a reply the events go before the values, those of the focus first, and both are counted.
func TestSignalsAreCutForRoomAndCounted(t *testing.T) {
	r := newRig(t)
	record := detailOf("widgets", "x")
	record["focus"] = subjectOf("c1", "widgets", "focused", "")
	r.publish(t, "main", record)
	var facts SignalFacts
	facts.EventsAsked = true
	for i := range MaxSignalValues {
		facts.Values = append(facts.Values, SignalValue{Plugin: "fixture-plugin", Connection: "c1", ID: fmt.Sprintf("value.%d", i), Value: valueOf(float64(i))})
	}
	for range MaxSignalEvents {
		facts.Events = append(facts.Events, SignalEvent{Plugin: "fixture-plugin", Severity: severity.Error, Reason: strings.Repeat("r", 4000), Message: strings.Repeat("m", 4000)})
	}
	r.saying(facts)

	whole, tree := r.read(t, newGate())

	assert.LessOrEqual(t, len(whole), maxAnswerBytes)
	listed := len(entries(t, tree, "subject", "signals", "events"))
	if events, ok := at(tree, "focus", "signals")["events"].([]any); ok {
		listed += len(events)
	}
	assert.Equal(t, 2*MaxSignalEvents, listed+number(t, tree, "truncated", "events"))
	assert.Len(t, entries(t, tree, "subject", "signals", "values"), MaxSignalValues, "no value is cut before every event")

	small, tree := r.readOf(t, newGate(), "", roomFor(1200))

	assert.LessOrEqual(t, len(small), 1200)
	assert.Equal(t, 2*MaxSignalEvents, number(t, tree, "truncated", "events"))
	assert.Positive(t, number(t, tree, "truncated", "signals"))
	assert.Contains(t, at(tree, "subject"), "signals", "the subject stays while anything of it can be cut")
}

// What was read for a page is not said when the window shows another by the time that the sources answered, and a call
// that is no longer admitted is answered nothing.
func TestARecordOrACallThatEndsDuringAReadLeavesNoFacts(t *testing.T) {
	r := newRig(t)
	r.publish(t, "main", detailOf("widgets", "x"))
	r.host.facts = func(_ context.Context, request SignalRequest) SignalFacts {
		require.NoError(t, request.Current())
		r.publish(t, "main", detailOf("widgets", "y"))
		require.Error(t, request.Current())
		return factsOf("canary")
	}

	body, _ := r.read(t, newGate())

	assert.NotContains(t, body, "canary")
	assert.Contains(t, body, `"signals":{"notRead":"unavailable"}`)

	// The relay cancels a call whose policy changed.
	ctx, cancel := context.WithCancel(t.Context())
	r.host.facts = func(context.Context, SignalRequest) SignalFacts {
		cancel()
		return factsOf("canary")
	}

	answered, err := r.view.Read(ctx, newGate(), "", roomFor(1<<20))

	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, answered)
}

// A window publishes again for each change of its page. Facts stay while the page and the object on it are the same, and
// those of an object that the window no longer shows are dropped, each on its own.
func TestFactsStayWhileTheWindowShowsTheSameObject(t *testing.T) {
	record := func(change func(members)) members {
		out := detailOf("widgets", "x")
		out["focus"] = subjectOf("c1", "widgets", "focused", "")
		change(out)
		return out
	}
	const gone = `{"notRead":"unavailable"}`
	const kept = `{"eventsState":"none"}`
	for _, item := range []struct {
		name           string
		before, after  func(members)
		subject, focus string
	}{
		{"a new title and an unsaved edit", nil, func(r members) { r["unsaved"] = true; at(r, "page")["title"] = "other" }, kept, kept},
		{"the incarnation arrives", nil, func(r members) { at(r, "subject", "reference")["incarnation"] = "u1" }, kept, kept},
		{
			"the object was made again",
			func(r members) { at(r, "subject", "reference")["incarnation"] = "u1" },
			func(r members) { at(r, "subject", "reference")["incarnation"] = "u2" },
			gone, kept,
		},
		{"another part of it", nil, func(r members) { delete(at(r, "subject"), "part") }, gone, kept},
		{"another focus", nil, func(r members) { r["focus"] = subjectOf("c1", "widgets", "other", "") }, kept, gone},
		{"another page on it", nil, func(r members) { at(r, "page")["kind"] = "graph" }, gone, gone},
	} {
		t.Run(item.name, func(t *testing.T) {
			r := newRig(t)
			before, after := item.before, item.after
			if before == nil {
				before = func(members) {}
			}
			r.publish(t, "main", record(before))
			var once sync.Once
			var published sync.WaitGroup
			published.Add(1)
			r.host.facts = func(context.Context, SignalRequest) SignalFacts {
				once.Do(func() {
					r.publish(t, "main", record(after))
					published.Done()
				})
				published.Wait()
				return SignalFacts{EventsAsked: true}
			}

			_, tree := r.read(t, newGate())

			for member, want := range map[string]string{"subject": item.subject, "focus": item.focus} {
				got, err := json.Marshal(at(tree, member)["signals"])
				require.NoError(t, err)
				assert.JSONEq(t, want, string(got), member)
			}
		})
	}
}

// The sources of the subject and of the focus share one deadline, and a source that does not answer holds nothing else.
func TestTheReadOfSignalsHasOneDeadlineAndHoldsNoLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		record := detailOf("widgets", "x")
		record["focus"] = subjectOf("c1", "widgets", "focused", "")
		r.publish(t, "main", record)
		entered := make(chan struct{}, 2)
		r.host.facts = func(ctx context.Context, _ SignalRequest) SignalFacts {
			entered <- struct{}{}
			<-ctx.Done()
			return SignalFacts{NotRead: "deadline"}
		}
		start := time.Now()
		done := make(chan []byte)
		go func() {
			body, err := r.view.Read(t.Context(), newGate(), "", roomFor(1<<20))
			assert.NoError(t, err)
			done <- body
		}()
		<-entered
		// Another publish and another read go through while the source holds the first.
		r.publish(t, "main", detailOf("gadgets", "y"))
		r.read(t, newGate())

		body := <-done

		assert.Equal(t, signalDeadline, time.Since(start))
		assert.Contains(t, string(body), "notRead")
		r.view.Close()
	})
}
