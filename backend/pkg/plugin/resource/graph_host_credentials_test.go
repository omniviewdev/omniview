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
)

// factsSource answers the facts a test sets, and says each time it is read.
type factsSource struct {
	mu    sync.Mutex
	facts CredentialFacts
	hook  func()
	reads chan struct{}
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

// passRead waits for the pass that reads the facts for the credentials and for the issuers, and for its end.
func (s *factsSource) passRead(t *testing.T, rig *hostRig) {
	t.Helper()
	for range 2 {
		select {
		case <-s.reads:
		case <-time.After(hostGuard):
			require.FailNow(t, "the writers did not read the facts")
		}
	}
	rig.settle()
}

func (c *ingestFakeClock) asked() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.delays)
}

func TestCredentialFactsAreReadOnceAndAskedAgainAfterAGrowingWaitWhileTheyAreNotKnown(t *testing.T) {
	rig := startHostRig(t, true)
	source := &factsSource{reads: make(chan struct{}, 16)}

	rig.ingest.SetCredentialFacts(source)
	source.passRead(t, rig)
	assert.Equal(t, []time.Duration{credentialRetryFirst}, rig.clock.asked(), "one wait, though two writers read")

	rig.clock.fire()
	source.passRead(t, rig)
	assert.Equal(t, []time.Duration{credentialRetryFirst, 2 * credentialRetryFirst}, rig.clock.asked())

	source.set(CredentialFacts{Known: true, Credentials: []CredentialFact{{ID: "crd-one"}}})
	rig.clock.fire()
	source.passRead(t, rig)
	assert.Len(t, rig.clock.asked(), 2, "facts that are known are not asked for again")

	environment := rig.environment(t)
	found, err := rig.sink.Find(context.Background(), graphhistory.FindQuery{
		Environment: environment, Type: hostgraph.CredentialType,
		Allow: []graphhistory.Population{{Environment: environment, Type: hostgraph.CredentialType, Scope: ""}},
	})
	require.NoError(t, err)
	require.Len(t, found.Matches, 1)
	assert.Equal(t, "crd-one", found.Matches[0].Ref.Name)

	ctx, cancel := context.WithTimeout(context.Background(), hostGuard)
	defer cancel()
	require.NoError(t, rig.ingest.Shutdown(ctx))
	assert.NotPanics(t, source.hook, "one late call after the end")
}
