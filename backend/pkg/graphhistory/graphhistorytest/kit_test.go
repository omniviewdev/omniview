package graphhistorytest

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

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

// The reference refuses the word env as a name, at its first place and before any other fault of the statement that stands after it, and reads it where it is not the word: a
// type in backticks, and the beginning of a longer name. It does not read past a character that the language does not read, so a statement that holds one before the word is
// refused for the first fault of its shape.
func TestTheReferenceRefusesTheWordEnvWhereverItStandsAsANameAndNowhereElse(t *testing.T) {
	k := start(t, referenceHarness(mutNone))
	allow := k.statementWorld()
	for name, test := range map[string]struct {
		text    string
		refused string
	}{
		"a fault of the shape that stands before it":             {"CREATE (w:widgets {env: 'x'})", "env"},
		"a procedure that the reference does not read":           {"CALL graph.catalog({facet: 'populations', env: 'x'})", "env"},
		"a property that is tested":                              {"MATCH (w:widgets) WHERE w.env", "env"},
		"a character that the language does not read, before it": {"MATCH (w:widgets) WHERE w.name = 'x' AND w.env = 'y'", "WHERE"},
		"the name of a type in backticks":                        {"MATCH (w:`env`) RETURN w.name", ""},
		"the beginning of a longer name":                         {"MATCH (envs:widgets) RETURN envs.name", ""},
	} {
		result, err := k.statement(allow, test.text, 0)
		if test.refused == "" {
			require.NoError(t, err, name)
			assert.NotEmpty(t, result.Envelope, name)
			continue
		}
		wantRefusal(t, name, test.text, err, test.refused, placeIs)
	}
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
		{"a sink that loses the origin of a run", mutActionLosesOrigin, "action runs: a run keeps its origin"},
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
		{"a cut that keeps the first resources and no other kind", mutNeighbourhoodCutInOrder, "neighbourhood: a cut shares"},
		{"a cut that leaves a resource without a link", mutNeighbourhoodLinksCutInOrder, "neighbourhood: a cut shares"},
		{"a window that cuts its resources in order", mutChangesCutInOrder, "changes: a window holds what"},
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
		{"a statement of an instant before the history starts that is answered", mutStatementBeforeStartIsAnswered, "statement: an instant before the history starts"},
		{"a statement that reads env as a property and as a key", mutStatementReadsEnvironment, "statement: the language names no environment"},
		{"a node that names a resource that two environments hold, which is read and not refused", mutStatementAmbiguityIgnored, "statement: a node that a pattern names is one resource"},
		{"a node that is ambiguous for an environment that the list leaves out", mutStatementAmbiguityOutsideTheList, "statement: a node that a pattern names is one resource"},
		{"a plan that reads the history and is refused for what it holds", mutStatementExplainReads, "statement: a node that a pattern names is one resource"},
		{"a cell of a row that holds the handle of an environment", mutStatementRowNamesEnvironment, "statement: no column, cell, line of a plan or notice"},
		{"a line of a plan that holds the handle of an environment", mutStatementPlanNamesEnvironment, "statement: no column, cell, line of a plan or notice"},
		{"a notice that holds the handle of an environment", mutStatementNoticeNamesEnvironment, "statement: no column, cell, line of a plan or notice"},
		{"a refusal that names no code", mutRefusalNoCode, "statement: a refusal says what is wrong and where"},
		{"a refusal that names no place", mutRefusalNoPlace, "statement: a refusal says what is wrong and where"},
		{"a refusal that names no end", mutRefusalNoEnd, "statement: a refusal says what is wrong and where"},
		{"a refusal that ends before it begins", mutRefusalEndBeforeStart, "statement: a refusal says what is wrong and where"},
		{"a count that is taken of the rows that the bounds left", mutStatementBoundsBeforeCount, "statement: the answer"},
		{"a limit of none that is accepted", mutStatementBoundsBeforeCount, "statement: text that writes"},
		{"coverage that shows no gap", mutCoverageNoGaps, "coverage: a population says"},
		{"coverage that takes the time before a first observation for a gap", mutCoverageGapBeforeFirst, "coverage: a population says"},
		{"reads that are never partial", mutCoverageNeverPartial, "coverage: a read says"},
		{"a window that ends at the largest instant, and is taken for one that holds no instant", mutCoverageEndWraps, "coverage: a read says"},
		{"a window that begins at the largest instant, and is taken for one that reaches back to the start of the history", mutCoverageStartWraps, "coverage: a read says"},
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
		{"keys that an upsert only adds to", mutKeysOnlyGrow, "keys: an upsert gives the complete set"},
		{"keys that begin again when a set repeats them", mutKeysRepeated, "keys: an upsert gives the complete set"},
		{"keys that survive the recreation of their resource", mutKeysSurviveRecreation, "keys: a resource that is recreated or removed"},
		{"keys that survive the removal of their resource", mutKeysSurviveRemoval, "keys: a resource that is recreated or removed"},
		{"rules that a set is added to", mutRulesAppend, "rules: a set replaces the one before it"},
		{"a set of rules that breaks a bound and is accepted", mutRulesAcceptInvalid, "rules: a set replaces the one before it"},
		{"a set of rules that is told to no one", mutRulesNoEvent, "rules: a changed set is told"},
		{"a set of rules of which only the first is kept", mutRulesKeepFirst, "rules: a set replaces the one before it"},
		{"a set of rules of which only the first is kept, which links what the first joins", mutRulesKeepFirst, "keys: every reference to a value"},
		{"a link that no rule makes", mutRulesNotRequired, "rules: a link is made by a rule"},
		{"keys that make no link", mutKeysNoLinks, "keys: every reference to a value"},
		{"a link made of the kind of a key and not its value", mutKeysLinkByKind, "rules: a link is made by a rule"},
		{"a link made of the kind of a key and not its value, among the resources of the fixture", mutKeysLinkByKind, "keys: every reference to a value"},
		{"a link that is seen from the resource that refers and not from the one that holds", mutKeysNoReverse, "keys: every reference to a value"},
		{"a link from a resource to itself", mutKeysSelfLink, "rules: a link is made by a rule"},
		{"a link that begins with the reference, whichever the holder", mutKeysLinkIgnoresIntervals, "keys: a link lasts while both"},
		{"a link that does not end with the key it was made of", mutKeysLinkNeverEnds, "keys: a link lasts while both"},
		{"a link that does not say which way its rule reads", mutKeysLinkNoSense, "rules: a rule gives the link it makes the sense"},
		{"a link whose rule reads both ways that is crossed as one that reads from the resource that refers", mutSenseSymmetricIsForward, "rules: a rule gives the link it makes the sense"},
		{"a link that does not say what made it", mutKeysLinkNoVia, "rules: a link says what made it"},
		{"a link that does not say how strong its rule is", mutKeysLinkNoStrength, "rules: a link says what made it"},
		{"changes that ignore the links that keys make when asked", mutChangesLinksIgnored, "keys: a change of a resource that a key links"},
		{"changes that tell the links that keys make when not asked", mutChangesKeyLinksUnasked, "keys: the changes of a resource tell"},
		{"changes that tell no key", mutChangesNoKeys, "keys: the changes of a resource tell"},
		{"changes that tell a relationship without its sense", mutChangesDropSense, "relationships: the sense of an edge"},
		{"a diff that tells what began and ended in between", mutDiffReportsTransient, "diff: it is the net"},
		{"a diff that tells what began as ended, and the reverse", mutDiffSwapped, "diff: it is the net"},
		{"changes that tell no distance", mutChangesNoDepth, "changes: every change tells how far"},
		{"changes that tell the distance without its sign", mutChangesDepthUnsigned, "changes: every change tells how far"},
		{"changes that tell the farther of the distances of the two ends of the window", mutChangesDepthFarthest, "changes: every change tells how far"},
		{"a diff that tells no key", mutDiffNoKeys, "keys: a diff tells the net"},
		{"a diff from before the history that does not say so", mutDiffNoBeforeStart, "keys: a diff tells the net"},
		{"a path that crosses relationships against their sense when asked to go down", mutPathIgnoresSense, "path: it crosses a relationship in the sense"},
		{"a path that is the first found and not the shortest", mutPathNotShortest, "path: it is the shortest chain"},
		{"a path that is not bounded in its hops", mutPathNoHopBound, "path: a list of relationships limits it"},
		{"a path that crosses relationships that it is limited from", mutPathIgnoresRelationships, "path: a list of relationships limits it"},
		{"a path that is read as of now whatever the instant", mutPathIgnoresInstant, "path: it is read as of an instant"},
		{"a path that does not cross the links that keys make when asked", mutPathIgnoresLinks, "path: it crosses the links that keys make"},
		{"a read that crosses links that goes by the start of the history of its root alone", mutLinksStartOfRootOnly, "keys: a read that crosses links depends on the start"},
		{"a statement that crosses the links that keys make unasked", mutStatementLinksUnasked, "statement: it crosses the links that keys make only when asked"},
		{"a statement that never crosses the links that keys make", mutStatementLinksIgnored, "statement: it crosses the links that keys make only when asked"},
		{"a relationship that a key made that does not say what joined its ends", mutStatementLinkNoVia, "statement: it crosses the links that keys make only when asked"},
		{"a link that does not say which way its rule reads, in a statement", mutKeysLinkNoSense, "statement: it crosses the links that keys make only when asked"},
		{"an answer whose coverage looks at the rows it has, and not at the populations that its pattern reads", mutStatementCoverageOfRowsOnly, "statement: the meta says an answer is complete"},
		{"a statement that tells the start of the history of an environment that the list leaves out", mutStatementStartOfHiddenEnvironment, "statement: an instant before the history starts"},
		{"a read that crosses links that goes by the start of every environment, and tells that of those that the list leaves out", mutLinksStartOfEveryEnvironment, "keys: a read that crosses links depends on the start"},
		{"a feed of populations that holds the changes of every population", mutFeedIgnoresPopulations, "feed: a read of populations holds their changes"},
		{"a feed whose window holds the change at its start", mutFeedFromInclusive, "feed: its pages hold every change once"},
		{"a window with no end of its own that reads the clock again on every page", mutFeedEndFollowsClock, "feed: a window that has no end of its own"},
		{"a read of runs by populations whose window has no end of its own that reads the clock again on every page", mutActionPopulationsEndFollowsClock, "feed: a window that has no end of its own"},
		{"a feed of keys that ignores the kinds it names", mutKeyFeedIgnoresKinds, "keys: the feed of keys tells"},
		{"a feed of keys that tells none that ended", mutKeyFeedMissesRemovals, "keys: the feed of keys tells"},
		{"a feed of keys that depends on the populations of the keys it tells and not on those of the list", mutKeyFeedDependsOnReturnedKeys, "keys: the feed of keys depends on every population"},
		{"a feed of keys that ends the list where the bound on its work ended a page", mutKeyFeedScanEndsTheList, "keys: a page of the feed of keys may be cut"},
		{"a feed of keys whose page is cut by the bound on its work and says nothing of it", mutKeyFeedScanUnnamed, "keys: a page of the feed of keys may be cut"},
		{"a read of runs by populations that ignores the populations", mutActionPopulationsIgnoresPopulations, "action runs: a read by populations returns"},
		{"a read of runs by populations that returns every link of a run", mutActionPopulationsLeakyLinks, "action runs: a read by populations returns"},
		{"a read of runs by populations whose window holds the run at its start", mutActionPopulationsFromInclusive, "action runs: a read by populations has a window"},
		{"a read of runs by populations that comes newest first", mutActionPopulationsNewestFirst, "action runs: a read by populations returns"},
		{"a read of runs by populations that windows and orders by the host's time of finishing", mutActionPopulationsWindowOnFinished, "action runs: a read by populations is windowed"},
		{"an answer that is complete up to an instant before the last run recorded for its list", mutActionSettledIgnoresRuns, "action runs: a read by populations is windowed"},
		{"an event of the commit of a run that says an instant before the run was recorded", mutActionEventAtBeforeRecorded, "action runs: a read by populations is windowed"},
		{"a find that ignores the key it names", mutFindIgnoresKey, "find: a key is found in every environment"},
		{"a find whose labels match when one of them is carried", mutFindLabelsAny, "find: labels match"},
		{"a find that ignores the name it names", mutFindIgnoresName, "find: labels match"},
		{"a find that matches the keys of now whatever the instant", mutFindKeyIgnoresInstant, "find: a key is matched as of the instant"},
		{"a find that does not find a resource that was removed by its keys", mutFindRemovedLosesKeys, "find: a key is matched as of the instant"},
		{"a cursor of a find that does not know the type it left", mutFindCursorLosesType, "find: a key is found in every environment"},
		{"an event that says no instant", mutEventNoAt, "committed: it carries the instant"},
		{"an event that says an instant before its change", mutEventAtBeforeChange, "committed: it carries the instant"},
		{"an event that says an instant after the clock", mutEventAtAfterClock, "committed: it carries the instant"},
		{"a plan that says it costs nothing", mutStatementCostMissing, "statement: the plan has a cost"},
		{"a plan that says its rows are fewer than a run returns", mutStatementCostRowsLow, "statement: the plan has a cost"},
		{"a plan whose cost is what the history holds", mutStatementCostFromData, "statement: the plan has a cost"},
		{"a plan that does not count the relationships of a pattern", mutStatementCostIgnoresHops, "statement: the plan has a cost"},
		{"a relationship whose sense is no part of what it is", mutSenseNotIdentity, "relationships: the sense of an edge"},
		{"a relationship that reads both ways that is crossed as one that reads from the resource that holds it", mutSenseSymmetricIsForward, "relationships: the sense of an edge"},
		{"a page of a history that holds five hundred versions", mutHistoryOldCap, "history: a page holds a thousand"},
		{"a link that keys make that crosses what lies outside the list", mutLeakKeyLinks, "reach: no key, link, find by key"},
		{"a path that starts at what lies outside the list", mutLeakPath, "reach: no path, diff, feed"},
		{"a diff that reads what lies outside the list", mutLeakDiff, "reach: no path, diff, feed"},
		{"a diff that reads what lies outside the list, through the links that keys make", mutLeakDiff, "reach: no key, link, find by key"},
		{"a feed of a population outside the list", mutLeakFeed, "reach: no path, diff, feed"},
		{"a feed of keys that tells the keys of what lies outside the list", mutLeakKeyFeed, "reach: no key, link, find by key"},
		{"a find by a key that finds what lies outside the list", mutLeakFindKeys, "reach: no key, link, find by key"},
		{"a read of the runs of a population outside the list", mutLeakActionPopulations, "reach: no path, diff, feed"},
		{"a size cap that is ignored", mutCapIgnored, "cap: the oldest history"},
		{"a size cap that refuses the writes that pass it", mutCapRefusesWrites, "cap: the oldest history"},
		{"a size cap that expires the newest history first", mutCapExpiresNewest, "cap: the oldest history"},
		{"a size cap that deletes live state", mutCapExpiresLive, "cap: live state is never deleted"},
		{"a size cap that expires the history of every environment", mutCapTouchesOthers, "cap: the oldest history"},
		{"a size cap whose expiry is told to no one", mutCapSilent, "cap: the oldest history"},
		{"a size cap that never says an environment is over it", mutCapNeverOver, "cap: live state is never deleted"},
		{"a size cap that is not reported", mutCapNotReported, "cap: a cap is set for an environment"},
		{"a size cap that is not removed by a cap of zero", mutCapRemovalKeeps, "cap: live state is never deleted"},
		{"a size cap that accepts what is not valid", mutCapAcceptsInvalid, "cap: a cap is set for an environment"},
		{"a sink that sends no event, which tells no commit", mutNoEvent, "committed: every commit is told"},
		{"a live sink that waits for a flush, which tells no commit until it is flushed", mutLiveNeedsFlush, "committed: every commit is told"},
		{"a sink that begins in economy, and says so", mutDefaultsToEconomy, "promptness: a sink is live"},
		{"keys that make no link, among the Ingresses of one group", mutKeysNoLinks, "keys: the resources of one group"},
		{"a link that is seen from the resource that refers and not from the one that holds, for the load balancer that a group shares", mutKeysNoReverse, "keys: the resources of one group"},
		{"keys that make no link, for an Ingress with no annotation", mutKeysNoLinks, "keys: a resource with no annotation"},
		{"a link made of the kind of a key and not its value, for an Ingress with no annotation", mutKeysLinkByKind, "keys: a resource with no annotation"},
		{"a link made of the kind of a key and not its value, for a name that nothing holds", mutKeysLinkByKind, "keys: both forms of the name"},
		{"a find that ignores the key it names, for the two forms of the name of a load balancer", mutFindIgnoresKey, "keys: both forms of the name"},
		{"a find that ignores the key it names, for the ARN of a certificate", mutFindIgnoresKey, "keys: a certificate that several"},
		{"a link that is seen from the resource that refers and not from the one that holds, for a certificate that several resources refer to", mutKeysNoReverse, "keys: a certificate that several"},
		{"a find that names no key, label or name, and no type of an environment, that is answered", mutFindNeedsNoScope, "find: a find that names no key"},
		{"a find of a scope that names no type, that is answered", mutFindScopeNeedsNoType, "find: a find that names no key"},
		{"a read of runs by populations that tells of the links of a run that lie outside the list", mutActionPopulationsLeakyLinks, "reach: a run that touched"},
		{"a find by labels or by name that finds what lies outside the list", mutLeakFindByLabelsAndName, "reach: a find by labels or by name"},
		{"a find that reads the scopes outside the list, by labels and by name", mutLeakFind, "reach: a find by labels or by name"},
		{"a path that crosses what lies outside the list", mutLeakPathThrough, "reach: no path, diff, feed"},
		{"an environment that is being cleared that Info still lists with what is left of it", mutClearListsUsage, "maintenance: a clear hides"},
		{"a feed of keys and a find that depend on the populations that the list leaves out, and tell where their history starts", mutStartOfHiddenPopulations, "reach: what an answer says of where"},
		{"a set of rules that is the one in force, told as a change", mutRulesAlwaysTold, "rules: a changed set is told"},
		{"a set of rules that is the one that was kept, told as a change when the host sends it again", mutRulesAlwaysTold, "rules: the rules that join keys are kept"},
		{"a history that forgets the rules that join keys when it is opened again", mutRulesForgottenOnReopen, "rules: the rules that join keys are kept"},
		{"a history that forgets the caps of its environments when it is opened again", mutCapForgottenOnReopen, "cap: the cap of an environment is kept"},
		{"two holders of one value that no rule joins", mutHoldersIgnored, "rules: two resources that hold one value"},
		{"a link of two holders that is told from both of its ends, as two links", mutHoldersBothWays, "rules: two resources that hold one value"},
		{"a link of two holders made of the kind of a key and not its value", mutKeysLinkByKind, "rules: two resources that hold one value"},
		{"a link from a resource to itself, for the holder of a value", mutKeysSelfLink, "rules: two resources that hold one value"},
		{"a link of two holders that does not say which way its rule reads", mutKeysLinkNoSense, "rules: two resources that hold one value"},
		{"a link of two holders whose rule reads both ways, crossed as one that reads from the resource that holds it", mutSenseSymmetricIsForward, "rules: two resources that hold one value"},
		{"a link of two holders that does not say what made it", mutKeysLinkNoVia, "rules: two resources that hold one value"},
		{"keys that make no link, for two holders of one value", mutKeysNoLinks, "rules: two resources that hold one value"},
		{"a pair of kinds that links where one kind matches", mutPairEitherKind, "rules: a pair of kinds"},
		{"a link of a pair that does not say the second key", mutPairNoSecondKey, "rules: a pair of kinds"},
		{"a pair that reports the greatest shared value", mutPairGreatest, sentencePairEvidence},
		{"a disagreement judged only when a link begins", mutConflictAtStart, sentenceConflictPieces},
		{"a weak link that consumes the place of a strong one", mutWeakAlways, sentenceStrongOnly},
		{"a count that merges two rules of one kind", mutDanglingByKind, "coverage: a reference to a value that nothing"},
		{"a hidden holder that takes a place among the first eight", mutFanOutCountsHidden, sentenceReachBeforeCap},
		{"a cap ordered by name before environment, type or scope", mutFanOutNameFirst, sentenceReachBeforeCap},
		{"a cap that passes all symmetric joins", mutFanOutSkipsSymmetric, sentenceSymmetricCap},
		{"a cut that forgets holders left out at the other endpoint", mutFanOutOneEndpoint, sentenceWindowCut},
		{"a hidden link reported on only one of two visible nodes", mutBeyondOneNode, sentenceBeyondTold},
		{"a relationship of a pair that a key made, in a statement, that does not say what joined its ends", mutStatementLinkNoVia, "rules: a pair of kinds"},
		{"holders that disagree, whose link is never marked", mutConflictNeverMarked, "rules: two holders of one value that disagree"},
		{"holders whose link is always marked", mutConflictAlwaysMarked, "rules: two holders of one value that disagree"},
		{"holders that disagree, whose link is hidden", mutConflictHidesTheLink, "rules: two holders of one value that disagree"},
		{"a reference that joins every holder of its value", mutFanOutUncapped, "rules: a reference joins at most eight"},
		{"a reference that joins the last holders and not the first", mutFanOutLastHolders, "rules: a reference joins at most eight"},
		{"a reference that is cut and does not say how many holders it left out", mutFanOutNoCount, "rules: a reference joins at most eight"},
		{"a reference that is cut and does not name fan-out", mutFanOutNoCause, "rules: a reference joins at most eight"},
		{"a holder that is linked to the first eight of the resources that refer to it, and no more", mutFanOutCapsTheReverse, "rules: a reference joins at most eight"},
		{"a link to what lies outside the list that is told when the read did not ask", mutBeyondUnasked, "reach: a link to what lies outside"},
		{"a link to what lies outside the list that is not told when the read asked", mutBeyondIgnored, "reach: a link to what lies outside"},
		{"a relationship that was declared to what lies outside the list, told as a link that keys made", mutBeyondDeclaredEdges, "reach: a link to what lies outside"},
		{"a link that keys make that crosses what lies outside the list, for a read that asks for what lies beyond it", mutLeakKeyLinks, "reach: a link to what lies outside"},
		{"a reference that only a resource outside the list holds, that a read that did not ask counts as held", mutDanglingIgnoresReach, "reach: a link to what lies outside"},
		{"references that nothing holds that are not counted", mutDanglingNotCounted, "coverage: a reference to a value that nothing"},
		{"an upsert of more keys than a resource carries that is accepted", mutKeysUnbounded, "keys: a resource carries at most"},
		{"a link of two holders that writes a key on each of them", mutHoldersWriteKeys, "keys: a link writes no key"},
		{"values of keys that are read in their folded case", mutKeysFoldValues, "keys: a value is compared byte for byte"},
		{"a projection that returns the whole object", mutProjectionAll, sentenceNamedFacts},
		{"a projection that invents a null for a missing fact", mutProjectionNull, sentenceNamedFacts},
		{"a projection that invents facts for a resource with no details", mutProjectionInventsFacts, sentenceBareFacts},
		{"a find that accepts invalid projections", mutProjectionUnchecked, sentenceFactNames},
		{"a repeated fact written twice", mutProjectionRepeat, sentenceOneFact},
		{"a missing projection on an unresolved neighbour", mutProjectionUnresolved, sentenceUnresolved},
		{"a neighbourhood that shows today's facts in the past", mutNeighbourhoodLatestFacts, sentenceNamedFacts},
		{"a find that shows today's facts in the past", mutFindLatestFacts, sentenceNamedFacts},
		{"a history that gives every version the newest facts", mutHistoryLatestFacts, sentenceNamedFacts},
		{"a projected history outside reach", mutLeakHistory, sentenceBareFacts},
		{"a projected neighbourhood outside reach", mutLeakNeighbourhood, sentenceBareFacts},
		{"a projected find outside reach", mutLeakFind, sentenceBareFacts},
		{"a history count outside the window", mutHistoryCountWhole, sentenceCountWindow},
		{"a history count of only the page", mutHistoryCountPage, sentenceCountWindow},
		{"a count of versions cut without saying so", mutHistoryCountExact, sentenceCountPast},
		{"a count of versions cut at the bound", mutHistoryCountEarly, sentenceCountPast},
		{"a count narrowed by a projection", mutHistoryCountFiltered, sentenceCountWindow},
		{"a count that ignores a page cursor", mutHistoryCountCursor, sentenceCountWindow},
		{"a count of every population", mutLeakCount, sentenceCountReach},
		{"a count that merges scopes", mutCountIgnoresScope, sentenceCountScopes},
		{"a count of zero for a population without live resources", mutCountZeros, sentenceCountScopes},
		{"a count at the wrong instant", mutCountNow, sentenceCountScopes},
		{"a count that ignores an invalid instant", mutCountNow, sentenceReadLimits},
		{"a population count cut without saying so", mutCountAlwaysExact, sentenceCountLimit},
		{"a count that lists a requested population twice", mutCountRepeated, sentenceCountScopes},
		{"population counts in sorted order", mutCountSorted, sentenceCountScopes},
		{"a population count cut at the bound", mutCountEarly, sentenceCountLimit},
		{"a count hiding populations never recorded", mutCountRecordedOnly, sentenceCountCover},
		{"a count that scans without bound", mutCountUnboundedScan, sentenceCountScan},
		{"a count leaving out a lower bound of zero", mutCountDropsUnknown, sentenceCountScan},
		{"a count reporting no matches for an unstarted population", mutCountUnstartedZero, sentenceCountScan},
		{"a walk that omits unresolved neighbours", mutWalkSkipsUnresolved, sentenceUnresolved},
		{"a walk that takes coverage from the whole allow list", mutWalkAllCoverage, sentenceWalkCover},
		{"a walk that ignores neighbour coverage", mutWalkSkipsFarCoverage, sentenceWalkCover},
		{"a walk that ignores root coverage", mutWalkSkipsRootCoverage, sentenceWalkCover},
		{"a tally outside reach", mutLeakTally, sentenceCountReach},
		{"a tally at the wrong instant", mutTallyNow, sentenceTallyGroups},
		{"a tally of the first hop only", mutTallyFirstHop, sentenceTallyWalk},
		{"a tally of every kind", mutTallyAllKinds, sentenceTallyGroups},
		{"a tally that drops resources without the fact", mutTallyDropsMissing, sentenceTallyGroups},
		{"a tally that follows edges as stored", mutNeighbourhoodStoredDirection, sentenceTallyGroups},
		{"a tally that ignores relationship filters", mutNeighbourhoodIgnoresRelationships, sentenceTallyGroups},
		{"a tally that counts a neighbourhood page", mutTallyNodeLimit, sentenceTallyBound},
		{"a tally with no bound on reading facts", mutTallyUnbounded, sentenceTallyBound},
		{"a first-hop tally cut without saying so", mutTallyEdgesExact, sentenceCountLimit},
		{"a tally that accepts any fact name", mutTallyInvalidAttribute, sentenceReadLimits},
		{"a tally that accepts too many far types", mutTallyTooManyKinds, sentenceReadLimits},
		{"a tally that scans all rejected kinds", mutTallyUnboundedScan, sentenceWalkScan},
		{"a tally that normalizes fact numbers", mutTallyReencodes, sentenceTallyValues},
		{"a tally that treats null as no value", mutTallyNullMissing, sentenceTallyValues},
		{"a tally that answers zero for a missing state", mutTallyEmptyRoot, sentenceRootState},
		{"a first hop cut at the bound", mutTallyEarly, sentenceCountLimit},
		{"a breakdown cut at the bound", mutTallyEarly, sentenceTallyBound},
		{"a tally counting two paths to one neighbour", mutTallyCountsPaths, sentenceTallyWalk},
		{"a tally that turns around", mutTallyTurns, sentenceTallyWalk},
		{"a tally that gives ties to up", mutTallyUpWins, sentenceTallyGroups},
		{"a tally reversing the relationship groups", mutTallyRelationshipOrder, sentenceTallyGroups},
		{"a tally reversing the fact groups", mutTallyAttributeOrder, sentenceTallyValues},
		{"a batch that reveals hidden roots", mutLeakLinkedRoot, sentenceCountReach},
		{"a hidden neighbour that takes a place or counts", mutLeakLinkedFar, sentenceCountReach},
		{"a batch that reads only now", mutLinkedNow, sentenceLinkedAt},
		{"a batch that includes every kind", mutLinkedAllKinds, sentenceLinkedAt},
		{"a batch that ignores relationship filters", mutNeighbourhoodIgnoresRelationships, sentenceLinkedAt},
		{"a batch that returns unrequested facts", mutProjectionAll, sentenceLinkedAt},
		{"a separate read for each root", mutLinkedSeparateReads, sentenceLinkedBatch},
		{"a batch without a per-root limit", mutLinkedIgnoresLimit, sentenceLinkedBatch},
		{"a batch counting only what it lists", mutLinkedCountsListed, sentenceLinkedBatch},
		{"a linked count cut without saying so", mutLinkedEdgesExact, sentenceCountLimit},
		{"a batch that accepts no kinds", mutLinkedNeedsNoKinds, sentenceReadLimits},
		{"a batch that accepts too many roots", mutLinkedTooManyRoots, sentenceReadLimits},
		{"a batch that accepts too many nodes per root", mutLinkedTooManyNodes, sentenceReadLimits},
		{"a batch that scans all rejected kinds", mutLinkedUnboundedScan, sentenceWalkScan},
		{"a batch that restarts the scan per root", mutLinkedPerRootScan, sentenceWalkScan},
		{"a batch that finds a root with no state at the instant", mutLinkedNoState, sentenceRootState},
		{"a linked count cut at the bound", mutLinkedEarly, sentenceCountLimit},
		{"a batch listing both edges to one neighbour", mutLinkedExtraLink, sentenceUnresolved},
		{"a batch that lists an unresolved name as live", mutNeighbourhoodAlwaysLive, sentenceUnresolved},
		{"a batch that takes storage order for reference order", mutLinkedStorageOrder, sentenceLinkedOrder},
		{"a walk that infers all senses from the stored direction", mutNeighbourhoodStoredDirection, sentenceTailSenses},
		{"a symmetric tail treated as one-way", mutSenseSymmetricIsForward, sentenceTailSenses},
		{"a walk that forgets names between pages", mutWalkForgetsPage, sentenceParallelEdges},
		{"a walk that expands an unfinished level", mutTallyEarlyFrontier, sentenceWholeLevel},
		{"a deep cut that includes a spurious group", mutTallyEarlyFrontier, sentenceCutLevel},
		{"a walk that charges only current intervals", mutWalkFreeClosed, sentenceIntervalSteps},
		{"a walk that charges only matching kinds", mutWalkFreeFiltered, sentenceIntervalSteps},
		{"a population count that skips dead identities now", mutCountFreeDead, sentenceIdentitySteps},
		{"a population count that reads one page of scopes", mutCountOneScopePage, sentenceManyScopes},
		{"a walk judging the coverage of rejected steps", mutWalkIncidentCoverage, sentenceRejectedCoverage},
		{"a count ignoring a population's later start", mutCountNoLeadingStart, sentenceFirstObservation},
		{"a tally that compacts recorded JSON before grouping", mutTallyCompactsFact, sentenceFactSpacing},
		{"a batch that sees a removal after its presence check", mutLinkedSplitSnapshot, sentenceLinkedSnapshot},
		{"an edge whose attributes are no part of what it is", mutEdgeAttributesNotIdentity, sentenceEdgeIdentity},
		{"an edge that attributes sent again end and begin again", mutEdgeAttributesRepeatReopens, sentenceEdgeIdentity},
		{"an edge whose attributes no read returns", mutEdgeAttributesDropped, sentenceEdgeFacts},
		{"an edge sent with no attributes that reads as one that holds an empty object", mutEdgeAttributesInvented, sentenceEdgeFacts},
		{"changes, diffs and feeds that tell the attributes of an edge", mutEdgeAttributesInChanges, sentenceEdgeSlim},
		{"a diff that does not tell a change of the attributes of an edge", mutDiffIgnoresEdgeAttributes, sentenceEdgeSlim},
		{"attributes of an edge that are held to no bound", mutEdgeAttributesUnbounded, sentenceEdgeBounds},
		{"attributes of an edge whose facts may be of any value", mutEdgeAttributesAnyValue, sentenceEdgeBounds},
		{"a history that holds the attributes of an edge and does not say so", mutEdgeAttributesNotSaid, sentenceEdgeSaid},
		{"a private order of changes that two edges that differ in their attributes alone share", mutEdgeAttributesTieIgnored, sentenceEdgeTie},
		{"edges that differ in their attributes alone listed in the reverse of the order of their bytes", mutEdgeAttributesUnordered, sentenceEdgeOrder},
		{"a statement whose graph tells the attributes of an edge", mutEdgeAttributesInStatement, sentenceEdgeStatement},
		{"attributes of an edge that count against no cap", mutEdgeAttributesNotCounted, sentenceEdgeCap},
		{"a removal of details that leaves the attributes of an edge", mutRedactKeepsEdgeAttributes, sentenceEdgeDetails},
		{"a linked read that follows no link when asked to", mutLinkedIgnoresLinks, sentenceLinkedLinks},
		{"a linked read that follows links it was not asked to", mutLinkedAlwaysLinks, sentenceLinkedLinks},
		{"a linked read that tells the greater of two links that tie", mutLinkedGreatestLink, sentenceLinkedLinks},
		{"a linked read that keeps a link whose keys ended", mutKeysLinkIgnoresIntervals, sentenceLinkedLinkSelection},
		{"a linked read that follows weak links unasked", mutWeakAlways, sentenceLinkedWeak},
		{"a linked read that joins holders the list leaves out", mutLeakKeyLinks, sentenceLinkedHidden},
		{"a linked read that caps the holders before the list", mutFanOutCountsHidden, sentenceLinkedHidden},
		{"a linked read that does not say a reference was capped", mutFanOutNoCause, sentenceLinkedFanOut},
		{"a linked read that calls a capped reference a lower bound", mutLinkedFanOutAtLeast, sentenceLinkedFanOut},
		{"a linked read that caps the referrers of a holder", mutFanOutCapsTheReverse, sentenceLinkedFanOut},
		{"a linked read whose links cost no step", mutLinkedFreeLinks, sentenceLinkedLinkScan},
		{"a linked read that crosses links and goes by the start of its roots", mutLinkedStartOfRootOnly, "keys: a read that crosses links depends"},
		{"a history that runs a procedure for a query that runs none", mutStatementRunsProcedures, sentenceStatementProcedures},
		{"a history that explains a procedure for a query that runs none", mutStatementRunsExplainedProcedures, sentenceStatementProcedures},
		{"a history that refuses the letters of a call wherever they are", mutStatementRefusesTheWordCall, sentenceStatementProcedures},
		{"a history that answers a statement that writes wherever it stands", mutStatementWrites, sentenceStatementWords},
		{"a write after the start that is told as a fault of its shape", mutStatementWriteNotTold, sentenceStatementWords},
		{"a history that does not take FOREACH for a write", mutStatementForeachNotAWrite, sentenceStatementWords},
		{"a history that reads the first of two statements", mutStatementIgnoresRest, sentenceStatementWords},
		{"a history that reads nothing from a comment on", mutStatementStopsAtComment, sentenceStatementWords},
		{"a match that names no object", mutFindNoIncarnation, sentenceFindIncarnation},
		{"a match that names the object that lives now", mutFindLiveIncarnation, sentenceFindIncarnation},
		{"a find that names the objects of what the list leaves out", mutLeakFind, sentenceFindIncarnation},
		{"a linked read that charges the pieces of a link that ended", mutLinkedChargesEndedLinks, sentenceLinkedLinkScan},
		{"a linked read that charges no step for a link of a relationship that was not asked for", mutLinkedFreeExcludedLinks, sentenceLinkedLinkScan},
		{"a linked read that applies the kinds before the cap on a reference", mutLinkedKindsBeforeCap, sentenceLinkedFanOut},
		{"a history that reuses the plan of a window for a query that runs no procedure", mutStatementReusesPlans, sentenceStatementProcedures},
		{"a history that looks for what a call of a procedure would read before it refuses it", mutStatementReadsBeforeRefusing, sentenceStatementProcedures},
		{"a write behind PROFILE that is not told as a write", mutStatementWriteBehindProfile, sentenceStatementWords},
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

// A sentence that no way of breaking the reference is about tests nothing that the table shows: every sentence of the kit is in it. A prefix that begins more than one sentence
// names the first, so that the others are not in the table, and this notices it.
func TestEverySentenceHasAWayOfBreakingTheReferenceThatItIsAbout(t *testing.T) {
	t.Parallel()
	tested := make(map[string]bool)
	for _, test := range mutationCases() {
		tested[sentenceNamed(t, test.sentence).Name] = true
	}
	for _, sentence := range Sentences() {
		assert.True(t, tested[sentence.Name], "the sentence %q is in no row of the table", sentence.Name)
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

// A harness that cannot say that its sink is drained is waited on for silence, measured from the last event that came: an event that comes while the kit waits puts the end of the wait a
// quiet after itself, and events that never stop are not waited on for ever. The clock is stepped, so that no time passes.
func TestSilenceIsMeasuredFromTheLastEvent(t *testing.T) {
	t.Parallel()
	const quiet, limit = 10 * time.Millisecond, 50 * time.Millisecond
	begin := time.Unix(0, 0)
	run := func(arrivals []time.Duration) (bool, time.Duration) {
		now, last := begin, time.Time{}
		sleep := func(d time.Duration) {
			end := now.Add(d)
			for len(arrivals) > 0 && !begin.Add(arrivals[0]).After(end) {
				last, arrivals = begin.Add(arrivals[0]), arrivals[1:]
			}
			now = end
		}
		silent := waitForSilence(quiet, limit, func() time.Time { return last }, func() time.Time { return now }, sleep)
		return silent, now.Sub(begin)
	}

	silent, waited := run(nil)
	assert.True(t, silent)
	assert.Equal(t, quiet, waited, "a sink that tells nothing is waited on for a quiet, from the call")

	silent, waited = run([]time.Duration{4 * time.Millisecond, 7 * time.Millisecond})
	assert.True(t, silent)
	assert.Equal(t, 7*time.Millisecond+quiet, waited, "events that come while the kit waits put the end of the wait a quiet after the last of them, and not after the call")

	var endless []time.Duration
	for at := time.Millisecond; at < 4*limit; at += 5 * time.Millisecond {
		endless = append(endless, at)
	}
	silent, _ = run(endless)
	assert.False(t, silent, "a sink that never stops telling is not waited on for ever")
}

// A history that cannot be opened again cannot show that it keeps its rules and its caps, and the kit says so and does not skip.
func TestAHistoryThatCannotBeOpenedAgainFailsTheSentencesThatNeedToOpenIt(t *testing.T) {
	t.Parallel()
	without := referenceHarness(mutNone)
	without.Reopen = nil
	for _, prefix := range []string{"rules: the rules that join keys are kept", "cap: the cap of an environment is kept"} {
		failures := attempt(sentenceNamed(t, prefix), without)
		require.NotEmpty(t, failures, prefix)
		assert.Contains(t, failures[0], "Harness.Reopen", prefix)
	}
}
