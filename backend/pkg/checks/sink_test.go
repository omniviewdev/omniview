package checks_test

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
)

// funcSink runs a function for each transition it is told, and ignores the rest.
type funcSink struct {
	onTransition func(checks.Transition)
}

func (s funcSink) Transition(_ context.Context, transition checks.Transition) {
	s.onTransition(transition)
}

func (funcSink) Quarantined(context.Context, checks.Quarantine) {}

func (funcSink) Released(context.Context, checks.Release) {}

func TestSinkMayCallTheStoreFromItsCalls(t *testing.T) {
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")
	var store *checks.Store
	var seen []checks.TransitionKind
	sink := funcSink{onTransition: func(transition checks.Transition) {
		seen = append(seen, transition.Kind)
		_ = store.Findings(checks.Query{}).Len()
		if transition.Kind == checks.TransitionOpened {
			store.Apply([]checks.Verdict{clearOn(subject, rule)})
		}
	}}
	store = checks.NewStore(t.Context(), memports.NewClock(storeEpoch()), sink)
	t.Cleanup(store.Close)

	store.Apply([]checks.Verdict{fireOn(subject, rule, "sentence one")})
	store.Flush()
	if want := []checks.TransitionKind{checks.TransitionOpened, checks.TransitionCleared}; !slices.Equal(seen, want) {
		t.Fatalf("the sink was told %v, want %v", seen, want)
	}
	if live := store.Findings(checks.Query{}); live.Len() != 0 {
		t.Fatalf("%d findings are live after the sink cleared the only one", live.Len())
	}
}

// gateSink holds its first call until it is let go.
type gateSink struct {
	memports.Sink
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *gateSink) Transition(ctx context.Context, transition checks.Transition) {
	g.once.Do(func() {
		close(g.started)
		<-g.release
	})
	g.Sink.Transition(ctx, transition)
}

func TestSinkThatIsSlowStallsNothingButItsOwnDelivery(t *testing.T) {
	sink := &gateSink{started: make(chan struct{}), release: make(chan struct{})}
	store := checks.NewStore(t.Context(), memports.NewClock(storeEpoch()), sink)
	t.Cleanup(store.Close)
	rule := storeCheck("rule-one")
	const subjects = 50

	store.Apply([]checks.Verdict{fireOn(storeSubject(storeConnection, "subject-0"), rule, "a")})
	<-sink.started
	for i := 1; i < subjects; i++ {
		store.Apply([]checks.Verdict{fireOn(storeSubject(storeConnection, "subject-"+strconv.Itoa(i)), rule, "a")})
	}
	if stats := store.Stats(); stats.Open != subjects || stats.Queued != subjects || stats.Delivering != 1 {
		t.Fatalf("with the sink held: %+v", stats)
	}
	if got := store.Findings(checks.Query{}).Len(); got != subjects {
		t.Fatalf("a held sink stalled the store: %d findings", got)
	}

	close(sink.release)
	store.Flush()
	if stats := store.Stats(); stats.Queued != 0 || stats.Delivering != 0 {
		t.Fatalf("after the sink was let go: %+v", stats)
	}
	told := sink.Transitions()
	if len(told) != subjects {
		t.Fatalf("the sink was told %d transitions, want %d", len(told), subjects)
	}
	for i, transition := range told {
		if want := "subject-" + strconv.Itoa(i); transition.Finding.Key != want {
			t.Fatalf("transition %d is about %s, want %s: delivery is out of order", i, transition.Finding.Key, want)
		}
	}
}

func TestSinkGoroutineRunsOnlyWhileThereIsSomethingToTell(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule-one")
	for round := range 3 {
		subject := storeSubject(storeConnection, "subject-"+strconv.Itoa(round))
		fx.apply(fireOn(subject, rule, "a"))
		fx.store.Flush()
		if stats := fx.store.Stats(); stats.Delivering != 0 || stats.Queued != 0 {
			t.Fatalf("round %d: at rest: %+v", round, stats)
		}
		if got := len(fx.sink.Transitions()); got != round+1 {
			t.Fatalf("round %d: the sink was told %d transitions, want %d", round, got, round+1)
		}
	}
}

func TestSinkOrderHoldsForEachConnectionWhileConnectionsInterleave(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule-one")
	const rounds = 20
	for i := range rounds {
		name := "subject-" + strconv.Itoa(i)
		fx.apply(fireOn(storeSubject("conn-a", name), rule, "a"), fireOn(storeSubject("conn-b", name), rule, "a"))
		fx.apply(clearOn(storeSubject("conn-a", name), rule))
	}
	fx.store.Flush()
	for _, connection := range []string{"conn-a", "conn-b"} {
		var keys []string
		for _, transition := range fx.sink.Transitions() {
			if transition.Finding.Connection == connection {
				keys = append(keys, transition.Finding.Key+"/"+string(transition.Kind))
			}
		}
		wantLen := rounds
		if connection == "conn-a" {
			wantLen = 2 * rounds
		}
		if len(keys) != wantLen {
			t.Fatalf("%s: %d transitions, want %d", connection, len(keys), wantLen)
		}
		if connection == "conn-a" && (keys[0] != "subject-0/opened" || keys[1] != "subject-0/cleared" || keys[2] != "subject-1/opened") {
			t.Fatalf("%s: delivery is out of order: %v", connection, keys[:3])
		}
	}
}

func TestSinkWhenTheContextEndsWhatIsQueuedIsDropped(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	sink := &gateSink{started: make(chan struct{}), release: make(chan struct{})}
	store := checks.NewStore(ctx, memports.NewClock(storeEpoch()), sink)
	t.Cleanup(store.Close)
	rule := storeCheck("rule-one")

	store.Apply([]checks.Verdict{fireOn(storeSubject(storeConnection, "subject-0"), rule, "a")})
	<-sink.started
	for i := 1; i < 5; i++ {
		store.Apply([]checks.Verdict{fireOn(storeSubject(storeConnection, "subject-"+strconv.Itoa(i)), rule, "a")})
	}
	cancel()
	close(sink.release)
	store.Flush()

	if got := len(sink.Transitions()); got != 1 {
		t.Fatalf("the sink was told %d transitions after its context ended, want only the one in flight", got)
	}
	if stats := store.Stats(); stats.Queued != 0 || stats.Delivering != 0 || stats.Open != 5 {
		t.Fatalf("after the context ended: %+v", stats)
	}
}

func TestStoreWithNoSinkTellsNothingAndRunsNothing(t *testing.T) {
	store := checks.NewStore(t.Context(), memports.NewClock(storeEpoch()), nil)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")
	store.Apply([]checks.Verdict{fireOn(subject, rule, "a"), clearOn(subject, rule)})
	if stats := store.Stats(); stats.Resolved != 1 || stats.Queued != 0 || stats.Delivering != 0 {
		t.Fatalf("a store with no sink: %+v", stats)
	}
}

func TestStoreCloseWaitsForWhatIsBeingToldAndTellsNothingAfter(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule-one")
	fx.apply(fireOn(storeSubject(storeConnection, "subject-1"), rule, "a"))
	fx.store.Close()
	if got := len(fx.sink.Transitions()); got != 1 {
		t.Fatalf("the sink was told %d transitions before Close returned, want 1", got)
	}

	fx.apply(fireOn(storeSubject(storeConnection, "subject-2"), rule, "a"))
	fx.store.Flush()
	if stats := fx.store.Stats(); stats.Open != 2 || stats.Delivering != 0 {
		t.Fatalf("after Close: %+v", stats)
	}
	if got := len(fx.sink.Transitions()); got != 1 {
		t.Fatalf("the sink was told %d transitions after Close, want 1", got)
	}
}
