package graphhistorytest_test

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
)

// recorder is a T that remembers what a sentence complained of, and ends the goroutine of the sentence at a Fatalf as a test does.
type recorder struct {
	mu       sync.Mutex
	failures []string
	cleanups []func()
}

func (r *recorder) Helper() {}

func (r *recorder) Cleanup(cleanup func()) {
	r.cleanups = append(r.cleanups, cleanup)
}

func (r *recorder) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func (r *recorder) Fatalf(format string, args ...any) {
	r.Errorf(format, args...)
	runtime.Goexit()
}

// attempt runs a sentence as a test would, and says what it complained of.
func attempt(sentence graphhistorytest.Sentence, harness graphhistorytest.Harness) []string {
	recorded := &recorder{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			for i := len(recorded.cleanups) - 1; i >= 0; i-- {
				recorded.cleanups[i]()
			}
		}()
		sentence.Run(recorded, harness)
	}()
	<-done
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	return recorded.failures
}

func sentenceNamed(t *testing.T, prefix string) graphhistorytest.Sentence {
	t.Helper()
	for _, sentence := range graphhistorytest.Sentences() {
		if strings.HasPrefix(sentence.Name, prefix) {
			return sentence
		}
	}
	t.Fatalf("no sentence begins %q", prefix)
	return graphhistorytest.Sentence{}
}

func TestTheReferencePassesEverySentence(t *testing.T) {
	graphhistorytest.Run(t, harness(mutNone))
}

func TestEverySentenceFailsForTheWayOfBreakingItThatItIsAbout(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		mutation mutation
		sentence string
	}{
		{"a sink that sends no event", mutNoEvent, "committed: it is sent after"},
		{"an event before the commit", mutEventBeforeCommit, "committed: it is sent after"},
		{"an event that names one of the populations of a commit", mutMissesPopulation, "committed: it names every"},
		{"an event for a frame that changes nothing", mutNamesNoChange, "committed: an empty batch"},
		{"an event that names more than it holds", mutNoOverflow, "committed: more populations"},
		{"an instant that is not canonical", mutSettledNotCanonical, "settled: every read"},
		{"an instant before the last frame", mutNoFrameBeforeSettled, "settled: with no frame"},
		{"an instant that vouches for a frame the sink holds", mutSettledIsClock, "settled: it holds back"},
		{"an instant that goes back", mutSettledGoesBack, "settled: it never goes back"},
		{"an instant later than the clock", mutSettledAfterClock, "settled: it never goes back"},
		{"an instant that belongs to every population and not the list", mutSettledOverAll, "settled: it belongs"},
		{"a promptness that is ignored", mutPromptnessIgnored, "promptness: either level"},
		{"a value that is not a level that is accepted", mutInvalidAccepted, "promptness: a value"},
		{"frames that are dropped when the level changes", mutDropsHeldOnSwitch, "promptness: no frame"},
		{"a live sink that waits for a flush", mutLiveNeedsFlush, "promptness: live commits"},
		{"a reset and a snapshot that name nothing when no resource changed", mutObservationNotNamed, "committed: a reset and a complete snapshot"},
		{"a sink that drops the commits that come past a bound", mutDropsPastBound, "committed: a handler that does not return"},
		{"a sink that drops denied attempts", mutActionSkipDenied, "action runs: a denied attempt"},
		{"a reader that leaks other action links", mutActionLeakyLinks, "action runs: only the exact"},
		{"a sink that loses action runs at reconnect", mutActionForgetOnReconnect, "action runs: evidence is kept"},
		{"a reader that reverses the tie break", mutActionPageTiesReverse, "action runs: pages are ordered"},
		{"a reader that ignores the byte budget", mutActionIgnoresPageBytes, "action runs: projected page bytes"},
		{"a backend that does not expire actions", mutActionKeepsExpired, "action runs: expiry removes"},
		{"a reader that exposes a partially cleared environment", mutActionClearExposesPartial, "action runs: a clear hides"},
		{"a sink that accepts a clear fence at a prior action stamp", mutActionClearAcceptsOldFence, "action runs: a new clear fence"},
		{"a sink that gates admission with wall-clock time", mutActionUsesWallStart, "action runs: admission, not wall-clock start"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			assert.NotEmpty(t, attempt(sentenceNamed(t, test.sentence), harness(test.mutation)), "the sentence did not notice")
		})
	}
}

// A sentence that is not run has not passed: a sink that cannot hold frames back for a population cannot show that an instant belongs to the list of
// its call, and the kit says so and does not skip.
func TestASinkThatCannotHoldFramesFailsTheSentenceThatNeedsToHoldThem(t *testing.T) {
	t.Parallel()
	without := harness(mutNone)
	without.Hold = nil
	failures := attempt(sentenceNamed(t, "settled: it belongs"), without)
	require.NotEmpty(t, failures)
	assert.Contains(t, failures[0], "Harness.Hold")
}
