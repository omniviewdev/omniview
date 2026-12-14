package graphhistorytest

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
func attempt(sentence Sentence, harness Harness) []string {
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

func sentenceNamed(t *testing.T, prefix string) Sentence {
	t.Helper()
	for _, sentence := range Sentences() {
		if strings.HasPrefix(sentence.Name, prefix) {
			return sentence
		}
	}
	t.Fatalf("no sentence begins %q", prefix)
	return Sentence{}
}

func TestTheReferencePassesEverySentence(t *testing.T) {
	Run(t, referenceHarness(mutNone))
}

// mutationCase is a way of breaking the reference, and the sentence that must notice.
type mutationCase struct {
	name     string
	mutation mutation
	sentence string
}

// mutationCases lists, for each way of breaking the reference, the sentence of the kit that is about it.
func mutationCases() []mutationCase {
	return []mutationCase{
		{"a sink that sends no event", mutNoEvent, "committed: it is sent after"},
		{"an event before the commit", mutEventBeforeCommit, "committed: it is sent after"},
		{"an event that names one of the populations of a commit", mutMissesPopulation, "committed: it names every"},
		{"an event for a frame that changes nothing", mutNamesNoChange, "committed: an empty batch"},
		{"an event that names more than it holds", mutNoOverflow, "committed: more populations"},
		{"an instant that is not canonical", mutSettledNotCanonical, "settled: every read"},
		{"an instant before the last frame", mutNoFrameBeforeSettled, "settled: with no frame"},
		{"an instant that vouches for a frame the sink holds", mutSettledIsClock, "settled: it holds back"},
		{"an instant that goes back", mutSettledGoesBack, "settled: it never goes back"},
		{"a history that does not find a resource that was changed", mutHistoryNotFoundAfterChange, "settled: it never goes back"},
		{"a history that vouches for a frame the sink holds, while the catalog holds back", mutHistoryOverstatesSettled, "settled: it holds back"},
		{"an instant later than the clock", mutSettledAfterClock, "settled: it never goes back"},
		{"an instant that belongs to every population and not the list", mutSettledOverAll, "settled: it belongs"},
		{"a promptness that is ignored", mutPromptnessIgnored, "promptness: either level"},
		{"a value that is not a level that is accepted", mutInvalidAccepted, "promptness: a value"},
		{"frames that are dropped when the level changes", mutDropsHeldOnSwitch, "promptness: no frame"},
		{"a live sink that waits for a flush", mutLiveNeedsFlush, "promptness: live commits"},
		{"a reset and a snapshot that name nothing when no resource changed", mutObservationNotNamed, "committed: a reset and a complete snapshot"},
		{"a sink that drops the commits that come past a bound", mutDropsPastBound, "committed: a handler that does not return"},
		{"a sink whose frame calls wait for a handler that does not return", mutWaitsForHandler, "committed: a handler that does not return"},
		{"a sink that drops denied attempts", mutActionSkipDenied, "action runs: a denied attempt"},
		{"a reader that leaks other action links", mutActionLeakyLinks, "action runs: only the exact"},
		{"a sink that loses action runs at reconnect", mutActionForgetOnReconnect, "action runs: evidence is kept"},
		{"a reader that reverses the tie break", mutActionPageTiesReverse, "action runs: pages are ordered"},
		{"a reader that ignores the byte budget", mutActionIgnoresPageBytes, "action runs: projected page bytes"},
		{"a backend that does not expire actions", mutActionKeepsExpired, "action runs: expiry removes"},
		{"a reader that exposes a partially cleared environment", mutActionClearExposesPartial, "action runs: a clear hides"},
		{"a sink that accepts a clear fence at a prior action stamp", mutActionClearAcceptsOldFence, "action runs: a new clear fence"},
		{"a sink that gates admission with wall-clock time", mutActionUsesWallStart, "action runs: admission, not wall-clock start"},
		{"versions that come oldest first", mutHistoryOldestFirst, "history: versions come newest first"},
		{"a page of versions that repeats one", mutHistoryPageRepeats, "history: versions come newest first"},
		{"a history whose last page names a cursor after it, and every page that follows names it again", mutHistoryNeverEnds, "history: versions come newest first"},
		{"a walk that follows the direction an edge is stored in", mutNeighbourhoodStoredDirection, "neighbourhood: down crosses"},
		{"a walk that follows every relationship it is limited to", mutNeighbourhoodIgnoresRelationships, "neighbourhood: a list of relationships"},
		{"a walk that does not say which bound cut it", mutNeighbourhoodNoCauses, "neighbourhood: a bound"},
		{"a walk that says the depth cut it where the other direction reached the resource", mutNeighbourhoodDepthPerSweep, "neighbourhood: a bound"},
		{"nodes that always stand live and resolved", mutNeighbourhoodAlwaysLive, "neighbourhood: a node says"},
		{"a prefix that folds case", mutFindFoldsCase, "find: a prefix matches"},
		{"a find that ignores the type", mutFindIgnoresType, "find: a prefix matches"},
		{"a page of a find that repeats a match", mutFindPageRepeats, "find: a cursor continues"},
		{"a find whose last page names a cursor after it, and every page that follows names it again", mutFindNeverEnds, "find: a cursor continues"},
		{"a find that goes on with the list that its first page read", mutFindFreezes, "find: a cursor continues"},
		{"a find that hides what was removed when asked for it", mutFindHidesRemoved, "find: a resource that was removed"},
		{"a find that shows what was removed unasked", mutFindShowsRemoved, "find: a resource that was removed"},
		{"a window that holds the change at its start", mutChangesFromInclusive, "changes: a window"},
		{"changes that tell a modification as an addition", mutChangesKindsBlurred, "changes: a window"},
		{"a page of changes that repeats one", mutChangesPageRepeats, "changes: the pages"},
		{"a page of changes that skips one", mutChangesPageSkips, "changes: the pages"},
		{"a window that has a start and tells each of its changes twice", mutChangesRepeatsInWindow, "changes: a window"},
		{"a window that ends at the first instant of the history and holds nothing", mutChangesEndAtStartIsEmpty, "changes: a window"},
		{"an envelope of another version", mutStatementVersion, "statement: the answer"},
		{"an envelope whose nodes carry no reference", mutStatementNoRef, "statement: the answer"},
		{"a statement that goes beyond the bound of its rows", mutStatementIgnoresMaxRows, "statement: the answer"},
		{"a statement that writes", mutStatementWrites, "statement: text that writes"},
		{"a statement that writes and is then refused", mutStatementWritesThenRefuses, "statement: text that writes"},
		{"a statement that filters on a property that it does not read and returns every resource", mutStatementIgnoresUnknownProps, "statement: text that writes"},
		{"a statement of an instant before the history starts that names no environment", mutStatementStartNeedsEnv, "statement: an instant before the history starts"},
		{"a count that is taken of the rows that the bounds left", mutStatementBoundsBeforeCount, "statement: the answer"},
		{"a limit of none that is accepted", mutStatementBoundsBeforeCount, "statement: text that writes"},
		{"coverage that shows no gap", mutCoverageNoGaps, "coverage: a population says"},
		{"coverage that takes the time before a first observation for a gap", mutCoverageGapBeforeFirst, "coverage: a population says"},
		{"reads that are never partial", mutCoverageNeverPartial, "coverage: a read says"},
		{"a window that ends at the largest instant, and is taken for one that holds no instant", mutCoverageEndWraps, "coverage: a read says"},
		{"reads of a list of one scope that lose the gap of a population that was recorded for every scope", mutScopedAllowLosesWideGap, "coverage: a list that holds one scope"},
		{"a catalog that counts what was removed", mutCatalogCountsRemoved, "catalog: it counts"},
		{"a catalog that lists each of its names twice", mutCatalogRepeatsEntries, "catalog: it counts"},
		{"an instant of the reads other than a history that goes back", mutSettledGoesBackInReads, "settled: no read goes back"},
		{"a history of a root outside the list", mutLeakHistory, "reach: a root"},
		{"a neighbourhood that walks through what lies outside the list", mutLeakNeighbourhood, "reach: a root"},
		{"a find of a type outside the list", mutLeakFind, "reach: a root"},
		{"changes of a root outside the list", mutLeakChanges, "reach: a root"},
		{"coverage of a population outside the list", mutLeakCoverage, "reach: a root"},
		{"a root outside the list that is answered with nothing", mutOutsideRootIsEmpty, "reach: a root"},
		{"a neighbourhood that walks through what lies outside the list", mutLeakNeighbourhood, "reach: no read returns"},
		{"changes that look at what lies outside the list", mutLeakChanges, "reach: no read returns"},
		{"a find that reads the scopes outside the list", mutLeakFind, "reach: no read returns"},
		{"coverage that discovers what lies outside the list", mutLeakCoverage, "reach: no read returns"},
		{"a catalog that counts what lies outside the list", mutLeakCatalog, "reach: no read returns"},
		{"a statement that reads what lies outside the list", mutLeakStatement, "reach: a statement"},
		{"a read that names a population outside the list as not observed", mutLeakUnobserved, "reach: no read returns"},
		{"a listing whose parts wait for its end, after the changes that came while it was open", mutPartsWaitForEnd, "listing: the parts of a listing"},
		{"a listing that does not name its parts", mutPartsNotNamed, "listing: the parts of a listing"},
		{"a listing that does not name the changes that arrive while it is open", mutChangesNotNamed, "listing: the parts of a listing"},
		{"an end of a listing that was not begun, which closes what no listing named", mutEndWithNothingOpenCloses, "listing: an end or a part"},
		{"a reset that leaves the listing open", mutResetKeepsListingOpen, "listing: an end or a part"},
		{"frames that hold resources of other scopes than their population", mutFramesIgnoreScope, "frames: a resource"},
		{"a listing whose parts wait for its end, and are lost when a reset ends it", mutPartsWaitForEnd, "listing: an end or a part"},
		{"a relationship that is told by the origin that declared it", mutEdgeKeyHasOrigin, "relationships: an edge that two origins"},
		{"a recreation that keeps the relationships of the object it replaces", mutRecreationKeepsEdges, "relationships: a resource that is recreated"},
		{"an incarnation that is empty and is taken for a claim", mutEmptyIncarnationIsAClaim, "history: an incarnation that is empty"},
		{"a catalog that answers an instant before the other reads of its list", mutSettledLagsInCatalog, "settled: no read goes back"},
		{"an answer that is complete though a population it depends on was not observed", mutStatementCompleteIgnoresPartial, "statement: the meta"},
		{"an answer whose coverage looks at the nodes that it returns and not at what it read", mutStatementCoverageOfNodesOnly, "statement: the meta"},
		{"a node that carries no gap for its end", mutStatementNoEndGap, "statement: an instant that the history noticed"},
		{"a relationship that carries no gap", mutStatementEdgesUnmarked, "statement: an instant that the history noticed"},
		{"an expiry that leaves the graph as it was", mutExpireKeepsGraph, "maintenance: an expiry"},
		{"an expiry that deletes what it hides and counts none of it", mutExpireCountsNothing, "maintenance: an expiry"},
		{"a find that asks for what was removed and does not say that it reaches before the history start", mutFindRemovedKeepsQuiet, "maintenance: an expiry"},
		{"a history that counts a gap in the observation that expired with the history", mutHistoryCountsExpiredGaps, "maintenance: an expiry"},
		{"an expiry that lets in the frames that were queued before its horizon", mutExpireAdmitsQueuedFrames, "maintenance: what ended at or before"},
		{"an abandon that does not say which pass it ended", mutAbandonForgetsFence, "maintenance: an abandoned pass"},
		{"an abandon that gives back what the pass removed", mutAbandonRestoresRuns, "maintenance: an abandoned pass"},
		{"a clear that leaves the graph as it was", mutClearKeepsGraph, "maintenance: a clear"},
		{"a clear whose pass does not hide the environment", mutClearReadsDuringPass, "maintenance: a clear"},
		{"a clear that leaves the graph as it was, so that no pass is under way to abandon", mutClearKeepsGraph, "maintenance: an abandoned pass"},
		{"a clear whose pass does not hide the environment, so that nothing holds it again", mutClearReadsDuringPass, "maintenance: an abandoned pass"},
	}
}

func TestEverySentenceFailsForTheWayOfBreakingItThatItIsAbout(t *testing.T) {
	t.Parallel()
	for _, test := range mutationCases() {
		t.Run(test.name+" ("+test.sentence+")", func(t *testing.T) {
			t.Parallel()
			assert.NotEmpty(t, attempt(sentenceNamed(t, test.sentence), referenceHarness(test.mutation)), "the sentence did not notice")
		})
	}
}

// A way of breaking the reference that no sentence is about is a way that nothing tests.
func TestEveryWayOfBreakingTheReferenceHasASentenceThatNoticesIt(t *testing.T) {
	t.Parallel()
	tested := make(map[mutation]bool)
	for _, test := range mutationCases() {
		tested[test.mutation] = true
	}
	for m := mutNoEvent; m < mutCount; m++ {
		assert.True(t, tested[m], "mutation %d is not in the table", m)
	}
}

// A sentence that is not run has not passed: a sink that cannot hold frames back for a population cannot show that an instant belongs to the list of
// its call, and the kit says so and does not skip.
func TestASinkThatCannotHoldFramesFailsTheSentenceThatNeedsToHoldThem(t *testing.T) {
	t.Parallel()
	without := referenceHarness(mutNone)
	without.Hold = nil
	failures := attempt(sentenceNamed(t, "settled: it belongs"), without)
	require.NotEmpty(t, failures)
	assert.Contains(t, failures[0], "Harness.Hold")
}
