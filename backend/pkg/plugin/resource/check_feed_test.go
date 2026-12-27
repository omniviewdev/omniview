package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const feedTestType = "group/item"

type feedTestFact string

func (v feedTestFact) Lookup(name string) (resourcev2.FactValue, bool) {
	return resourcev2.StringFact(string(v)), name == "state"
}

func feedTestSubject(c checks.Connection, key string, version uint64) checks.Subject {
	return checks.Subject{
		Connection: c.ID, Provider: c.Provider, Type: feedTestType, Key: key, Version: version, Facts: feedTestFact("failed"),
		Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: c.Provider, Type: feedTestType, ID: key}},
	}
}

type feedTestSink struct {
	events []string
	onList func()
}

func (s *feedTestSink) record(event, typ string, subjects []checks.Subject) {
	var entry strings.Builder
	entry.WriteString(event)
	entry.WriteByte(' ')
	entry.WriteString(typ)
	for i := range subjects {
		entry.WriteByte(' ')
		entry.WriteString(subjects[i].Key)
		entry.WriteByte(':')
		entry.WriteString(strconv.FormatUint(subjects[i].Version, 10))
	}
	s.events = append(s.events, entry.String())
}

func (s *feedTestSink) Snapshot(typ string, subjects []checks.Subject) {
	s.record("list", typ, subjects)
	if s.onList != nil {
		s.onList()
	}
}

func (s *feedTestSink) Upsert(typ string, subjects []checks.Subject) { s.record("put", typ, subjects) }
func (s *feedTestSink) Remove(typ string, keys []string) {
	s.events = append(s.events, "gone "+typ+" "+strings.Join(keys, " "))
}
func (s *feedTestSink) Partial(typ string, subjects []checks.Subject) {
	s.record("part", typ, subjects)
}
func (s *feedTestSink) Reset(typ string)  { s.record("reset", typ, nil) }
func (s *feedTestSink) Schema(typ string) { s.record("schema", typ, nil) }

func (s *feedTestSink) want(t *testing.T, expected ...string) {
	t.Helper()
	if !slices.Equal(s.events, expected) {
		t.Fatalf("deliveries = %q, want %q", s.events, expected)
	}
}

func feedWants(types ...string) []checks.Want {
	wants := make([]checks.Want, len(types))
	for i, typ := range types {
		wants[i] = checks.Want{Type: typ, Body: false}
	}
	return wants
}

func observeFeedTest(t *testing.T, f *checkFeed, c checks.Connection, types []string, sink checks.InputSink) func() {
	t.Helper()
	stop, err := f.Observe(t.Context(), c, feedWants(types...), sink)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return stop
}

// feedWriter is the writer that the population of a type has, claimed when it has none.
func feedWriter(f *checkFeed, connection checks.Connection, typ string) *checkWriter {
	p := f.population(connection, typ)
	if p == nil {
		return f.claim(connection, typ, nil)
	}
	p.send.Lock()
	defer p.send.Unlock()
	return &checkWriter{feed: f, connection: connection, population: p, turn: p.turn, stands: nil}
}

// feedWanted says a live observation of the connection wants the type.
func feedWanted(f *checkFeed, connection checks.Connection, typ string) bool {
	return slices.ContainsFunc(f.patterns(connection), func(pattern string) bool { return checkPatternMatches(pattern, typ) })
}

func TestGraphCheckFeedTargetHandoff(t *testing.T) {
	c := checks.Connection{ID: "route", Provider: "provider"}
	f := newCheckFeed()
	var demand []bool
	f.onDemand = func(connection checks.Connection) {
		demand = append(demand, feedWanted(f, connection, feedTestType))
	}
	rows := []checks.Subject{feedTestSubject(c, "b", 1), feedTestSubject(c, "a", 1)}
	feedWriter(f, c, feedTestType).snapshot(rows)
	first, next := new(feedTestSink), new(feedTestSink)
	patterns := []string{"group/*", feedTestType}
	stop := observeFeedTest(t, f, c, patterns, first)
	patterns[0], patterns[1] = "*", "other"
	if feedWanted(f, c, "groups/item") || !feedWanted(f, c, "group/other") {
		t.Fatal("a prefix target did not keep its segment boundary")
	}
	feedWriter(f, c, feedTestType).upsert(rows)
	// The population lasts as long as it is written, so an observer that comes later hears what it holds.
	first.want(t, "list group/item a:1 b:1", "put group/item a:1 b:1")
	feedWriter(f, c, feedTestType).snapshot(rows)
	rows[0] = feedTestSubject(c, "a", 2)
	feedWriter(f, c, feedTestType).upsert(rows[:1])
	clear(rows)
	stopNext := observeFeedTest(t, f, c, []string{feedTestType}, next)
	stop()
	stop()
	feedWriter(f, c, feedTestType).remove([]string{"b"})
	first.want(t, "list group/item a:1 b:1", "put group/item a:1 b:1", "list group/item a:1 b:1", "put group/item a:2")
	next.want(t, "list group/item a:2 b:1", "gone group/item b")
	if row, ok := f.lookup(c, feedTestType, "a"); !ok || row.Version != 2 {
		t.Fatalf("latest a = %d, %t", row.Version, ok)
	}
	if _, ok := f.lookup(c, feedTestType, "b"); ok {
		t.Fatal("removed b still visible")
	}
	stopNext()
	if _, ok := f.lookup(c, feedTestType, "a"); ok || feedWanted(f, c, feedTestType) {
		t.Fatal("a population that nothing wants is still read")
	}
	if len(demand) == 0 || !demand[0] || demand[len(demand)-1] {
		t.Fatalf("source did not see demand start and end: %v", demand)
	}
	later := new(feedTestSink)
	observeFeedTest(t, f, c, []string{"*"}, later)
	feedWriter(f, c, feedTestType).remove([]string{"a"})
	later.want(t, "list group/item a:2", "gone group/item a")
	f.retire(c, feedTestType)
	later.want(t, "list group/item a:2", "gone group/item a", "reset group/item")
	if _, ok := f.lookup(c, feedTestType, "a"); ok {
		t.Fatal("a population that was retired is still held")
	}
}

func TestGraphCheckFeedReplayIncludesPendingTypeChanges(t *testing.T) {
	c := checks.Connection{ID: "route", Provider: "provider"}
	f := newCheckFeed()
	observeFeedTest(t, f, c, []string{"group/*"}, new(feedTestSink))
	feedWriter(f, c, feedTestType).snapshot([]checks.Subject{feedTestSubject(c, "a", 1)})
	later := feedTestSubject(c, "b", 1)
	later.Type, later.Reference.Address.Type = "group/later", "group/later"
	feedWriter(f, c, later.Type).snapshot([]checks.Subject{later})
	next := new(feedTestSink)
	next.onList = func() {
		next.onList = nil
		// This type has not replayed yet. Its first delivery must include this
		// change, without an upsert before (or repeated after) the snapshot.
		later.Version++
		feedWriter(f, c, later.Type).upsert([]checks.Subject{later})
	}
	observeFeedTest(t, f, c, []string{"*"}, next)
	next.want(t, "list group/item a:1", "list group/later b:2")
}

// A type that has lost its place says so to an observation as it joins: that is where its delivery of the type starts.
func TestGraphCheckFeedJoinOfAnUnlistedTypeSaysSo(t *testing.T) {
	c := checks.Connection{ID: "route", Provider: "provider"}
	f := newCheckFeed()
	observeFeedTest(t, f, c, []string{"*"}, new(feedTestSink))
	feedWriter(f, c, feedTestType).snapshot([]checks.Subject{feedTestSubject(c, "a", 1)})
	feedWriter(f, c, feedTestType).reset()
	next := new(feedTestSink)
	observeFeedTest(t, f, c, []string{"*"}, next)
	next.want(t, "reset group/item")
}

// The engine mutes the observation that a new one takes over from with the new one's first delivery of a type: the new
// one is told first, so that a type listed during the handover is passed over once.
func TestCheckFeedTellsTheNewestObservationFirst(t *testing.T) {
	c := checks.Connection{ID: "c", Provider: "p"}
	f := newCheckFeed()
	var order []string
	observeFeedTest(t, f, c, []string{feedTestType}, &feedTestSink{onList: func() { order = append(order, "old") }})
	observeFeedTest(t, f, c, []string{feedTestType}, &feedTestSink{onList: func() { order = append(order, "new") }})

	feedWriter(f, c, feedTestType).snapshot([]checks.Subject{feedTestSubject(c, "a", 1)})

	if !slices.Equal(order, []string{"new", "old"}) {
		t.Fatalf("delivery order = %q", order)
	}
}

func TestCheckFeedDropsWhatAnEarlierWriterWrites(t *testing.T) {
	c := checks.Connection{ID: "c", Provider: "p"}
	f := newCheckFeed()
	sink := new(feedTestSink)
	observeFeedTest(t, f, c, []string{feedTestType}, sink)
	earlier := f.claim(c, feedTestType, nil)
	later := f.claim(c, feedTestType, nil)
	later.snapshot([]checks.Subject{feedTestSubject(c, "a", 1)})

	earlier.upsert([]checks.Subject{feedTestSubject(c, "b", 1)})
	earlier.reset()

	sink.want(t, "list group/item a:1")
}

func TestGraphCheckFeedRejectsMixedPopulation(t *testing.T) {
	c := checks.Connection{ID: "route", Provider: "provider"}
	f := newCheckFeed()
	sink := new(feedTestSink)
	observeFeedTest(t, f, c, []string{"*"}, sink)
	a := feedTestSubject(c, "a", 1)
	feedWriter(f, c, feedTestType).snapshot([]checks.Subject{a})
	foreign := feedTestSubject(checks.Connection{ID: "other", Provider: c.Provider}, "b", 1)
	feedWriter(f, c, feedTestType).snapshot([]checks.Subject{a, foreign})
	sink.want(t, "list group/item a:1", "reset group/item")
	if _, held := f.lookup(c, feedTestType, "a"); held {
		t.Fatal("an incomplete listing left the previous population current")
	}
}

func TestGraphCheckFeedOrdersReplayBeforeChanges(t *testing.T) {
	c := checks.Connection{ID: "route", Provider: "provider"}
	f := newCheckFeed()
	observeFeedTest(t, f, c, []string{"*"}, new(feedTestSink))
	feedWriter(f, c, feedTestType).snapshot([]checks.Subject{feedTestSubject(c, "a", 1)})
	entered, release := make(chan struct{}), make(chan struct{})
	next := &feedTestSink{onList: func() {
		close(entered)
		<-release
	}}
	registered := make(chan error, 1)
	go func() {
		stop, err := f.Observe(t.Context(), c, feedWants(feedTestType), next)
		if err == nil {
			t.Cleanup(stop)
		}
		registered <- err
	}()
	<-entered
	changed := make(chan struct{})
	go func() {
		feedWriter(f, c, feedTestType).upsert([]checks.Subject{feedTestSubject(c, "a", 2)})
		close(changed)
	}()
	// The replay must not block another provider on the same route, or another route of this provider.
	for _, other := range []checks.Connection{{ID: c.ID, Provider: "other"}, {ID: "other", Provider: c.Provider}} {
		sink := new(feedTestSink)
		observeFeedTest(t, f, other, []string{"*"}, sink)
		feedWriter(f, other, feedTestType).snapshot([]checks.Subject{feedTestSubject(other, "b", 1)})
		sink.want(t, "list group/item b:1")
	}
	close(release)
	if err := <-registered; err != nil {
		t.Fatal(err)
	}
	<-changed
	next.want(t, "list group/item a:1", "put group/item a:2")
}

func TestGraphCheckFeedCancellationAndStop(t *testing.T) {
	c := checks.Connection{ID: "route", Provider: "provider"}
	f := newCheckFeed()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	sink := &feedTestSink{onList: func() {
		close(entered)
		<-release
	}}
	stop, err := f.Observe(ctx, c, feedWants("*"), sink)
	if err != nil {
		t.Fatal(err)
	}
	listed := make(chan struct{})
	go func() {
		feedWriter(f, c, feedTestType).snapshot([]checks.Subject{feedTestSubject(c, "a", 1)})
		close(listed)
	}()
	<-entered
	cancel()
	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()
	close(release)
	<-listed
	<-stopped
	feedWriter(f, c, feedTestType).upsert([]checks.Subject{feedTestSubject(c, "a", 2)})
	feedWriter(f, c, feedTestType).reset()
	feedWriter(f, c, feedTestType).snapshot(nil)
	if _, observeErr := f.Observe(ctx, c, feedWants("*"), sink); !errors.Is(observeErr, context.Canceled) {
		t.Fatalf("canceled Observe = %v", observeErr)
	}
	if feedWanted(f, c, feedTestType) {
		t.Fatal("canceled observation kept demand alive")
	}
	sink.want(t, "list group/item a:1")
}

func TestGraphCheckFeedScan(t *testing.T) {
	c := checks.Connection{ID: "route", Provider: "provider"}
	f := newCheckFeed()
	stop := observeFeedTest(t, f, c, []string{"*"}, new(feedTestSink))
	rows := make([]checks.Subject, graphCheckBatch+1)
	for i := range rows {
		rows[i] = feedTestSubject(c, fmt.Sprintf("k%05d", i), 1)
	}
	feedWriter(f, c, feedTestType).snapshot(rows)
	feedWriter(f, c, feedTestType).remove([]string{rows[0].Key})
	feedWriter(f, c, feedTestType).upsert([]checks.Subject{feedTestSubject(c, "a", 2)})
	var seen []string
	err := f.Subjects(t.Context(), c, feedTestType, func(batch []checks.Subject) bool {
		if len(batch) > graphCheckBatch || cap(batch) != len(batch) {
			t.Fatalf("unbounded batch: len %d cap %d", len(batch), cap(batch))
		}
		for i := range batch {
			seen = append(seen, batch[i].Key)
		}
		return true
	})
	if err != nil || len(seen) != len(rows) || seen[0] != "a" || !slices.IsSorted(seen) || slices.Contains(seen, rows[0].Key) {
		t.Fatalf("scan = %v, %v", seen, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	scanErr := f.Subjects(ctx, c, feedTestType, func([]checks.Subject) bool {
		calls++
		cancel()
		return true
	})
	if calls != 1 || !errors.Is(scanErr, context.Canceled) {
		t.Fatalf("canceled scan: %d visits, %v", calls, scanErr)
	}
	calls = 0
	stopErr := f.Subjects(t.Context(), c, feedTestType, func([]checks.Subject) bool {
		calls++
		return false
	})
	if calls != 1 || stopErr != nil {
		t.Fatalf("early stop: %d visits, %v", calls, stopErr)
	}
	calls = 0
	retiredErr := f.Subjects(t.Context(), c, feedTestType, func([]checks.Subject) bool {
		calls++
		stop()
		return true
	})
	if calls != 1 || !errors.Is(retiredErr, errGraphCheckUnlisted) {
		t.Fatalf("retired population: %d visits, %v", calls, retiredErr)
	}
}

func TestGraphCheckFeedRelistBarrier(t *testing.T) {
	c := checks.Connection{ID: "route", Provider: "provider"}
	f := newCheckFeed()
	engine := checks.New(t.Context(), checks.Ports{
		Inputs: f, Settings: memports.NewSettings(), Clock: memports.NewClock(time.Unix(0, 0)), Redactor: memports.NewRedactor(),
	}, checks.Options{})
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
	})
	pack := check.Pack{Schema: check.PackSchema, Checks: []check.Check{{
		ID: "owner/failed", Version: "1.0.0", Title: "Item failed", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: c.Provider, Type: feedTestType},
		When: `self.facts.state == "failed"`, Message: "Item failed",
	}}}
	if errs := engine.LoadPacks("owner", []check.Pack{pack}); len(errs) > 0 {
		t.Fatal(errs)
	}
	// The host says whose a connection is before the engine watches it: a feed lends nothing of one that it was not told of.
	f.owned(c, "owner")
	if err := engine.Observe(c); err != nil {
		t.Fatal(err)
	}
	query := checks.Query{Connection: c.ID}
	rows := []checks.Subject{feedTestSubject(c, "a", 1)}
	feedWriter(f, c, feedTestType).snapshot(rows)
	if got := engine.Findings(query); got.Len() != 1 || got.At(0).IsStale() {
		t.Fatal("the engine missed the initial finding")
	}
	feedWriter(f, c, feedTestType).reset()
	feedWriter(f, c, feedTestType).upsert([]checks.Subject{feedTestSubject(c, "b", 1)})
	feedWriter(f, c, feedTestType).remove([]string{"a"})
	if _, held := f.lookup(c, feedTestType, "a"); held {
		t.Fatal("lookup returned a subject from before the reset")
	}
	if err := f.Subjects(t.Context(), c, feedTestType, func([]checks.Subject) bool {
		t.Fatal("a scan saw subjects from before the relist")
		return false
	}); err == nil {
		t.Fatal("the engine could count an unavailable scan as complete")
	}
	if got := engine.Findings(query); got.Len() != 1 || got.At(0).Key != "a" || !got.At(0).IsStale() {
		t.Fatal("deltas confirmed or resolved a stale verdict without a whole listing")
	}
	feedWriter(f, c, feedTestType).snapshot(rows)
	if got := engine.Findings(query); got.Len() != 1 || got.At(0).IsStale() {
		t.Fatal("an unchanged member was not confirmed by a complete relist")
	}
	feedWriter(f, c, feedTestType).snapshot(nil)
	if got := engine.Findings(query); got.Len() != 0 {
		t.Fatal("a complete empty listing did not resolve the finding")
	}
}
