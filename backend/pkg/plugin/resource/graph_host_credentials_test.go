package resource

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// factsSource answers the facts a test sets, and says each time it is read.
type factsSource struct {
	mu    sync.Mutex
	facts CredentialFacts
	hook  func()
	reads chan struct{}
}

func newFactsSource(facts CredentialFacts) *factsSource {
	return &factsSource{facts: facts, reads: make(chan struct{}, 64)}
}

func (s *factsSource) CredentialFacts(context.Context) CredentialFacts {
	s.mu.Lock()
	facts := s.facts
	s.mu.Unlock()
	s.reads <- struct{}{}
	return facts
}

func (s *factsSource) OnCredentialChange(hook func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hook = hook
}

func (s *factsSource) set(facts CredentialFacts) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.facts = facts
}

func (s *factsSource) changed(facts CredentialFacts) {
	s.mu.Lock()
	s.facts = facts
	hook := s.hook
	s.mu.Unlock()
	hook()
}

// passRead waits for a pass that reads the facts, and for its end. A pass reads them once, for the credentials and for the
// issuers.
func (s *factsSource) passRead(t *testing.T, rig *hostRig) {
	t.Helper()
	select {
	case <-s.reads:
	case <-time.After(hostGuard):
		require.FailNow(t, "the writers did not read the facts")
	}
	rig.settle()
	require.Empty(t, s.reads, "a pass reads the facts once")
}

func (c *ingestFakeClock) asked() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.delays)
}

// liveOf lists the names of the resources of a type of the host environment that are live in the history.
func (r *hostRig) liveOf(t *testing.T, typ string) []string {
	t.Helper()
	environment := r.environment(t)
	found, err := r.sink.Find(context.Background(), graphhistory.FindQuery{
		Environment: environment, Type: typ, Allow: []graphhistory.Population{{Environment: environment, Type: typ, Scope: ""}},
	})
	require.NoError(t, err)
	var names []string
	for _, match := range found.Matches {
		names = append(names, match.Ref.Name)
	}
	slices.Sort(names)
	return names
}

// listedAgain waits for the end of a listing of each of the types. A frame left from before is not one.
func (r *hostRig) listedAgain(t *testing.T, types ...string) {
	t.Helper()
	left := make(map[string]bool, len(types))
	for _, typ := range types {
		left[typ] = true
	}
	for len(left) > 0 {
		if frame := r.sink.next(t); frame.kind == "end" {
			delete(left, frame.population.Type)
		}
	}
}

func (r *hostRig) dropFrames() {
	for len(r.sink.events) > 0 {
		<-r.sink.events
	}
}

func knownFacts() CredentialFacts {
	return CredentialFacts{Known: true, Credentials: []CredentialFact{{ID: "crd-one"}}}
}

func TestCredentialFactsAreReadOnceAndAskedAgainAfterAGrowingWaitWhileTheyAreNotKnown(t *testing.T) {
	rig := startHostRig(t, true)
	source := newFactsSource(CredentialFacts{})

	rig.ingest.SetCredentialFacts(source)
	source.passRead(t, rig)
	want := []time.Duration{10 * time.Second}
	assert.Equal(t, want, rig.clock.asked(), "one wait")

	for _, seconds := range []int{20, 40, 80, 160, 300, 300} {
		rig.clock.fire()
		source.passRead(t, rig)
		want = append(want, time.Duration(seconds)*time.Second)
	}
	assert.Equal(t, want, rig.clock.asked(), "the wait doubles, to five minutes")

	source.set(knownFacts())
	rig.clock.fire()
	source.passRead(t, rig)
	assert.Equal(t, want, rig.clock.asked(), "facts that are known are not asked for again")
	assert.Equal(t, []string{"crd-one"}, rig.liveOf(t, hostgraph.CredentialType))

	source.changed(CredentialFacts{})
	source.passRead(t, rig)
	want = append(want, 10*time.Second)
	assert.Equal(t, want, rig.clock.asked(), "and the wait starts over")

	// No wait is under way when the end comes.
	source.changed(knownFacts())
	source.passRead(t, rig)

	ctx, cancel := context.WithTimeout(context.Background(), hostGuard)
	defer cancel()
	require.NoError(t, rig.ingest.Shutdown(ctx))
	source.set(CredentialFacts{})
	assert.NotPanics(t, source.hook, "one late call after the end")
	rig.ingest.readHostCredentials(context.Background())
	assert.Equal(t, want, rig.clock.asked(), "nothing waits after the end")
}

func TestAWaitThatIsUnderWayIsStoppedWhenTheFactsAreKnown(t *testing.T) {
	rig := startHostRig(t, true)
	source := newFactsSource(CredentialFacts{})
	rig.ingest.SetCredentialFacts(source)
	source.passRead(t, rig)

	source.changed(knownFacts())
	source.passRead(t, rig)
	source.changed(CredentialFacts{})
	source.passRead(t, rig)

	assert.Equal(t, []time.Duration{10 * time.Second, 10 * time.Second}, rig.clock.asked(), "a new outage does not sit out the old wait")
}

func TestTheCredentialsAndIssuersAreListedAgainWhenTheHistoryMayNotHoldThem(t *testing.T) {
	rig := startHostRig(t, true)
	source := newFactsSource(CredentialFacts{
		Known: true, Credentials: []CredentialFact{{ID: "crd-one"}},
		Issuers: []CredentialIssuerFact{{Plugin: "p1", Issuer: "mint"}}, BoundPlugins: []string{"p1"},
	})
	rig.ingest.SetCredentialFacts(source)
	source.passRead(t, rig)
	rig.dropFrames()

	rig.ingest.hostRelisted()

	rig.listedAgain(t, hostgraph.CredentialType, hostgraph.IssuerType)
}

func TestAPluginInstalledWhileTheAppRunsIsNotTakenForUninstalled(t *testing.T) {
	rig := startHostRig(t, true)
	rig.settings.set(true, "p3/east")
	bound := CredentialFacts{Known: true, Issuers: []CredentialIssuerFact{{Plugin: "p3", Issuer: "mint"}}, BoundPlugins: []string{"p3"}}
	source := newFactsSource(CredentialFacts{Known: true})
	rig.ingest.SetCredentialFacts(source)
	source.passRead(t, rig)
	rig.ingest.PluginsInstalled([]string{"p1", "p2"})
	rig.settle()

	registerMockPlugin(rig.ctrl, "p3", &mockProvider{})
	rig.ctrl.OnPluginInit("p3", defaultMeta())
	rig.connections("p3", types.Connection{ID: "east"})
	rig.dropFrames()
	rig.ingest.connectionsListed("p3")
	source.changed(bound)
	source.passRead(t, rig)
	rig.listedAgain(t, hostgraph.IssuerType, hostgraph.ConnectionType)
	assert.Equal(t, []string{"p3/mint"}, rig.liveOf(t, hostgraph.IssuerType))
	assert.Equal(t, []string{"p3/east"}, rig.liveOf(t, hostgraph.ConnectionType))

	// The store cannot be read for a moment: nobody is gone.
	source.changed(CredentialFacts{})
	source.passRead(t, rig)
	assert.Equal(t, []string{"p3/mint"}, rig.liveOf(t, hostgraph.IssuerType), "not known")

	// The plugin stops: what it held stays as it was last seen.
	rig.ingest.connectionsForgotten("p3")
	source.changed(CredentialFacts{Known: true})
	source.passRead(t, rig)
	assert.Equal(t, []string{"p3/mint"}, rig.liveOf(t, hostgraph.IssuerType), "stopped")
	assert.Equal(t, []string{"p3/east"}, rig.liveOf(t, hostgraph.ConnectionType), "stopped")
}
