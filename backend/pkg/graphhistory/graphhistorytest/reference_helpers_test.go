package graphhistorytest

import (
	"context"
	"crypto/sha256"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The kit tests what the seam says of a sink. What follows is what the reference says of the helpers that a test of the host uses to drive it: the clock, the
// holds and the end of the reference, which no backend has and no sentence of the kit can reach.

// openReference returns a reference with one environment that is closed when the test ends.
func openReference(t *testing.T) (*Reference, graphhistory.Environment) {
	t.Helper()
	ref := NewReference()
	t.Cleanup(func() {
		_ = ref.Close(context.Background())
		ref.wait()
	})
	env, err := ref.EnsureEnvironment(context.Background(), graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.uid", Value: "one", Strong: true, Exclusive: false}}, DisplayName: "one",
	})
	require.NoError(t, err)
	return ref, env
}

// afterOneRead is a context that is live the first time its error is read and ended every time after: one that ends while a call is under way.
type afterOneRead struct {
	context.Context
	reads atomic.Int32
}

func (c *afterOneRead) Err() error {
	if c.reads.Add(1) == 1 {
		return nil
	}
	return context.Canceled
}

func TestACloseWhoseContextEndsWhileItRunsChangesNothing(t *testing.T) {
	ref, env := openReference(t)
	population := graphhistory.Population{Environment: env, Type: "widgets", Scope: ""}
	release := ref.Hold(population)
	defer release()

	require.ErrorIs(t, ref.Close(&afterOneRead{Context: context.Background(), reads: atomic.Int32{}}), context.Canceled)

	ref.mu.Lock()
	closing, held := ref.closing, ref.holding[population]
	ref.mu.Unlock()
	assert.False(t, closing, "a close that said it changed nothing must go on admitting frames")
	assert.Equal(t, 1, held, "and must keep the hold that it found")
}

// versionsOf counts the versions that the history holds of a resource of a population.
func versionsOf(ref *Reference, population graphhistory.Population, name string) int {
	ref.mu.Lock()
	defer ref.mu.Unlock()
	if res := ref.graph.resources[graphhistory.Ref{Environment: population.Environment, Type: population.Type, Scope: population.Scope, Name: name}]; res != nil {
		return len(res.versions)
	}
	return 0
}

// clockOf is the instant that the clock of a reference has reached, in microseconds.
func clockOf(ref *Reference) int64 {
	ref.mu.Lock()
	defer ref.mu.Unlock()
	return ref.now
}

func TestAdvanceNeverMovesTheClockBack(t *testing.T) {
	t.Parallel()
	ref := NewReference()
	before := ref.Clock()
	ref.Advance(-time.Hour)
	after := ref.Clock()
	earlier, err := before.Micros()
	require.NoError(t, err)
	later, err := after.Micros()
	require.NoError(t, err)
	assert.Equal(t, earlier+1, later, "a duration that is not positive passes no time, and the clock goes on from where it was")
}

func TestAPopulationThatTwoCallsHoldIsHeldUntilBothAreReleased(t *testing.T) {
	t.Parallel()
	ref, env := openReference(t)
	held := graphhistory.Population{Environment: env, Type: "held", Scope: ""}
	first, second := ref.Hold(held), ref.Hold(held)
	require.NoError(t, ref.Update(held, []graphhistory.Upsert{upsert("", nameW0, "1")}, nil))

	first()
	first()
	require.NoError(t, ref.Flush(context.Background()))
	assert.Zero(t, versionsOf(ref, held, nameW0), "a population that a call still holds commits nothing, though the other call was released twice")

	second()
	assert.Equal(t, 1, versionsOf(ref, held, nameW0), "the last release lets the frame commit")
}

func TestAReleaseCommitsWhatThePromptnessCommitsAndNoMore(t *testing.T) {
	t.Parallel()
	ref, env := openReference(t)
	held, other := graphhistory.Population{Environment: env, Type: "held", Scope: ""}, graphhistory.Population{Environment: env, Type: "other", Scope: ""}
	require.NoError(t, ref.SetPromptness(graphhistory.PromptnessEconomy))
	release := ref.Hold(held)
	require.NoError(t, ref.Update(held, []graphhistory.Upsert{upsert("", nameW0, "1")}, nil))
	require.NoError(t, ref.Update(other, []graphhistory.Upsert{upsert("", nameW0, "1")}, nil))

	release()
	assert.Zero(t, versionsOf(ref, other, nameW0), "an economical reference keeps the frame of a population that was never held until it is flushed")
	assert.Zero(t, versionsOf(ref, held, nameW0), "and so the frame that a release let go of")

	require.NoError(t, ref.Flush(context.Background()))
	assert.Equal(t, 1, versionsOf(ref, held, nameW0))
	assert.Equal(t, 1, versionsOf(ref, other, nameW0))
}

func TestCloseWritesEveryFrameItWasGivenAndTellsTheCommit(t *testing.T) {
	t.Parallel()
	ref, env := openReference(t)
	var mu sync.Mutex
	var heard []graphhistory.Event
	ref.SetEventHandler(func(event graphhistory.Event) {
		mu.Lock()
		defer mu.Unlock()
		heard = append(heard, event)
	})
	held, queued := graphhistory.Population{Environment: env, Type: "held", Scope: ""}, graphhistory.Population{Environment: env, Type: "queued", Scope: ""}
	require.NoError(t, ref.SetPromptness(graphhistory.PromptnessEconomy))
	t.Cleanup(ref.Hold(held))
	require.NoError(t, ref.Update(held, []graphhistory.Upsert{upsert("", nameW0, "1")}, nil))
	require.NoError(t, ref.Update(queued, []graphhistory.Upsert{upsert("", nameW0, "1")}, nil))

	// A call whose context has ended changes nothing, and does not end the reference: the frames that were given are still to be written.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, ref.Close(ended), context.Canceled)
	require.NoError(t, ref.Update(queued, []graphhistory.Upsert{upsert("", nameW1, "1")}, nil))

	require.NoError(t, ref.Close(context.Background()))
	require.NoError(t, ref.Close(context.Background()), "a close that is called again returns what the first returned")
	ref.wait()
	assert.Equal(t, 1, versionsOf(ref, held, nameW0), "a frame that a hold kept back is written when the reference closes")
	assert.Equal(t, 1, versionsOf(ref, queued, nameW0))
	assert.Equal(t, 1, versionsOf(ref, queued, nameW1))
	require.ErrorIs(t, ref.Update(queued, []graphhistory.Upsert{upsert("", nameW2, "1")}, nil), graphhistory.ErrClosed)

	mu.Lock()
	defer mu.Unlock()
	var named []graphhistory.Population
	for _, event := range heard {
		named = append(named, event.Populations...)
	}
	assert.Subset(t, named, []graphhistory.Population{held, queued}, "the commit that a close makes is told")
}

func TestAHandlerThatDoesNotReturnHoldsUpNoFrameCallAndLosesNoCommit(t *testing.T) {
	t.Parallel()
	ref, env := openReference(t)
	release := make(chan struct{})
	var once, released sync.Once
	let := func() { released.Do(func() { close(release) }) }
	t.Cleanup(let)
	var mu sync.Mutex
	named := make(map[graphhistory.Population]bool)
	overflowed := make(map[graphhistory.Environment]bool)
	ref.SetEventHandler(func(event graphhistory.Event) {
		once.Do(func() { <-release })
		mu.Lock()
		defer mu.Unlock()
		for _, population := range event.Populations {
			named[population] = true
		}
		for _, overflow := range event.Overflow {
			overflowed[overflow] = true
		}
	})

	// More commits than the queue of events holds are given while the handler is held up, from a goroutine of their own, and a linked action run after them, which
	// a reference that waits for room in the queue holds up under its own lock.
	populations := make([]graphhistory.Population, eventQueueSize+16)
	given := make(chan error, 1)
	go func() {
		for i := range populations {
			populations[i] = graphhistory.Population{Environment: env, Type: "type-" + strconv.Itoa(i), Scope: ""}
			if err := ref.Update(populations[i], []graphhistory.Upsert{upsert("", nameW0, "1")}, nil); err != nil {
				given <- err
				return
			}
		}
		stamp := ref.Clock()
		given <- ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
			Environment: env, RunID: "run-0", PluginID: "kubernetes", ActionID: "drain", DescriptorDigest: strings.Repeat("a", 2*sha256.Size),
			ParamsHash: strings.Repeat("b", 2*sha256.Size), ActorKind: "agent", SessionLabel: "a1234bcd", Outcome: "failed", RetryOf: "", ParentID: "",
			Started: stamp, Finished: stamp, Admitted: "", Incomplete: false,
			Links: []graphhistory.ActionLink{targetLink(graphhistory.Population{Environment: env, Type: "nodes", Scope: ""}, "worker", "node-uid")},
		})
	}()
	select {
	case err := <-given:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("a frame call waited for a handler that does not return")
	}

	// When the handler returns the reference tells it of every event that it owes, the events that overflowed the queue as one, and is then drained.
	let()
	require.True(t, ref.Drain(5*time.Second), "the handler was told of everything that was announced")
	mu.Lock()
	defer mu.Unlock()
	for _, population := range populations {
		assert.True(t, named[population] || overflowed[env], "every commit is named, or its environment is said to have overflowed: %v", population)
	}
}

func TestDrainWaitsForWhatIsOwedAndNoLonger(t *testing.T) {
	t.Parallel()
	owing := newTally()
	assert.True(t, owing.wait(time.Minute), "a reference that owes nothing is drained at once")

	owing.owe(2)
	assert.False(t, owing.wait(time.Millisecond), "a handler that has not been told of two events keeps a reference from being drained")
	drained := make(chan bool, 1)
	go func() { drained <- owing.wait(time.Minute) }()
	owing.owe(-1)
	owing.owe(-1)
	assert.True(t, <-drained, "it is drained when the handler has been told of both")

	owing.owe(1)
	owing.end()
	assert.True(t, owing.wait(time.Minute), "and when the goroutine that tells has ended, whatever is owed: nothing more will be told")
}

func TestPassMovesOnlyTheClockOfTheReferencesThatAreOpen(t *testing.T) {
	t.Parallel()
	harness := referenceHarness(mutNone)
	closed := &recorder{mu: sync.Mutex{}, failures: nil, cleanups: nil}
	first, ok := harness.Open(closed).(*Reference)
	require.True(t, ok)
	for i := len(closed.cleanups) - 1; i >= 0; i-- {
		closed.cleanups[i]()
	}
	open := &recorder{mu: sync.Mutex{}, failures: nil, cleanups: nil}
	second, ok := harness.Open(open).(*Reference)
	require.True(t, ok)
	t.Cleanup(func() {
		for i := len(open.cleanups) - 1; i >= 0; i-- {
			open.cleanups[i]()
		}
	})
	stopped, running := clockOf(first), clockOf(second)

	harness.Pass()

	assert.Equal(t, stopped, clockOf(first), "the clock of a reference that was closed does not move")
	assert.Greater(t, clockOf(second), running)
}
