package mcprelay

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

// listChanges is a client that counts what the relay tells it of its lists. Each notification is one value on a channel.
type listChanges struct {
	tools, resources chan struct{}
}

func newListChanges() *listChanges {
	return &listChanges{tools: make(chan struct{}, 16), resources: make(chan struct{}, 16)}
}

func (l *listChanges) options() *mcp.ClientOptions {
	return &mcp.ClientOptions{
		ToolListChangedHandler:     func(context.Context, *mcp.ToolListChangedRequest) { l.tools <- struct{}{} },
		ResourceListChangedHandler: func(context.Context, *mcp.ResourceListChangedRequest) { l.resources <- struct{}{} },
	}
}

// told blocks until one notification arrives, or the test ends. It never reads a clock.
func told(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-t.Context().Done():
		t.Fatalf("no %s before the test ended", what)
	}
}

func fixtureText(text string) PluginText {
	return PluginText{PluginID: "fixture-plugin", DisplayName: "Fixture", Version: "1", Text: text}
}

// composedFor is the text that a relay composes for one plugin with text.
func composedFor(text string) string { return composeInstructions([]PluginText{fixtureText(text)}) }

// madeGenerations is how many generations the relay made, the first included.
func madeGenerations(r *Relay) uint64 {
	r.gens.mu.Lock()
	defer r.gens.mu.Unlock()
	return r.gens.made
}

// serverSession is the relay's side of a client's session.
func serverSession(t *testing.T, r *Relay, client *mcp.ClientSession) *mcp.ServerSession {
	t.Helper()
	for _, session := range r.gens.allSessions() {
		if session.ID() == client.ID() {
			return session
		}
	}
	t.Fatalf("the relay holds no session %s", client.ID())
	return nil
}

// sessionState is what the relay keeps of a session: its calls, and whether retirement will close it.
func sessionState(t *testing.T, r *Relay, client *mcp.ClientSession) genSession {
	t.Helper()
	session := serverSession(t, r, client)
	r.gens.mu.Lock()
	defer r.gens.mu.Unlock()
	for _, g := range r.gens.live {
		if held, ok := g.sessions[session]; ok {
			return *held
		}
	}
	for g := range r.gens.retiring {
		if held, ok := g.sessions[session]; ok {
			return *held
		}
	}
	t.Fatalf("no generation holds session %s", client.ID())
	return genSession{}
}

func liveGenerationCount(r *Relay) int {
	live, _ := r.gens.counts()
	return live
}

// bearer is a client of the relay's HTTP endpoint that sends no session.
func (h *harness) bearer() *http.Client {
	return &http.Client{Transport: bearerTransport{token: h.token}}
}

func TestANewSessionGetsTheChangedTextAndAnOldOneKeepsItsOwn(t *testing.T) {
	source := &fakeInstructions{}
	h := newHarnessWith(t, func(o *Options) { o.Instructions = source })
	settle(h.relay)

	oldChanges := newListChanges()
	old := h.connect(t, oldChanges.options())
	require.Equal(t, hostText(), old.InitializeResult().Instructions)

	source.set(fixtureText("Look at the catalog first."))
	settle(h.relay)
	changed := composedFor("Look at the catalog first.")
	require.NotEqual(t, hostText(), changed)

	freshChanges := newListChanges()
	fresh := h.connect(t, freshChanges.options())
	require.Equal(t, changed, fresh.InitializeResult().Instructions, "a new session gets the newest text")
	require.Equal(t, hostText(), old.InitializeResult().Instructions, "an old session keeps the text it started with")

	require.ElementsMatch(t, toolNames(t, old), toolNames(t, fresh), "the new generation starts with every tool that is published")

	// A tool withdrawn after the change reaches both sessions, and both list the same tools.
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(false)}))
	told(t, oldChanges.tools, "tools/list_changed on the old session")
	told(t, freshChanges.tools, "tools/list_changed on the new session")
	require.ElementsMatch(t, toolNames(t, old), toolNames(t, fresh))
	require.NotContains(t, toolNames(t, old), "alpha_ping")
}

func TestAChangedTextMakesOneGenerationAndAnUnchangedOneNone(t *testing.T) {
	source := &fakeInstructions{}
	connections := &watchedConnections{}
	h := newHarnessWith(t, func(o *Options) {
		o.Instructions = source
		o.Connections = connections
	})
	settle(h.relay)
	require.EqualValues(t, 1, madeGenerations(h.relay), "no source text: the host text alone, in the first generation")

	source.set(fixtureText("A"))
	settle(h.relay)
	require.EqualValues(t, 2, madeGenerations(h.relay))

	source.set(fixtureText("A"))
	h.relay.resync()
	settle(h.relay)
	require.EqualValues(t, 2, madeGenerations(h.relay), "the same text is the same generation")

	source.set(fixtureText("A"), PluginText{PluginID: "other-plugin"})
	h.relay.resync()
	settle(h.relay)
	require.EqualValues(t, 2, madeGenerations(h.relay), "a plugin with no text composes no text, so it makes none")

	// Ten changes that arrive while one inventory read runs are composed once.
	connections.hook = sync.OnceFunc(func() {
		for i := range 10 {
			source.set(fixtureText(fmt.Sprint("burst ", i)))
		}
	})
	h.relay.resync()
	settle(h.relay)
	require.EqualValues(t, 3, madeGenerations(h.relay), "a burst of ten changes makes one generation")
	require.Equal(t, composedFor("burst 9"), h.relay.gens.newestText())
}

func TestAGenerationThatNoSessionHoldsIsDroppedAtOnce(t *testing.T) {
	source := &fakeInstructions{}
	h := newHarnessWith(t, func(o *Options) { o.Instructions = source })
	settle(h.relay)

	source.set(fixtureText("one"))
	settle(h.relay)
	require.Equal(t, 1, liveGenerationCount(h.relay), "the first generation had no session: the new one replaced it")

	held := h.connect(t, nil)
	source.set(fixtureText("two"))
	settle(h.relay)
	require.Equal(t, 2, liveGenerationCount(h.relay), "a session keeps its generation")

	source.set(fixtureText("three"))
	settle(h.relay)
	require.Equal(t, 2, liveGenerationCount(h.relay), "the generation between, with no session, was dropped when the next was made")

	require.NoError(t, held.Close())
	waitUntil(t, "the generation of the closed session is dropped", func() bool { return liveGenerationCount(h.relay) == 1 })
	live, retiring := h.relay.gens.counts()
	require.Equal(t, [2]int{1, 0}, [2]int{live, retiring})
}

func TestAFifthGenerationClosesTheIdleSessionsOfTheOldestAndNeverHoldsMoreThanFour(t *testing.T) {
	source := &fakeInstructions{}
	h := newHarnessWith(t, func(o *Options) { o.Instructions = source })
	settle(h.relay)

	// Two idle sessions on the first generation, then one on each of the next three.
	twin := h.connect(t, nil)
	var clients []*mcp.ClientSession
	for i := range 3 {
		clients = append(clients, h.connect(t, nil))
		source.set(fixtureText(fmt.Sprint("text ", i)))
		settle(h.relay)
		require.LessOrEqual(t, liveGenerationCount(h.relay), maxGenerations)
	}
	clients = append(clients, h.connect(t, nil)) // on the fourth, which is the newest
	first, second := serverSession(t, h.relay, clients[0]), serverSession(t, h.relay, twin)
	require.Equal(t, 4, liveGenerationCount(h.relay))

	source.set(fixtureText("text 3")) // the fifth
	settle(h.relay)
	require.LessOrEqual(t, liveGenerationCount(h.relay), maxGenerations, "at no time are more than four live")

	// The first generation was retired: its idle sessions end.
	_ = first.Wait()
	_ = second.Wait()
	waitUntil(t, "the retired generation is dropped", func() bool {
		live, retiring := h.relay.gens.counts()
		return live == 4 && retiring == 0
	})

	// The client of a closed session starts a new session on its next request and gets the newest text.
	_, err := clients[0].ListTools(t.Context(), nil)
	require.Error(t, err, "the session was closed")
	again := h.connect(t, nil)
	require.Equal(t, composedFor("text 3"), again.InitializeResult().Instructions)

	// The sessions of the generations that were kept are untouched.
	for _, kept := range clients[1:] {
		_, err = kept.ListTools(t.Context(), nil)
		require.NoError(t, err)
	}
}

func TestASessionWithACallInFlightIsNotClosedByRetirementAndIsClosedAfterTheCall(t *testing.T) {
	source := &fakeInstructions{}
	h := newHarnessWith(t, func(o *Options) { o.Instructions = source })
	settle(h.relay)

	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h.tools.mu.Lock()
	h.tools.callHook = func(ctx context.Context) error {
		once.Do(func() { close(started) })
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	h.tools.mu.Unlock()

	busy := h.connect(t, nil)
	idle := h.connect(t, nil)
	busyServer, idleServer := serverSession(t, h.relay, busy), serverSession(t, h.relay, idle)
	type answer struct {
		result *mcp.CallToolResult
		err    error
	}
	answered := make(chan answer, 1)
	go func() {
		result, err := busy.CallTool(t.Context(), &mcp.CallToolParams{Name: "alpha_ping", Arguments: map[string]any{}})
		answered <- answer{result, err}
	}()
	h.presenter.next(t).decide <- true // the person approves the call, which then runs and blocks in the plugin's tool
	told(t, started, "the call to start")
	require.Equal(t, 1, sessionState(t, h.relay, busy).calls)

	// Four generations more, a session on each of the first three so that they are kept: the fifth retires the first.
	for i := range 4 {
		source.set(fixtureText(fmt.Sprint("text ", i)))
		settle(h.relay)
		if i < 3 {
			h.connect(t, nil)
		}
	}

	_ = idleServer.Wait() // the idle session of the retired generation was closed at once
	state := sessionState(t, h.relay, busy)
	require.True(t, state.closeWhenIdle, "the busy session is to be closed when its call returns")
	require.False(t, state.closing, "the busy session is not closed while its call runs")
	live, retiring := h.relay.gens.counts()
	require.LessOrEqual(t, live, maxGenerations)
	require.Equal(t, 1, retiring, "only the call holds the retired generation")

	close(release)
	got := <-answered
	require.NoError(t, got.err, "the call returns normally")
	require.False(t, got.result.IsError)
	_ = busyServer.Wait()
	waitUntil(t, "the retired generation is dropped after its call", func() bool {
		_, stillRetiring := h.relay.gens.counts()
		return stillRetiring == 0
	})
}

func TestAStatelessDiscoverGetsTheNewestText(t *testing.T) {
	source := &fakeInstructions{}
	h := newHarnessWith(t, func(o *Options) { o.Instructions = source })
	settle(h.relay)
	h.connect(t, nil) // the first generation keeps a session

	require.Equal(t, hostText(), discoverInstructions(t, h.bearer(), h.url))
	source.set(fixtureText("Look at the catalog first."))
	settle(h.relay)
	require.Equal(t, composedFor("Look at the catalog first."), discoverInstructions(t, h.bearer(), h.url))
}

func TestAnOldSessionIsRefusedWhatThePolicyRefusesNow(t *testing.T) {
	source := &fakeInstructions{}
	h := newHarnessWith(t, func(o *Options) { o.Instructions = source })
	settle(h.relay)
	old := h.connect(t, nil)
	_, isError := callTextWithConsent(t, h.presenter, old, "alpha_ping", map[string]any{}, true)
	require.False(t, isError)

	source.set(fixtureText("Look at the catalog first."))
	settle(h.relay)
	fresh := h.connect(t, nil)

	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(false)}))
	oldText, oldErr := callText(t, old, "alpha_ping", nil)
	freshText, freshErr := callText(t, fresh, "alpha_ping", nil)
	require.True(t, oldErr, "the policy of now refuses the call of a session that began under another")
	require.Equal(t, [2]any{freshText, freshErr}, [2]any{oldText, oldErr}, "both generations refuse it in the same words")
}

func TestListChangesReachTheSessionsOfEveryGeneration(t *testing.T) {
	source := &fakeInstructions{}
	f := newProvidersFixture(t, func(o *Options) { o.Instructions = source })
	settle(f.relay)

	oldChanges, freshChanges := newListChanges(), newListChanges()
	old := f.connect(t, oldChanges.options())
	source.set(fixtureText("Look at the catalog first."))
	settle(f.relay)
	fresh := f.connect(t, freshChanges.options())
	require.NotEqual(t, old.InitializeResult().Instructions, fresh.InitializeResult().Instructions)

	listed := func(session *mcp.ClientSession) []string {
		resources, err := session.ListResources(t.Context(), nil)
		require.NoError(t, err)
		return uris(resources.Resources)
	}
	require.ElementsMatch(t, listed(old), listed(fresh), "the new generation starts with every entry that the old one holds")

	extra := append(fixtureResources(), ResourceSpec{Area: AreaContext, URI: "omniview://context/extra", Name: "extra", MIMEType: "text/plain"})
	f.resources.set(extra...)
	told(t, oldChanges.resources, "resources/list_changed on the old session")
	told(t, freshChanges.resources, "resources/list_changed on the new session")
	require.ElementsMatch(t, listed(old), listed(fresh))
	require.Contains(t, listed(old), "omniview://context/extra")
}

func TestASubscriptionOfAnOldSessionIsToldOfAnUpdateAndEndsWithTheSession(t *testing.T) {
	source := &fakeInstructions{}
	f := newSubscriptionsFixture(t, func(o *Options) { o.Instructions = source })
	settle(f.relay)

	old := f.connectWatching(t, "")
	old.subscribe(t, fixtureContext)
	f.watched.next(t)
	f.quiet(t, old)

	source.set(fixtureText("Look at the catalog first."))
	settle(f.relay)
	fresh := f.connectWatching(t, "")
	require.NotEqual(t, old.InitializeResult().Instructions, fresh.InitializeResult().Instructions)

	f.watched.touch(fixtureContext)
	old.expect(t, fixtureContext)
	f.quiet(t, old)
	f.quiet(t, fresh) // a session that did not subscribe is told nothing

	total, _, sessions := f.held()
	require.Equal(t, [2]int{1, 1}, [2]int{total, sessions})
	require.NoError(t, old.Close())
	waitUntil(t, "the subscription ends with its session", func() bool {
		total, _, sessions = f.held()
		return total == 0 && sessions == 0
	})
}

func TestOneChangeIsToldToTheApplicationOnceWhateverTheNumberOfGenerations(t *testing.T) {
	source := &fakeInstructions{}
	h := newHarnessWith(t, func(o *Options) { o.Instructions = source })
	notifier := notifierOf(h.relay)
	settle(h.relay)
	for i := range 2 {
		h.connect(t, nil)
		source.set(fixtureText(fmt.Sprint("text ", i)))
		settle(h.relay)
	}
	require.Equal(t, 3, liveGenerationCount(h.relay))

	toolsChanged := func() int {
		count := 0
		for _, event := range notifier.emitted() {
			if event.Name == EventToolsChanged {
				count++
			}
		}
		return count
	}
	before := toolsChanged()
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(false)}))
	require.Equal(t, before+1, toolsChanged(), "one change is one event, not one for each live generation")

	made := toolsChanged()
	source.set(fixtureText("text 2"))
	settle(h.relay)
	require.Equal(t, made, toolsChanged(), "a new generation changes no list: the application is told nothing")
}

// A request that may create a session holds the newest generation, so that a swap between the choice of the server and the
// session's first request cannot drop it.
func TestAGenerationThatARequestHoldsIsNotDroppedByASwap(t *testing.T) {
	gs := newGenerations()
	first, second := newBareGeneration(), newBareGeneration()
	gs.install(first)
	leased := gs.lease()
	require.Same(t, first, leased)

	gs.install(second)
	live, retiring := gs.counts()
	require.Equal(t, [2]int{2, 0}, [2]int{live, retiring}, "the leased generation is live although no session holds it")

	gs.release(leased)
	live, retiring = gs.counts()
	require.Equal(t, [2]int{1, 0}, [2]int{live, retiring}, "it is dropped when the request returns")
	require.Same(t, second, gs.newestGeneration())
}

func TestRetiringAGenerationClosesItsIdleSessionsAndMarksTheBusyOnes(t *testing.T) {
	gs := newGenerations()
	oldest := newBareGeneration()
	idle, busy := new(mcp.ServerSession), new(mcp.ServerSession)
	oldest.sessions[idle] = &genSession{gen: oldest, session: idle}
	oldest.sessions[busy] = &genSession{gen: oldest, session: busy, calls: 1}
	gs.install(oldest)
	for range maxGenerations - 1 {
		g := newBareGeneration()
		g.sessions[new(mcp.ServerSession)] = &genSession{gen: g}
		require.Empty(t, gs.install(g), "up to four generations, nothing is closed")
	}
	live, retiring := gs.counts()
	require.Equal(t, [2]int{maxGenerations, 0}, [2]int{live, retiring})

	toClose := gs.install(newBareGeneration())
	require.Equal(t, []*mcp.ServerSession{idle}, toClose, "the idle session of the oldest is closed, the busy one is not")
	require.True(t, oldest.sessions[busy].closeWhenIdle)
	require.False(t, oldest.sessions[busy].closing)
	require.True(t, oldest.sessions[idle].closing)
	live, retiring = gs.counts()
	require.LessOrEqual(t, live, maxGenerations)
	require.Equal(t, 1, retiring)
	require.Equal(t, genRetiring, oldest.state)
	require.Contains(t, gs.servers(), oldest.server)
}

// A retired generation closes a session when nothing holds it busy: no call in the server, no POST that has not returned (it
// writes the answer), and no request that created it and has not returned (it writes the answer to initialize).
func TestARetiredSessionIsClosedOnlyWhenNothingHoldsItBusy(t *testing.T) {
	gs := newGenerations()
	g := newBareGeneration()
	gs.install(g)
	held := &genSession{gen: g, closeWhenIdle: true, calls: 1, requests: 1}
	g.leases = 1

	gs.mu.Lock()
	defer gs.mu.Unlock()
	require.False(t, gs.closeLocked(held), "a call runs")
	held.calls = 0
	require.False(t, gs.closeLocked(held), "its POST has not returned")
	held.requests = 0
	require.False(t, gs.closeLocked(held), "the request that created it has not returned")
	g.leases = 0
	require.True(t, gs.closeLocked(held))
	require.False(t, gs.closeLocked(held), "it is closed once")

	kept := &genSession{gen: g}
	require.False(t, gs.closeLocked(kept), "a session of a generation that is not retired is not closed")
}

func newBareGeneration() *generation {
	return &generation{server: new(mcp.Server), sessions: map[*mcp.ServerSession]*genSession{}, state: genLive}
}

// Sessions end while generations are made. Under -race, no state is shared without the lock, and when every session is gone
// only the newest generation is left.
func TestSessionsEndingWhileGenerationsAreMade(t *testing.T) {
	source := &fakeInstructions{}
	h := newHarnessWith(t, func(o *Options) { o.Instructions = source })
	settle(h.relay)

	var wg sync.WaitGroup
	for worker := range 4 {
		wg.Go(func() {
			for range 3 {
				client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
				session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: h.url, HTTPClient: h.bearer()}, nil)
				if err != nil {
					t.Errorf("worker %d: %v", worker, err)
					return
				}
				if _, err = session.ListTools(t.Context(), nil); err != nil {
					t.Errorf("worker %d: %v", worker, err)
				}
				_ = session.Close()
			}
		})
	}
	for i := range 8 {
		source.set(fixtureText(fmt.Sprint("text ", i)))
		settle(h.relay)
		require.LessOrEqual(t, liveGenerationCount(h.relay), maxGenerations)
	}
	wg.Wait()
	waitUntil(t, "only the newest generation is left", func() bool {
		live, retiring := h.relay.gens.counts()
		return live == 1 && retiring == 0
	})
}
