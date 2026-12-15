package mcprelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

// waitUntil waits for something that another goroutine does and that nothing signals. It spins on the condition; only a hang
// ends it any other way.
func waitUntil(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(eventTimeout)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
		runtime.Gosched()
	}
}

// held is how many subscriptions, URIs and sessions the relay's table holds.
func (f *subscriptionsFixture) held() (int, int, int) {
	f.relay.subs.mu.Lock()
	defer f.relay.subs.mu.Unlock()
	return f.relay.subs.total, len(f.relay.subs.byURI), len(f.relay.subs.bySession)
}

// stopped waits for the provider's functions that the relay calls to end watches, and says how many watches are still live.
func (f *subscriptionsFixture) stopped() int {
	f.relay.subs.cancelling.Wait()
	return f.watched.liveWatches()
}

func TestSubscriptionsFirstChangeAfterAQuietIntervalIsToldAtOnce(t *testing.T) {
	f := newTableFixture(t, nil)
	watch, added, err := f.subscribe(t, f.session(t), "omniview://context/a")
	require.NoError(t, err)
	require.True(t, added)
	require.Zero(t, f.clock.Started(), "a subscription arms no timer")

	watch.updated()
	require.Equal(t, "omniview://context/a", f.next(t))
	require.Zero(t, f.clock.Started(), "the first change waits for nothing")

	f.clock.Advance(resourceUpdateInterval)
	watch.updated()
	require.Equal(t, "omniview://context/a", f.next(t), "a change after a quiet interval is told at once as well")
	require.Zero(t, f.clock.Started())
	require.Zero(t, f.sentCount())
}

func TestSubscriptionsChangesInsideTheIntervalAreOneSendWhenItEnds(t *testing.T) {
	f := newTableFixture(t, nil)
	watch, _, err := f.subscribe(t, f.session(t), "omniview://context/a")
	require.NoError(t, err)
	watch.updated()
	f.next(t)

	var flood sync.WaitGroup
	for range 8 {
		flood.Go(func() {
			for range 1000 {
				watch.updated()
			}
		})
	}
	flood.Wait()
	require.Equal(t, 1, f.clock.Armed(), "a flood arms one timer")
	require.Equal(t, 1, f.clock.Started())
	require.Zero(t, f.sentCount())

	f.clock.Advance(resourceUpdateInterval - time.Nanosecond)
	require.Zero(t, f.sentCount(), "nothing is told before the interval ends")
	f.clock.Advance(time.Nanosecond)
	require.Equal(t, "omniview://context/a", f.next(t))
	require.Zero(t, f.sentCount(), "the changes of the interval are one send")
	require.Zero(t, f.clock.Armed(), "no timer is left once the change is told")
}

func TestSubscriptionsTheIntervalRunsFromTheLastSend(t *testing.T) {
	f := newTableFixture(t, nil)
	watch, _, err := f.subscribe(t, f.session(t), "omniview://context/a")
	require.NoError(t, err)
	watch.updated()
	f.next(t)

	f.clock.Advance(400 * time.Millisecond)
	watch.updated()
	f.clock.Advance(599 * time.Millisecond)
	require.Zero(t, f.sentCount())
	f.clock.Advance(time.Millisecond)
	f.next(t)

	f.clock.Advance(300 * time.Millisecond)
	watch.updated()
	require.Equal(t, 1, f.clock.Armed(), "the interval that is left is the one that the last send started")
	f.clock.Advance(699 * time.Millisecond)
	require.Zero(t, f.sentCount())
	f.clock.Advance(time.Millisecond)
	f.next(t)
	require.Zero(t, f.clock.Armed())
}

func TestSubscriptionsNothingChangedNothingIsSentAndNoTimerRuns(t *testing.T) {
	f := newTableFixture(t, nil)
	_, _, err := f.subscribe(t, f.session(t), "omniview://context/a")
	require.NoError(t, err)
	f.clock.Advance(time.Hour)
	require.Zero(t, f.sentCount())
	require.Zero(t, f.clock.Started(), "a subscription that nothing changes arms no timer, whatever the time")
}

func TestSubscriptionsSessionsOfOneURIShareOneWatchAndOneTimer(t *testing.T) {
	f := newTableFixture(t, nil)
	const uri = "omniview://context/a"
	sessions := []*tableSession{f.session(t), f.session(t), f.session(t)}
	first, added, err := f.subscribe(t, sessions[0], uri)
	require.NoError(t, err)
	require.True(t, added)
	for _, s := range sessions[1:] {
		joined, joinedAdded, joinErr := f.subscribe(t, s, uri)
		require.NoError(t, joinErr)
		require.True(t, joinedAdded)
		require.False(t, joined.wasStarted(), "the provider is asked to watch a URI once")
	}
	_, again, err := f.subscribe(t, sessions[0], uri)
	require.NoError(t, err)
	require.False(t, again, "a session that subscribes again holds one subscription")
	total, uris, held := f.held()
	require.Equal(t, [3]int{3, 1, 3}, [3]int{total, uris, held})

	first.updated()
	f.next(t)
	for range 5 {
		first.updated()
	}
	require.Equal(t, 1, f.clock.Armed(), "three sessions cost one timer")

	f.table.leave(sessions[0].server, uri)
	f.table.leave(sessions[1].server, uri)
	f.table.cancelling.Wait()
	require.False(t, first.isStopped(), "the watch stays while a session holds the URI")
	require.Equal(t, 1, f.clock.Armed())
	f.table.leave(sessions[2].server, uri)
	first.waitStopped(t)
	require.Zero(t, f.clock.Armed(), "the timer ends with the entry")
	f.clock.Advance(time.Hour)
	require.Zero(t, f.sentCount(), "a change that waited is not told once nobody holds the URI")
	total, uris, held = f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, held})
}

func TestSubscriptionsAChangeAfterTheWatchEndedIsIgnored(t *testing.T) {
	f := newTableFixture(t, nil)
	s := f.session(t)
	watch, _, err := f.subscribe(t, s, "omniview://context/a")
	require.NoError(t, err)
	watch.updated()
	f.next(t)
	f.table.leave(s.server, "omniview://context/a")
	watch.waitStopped(t)
	started := f.clock.Started()
	watch.updated() // A provider that kept the function that it was given.
	require.Equal(t, started, f.clock.Started(), "a watch that ended arms no timer")
	require.Zero(t, f.sentCount())
}

func TestSubscriptionsASlowClientHoldsUpOneURIAtOneSend(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 8)
	var inFlight, most atomic.Int32
	f := newTableFixture(t, func(string) {
		now := inFlight.Add(1)
		for {
			seen := most.Load()
			if now <= seen || most.CompareAndSwap(seen, now) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		inFlight.Add(-1)
	})
	watch, _, err := f.subscribe(t, f.session(t), "omniview://context/a")
	require.NoError(t, err)
	watch.updated()
	<-entered
	watch.updated()
	f.clock.Advance(resourceUpdateInterval) // The interval ends while the send still runs: one more is owed to it.
	require.EqualValues(t, 1, inFlight.Load())
	close(release)
	f.next(t)
	f.next(t)
	require.Zero(t, f.sentCount())
	require.EqualValues(t, 1, most.Load(), "a URI has one send at a time, whatever the changes and the time")
}

func TestSubscriptionsAreBoundedForASessionAndForTheRelay(t *testing.T) {
	f := newTableFixture(t, nil)
	s := f.session(t)
	for i := range maxSessionSubscriptions {
		_, added, err := f.subscribe(t, s, fmt.Sprintf("omniview://context/%d", i))
		require.NoError(t, err)
		require.True(t, added)
	}
	_, added, err := f.subscribe(t, s, "omniview://context/over")
	require.ErrorIs(t, err, errSubscriptionLimit)
	require.False(t, added)
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{maxSessionSubscriptions, maxSessionSubscriptions, 1}, [3]int{total, uris, sessions}, "the subscription that is refused leaves nothing")
	_, added, err = f.subscribe(t, s, "omniview://context/0")
	require.NoError(t, err)
	require.False(t, added, "a subscription that is held again costs no room")
	f.table.leave(s.server, "omniview://context/0")
	_, added, err = f.subscribe(t, s, "omniview://context/over")
	require.NoError(t, err)
	require.True(t, added, "a subscription that is given up makes room")

	for j := range maxSubscriptions/maxSessionSubscriptions - 1 {
		other := f.session(t)
		for i := range maxSessionSubscriptions {
			_, _, err = f.subscribe(t, other, fmt.Sprintf("omniview://context/%d-%d", j, i))
			require.NoError(t, err)
		}
	}
	total, _, _ = f.held()
	require.Equal(t, maxSubscriptions, total)
	_, _, sessionsBefore := f.held()
	_, added, err = f.subscribe(t, f.session(t), "omniview://context/everything")
	require.ErrorIs(t, err, errSubscriptionLimit, "the relay holds no more subscriptions than its bound, whoever asks")
	require.False(t, added)
	total, _, sessions = f.held()
	require.Equal(t, [2]int{maxSubscriptions, sessionsBefore}, [2]int{total, sessions})
}

func TestSubscriptionsAWatchThatStartsOrFailsIsTheOutcomeOfEverySessionThatJoinedIt(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprintf("fails=%v", fails), func(t *testing.T) {
			f := newTableFixture(t, nil)
			const uri = "omniview://context/a"
			first, second := f.session(t), f.session(t)
			starter := newRecordedWatch(uri)
			starter.block = make(chan struct{})
			if fails {
				starter.err = errors.New("the watch failed")
			}
			var firstErr, joinErr error
			var done sync.WaitGroup
			done.Go(func() { _, firstErr = f.table.subscribe(t.Context(), first.server, first.owner, uri, starter.start) })
			<-starter.begun
			joined := newRecordedWatch(uri)
			done.Go(func() { _, joinErr = f.table.subscribe(t.Context(), second.server, second.owner, uri, joined.start) })
			waitUntil(t, "the second session joined", func() bool { total, _, _ := f.held(); return total == 2 })
			close(starter.block)
			done.Wait()
			require.False(t, joined.wasStarted())
			total, uris, sessions := f.held()
			if fails {
				require.ErrorIs(t, firstErr, starter.err)
				require.ErrorIs(t, joinErr, starter.err)
				require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions}, "a watch that fails leaves no entry and no subscription")
				return
			}
			require.NoError(t, firstErr)
			require.NoError(t, joinErr)
			require.Equal(t, [3]int{2, 1, 2}, [3]int{total, uris, sessions})
		})
	}
}

func TestSubscriptionsAJoinerThatCannotWaitGivesUpOnlyItsOwn(t *testing.T) {
	f := newTableFixture(t, nil)
	const uri = "omniview://context/a"
	first, second := f.session(t), f.session(t)
	starter := newRecordedWatch(uri)
	starter.block = make(chan struct{})
	var firstErr error
	var done sync.WaitGroup
	done.Go(func() { _, firstErr = f.table.subscribe(t.Context(), first.server, first.owner, uri, starter.start) })
	<-starter.begun
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := f.table.subscribe(gone, second.server, second.owner, uri, newRecordedWatch(uri).start)
	require.ErrorIs(t, err, context.Canceled)
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, uris, sessions}, "the joiner that gave up holds nothing and the starter still holds its own")
	close(starter.block)
	done.Wait()
	require.NoError(t, firstErr)
}

func TestSubscriptionsASessionThatEndsLeavesNothing(t *testing.T) {
	f := newTableFixture(t, nil)
	const shared, own = "omniview://context/shared", "omniview://context/own"
	first, second := f.session(t), f.session(t)
	sharedWatch, _, err := f.subscribe(t, first, shared)
	require.NoError(t, err)
	_, _, err = f.subscribe(t, second, shared)
	require.NoError(t, err)
	ownWatch, _, err := f.subscribe(t, first, own)
	require.NoError(t, err)

	first.end()
	ownWatch.waitStopped(t)
	require.False(t, sharedWatch.isStopped(), "the watch stays while another session holds the URI")
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, uris, sessions})
	second.end()
	sharedWatch.waitStopped(t)
	total, uris, sessions = f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions}, "the sessions that ended hold nothing")
}

func TestSubscriptionsRevalidateEndsWhatAReadWouldRefuse(t *testing.T) {
	f := newTableFixture(t, nil)
	s := f.session(t)
	const kept, hidden, gone = "omniview://plugins/other-plugin/doc", "omniview://plugins/fixture-plugin/doc", "omniview://plugins/never-existed/doc"
	lists := providerLists{exact: map[string]string{kept: otherPlugin, hidden: fixturePlugin}}
	cfg := DefaultConfig("token")
	cfg.PluginEnabled = map[string]bool{fixturePlugin: false}
	watches := map[string]*recordedWatch{}
	for _, uri := range []string{kept, hidden, gone} {
		watch, _, err := f.subscribe(t, s, uri)
		require.NoError(t, err)
		watches[uri] = watch
	}
	f.clock.Advance(0)
	watches[hidden].updated()
	f.next(t)
	watches[hidden].updated() // Arms the timer of the entry that is about to end.
	require.Equal(t, 1, f.clock.Armed())

	f.table.revalidate(&lists, &cfg)
	watches[hidden].waitStopped(t)
	watches[gone].waitStopped(t)
	f.table.cancelling.Wait()
	require.False(t, watches[kept].isStopped())
	require.Zero(t, f.clock.Armed(), "the timer of an entry that ends is stopped")
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, uris, sessions})
}

func TestSubscriptionsAnEntryThatEndsWhileItsWatchStartsIsStoppedByTheCallThatStartedIt(t *testing.T) {
	f := newTableFixture(t, nil)
	const uri = "omniview://plugins/fixture-plugin/doc"
	s := f.session(t)
	watch := newRecordedWatch(uri)
	watch.block = make(chan struct{})
	var err error
	var done sync.WaitGroup
	done.Go(func() { _, err = f.table.subscribe(t.Context(), s.server, s.owner, uri, watch.start) })
	<-watch.begun
	cfg := DefaultConfig("token")
	cfg.PluginEnabled = map[string]bool{fixturePlugin: false}
	f.table.revalidate(&providerLists{exact: map[string]string{uri: fixturePlugin}}, &cfg)
	close(watch.block)
	done.Wait()
	require.ErrorIs(t, err, errAuthority)
	watch.waitStopped(t)
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})
}

func TestSubscriptionsAWatchThatCallsUpdatedWhileItStartsIsNotAJam(t *testing.T) {
	f := newTableFixture(t, nil)
	s := f.session(t)
	added, err := f.table.subscribe(t.Context(), s.server, s.owner, "omniview://context/a", func(_ context.Context, updated func()) (func(), error) {
		updated()
		updated()
		return func() {}, nil
	})
	require.NoError(t, err)
	require.True(t, added)
	require.Equal(t, "omniview://context/a", f.next(t))
	require.Equal(t, 1, f.clock.Armed())
}

func TestSubscriptionsCloseEndsEveryWatchAndEveryTimer(t *testing.T) {
	f := newTableFixture(t, nil)
	first, second := f.session(t), f.session(t)
	var watches []*recordedWatch
	for i, s := range []*tableSession{first, first, second} {
		watch, _, err := f.subscribe(t, s, fmt.Sprintf("omniview://context/%d", i))
		require.NoError(t, err)
		watch.updated()
		f.next(t)
		watch.updated()
		watches = append(watches, watch)
	}
	require.Equal(t, 3, f.clock.Armed())

	f.table.close()
	f.table.cancelling.Wait()
	for _, watch := range watches {
		require.True(t, watch.isStopped())
	}
	require.Zero(t, f.clock.Armed(), "no timer outlives the table")
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})
	_, _, err := f.subscribe(t, second, "omniview://context/late")
	require.ErrorIs(t, err, errAuthority, "a closed table holds no new subscription")
}

func TestSubscriptionsAWatchThatPanicsWhenStoppedIsReportedAndTheTableGoesOn(t *testing.T) {
	f := newTableFixture(t, nil)
	s := f.session(t)
	watch := newRecordedWatch("omniview://context/a")
	watch.cancelPanics = true
	_, err := f.table.subscribe(t.Context(), s.server, s.owner, watch.uri, watch.start)
	require.NoError(t, err)
	f.table.leave(s.server, watch.uri)
	watch.waitStopped(t)
	var panicked *providerPanicError
	require.ErrorAs(t, <-f.faults, &panicked)
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})
	_, added, err := f.subscribe(t, s, "omniview://context/b")
	require.NoError(t, err)
	require.True(t, added)
}

func TestSubscriptionsAreAdvertisedOnlyWhenAProviderCanWatch(t *testing.T) {
	plain := func() ResourceProvider {
		return newFakeResources(ResourceSpec{Area: AreaChecks, URI: "omniview://checks/summary", Name: "summary", MIMEType: "text/plain"})
	}
	cases := []struct {
		name      string
		resources []ResourceProvider
		want      string
		// subscribes says that the server takes a subscription to the context resource, which the fixture's watcher serves.
		subscribes bool
	}{
		{name: "no provider", want: `{"logging":{},"tools":{"listChanged":true}}`},
		{name: "a provider that cannot watch", resources: []ResourceProvider{newFakeResources(fixtureResources()...)},
			want: `{"logging":{},"resources":{"listChanged":true},"tools":{"listChanged":true}}`},
		{name: "a watcher", resources: []ResourceProvider{newWatchedResources(fixtureResources()...)}, subscribes: true,
			want: `{"logging":{},"resources":{"listChanged":true,"subscribe":true},"tools":{"listChanged":true}}`},
		{name: "a watcher with none listed yet", resources: []ResourceProvider{newWatchedResources()},
			want: `{"logging":{},"resources":{"listChanged":true,"subscribe":true},"tools":{"listChanged":true}}`},
		{name: "one of two providers can watch", resources: []ResourceProvider{plain(), newWatchedResources(fixtureResources()...)}, subscribes: true,
			want: `{"logging":{},"resources":{"listChanged":true,"subscribe":true},"tools":{"listChanged":true}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarnessWith(t, func(o *Options) { o.Resources = c.resources })
			session := h.connect(t, nil)
			got, err := json.Marshal(session.InitializeResult().Capabilities)
			require.NoError(t, err)
			if len(c.resources) == 0 {
				require.Equal(t, c.want, string(got), "with no provider the answer is the one the relay gave before providers")
			} else {
				require.JSONEq(t, c.want, string(got))
			}
			err = session.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureContext})
			if c.subscribes {
				require.NoError(t, err)
				require.NoError(t, session.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: fixtureContext}))
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestSubscriptionsAResourceThatCannotBeWatchedIsRefusedWithAFixedSentence(t *testing.T) {
	const summary, hiddenDoc = "omniview://checks/summary", "omniview://checks/other-plugin-doc"
	plain := newFakeResources(
		ResourceSpec{Area: AreaChecks, URI: summary, Name: "summary"},
		ResourceSpec{Area: AreaChecks, Plugin: otherPlugin, URI: hiddenDoc, Name: "doc"})
	f := newSubscriptionsFixture(t, func(o *Options) { o.Resources = append(o.Resources, plain) })
	c := f.connectWatching(t, "")

	err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: summary})
	code, message, _ := toldOf(t, err, summary)
	require.EqualValues(t, jsonrpc.CodeInvalidParams, code)
	require.Equal(t, subscribeUnwatchableSentence, message)

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, false))
	hiddenErr := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: hiddenDoc})
	neverErr := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: "omniview://checks/never-existed"})
	hiddenCode, hiddenMessage, hiddenData := toldOf(t, hiddenErr, hiddenDoc)
	neverCode, neverMessage, neverData := toldOf(t, neverErr, "omniview://checks/never-existed")
	require.Equal(t, [3]any{neverCode, neverMessage, neverData}, [3]any{hiddenCode, hiddenMessage, hiddenData},
		"what a person switched off is told as what does not exist, by a provider that cannot watch as well")
	f.watched.none(t)
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})
}

func TestSubscriptionsToldOncePerIntervalWithNoContent(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	require.Equal(t, fixtureContext, f.watched.next(t).uri)
	for range 50 {
		f.watched.touch(fixtureContext)
	}
	c.expect(t, fixtureContext)
	f.quiet(t, c)
	require.Equal(t, 1, f.clock.Armed(), "the changes of an interval wait on one timer")

	f.clock.Advance(resourceUpdateInterval)
	c.expect(t, fixtureContext)
	f.quiet(t, c)
	require.Zero(t, f.clock.Armed())
	f.clock.Advance(time.Hour)
	f.quiet(t, c)
	require.Equal(t, 1, f.clock.Started(), "no timer is armed unless a change waits")
}

func TestSubscriptionsAFloodingWatcherIsCoalescedWhateverTheNumberOfGoroutines(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	watch := f.watched.next(t)
	var flood sync.WaitGroup
	for range 8 {
		flood.Go(func() {
			for range 1000 {
				watch.updated()
			}
		})
	}
	flood.Wait()
	c.expect(t, fixtureContext)
	f.quiet(t, c)
	require.Equal(t, 1, f.clock.Armed())
	f.clock.Advance(resourceUpdateInterval)
	c.expect(t, fixtureContext)
	f.quiet(t, c)
	require.Zero(t, f.clock.Armed())
}

func TestSubscriptionsOnlyTheSessionsThatSubscribedAreToldOfTheURIsTheyAskedFor(t *testing.T) {
	f := newSubscriptionsFixture(t)
	a, b, bystander := f.connectWatching(t, ""), f.connectWatching(t, ""), f.connectWatching(t, "")
	a.subscribe(t, fixtureContext)
	f.watched.next(t)
	b.subscribe(t, fixtureInstructions)
	f.watched.next(t)

	for range 100 {
		f.watched.touch(fixtureInstructions)
	}
	b.expect(t, fixtureInstructions)
	f.watched.touch(fixtureContext)
	a.expect(t, fixtureContext)
	require.Equal(t, 1, f.clock.Armed(), "what changes for another session neither delays nor advances this one: the flood of one URI waits on the timer of that URI")
	for _, c := range []*watchingClient{a, b, bystander} {
		f.quiet(t, c)
	}
}

// asked is what a client was told, and what the audit holds, of a request.
type asked struct {
	err    error
	events []AuditEvent
}

func TestSubscriptionsAreAdmittedAsAReadIs(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	const never, neverTemplate = "omniview://plugins/never-existed/instructions", "omniview://skills/never-existed/crashloop"
	const skill = "omniview://skills/fixture-plugin/crashloop"
	ask := func(uri string) (asked, asked) {
		var read, subscribe asked
		f.audited()
		_, read.err = c.ReadResource(t.Context(), readParams(uri))
		read.events = f.audited()
		subscribe.err = c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: uri})
		subscribe.events = f.audited()
		return read, subscribe
	}
	// agree asks for a read and for a subscription, checks that they are admitted, told and audited alike, and answers what the
	// client was told of the subscription.
	agree := func(state, uri string) [3]any {
		read, subscribe := ask(uri)
		require.Equal(t, read.err == nil, subscribe.err == nil, "%s: %s", state, uri)
		require.Equal(t, outcomesOf(read.events), outcomesOf(subscribe.events), "%s: %s: the audit of a subscription is that of a read", state, uri)
		for i, event := range subscribe.events {
			require.Equal(t, string(ResourcesSubscribe), event.Operation)
			require.Equal(t, read.events[i].Tool, event.Tool, "%s: %s", state, uri)
			require.Equal(t, read.events[i].PluginID, event.PluginID, "%s: %s", state, uri)
		}
		if read.err == nil {
			return [3]any{nil, "", ""}
		}
		readCode, readMessage, readData := toldOf(t, read.err, uri)
		code, message, data := toldOf(t, subscribe.err, uri)
		require.Equal(t, [3]any{readCode, readMessage, readData}, [3]any{code, message, data}, "%s: %s: refused as a read is", state, uri)
		return [3]any{code, message, data}
	}

	for _, uri := range []string{fixtureContext, fixtureInstructions, skill} {
		require.Nil(t, agree("plugin on", uri)[0], uri)
	}
	require.NotNil(t, agree("plugin on", never)[0])
	require.NotNil(t, agree("plugin on", neverTemplate)[0])
	require.Equal(t, 3, f.watched.liveWatches())
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{3, 3, 1}, [3]int{total, uris, sessions}, "the URIs that nothing serves leave no entry")

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, false))
	require.Equal(t, 1, f.stopped(), "switching a plugin off ends the subscriptions to its content")
	total, uris, sessions = f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, uris, sessions})
	neverTold := agree("plugin off", never)
	for _, uri := range []string{fixtureInstructions, skill} {
		require.Equal(t, neverTold, agree("plugin off", uri), "content a person switched off cannot be told from content that does not exist: %s", uri)
	}
	require.Nil(t, agree("plugin off", fixtureContext)[0], "the host's own content stays")
}

func TestSubscriptionsAreRefusedAsAReadIsBeforeTheProjectionCatchesUp(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	cfg := f.relay.authority.cfg.clone()
	cfg.PluginEnabled[fixturePlugin] = false
	f.relay.authority.UpdatePolicy(cfg) // The authority has the new document and the server still holds the resource.
	f.audited()
	err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureInstructions})
	code, message, _ := toldOf(t, err, fixtureInstructions)
	require.EqualValues(t, jsonrpc.CodeInvalidParams, code)
	require.Equal(t, "Resource not found", message)
	events := f.audited()
	require.Equal(t, []string{auditRefused}, outcomesOf(events))
	require.Equal(t, string(ResourcesSubscribe), events[0].Operation)
	require.Equal(t, string(AreaPlugins), events[0].Tool)
	require.Equal(t, fixturePlugin, events[0].PluginID)
	f.watched.none(t)
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})
}

func TestSubscriptionsThatAreRefusedLeaveNoEntry(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	for i := range maxSessionSubscriptions {
		c.subscribe(t, fmt.Sprintf("omniview://skills/fixture-plugin/n-%d", i))
	}
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{maxSessionSubscriptions, maxSessionSubscriptions, 1}, [3]int{total, uris, sessions})
	for range maxSessionSubscriptions {
		f.watched.next(t)
	}
	f.watched.none(t)

	for name, refused := range map[string]struct {
		uri      string
		sentence string
	}{
		"one over the bound of the session": {"omniview://skills/fixture-plugin/over", subscribeLimitSentence},
		"a URI that is too long":            {"omniview://skills/fixture-plugin/" + strings.Repeat("x", maxSubscribedURIBytes), subscribeURITooLongSentence},
	} {
		err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: refused.uri})
		code, message, _ := toldOf(t, err, refused.uri)
		require.EqualValues(t, jsonrpc.CodeInvalidParams, code, name)
		require.Equal(t, refused.sentence, message, name)
	}
	f.watched.none(t)
	total, uris, sessions = f.held()
	require.Equal(t, [3]int{maxSessionSubscriptions, maxSessionSubscriptions, 1}, [3]int{total, uris, sessions}, "a refused subscription is not held")
	require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: "omniview://skills/fixture-plugin/n-0"}))
	c.subscribe(t, "omniview://skills/fixture-plugin/over")
	f.watched.next(t)
}

func TestSubscriptionsAreGivenUpByTheClientAndNeedNoAdmission(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	f.audited()
	c.subscribe(t, fixtureContext)
	first := f.watched.next(t)
	subscribed := f.audited()
	require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: fixtureContext}))
	first.wait(t)
	given := f.audited()
	require.Equal(t, []string{auditAdmitted, auditSucceeded}, outcomesOf(subscribed))
	require.Equal(t, []string{auditAdmitted, auditSucceeded}, outcomesOf(given))
	require.Equal(t, string(ResourcesUnsubscribe), given[0].Operation)
	require.Equal(t, string(AreaContext), given[0].Tool)
	f.watched.touch(fixtureContext)
	f.quiet(t, c)
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, false))
	for _, uri := range []string{fixtureContext, "omniview://context/never-existed", fixtureInstructions} {
		require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: uri}), "giving up what is not held, or what is hidden, is no error: %s", uri)
	}
	c.subscribe(t, fixtureContext)
	require.NotSame(t, first, f.watched.next(t), "a client that subscribes again gets a watch of its own")
}

func TestSubscriptionsAPolicyChangeEndsWhatAReadWouldRefuse(t *testing.T) {
	f := newSubscriptionsFixture(t)
	a, b := f.connectWatching(t, ""), f.connectWatching(t, "")
	a.subscribe(t, fixtureInstructions)
	instructions := f.watched.next(t)
	a.subscribe(t, fixtureContext)
	hostOwn := f.watched.next(t)

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, false))
	require.Equal(t, 2, f.stopped(), "a change of the policy that touches neither URI ends nothing")
	f.watched.touch(fixtureInstructions)
	a.expect(t, fixtureInstructions)
	f.quiet(t, a)

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, false))
	instructions.wait(t)
	require.Equal(t, 1, f.stopped())
	require.False(t, hostOwn.isStopped(), "the host's own content is not the plugin's")
	require.Zero(t, f.clock.Armed())
	started := f.clock.Started()
	instructions.updated() // A provider that kept the function: the subscription is over.
	require.Equal(t, started, f.clock.Started())
	f.quiet(t, a)

	// The plugin is on again. The session that subscribed before is not told: its subscription ended. The one that subscribes now is,
	// though the server still lists the first one for the URI.
	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, true))
	b.subscribe(t, fixtureInstructions)
	second := f.watched.next(t)
	require.NotSame(t, instructions, second)
	instructions.updated()
	second.updated()
	b.expect(t, fixtureInstructions)
	f.quiet(t, b)
	f.quiet(t, a)
}

// TestSubscriptionsGateHoldsBackWhatIsNotForASession tests the last place that decides who is told. The server keeps its own list
// of the sessions that subscribed and sends to all of them, a session whose subscription the relay ended included.
func TestSubscriptionsGateHoldsBackWhatIsNotForASession(t *testing.T) {
	f := newSubscriptionsFixture(t)
	subscribed, other := new(mcp.ServerSession), new(mcp.ServerSession)
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	_, err := f.relay.subs.subscribe(t.Context(), subscribed, &authoritySession{id: "gate", epoch: 0, ctx: life, cancel: end}, fixtureInstructions,
		func(context.Context, func()) (func(), error) { return func() {}, nil })
	require.NoError(t, err)

	var passed []string
	gate := f.relay.gateResourceUpdates()(func(_ context.Context, method string, _ mcp.Request) (mcp.Result, error) {
		passed = append(passed, method)
		return nil, nil
	})
	send := func(session *mcp.ServerSession, method, uri string) {
		t.Helper()
		params := new(mcp.ResourceUpdatedNotificationParams)
		params.URI = uri
		result, sendErr := gate(t.Context(), method, &mcp.ServerRequest[*mcp.ResourceUpdatedNotificationParams]{Session: session, Params: params})
		require.NoError(t, sendErr)
		require.Nil(t, result)
	}
	send(subscribed, resourceUpdatedMethod, fixtureInstructions)
	send(other, resourceUpdatedMethod, fixtureInstructions)   // A session that did not subscribe.
	send(subscribed, resourceUpdatedMethod, fixtureContext)   // A URI that the session did not subscribe to.
	send(subscribed, "notifications/message", fixtureContext) // What is not a notification of a changed resource is not the gate's.
	require.Equal(t, []string{resourceUpdatedMethod, "notifications/message"}, passed)

	// The policy of now decides as well: the plugin is off in the relay's document and the sweep has not run.
	f.relay.mu.Lock()
	f.relay.cfg.PluginEnabled = map[string]bool{fixturePlugin: false}
	f.relay.mu.Unlock()
	passed = nil
	send(subscribed, resourceUpdatedMethod, fixtureInstructions)
	require.Empty(t, passed, "a notification of content that the policy keeps from agents is held back, whoever subscribed")
}

func TestSubscriptionsEndWhenTheListNoLongerServesTheURI(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureInstructions)
	instructions := f.watched.next(t)
	c.subscribe(t, fixtureContext)
	hostOwn := f.watched.next(t)

	f.watched.set(fixtureResources()[0])
	f.refreshed()
	instructions.wait(t)
	require.False(t, hostOwn.isStopped())
	instructions.updated()
	f.quiet(t, c)
}

func TestSubscriptionsEndWithTheirSessionAndWithTheRelaysStop(t *testing.T) {
	f := newSubscriptionsFixture(t)
	a, b := f.connectWatching(t, ""), f.connectWatching(t, "")
	a.subscribe(t, fixtureContext)
	shared := f.watched.next(t)
	b.subscribe(t, fixtureContext)
	b.subscribe(t, fixtureInstructions)
	own := f.watched.next(t)
	f.watched.none(t)
	f.watched.touch(fixtureContext)
	f.watched.touch(fixtureContext)
	require.Equal(t, 1, f.clock.Armed())

	require.NoError(t, a.Close())
	waitUntil(t, "the session that ended gave up its subscription", func() bool { total, _, _ := f.held(); return total == 2 })
	require.False(t, shared.isStopped(), "the watch stays for the session that still holds it")

	require.NoError(t, f.service.SetEnabled(f.settingsCtx, false))
	shared.wait(t)
	own.wait(t)
	require.Zero(t, f.stopped())
	require.Zero(t, f.clock.Armed(), "stopping the relay stops the timers")
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})
}

func TestSubscriptionsShutdownLeavesNothingRunning(t *testing.T) {
	f := newSubscriptionsFixture(t)
	var watches []*fakeWatch
	for _, uri := range []string{fixtureContext, fixtureInstructions, "omniview://skills/fixture-plugin/a"} {
		c := f.connectWatching(t, "")
		c.subscribe(t, uri)
		watches = append(watches, f.watched.next(t))
		f.watched.touch(uri)
		f.watched.touch(uri)
	}
	require.Equal(t, 3, f.clock.Armed())

	require.NoError(t, f.relay.ServiceShutdown())
	for _, w := range watches {
		w.wait(t)
	}
	f.relay.subs.cancelling.Wait()
	require.Zero(t, f.clock.Armed())
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})
	var dump bytes.Buffer
	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&dump, 2))
	for _, symbol := range []string{"(*subscriptions)", "mcprelay.startWatch"} {
		require.NotContains(t, dump.String(), symbol, "a goroutine of the subscriptions outlived the relay")
	}
	f.watched.touch(fixtureContext)
	require.Zero(t, f.clock.Started()-3, "a change after the stop arms no timer")
}

func TestSubscriptionsIdleRelayHoldsNoTimerAndNoGoroutineOfItsOwn(t *testing.T) {
	f := newSubscriptionsFixture(t)
	f.watched.set(manyResources(20, 50)...)
	f.prompts.set(manyPrompts(20, 50)...)
	f.refreshed()
	clients := make([]*watchingClient, 32)
	for i := range clients {
		clients[i] = f.connectWatching(t, "")
		listed, err := clients[i].ListResources(t.Context(), nil)
		require.NoError(t, err)
		require.Len(t, listed.Resources, 1000)
		// The authority starts a goroutine for a session when the session first makes a call that it admits: that one is today's,
		// and the count below is of what a subscription adds to it.
		_, err = clients[i].ReadResource(t.Context(), readParams("omniview://plugins/fixture-plugin-00/doc-0000"))
		require.NoError(t, err)
	}
	require.Zero(t, f.clock.Started(), "a relay that nothing subscribed to arms no timer")
	before := runtime.NumGoroutine()

	for i, c := range clients {
		c.subscribe(t, "omniview://plugins/fixture-plugin-00/doc-0000")
		c.subscribe(t, fmt.Sprintf("omniview://plugins/fixture-plugin-%02d/doc-%04d", i%20, i+1))
	}
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{64, 33, 32}, [3]int{total, uris, sessions})
	require.Zero(t, f.clock.Started(), "subscriptions that nothing changes arm no timer")
	require.Zero(t, f.clock.Armed())
	waitUntil(t, "the goroutines of the requests ended", func() bool { return runtime.NumGoroutine() <= before })
	var dump bytes.Buffer
	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&dump, 2))
	for _, symbol := range []string{"(*subscriptions)", "mcprelay.startWatch"} {
		require.NotContains(t, dump.String(), symbol, "a subscription holds no goroutine at rest")
	}
}

// TestSubscriptionsOnTheStatelessProtocol runs the subscription over the protocol that opens a stream for each subscription
// (subscriptions/listen), which reaches the same handlers. The relay's listener speaks only the classic protocol to a client, so
// this connects over memory as an authenticated client.
func TestSubscriptionsOnTheStatelessProtocol(t *testing.T) {
	f := newSubscriptionsFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	server, err := f.relay.server.Connect(f.relay.authority.Authenticate(ctx), serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Close() })
	updated := make(chan *mcp.ResourceUpdatedNotificationParams, 16)
	acknowledged := make(chan struct{}, 4)
	sdkClient := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, req *mcp.ResourceUpdatedNotificationRequest) { updated <- req.Params },
	})
	// A client that subscribes on this protocol does not wait for the server: the server says that it holds the subscription, and
	// has told its own list of sessions, with this notification.
	sdkClient.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "notifications/subscriptions/acknowledged" {
				acknowledged <- struct{}{}
			}
			return next(ctx, method, req)
		}
	})
	client, err := sdkClient.Connect(ctx, clientTransport, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	require.Equal(t, "2026-07-28", client.InitializeResult().ProtocolVersion, "this test runs the second protocol")

	require.NoError(t, client.Subscribe(ctx, &mcp.SubscribeParams{URI: fixtureContext}))
	select {
	case <-acknowledged:
	case <-time.After(eventTimeout):
		t.Fatal("the server never acknowledged the subscription")
	}
	watch := f.watched.next(t)
	require.Equal(t, fixtureContext, watch.uri)
	f.watched.touch(fixtureContext)
	select {
	case params := <-updated:
		require.Equal(t, fixtureContext, params.URI)
	case <-time.After(eventTimeout):
		t.Fatal("the client was not told that the resource changed")
	}
	f.watched.touch(fixtureContext)
	f.watched.touch(fixtureContext)
	f.relay.subs.sends.Wait()
	require.NoError(t, client.Ping(ctx, nil))
	require.Empty(t, updated, "the changes of the interval are held back")
	f.clock.Advance(resourceUpdateInterval)
	select {
	case params := <-updated:
		require.Equal(t, fixtureContext, params.URI)
	case <-time.After(eventTimeout):
		t.Fatal("the client was not told of the change that waited")
	}

	require.NoError(t, client.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: fixtureContext}))
	watch.wait(t)
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})
}

func TestSubscriptionsAWatchThatPanicsIsTheContentBeingUnavailable(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	f.watched.watchHook = func(string, func()) { panic("the watch panicked at token=abc123") }
	f.audited()
	err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureContext})
	require.ErrorContains(t, err, readUnavailableSentence)
	require.NotContains(t, err.Error(), "abc123")
	require.Equal(t, []string{auditAdmitted, auditFailed}, outcomesOf(f.audited()))
	failures := f.logged("mcp relay: a provider's read did not complete")
	require.Len(t, failures, 1)
	require.Equal(t, "string", failures[0]["panicType"])
	require.Equal(t, string(ResourcesSubscribe), failures[0]["operation"])
	for _, record := range f.logs.Records() {
		require.NotContains(t, fmt.Sprint(record.Message, record.Fields), "abc123", "the text of a panic is never logged")
	}
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})

	f.watched.watchHook = nil
	c.subscribe(t, fixtureContext)
	f.watched.next(t)
}

func TestSubscriptionsAWatchThatDoesNotReturnHasADeadlineAndNothingElseWaitsForIt(t *testing.T) {
	f := newSubscriptionsFixture(t)
	a, b := f.connectWatching(t, ""), f.connectWatching(t, "")
	gate := make(chan struct{})
	f.relay.readTimeout = time.Millisecond
	f.watched.watchHook = func(uri string, _ func()) {
		if uri == fixtureInstructions {
			<-gate
		}
	}
	f.audited()
	err := a.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureInstructions})
	require.ErrorContains(t, err, readUnavailableSentence, "a watch that takes too long is the content being unavailable")
	require.Equal(t, []string{auditAdmitted, auditFailed}, outcomesOf(f.audited()))
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})

	f.relay.readTimeout = defaultReadTimeout
	b.subscribe(t, fixtureContext) // The watch that is stuck holds up nothing else.
	require.Equal(t, fixtureContext, f.watched.next(t).uri)
	_, err = b.ReadResource(t.Context(), readParams(fixtureContext))
	require.NoError(t, err)

	close(gate)
	late := f.watched.next(t)
	require.Equal(t, fixtureInstructions, late.uri)
	late.wait(t) // The watch that returned late is stopped as it comes.
	total, uris, sessions = f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, uris, sessions})
}

func TestSubscriptionsAWatchThatCannotBeStoppedIsReportedByClassOnly(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	f.watched.cancelHook = func(string) { panic("the watch could not be stopped at token=abc123") }
	c.subscribe(t, fixtureContext)
	watch := f.watched.next(t)
	require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: fixtureContext}))
	watch.wait(t)
	f.relay.subs.cancelling.Wait()
	failures := f.logged("mcp relay: a provider's watch did not stop cleanly")
	require.Len(t, failures, 1)
	require.Equal(t, "string", failures[0]["panicType"])
	for _, record := range f.logs.Records() {
		require.NotContains(t, fmt.Sprint(record.Message, record.Fields), "abc123")
	}
	c.subscribe(t, fixtureContext)
	f.watched.next(t)
}

func TestSubscriptionsAuditEachOperationWithoutWhatWasAsked(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	const secret = "secret-uri-token"
	skill, never := "omniview://skills/fixture-plugin/"+secret, "omniview://skills/never-existed/"+secret
	var all []AuditEvent
	take := func(operation ReadOperation, subject, plugin string, outcomes ...string) {
		t.Helper()
		events := f.audited()
		require.Equal(t, outcomes, outcomesOf(events))
		for _, event := range events {
			require.Equal(t, string(operation), event.Operation)
			require.Equal(t, subject, event.Tool)
			require.Equal(t, plugin, event.PluginID)
			require.NotEmpty(t, event.InvocationID)
			require.NotEmpty(t, event.SessionID)
		}
		all = append(all, events...)
	}
	f.audited()

	c.subscribe(t, skill)
	take(ResourcesSubscribe, string(AreaSkills), fixturePlugin, auditAdmitted, auditSucceeded)
	require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: skill}))
	take(ResourcesUnsubscribe, string(AreaSkills), fixturePlugin, auditAdmitted, auditSucceeded)
	require.Error(t, c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: never}))
	take(ResourcesSubscribe, unknownSubject, "", auditAdmitted, auditFailed)

	f.watched.watchHook = func(string, func()) { panic("failed") }
	require.Error(t, c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureContext}))
	take(ResourcesSubscribe, string(AreaContext), "", auditAdmitted, auditFailed)

	entered, gate := make(chan struct{}), make(chan struct{})
	f.watched.watchHook = func(string, func()) {
		close(entered)
		<-gate
	}
	done := make(chan error, 1)
	go func() { done <- c.Subscribe(context.Background(), &mcp.SubscribeParams{URI: skill}) }()
	<-entered
	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, false), "any change of the document cancels what it was bound under")
	require.ErrorContains(t, <-done, readExpiredSentence)
	take(ResourcesSubscribe, string(AreaSkills), fixturePlugin, auditAdmitted, auditCancelled)
	close(gate)
	f.watched.next(t).wait(t)

	f.watched.watchHook = nil
	cfg := f.relay.authority.cfg.clone()
	cfg.PluginEnabled[fixturePlugin] = false
	f.relay.authority.UpdatePolicy(cfg)
	f.audited()
	require.Error(t, c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: skill}))
	take(ResourcesSubscribe, string(AreaSkills), fixturePlugin, auditRefused)

	for _, event := range all {
		encoded, err := json.Marshal(event)
		require.NoError(t, err)
		require.NotContains(t, string(encoded), secret)
	}
	var out bytes.Buffer
	for _, record := range f.logs.Records() {
		out.WriteString(record.Message)
		for _, field := range record.Fields {
			fmt.Fprint(&out, field.Key, field.Value)
		}
	}
	require.NotContains(t, out.String(), secret)
}

func TestSubscriptionsUnauthenticatedRequestNeverReachesTheHandlers(t *testing.T) {
	f := newSubscriptionsFixture(t)
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"resources/subscribe","params":{"uri":"` + fixtureContext + `"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/unsubscribe","params":{"uri":"` + fixtureContext + `"}}`,
	} {
		for _, authorization := range []string{"", "Bearer not-the-token"} {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.url, strings.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			if authorization != "" {
				req.Header.Set("Authorization", authorization)
			}
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		}
	}
	f.watched.none(t)
	total, uris, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, uris, sessions})
}

func TestSubscriptionsRetiredSessionCannotSubscribeAndLosesWhatItHeld(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	watch := f.watched.next(t)
	f.relay.authority.Retire()
	watch.wait(t)
	err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureInstructions})
	require.ErrorContains(t, err, readExpiredSentence)
	f.watched.none(t)
}
