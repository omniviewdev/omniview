// Package graphhistorytest holds contract tests for a window that follows history and for action run history.
// An implementation of [graphhistory.Backend] runs them against itself:
//
//	func TestContract(t *testing.T) {
//		graphhistorytest.Run(t, graphhistorytest.Harness{
//			Open: func(t graphhistorytest.T) graphhistory.Backend { return openMyBackend(t) },
//		})
//	}
//
// Each [Sentence] is one sentence of the seam's contract, in words, and a test of it. The kit imports the standard library and the seam
// and nothing else, as the seam does, so that an implementation in a module of its own needs no more than it needs already.
//
// The sentences wait for a sink's goroutines with real time, up to a few seconds, for what the sink does. For what it does not do, an event that must not come,
// they wait for the sink to be drained ([Harness.Drain]), which no clock decides; a harness that cannot say that has them wait for silence ([Harness.Quiet])
// instead, which a clock does.
package graphhistorytest

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// T is the part of [testing.T] that a sentence uses, so that a test of the kit can watch a sentence fail without failing itself.
type T interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
}

// Harness is what the kit needs of an implementation.
type Harness struct {
	// Open opens a new, empty history that records nothing yet, and sees that it is closed when the test ends. Every sentence opens its own.
	Open func(t T) graphhistory.Backend
	// Pass makes time pass for the history, so that two frames sent one after the other are stamped apart. Without it the kit sleeps two
	// milliseconds, which is enough for a history on the system's clock.
	Pass func()
	// Hold makes the sink hold back the frames of the populations it is given until the function it returns is called, whatever the
	// promptness, and commit those of every other population as it would. It is how the kit tells whether an instant that is
	// complete up to depends on the list of the call alone. A sink that cannot hold frames cannot be told to keep that sentence, and the sentence
	// fails without it: one that was not run has not passed.
	Hold func(t T, backend graphhistory.Backend, populations ...graphhistory.Population) (release func())
	// Reopen closes the history it is given, as a host that stops does, and opens the same history again, as a host that starts does, and returns the backend that is
	// open then: what the history keeps is what it holds again, and what only the process that closed it held is gone. It sees that the backend it returns is closed
	// when the test ends, as Open does. It is how the kit tells whether the history keeps the rules that join keys and the caps of its environments, as it keeps what it
	// recorded, and not only the sink that was given them. A history that cannot be opened again cannot be told to keep the sentences that ask, and they fail without
	// it: one that was not run has not passed.
	Reopen func(t T, backend graphhistory.Backend) graphhistory.Backend
	// Drain blocks until the sink has told the handler of every commit that it has made: every event that the frames committed so far give rise to has been delivered, and none is
	// on its way, whatever the sink holds events back for, such as a throttle on how often it notices a change or a goroutine that delivers them. The kit flushes the sink before it
	// calls Drain, so that every frame it was given has been committed. It is how the kit tells that nothing more is told, and takes the place from which what is told next is what it
	// does next, without waiting for a time to pass: the outcome of a sentence then never depends on how long a sink takes. It is optional, and fails t when the sink does not
	// drain. A harness that sets none has the kit wait for silence instead (see Quiet), which depends on the clock.
	Drain func(t T, backend graphhistory.Backend)
	// Quiet is how long the kit waits for silence when Drain is not set: until no event has come for Quiet, measured from the last event that came. It is a time, so it must be longer
	// than the longest that the sink delays an event by after the commit that gave rise to it (a throttle on how often it notices a change, a goroutine that delivers them), and a sink that
	// throttles its notices must set it above the throttle, or a sentence that waits for the absence of an event fails it, or passes a sink that tells one late. It is fifty milliseconds
	// when zero, and ignored when Drain is set.
	Quiet time.Duration
	// Timeout is how long the kit waits for what a sink does on goroutines of its own. It is five seconds when zero.
	Timeout time.Duration
}

// Sentence is one sentence of the contract, in words, and a test of it.
type Sentence struct {
	Name string
	Run  func(t T, harness Harness)
}

// Run runs every sentence as a subtest.
func Run(t *testing.T, harness Harness) {
	t.Helper()
	for _, sentence := range Sentences() {
		t.Run(sentence.Name, func(t *testing.T) { sentence.Run(t, harness) })
	}
}

// Sentences lists the sentences of the contract that the kit tests.
func Sentences() []Sentence {
	return []Sentence{
		{"committed: it is sent after the frames are committed, and the handler may read", sentenceSentAfterCommit},
		{"committed: it names every population whose committed frames changed what a read returns", sentenceNamesEveryChange},
		{"committed: an empty batch and a frame that changes nothing name nothing", sentenceNamesNothingForNoChange},
		{"committed: a reset and a complete snapshot name their population, though no resource changed", sentenceObservationIsNamed},
		{"committed: every commit is told, one after the other", sentenceEveryCommitIsTold},
		{"committed: more populations than an event holds are an overflow of their environments, never named and never lost", sentenceOverflow},
		{"committed: a handler that does not return holds up many commits and loses none: every population is named or its environment overflowed", sentenceSlowHandlerLosesNoCommit},
		{"settled: every read answers it in canonical form, or says nothing", sentenceSettledEveryRead},
		{"settled: with no frame of the list waiting it is not before the last frame of the list", sentenceSettledNotBeforeTheLastFrame},
		{"settled: it holds back while a frame of the list is not committed", sentenceSettledHoldsBack},
		{"settled: it never goes back for one list and is never later than the clock", sentenceSettledNeverGoesBack},
		{"settled: it belongs to the list of the call, so a frame held for another population does not hold it back", sentenceSettledPerList},
		{"promptness: a sink is live until it is told otherwise, and says so in Info", sentencePromptnessDefault},
		{"promptness: either level can be set at any time and Info says which", sentencePromptnessSettable},
		{"promptness: a value that is not a level is invalid and changes nothing", sentencePromptnessInvalid},
		{"promptness: no frame is lost whatever the level, and a change of level loses none", sentencePromptnessLosesNothing},
		{"promptness: live commits without a flush", sentenceLiveCommitsWithoutAFlush},
		{"action runs: a denied attempt is committed once without a flush", sentenceActionAttempt},
		{"action runs: a run keeps its origin and an invalid origin is refused", sentenceActionOrigin},
		{"action runs: only the exact authorized identity and incarnation are returned", sentenceActionIsolation},
		{"action runs: evidence is kept across reconnects", sentenceActionReconnect},
		{"action runs: pages are ordered by finish time and ID", sentenceActionPages},
		{"action runs: projected page bytes are bounded without skipping runs", sentenceActionBytePages},
		{"action runs: expiry removes old attempts from reads", sentenceActionExpire},
		{"action runs: a clear hides the entire environment until complete and leaves others alone", sentenceActionClear},
		{"action runs: a new clear fence must follow every durable recording stamp", sentenceActionClearFence},
		{"action runs: admission, not wall-clock start, decides whether a run can be recorded after clear", sentenceActionClearAdmission},
		{"history: versions come newest first, a page at a time, each replacing the one before it", sentenceHistoryPages},
		{sentenceNamedFacts, sentenceAttributesOfEachState},
		{sentenceBareFacts, sentenceBareAndHiddenFacts},
		{sentenceFactNames, sentenceAttributeBounds},
		{sentenceOneFact, sentenceRepeatedFact},
		{sentenceCountWindow, sentenceHistoryCountWindow},
		{sentenceCountPast, sentenceHistoryCountBound},
		{sentenceCountScopes, sentenceCountPopulations},
		{sentenceCountLimit, sentenceCountBound},
		{sentenceCountCover, sentenceCountCoverage},
		{sentenceCountScan, sentencePopulationScan},
		{sentenceWalkScan, sentenceFilteredScan},
		{sentenceWalkCover, sentenceWalkCoverage},
		{sentenceRootState, sentenceRootsWithNoState},
		{sentenceUnresolved, sentenceOneUnresolvedNeighbour},
		{sentenceTallyValues, sentenceTallyRecordedBytes},
		{sentenceTallyGroups, sentenceTallyFirstHop},
		{sentenceTallyWalk, sentenceTallyDeeper},
		{sentenceTallyBound, sentenceTallyLimits},
		{sentenceLinkedBatch, sentenceLinkedManyRoots},
		{sentenceLinkedAt, sentenceLinkedInstant},
		{sentenceCountReach, sentenceReachBeforeCounting},
		{sentenceReadLimits, sentenceCountedReadBounds},
		{sentenceLinkedOrder, sentenceLinkedAdmittedOrder},
		{sentenceTailSenses, sentenceLargeWalkSenses},
		{sentenceParallelEdges, sentenceOneNameManyLabels},
		{sentenceWholeLevel, sentenceFinishLevelBeforeExpanding},
		{sentenceCutLevel, sentenceCutOnlyRealGroups},
		{sentenceIntervalSteps, sentenceChargeBeforeFilters},
		{sentenceIdentitySteps, sentenceSameScanNowAndThen},
		{sentenceManyScopes, sentenceCountEveryScope},
		{sentenceRejectedCoverage, sentenceIgnoreRejectedPopulations},
		{sentenceFirstObservation, sentenceReadBeforeObservation},
		{sentenceFactSpacing, sentenceKeepFactSpacing},
		{sentenceLinkedSnapshot, sentenceConcurrentLinkedReads},
		{"neighbourhood: down crosses an edge from the end its relationship reads from, and up from the other, whichever way it is stored", sentenceNeighbourhoodSense},
		{"neighbourhood: a list of relationships limits the edges that are followed", sentenceNeighbourhoodRelationships},
		{"neighbourhood: a bound that cuts the answer is named, and no link names a node that is not returned", sentenceNeighbourhoodBounds},
		{"neighbourhood: a cut shares its room between the kinds, so that a small one does not vanish behind a large one", sentenceNeighbourhoodSharesItsCut},
		{"neighbourhood: a node says how its name stands now, and whether only a relationship names it", sentenceNeighbourhoodStates},
		{"find: a prefix matches the names of one type byte for byte, in order of scope key and name", sentenceFindPrefix},
		{"find: a cursor continues where the order was left, and every match comes once", sentenceFindPages},
		{"find: a resource that was removed is found only when asked, as the last state it had", sentenceFindRemoved},
		{"changes: a window is after its start and up to its end, and says what began, changed and ended", sentenceChangesWindow},
		{"changes: a window holds what the shared cut of the neighbourhood holds", sentenceChangesOfASharedCut},
		{"changes: the pages of a window hold every change of it once, in order of time", sentenceChangesPages},
		{"statement: the answer is the envelope of the seam and holds only what the list holds", sentenceStatementEnvelope},
		{"statement: text that writes, that is not a statement or that is too long is invalid", sentenceStatementRefusals},
		{"statement: an instant before the history starts has no history to read, and the start of an environment that the list leaves out decides nothing", sentenceStatementBeforeTheStart},
		{"statement: the language names no environment: one written as a property, a key, an option, an argument or a column is refused at the word", sentenceStatementNamesNoEnvironment},
		{"statement: no column, cell, line of a plan or notice of an answer holds the handle of an environment", sentenceStatementShowsNoEnvironment},
		{"statement: a node that a pattern names is one resource: two environments of the list that hold it make the statement ambiguous, and one connection reads it", sentenceStatementNamedNodeIsOne},
		{"statement: a refusal says what is wrong and where, with a code and the place from its beginning to its end", sentenceStatementRefusalSaysWhere},
		{"coverage: a population says since when it is observed, and the gaps in the time after", sentenceCoverageGaps},
		{"coverage: a read says that it is partial when it depends on a population that was not observed", sentenceCoverageReads},
		{"coverage: a list that holds one scope of a population that was recorded for every scope has its gap, for that scope alone", sentenceCoverageOfAScope},
		{"catalog: it counts what the allowed populations hold now", sentenceCatalogCounts},
		{"settled: no read goes back for one list, whichever it is", sentenceSettledEveryReadKeepsOn},
		{"reach: a root outside the list, or never recorded, is not found by any read", sentenceReachRoots},
		{"reach: no read returns, counts or walks through what lies outside the list", sentenceReachAnswers},
		{"reach: a statement reads nothing outside the list", sentenceReachStatements},
		{"listing: the parts of a listing commit as they come, in order with the changes that arrive while it is open, and the listing names them", sentenceListingParts},
		{"listing: an end or a part of a listing that is not open records nothing, and a reset ends the listing that is open", sentenceListingNotOpen},
		{"frames: a resource is of the scope of the population that holds it, and a frame that holds another is invalid and records nothing", sentenceFrameScope},
		{"relationships: an edge that two origins declare is one link and one count, and the origin that opened it keeps it", sentenceEdgeOrigins},
		{"relationships: a resource that is recreated closes its links, and the ones it declares open anew", sentenceEdgeRecreation},
		{"history: an incarnation that is empty makes no claim, and one that differs from the one named recreates", sentenceHistoryIncarnation},
		{"statement: the meta says an answer is complete only when no bound cut it and every population it depends on was observed", sentenceStatementMeta},
		{"statement: an instant that the history noticed after a gap carries the gap, for a node and for a relationship, at its beginning and at its end", sentenceStatementGaps},
		{"maintenance: an expiry raises the history start to its horizon, and what ended at or before it is not read", sentenceMaintenanceExpire},
		{"maintenance: what ended at or before the horizon of an expiry is not read, though a frame that was queued before it is written after", sentenceMaintenanceQueued},
		{"maintenance: a clear hides the environment until its pass ends, and its history starts at the fence of the pass", sentenceMaintenanceClear},
		{"maintenance: an abandoned pass holds the environment again, with what it left", sentenceMaintenanceAbandon},
		{"keys: every reference to a value that a resource holds is a link to it, and nothing else is", sentenceKeysLinkTheHolder},
		{"keys: the resources of one group that name one load balancer are all linked to it", sentenceKeysShareALoadBalancer},
		{"keys: a resource with no annotation is linked by what its status names, and the links go on from there", sentenceKeysNeedNoAnnotations},
		{"keys: both forms of the name of a load balancer link to it, and a name that nothing holds links to nothing", sentenceKeysTakeBothNames},
		{"keys: a certificate that several resources refer to is found by its ARN, and linked from all of them", sentenceKeysHoldACertificate},
		{"keys: a change of a resource that a key links is a change of what is linked to it", sentenceKeysChangeWithTheirHolder},
		{"keys: an upsert gives the complete set of keys, and a key that it leaves out ends", sentenceKeysAreTheCompleteSet},
		{"keys: a resource that is recreated or removed ends its keys, and the links they made", sentenceKeysEndWithTheirResource},
		{"keys: a link lasts while both of its keys are carried", sentenceKeysLastWhileBothAreCarried},
		{"keys: the changes of a resource tell the keys it gained and lost, and the links that keys made when asked", sentenceKeysChangesTellTheLinks},
		{"keys: a diff tells the net of the keys and links between two instants", sentenceKeysDiffTellTheNet},
		{"keys: the feed of keys tells those that began and ended in a window, of the kinds it names", sentenceKeyFeedTellsTheKeys},
		{"keys: the feed of keys depends on every population that the list holds, whether or not a key of it is told", sentenceKeyFeedDependsOnTheList},
		{"keys: a page of the feed of keys may be cut by the bound on its work, and then says so and gives a cursor", sentenceKeyFeedMayBeCutByItsWork},
		{"rules: a link is made by a rule, between a reference and a holder of the same kind and value", sentenceRulesJoinByKindAndValue},
		{"rules: a link says what made it: the kind, the value, the rule and its strength", sentenceRulesSayWhatMadeTheLink},
		{"rules: a rule gives the link it makes the sense it names", sentenceRulesGiveTheLinkItsSense},
		{"rules: a set replaces the one before it, and one that breaks a bound changes nothing", sentenceRulesAreASet},
		{"rules: a changed set is told for every environment, and the same set is not", sentenceRulesAreTold},
		{"find: a key is found in every environment and type that holds it, in order, and a reference is no holder", sentenceFindKeyAcrossEnvironments},
		{"find: labels match when a resource carries every one of them, and a name matches in full", sentenceFindLabelsAndName},
		{"find: a key is matched as of the instant, and a resource that was removed is found by its last keys", sentenceFindKeyAsOfAnInstant},
		{"find: a find that names no key, label or name reads one type of one environment, and a scope is of a type", sentenceFindNeedsAScope},
		{"changes: every change tells how far its resource is from the root of the read, down or up, at the nearer of its two distances", sentenceChangesTellTheirDistance},
		{"diff: it is the net of the changes between two instants", sentenceDiffIsTheNet},
		{"path: it is the shortest chain of relationships from one resource to another", sentencePathIsTheShortest},
		{"path: it crosses a relationship in the sense it reads in, or either way when asked", sentencePathKeepsTheSense},
		{"path: a list of relationships limits it, and the hops it crosses are bounded", sentencePathIsLimited},
		{"path: it is read as of an instant", sentencePathIsReadAsOfAnInstant},
		{"path: it crosses the links that keys make only when asked", sentencePathCrossesLinksWhenAsked},
		{"keys: a read that crosses links depends on the start of the history of every environment that the list holds", sentenceLinkedReadsDependOnEveryEnvironmentOfTheList},
		{"statement: it crosses the links that keys make only when asked, and says what joined their ends", sentenceStatementCrossesLinksWhenAsked},
		{sentenceLinkedLinks, sentenceLinkedCrossesLinks},
		{sentenceLinkedLinkSelection, sentenceLinkedSelectsLinks},
		{sentenceLinkedWeak, sentenceLinkedWeakLinksAreOptIn},
		{sentenceLinkedHidden, sentenceLinkedHiddenHolders},
		{sentenceLinkedFanOut, sentenceLinkedCapsReferences},
		{sentenceLinkedLinkScan, sentenceLinkedLinksCostSteps},
		{sentenceStatementProcedures, sentenceStatementRefusesProcedures},
		{sentenceStatementWords, sentenceStatementRefusesEveryWrite},
		{sentenceFindIncarnation, sentenceFindNamesTheObject},
		{"feed: a read of populations holds their changes, with the relationships and keys of their resources", sentenceFeedHoldsThePopulationsItNames},
		{"feed: its pages hold every change once, and windows that follow each other tile", sentenceFeedPagesAndWindows},
		{"feed: a window that has no end of its own is fixed by its first page, so that a change that commits late, or a run that is recorded after it, is in the window that follows", sentenceWindowsAreFixedByTheirFirstPage},
		{"action runs: a read by populations returns the runs that link their resources, oldest first, with those links and no other", sentenceActionPopulationsReturnTheirRuns},
		{"action runs: a read by populations has a window that is after its start and up to its end", sentenceActionPopulationsHaveAWindow},
		{"action runs: a read by populations is windowed and ordered by when each run was recorded, so that a run that finished earlier and is recorded late is in the window that follows", sentenceActionPopulationsAreWindowedByTheirRecording},
		{"committed: it carries the instant its commit is complete up to", sentenceCommittedCarriesAnInstant},
		{"relationships: the sense of an edge is part of what it is, and every read returns it", sentenceEdgeSense},
		{"history: a page holds a thousand versions, and no more", sentenceHistoryHoldsAThousand},
		{"statement: the plan has a cost that the text and the bounds make, the same for a plan and a run", sentenceStatementCost},
		{"cap: the oldest history of an environment expires first, and a write is never refused", sentenceCapExpiresTheOldestFirst},
		{"cap: live state is never deleted, and an environment whose live state is over its cap says so", sentenceCapNeverDeletesLiveState},
		{"cap: a cap is set for an environment that holds history, and is reported against what it holds", sentenceCapIsAnEnvironmentsToSet},
		{"reach: no key, link, find by key or feed of keys names what lies outside the list", sentenceReachKeys},
		{"reach: no path, diff, feed or read of runs by populations names what lies outside the list", sentenceReachWalks},
		{"reach: a run that touched what lies outside the list tells of what the list holds only", sentenceReachRuns},
		{"reach: a find by labels or by name, in no environment or type of its own, finds what the list holds and nothing outside it", sentenceReachFinds},
		{"reach: what an answer says of where the history starts, and of reaching before it, is that of what the list holds, whatever a population outside it began recording since", sentenceReachStarts},
		{"rules: the rules that join keys are kept with the history, so that a history that is opened again joins keys with them, and the same set sent again is no change", sentenceRulesAreKept},
		{"cap: the cap of an environment is kept with the history, and the history of the environment gives way to it after the history is opened again", sentenceCapIsKept},
		{sentenceHoldersJoin, sentenceRulesJoinHoldersOfOneValue},
		{sentencePairJoin, sentenceRulesJoinAPairOfKinds},
		{sentencePairEvidence, sentencePairUsesLeastValues},
		{sentenceConflictMarked, sentenceRulesMarkTheDisagreementOfTwoHolders},
		{sentenceConflictPieces, sentenceConflictFollowsTime},
		{sentenceFanOutCapped, sentenceRulesCapWhatAReferenceJoins},
		{sentenceReachBeforeCap, sentenceReachPrecedesTheCap},
		{sentenceWindowCut, sentenceCutCountsDistinctHolders},
		{sentenceSymmetricCap, sentenceSymmetricJoinsAreCapped},
		{sentenceStrongOnly, sentenceWeakLinksAreOptIn},
		{sentenceBeyondTold, sentenceReachTellsWhatLiesBeyondTheListOnlyWhenAsked},
		{sentenceDangling, sentenceCoverageCountsTheReferencesNothingHolds},
		{"keys: a resource carries at most the bound, and an upsert of more is not valid and changes nothing", sentenceKeysAResourceCarriesAtMostTheBound},
		{"keys: a link writes no key: reading the links of two holders adds no key to either", sentenceKeysALinkWritesNoKey},
		{"keys: a value is compared byte for byte, so that a keyed hash joins as any value does", sentenceKeysAreComparedByteForByte},
		{sentenceEdgeFacts, sentenceEdgeAttributesAreReturned},
		{sentenceEdgeIdentity, sentenceEdgeAttributesAreIdentity},
		{sentenceEdgeSlim, sentenceEdgeAttributesAreSlim},
		{sentenceEdgeBounds, sentenceEdgeAttributeBounds},
		{sentenceEdgeSaid, sentenceEdgeAttributesAreSaid},
		{sentenceEdgeTie, sentenceEdgeAttributesTie},
		{sentenceEdgeOrder, sentenceEdgeAttributesAreInOrder},
		{sentenceEdgeDetails, sentenceEdgeAttributesAreDetails},
		{sentenceEdgeStatement, sentenceEdgeAttributesAreNotInStatements},
		{sentenceEdgeCap, sentenceEdgeAttributesCount},
	}
}

const (
	eventuallyTimeout  = 5 * time.Second
	defaultQuiet       = 50 * time.Millisecond
	passDelay          = 2 * time.Millisecond
	kitEnvironmentName = "kit"
	kitUIDScheme       = "kit.uid"
	// pageSize is how many versions or matches a read of the kit asks for, and smallPage the page of the read a handler makes.
	pageSize  = 10
	smallPage = 5
	// twoVersions is what a resource has after a second revision of it was committed, and threeVersions what it has after a third.
	twoVersions   = 2
	threeVersions = 3
	// heldCommits is how many commits a handler that does not return holds up: more than any queue that a sink keeps for it.
	heldCommits = 2048
	// latePopulations are committed once each when the handler has held up heldCommits: the events of a sink that drops what comes past a bound.
	latePopulations = 8
	// firstHeldRevision is the revision the first commit that is given while the handler is held up carries.
	firstHeldRevision = 2
)

// eventLog collects the commit events a sink sends, and runs a hook in the handler for each.
type eventLog struct {
	mu     sync.Mutex
	events []graphhistory.Event
	// last is when the last event came, and the zero time while none has.
	last     time.Time
	onCommit func(graphhistory.Event)
}

func (l *eventLog) add(event graphhistory.Event) {
	if event.Kind != graphhistory.EventCommitted {
		return
	}
	l.mu.Lock()
	l.events = append(l.events, event)
	l.last = time.Now()
	hook := l.onCommit
	l.mu.Unlock()
	if hook != nil {
		hook(event)
	}
}

// lastAt says when the last event came, and the zero time while none has.
func (l *eventLog) lastAt() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last
}

func (l *eventLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.events)
}

func (l *eventLog) since(mark int) []graphhistory.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events[min(mark, len(l.events)):])
}

// names reports whether an event names a population, by itself or as part of an environment that overflowed.
func names(event graphhistory.Event, population graphhistory.Population) bool {
	return slices.Contains(event.Populations, population) || slices.Contains(event.Overflow, population.Environment)
}

func (l *eventLog) namedSince(mark int, population graphhistory.Population) bool {
	return slices.ContainsFunc(l.since(mark), func(event graphhistory.Event) bool { return names(event, population) })
}

// kit is one sentence's history, with the events it sent.
type kit struct {
	t      T
	h      Harness
	b      graphhistory.Backend
	env    graphhistory.Environment
	events *eventLog
	ctx    context.Context
}

func start(t T, harness Harness) *kit {
	t.Helper()
	backend := harness.Open(t)
	if backend == nil {
		t.Fatalf("Harness.Open returned no backend")
	}
	log := &eventLog{mu: sync.Mutex{}, events: nil, last: time.Time{}, onCommit: nil}
	backend.SetEventHandler(log.add)
	ctx := context.Background()
	env, err := backend.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: kitUIDScheme, Value: kitEnvironmentName, Strong: true, Exclusive: false}}, DisplayName: kitEnvironmentName,
	})
	if err != nil {
		t.Fatalf("EnsureEnvironment: %v", err)
	}
	return &kit{t: t, h: harness, b: backend, env: env, events: log, ctx: ctx}
}

// pop names a population of the kit's environment: every scope of a type.
func (k *kit) pop(typ string) graphhistory.Population {
	return graphhistory.Population{Environment: k.env, Type: typ, Scope: ""}
}

// upsert is a resource at a revision: a new version when it is not the revision the resource has.
func upsert(scope, name, revision string) graphhistory.Upsert {
	return graphhistory.Upsert{
		Scope: scope, Name: name, Incarnation: "", Labels: map[string]string{labelRev: revision}, WithheldLabels: nil, Attributes: nil, SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
	}
}

func ref(population graphhistory.Population, name string) graphhistory.Ref {
	return graphhistory.Ref{Environment: population.Environment, Type: population.Type, Scope: population.Scope, Name: name}
}

func (k *kit) must(what string, err error) {
	k.t.Helper()
	if err != nil {
		k.t.Fatalf("%s: %v", what, err)
	}
}

// quiet returns when the sink has told everything that it will tell of what it was given, so that an event that comes after it is the doing of what the sentence does next, and one
// that does not come is one that the sink does not tell. It commits what is queued, so that every frame has been, and then waits for the sink to be drained ([Harness.Drain]), which
// takes no time that a clock measures. A harness that cannot say so is waited on for silence ([Harness.Quiet]), measured from the last event that came.
func (k *kit) quiet() {
	k.t.Helper()
	k.flush()
	if k.h.Drain != nil {
		k.h.Drain(k.t, k.b)
		return
	}
	if !waitForSilence(cmpOr(k.h.Quiet, defaultQuiet), cmpOr(k.h.Timeout, eventuallyTimeout), k.events.lastAt, time.Now, time.Sleep) {
		k.t.Fatalf("a sink did not go quiet: events kept coming, and none stopped for %v", cmpOr(k.h.Quiet, defaultQuiet))
	}
}

// waitForSilence waits until no event has come for quiet, measured from the last one that did, or from the call when none has come since: an event that comes while it waits puts
// the end of the wait a quiet after itself. It says false when events kept coming for as long as limit. lastEvent says when the last event came, the zero time while none has,
// and now and sleep are the clock, which a test of it steps.
func waitForSilence(quiet, limit time.Duration, lastEvent func() time.Time, now func() time.Time, sleep func(time.Duration)) bool {
	began := now()
	for {
		from := began
		if last := lastEvent(); last.After(from) {
			from = last
		}
		wait := from.Add(quiet).Sub(now())
		if wait <= 0 {
			return true
		}
		if now().Sub(began) >= limit {
			return false
		}
		sleep(wait)
	}
}

func cmpOr(value, otherwise time.Duration) time.Duration {
	if value == 0 {
		return otherwise
	}
	return value
}

func (k *kit) pass() {
	if k.h.Pass != nil {
		k.h.Pass()
		return
	}
	time.Sleep(passDelay)
}

func (k *kit) eventually(what string, condition func() bool) {
	k.t.Helper()
	for end := time.Now().Add(cmpOr(k.h.Timeout, eventuallyTimeout)); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if condition() {
			return
		}
	}
	k.t.Fatalf("timed out waiting for %s", what)
}

// snapshot lists the resources of a population whole, with one version each.
func (k *kit) snapshot(population graphhistory.Population, resources ...string) {
	k.t.Helper()
	upserts := make([]graphhistory.Upsert, len(resources))
	for i, name := range resources {
		upserts[i] = upsert(population.Scope, name, "1")
	}
	k.must("BeginSnapshot", k.b.BeginSnapshot(population))
	k.must("SnapshotPart", k.b.SnapshotPart(population, upserts))
	k.must("EndSnapshot", k.b.EndSnapshot(population, true))
}

// change gives a resource the content of a revision: a new version when the revision is not the one it has.
func (k *kit) change(population graphhistory.Population, name, revision string) {
	k.t.Helper()
	k.must("Update", k.b.Update(population, []graphhistory.Upsert{upsert(population.Scope, name, revision)}, nil))
}

func (k *kit) flush() {
	k.t.Helper()
	k.must("Flush", k.b.Flush(k.ctx))
}

// history reads the versions of a resource that the history holds: any error of the read fails the sentence, a resource that is not found
// as much as another.
func (k *kit) history(allow []graphhistory.Population, population graphhistory.Population, name string) graphhistory.HistoryResult {
	k.t.Helper()
	result, err := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: ref(population, name), From: "", To: "", Limit: pageSize, Cursor: "", Allow: allow})
	k.must("History", err)
	return result
}

// historySoFar reads the versions of a resource that the sink may not have committed yet, for a sentence that waits for it. A resource that the
// history does not hold yet is not found, as the seam says of one that was never recorded, so its history is empty, and the instant an answer would
// be complete up to is that of a read of the same list that began before the history was read: the seam takes the instant before a read begins, and
// one taken after would vouch for a commit that the read did not see. So the list is read first.
func (k *kit) historySoFar(allow []graphhistory.Population, population graphhistory.Population, name string) graphhistory.HistoryResult {
	k.t.Helper()
	catalog, catalogErr := k.b.Catalog(k.ctx, graphhistory.CatalogQuery{Allow: allow})
	k.must("Catalog", catalogErr)
	result, err := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: ref(population, name), From: "", To: "", Limit: pageSize, Cursor: "", Allow: allow})
	if errors.Is(err, graphhistory.ErrNotFound) {
		return graphhistory.HistoryResult{
			Versions: nil, Next: "", Coverage: graphhistory.Coverage{Partial: false, Unobserved: nil, UnobservedTotal: 0, HistoryStart: "", BeforeHistoryStart: false},
			Truncation: graphhistory.Cut(), Settled: catalog.Settled,
		}
	}
	k.must("History", err)
	return result
}

func micros(t T, what string, instant graphhistory.Instant) int64 {
	t.Helper()
	value, err := instant.Micros()
	if err != nil {
		t.Errorf("%s is %q, which is not an instant in canonical form", what, instant)
	}
	return value
}

func sentenceSentAfterCommit(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	var mu sync.Mutex
	var told, seen int
	k.events.onCommit = func(event graphhistory.Event) {
		if !names(event, a) {
			return
		}
		result, err := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: ref(a, nameW0), From: "", To: "", Limit: smallPage, Cursor: "", Allow: []graphhistory.Population{a}})
		mu.Lock()
		defer mu.Unlock()
		told++
		if err == nil && len(result.Versions) > 0 {
			seen++
		}
	}
	k.snapshot(a, nameW0)
	k.eventually("an event that names the population", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return told > 0
	})
	mu.Lock()
	defer mu.Unlock()
	if seen != told {
		t.Errorf("a read inside the handler of an event that named the population saw its frame %d times of %d", seen, told)
	}
}

func sentenceNamesEveryChange(t T, harness Harness) {
	k := start(t, harness)
	a, b := k.pop(typeWidgets), k.pop("gadgets")
	// An economical sink commits what it was given together, which is what an event must name every population of.
	k.must("SetPromptness", k.b.SetPromptness(graphhistory.PromptnessEconomy))
	k.snapshot(a, nameW0)
	k.snapshot(b, nameG0)
	k.flush()
	k.eventually("both populations to be named", func() bool { return k.events.namedSince(0, a) && k.events.namedSince(0, b) })
	k.quiet()
	mark := k.events.count()

	k.change(a, nameW0, "2")
	k.flush()
	k.eventually("the changed population to be named", func() bool { return k.events.namedSince(mark, a) })
	k.quiet()
	if k.events.namedSince(mark, b) {
		t.Errorf("an event named a population that nothing changed")
	}
}

func sentenceNamesNothingForNoChange(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	k.snapshot(a, nameW0)
	k.eventually("the population to be named", func() bool { return k.events.namedSince(0, a) })
	k.quiet()
	mark := k.events.count()

	k.must("Update (an empty batch)", k.b.Update(a, nil, nil))
	k.change(a, nameW0, "1")
	k.flush()
	k.quiet()
	if k.events.namedSince(mark, a) {
		t.Errorf("an event named a population for an empty batch or for a frame that gave a resource the content it had")
	}
}

func sentenceEveryCommitIsTold(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	k.snapshot(a, nameW0)
	for revision := 2; revision <= 6; revision++ {
		k.eventually("the population to be named", func() bool { return k.events.namedSince(0, a) })
		k.quiet()
		mark := k.events.count()
		k.change(a, nameW0, strconv.Itoa(revision))
		k.eventually(fmt.Sprintf("an event for revision %d", revision), func() bool { return k.events.namedSince(mark, a) })
	}
}

func sentenceOverflow(t T, harness Harness) {
	k := start(t, harness)
	k.must("SetPromptness", k.b.SetPromptness(graphhistory.PromptnessEconomy))
	populations := make([]graphhistory.Population, 0, graphhistory.MaxAllow+1)
	for i := range graphhistory.MaxAllow + 1 {
		population := k.pop("type-" + strconv.Itoa(i))
		populations = append(populations, population)
		k.snapshot(population, "r-0")
	}
	k.flush()
	k.eventually("every population to be named or its environment to overflow", func() bool {
		return !slices.ContainsFunc(populations, func(population graphhistory.Population) bool { return !k.events.namedSince(0, population) })
	})
	for _, event := range k.events.since(0) {
		if len(event.Populations) > graphhistory.MaxAllow {
			t.Errorf("an event names %d populations, and an event holds at most %d", len(event.Populations), graphhistory.MaxAllow)
		}
		for _, environment := range event.Overflow {
			if slices.ContainsFunc(event.Populations, func(population graphhistory.Population) bool { return population.Environment == environment }) {
				t.Errorf("an event names a population of an environment it says overflowed")
			}
		}
	}
}

func sentenceSettledEveryRead(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	k.snapshot(a, nameW0)
	k.flush()
	allow := []graphhistory.Population{a}
	root := ref(a, nameW0)
	answers := make(map[string]graphhistory.Instant)
	history, err := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: root, From: "", To: "", Limit: pageSize, Cursor: "", Allow: allow})
	k.must("History", err)
	answers["History"] = history.Settled
	neighbourhood, err := k.b.Neighbourhood(k.ctx, graphhistory.NeighbourhoodQuery{Root: root, At: "", Up: 1, Down: 1, Relationships: nil, Links: false, MaxNodes: 0, Allow: allow})
	k.must("Neighbourhood", err)
	answers["Neighbourhood"] = neighbourhood.Settled
	found, err := k.b.Find(k.ctx, graphhistory.FindQuery{
		Environment: k.env, Type: typeWidgets, Scope: "", Prefix: "w", Name: "", Labels: nil, Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""}, At: "",
		Limit: pageSize, Cursor: "", Allow: allow, IncludeRemoved: false,
	})
	k.must("Find", err)
	answers["Find"] = found.Settled
	changes, err := k.b.Changes(k.ctx, graphhistory.ChangesQuery{Root: root, Up: 1, Down: 1, Relationships: nil, Links: false, From: "", To: "", Limit: pageSize, Cursor: "", Allow: allow})
	k.must("Changes", err)
	answers["Changes"] = changes.Settled
	maps.Copy(answers, k.settledOfSeam(allow, a, root))
	coverage, err := k.b.Coverage(k.ctx, graphhistory.CoverageQuery{Environment: k.env, Units: []graphhistory.Unit{{Type: typeWidgets, Scope: ""}}, Type: "", From: "", To: "", Allow: allow})
	k.must("Coverage", err)
	answers["Coverage"] = coverage.Settled
	catalog, err := k.b.Catalog(k.ctx, graphhistory.CatalogQuery{Allow: allow})
	k.must("Catalog", err)
	answers["Catalog"] = catalog.Settled
	for _, read := range slices.Sorted(maps.Keys(answers)) {
		micros(t, "the Settled of "+read, answers[read])
	}
}

// settledOfSeam reads the reads that the seam has besides those of a history of one resource, and returns the instant that each answered.
func (k *kit) settledOfSeam(allow []graphhistory.Population, population graphhistory.Population, root graphhistory.Ref) map[string]graphhistory.Instant {
	k.t.Helper()
	answers := make(map[string]graphhistory.Instant)
	path := k.path(graphhistory.PathQuery{From: root, To: root, Direction: graphhistory.PathDown, At: "", MaxHops: 0, Relationships: nil, Links: false, Allow: allow})
	answers["Path"] = path.Settled
	answers["Diff"] = k.diff(allow, root, graphhistory.InstantFromMicros(1), "", false).Settled
	answers["PopulationChanges"] = k.feed(allow, []graphhistory.Population{population}, "", "").Settled
	answers["KeyChanges"] = k.keyChanges(allow, nil, "", "", 0, "").Settled
	runs, err := k.b.PopulationActionRuns(k.ctx, runsOf([]graphhistory.Population{population}, allow))
	k.must("PopulationActionRuns", err)
	answers["PopulationActionRuns"] = runs.Settled
	answers["Count"] = k.counts(allow, "").Settled
	answers["Tally"] = k.tally(tallyQuery(allow, root)).Settled
	answers["Linked"] = k.linked(linkedQuery(allow, []graphhistory.Ref{root}, population.Type)).Settled
	return answers
}

func sentenceSettledNotBeforeTheLastFrame(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	k.snapshot(a, nameW0)
	k.pass()
	k.change(a, nameW0, "2")
	k.flush()
	result := k.history([]graphhistory.Population{a}, a, nameW0)
	if len(result.Versions) == 0 {
		t.Errorf("a committed frame is missing from an answer that was read after a flush")
		return
	}
	if result.Settled != "" && micros(t, "Settled", result.Settled) < micros(t, "the start of the newest version", result.Versions[0].From) {
		t.Errorf("an answer with no frame of its list waiting says it is complete up to %s, before the last frame of the list, stamped %s", result.Settled, result.Versions[0].From)
	}
}

func sentenceSettledHoldsBack(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	allow := []graphhistory.Population{a}
	// The history itself answers, and not the catalog: a version is committed, and then the next revision is held back.
	k.snapshot(a, nameW0)
	k.flush()
	k.must("SetPromptness", k.b.SetPromptness(graphhistory.PromptnessEconomy))
	k.change(a, nameW0, "2")
	after := k.b.Clock()
	result := k.history(allow, a, nameW0)
	if len(result.Versions) == 0 {
		t.Errorf("the version that was committed before the next revision was given is not read")
	} else if len(result.Versions) == 1 && result.Settled != "" && after != "" && micros(t, "Settled", result.Settled) >= micros(t, "the clock", after) {
		t.Errorf("a history without a frame that the sink was given before the read says it is complete up to %s, which is not before the frame (the clock read %s)", result.Settled, after)
	}
	k.flush()
	if len(k.history(allow, a, nameW0).Versions) != twoVersions {
		t.Errorf("a frame that was given is not committed after a flush")
	}
}

func sentenceSettledNeverGoesBack(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	allow := []graphhistory.Population{a}
	k.snapshot(a, nameW0)
	var previous graphhistory.Instant
	for revision := 2; revision <= 7; revision++ {
		k.pass()
		k.change(a, nameW0, strconv.Itoa(revision))
		if revision%2 == 0 {
			k.flush()
		}
		result := k.history(allow, a, nameW0)
		clock := k.b.Clock()
		if result.Settled == "" {
			continue
		}
		settled := micros(t, "Settled", result.Settled)
		if clock != "" && settled > micros(t, "the clock", clock) {
			t.Errorf("an answer says it is complete up to %s, which is later than the clock of the sink, %s", result.Settled, clock)
		}
		if previous != "" && settled < micros(t, "the earlier Settled", previous) {
			t.Errorf("the instant went back from %s to %s for one list", previous, result.Settled)
		}
		previous = result.Settled
	}
}

func sentenceSettledPerList(t T, harness Harness) {
	if harness.Hold == nil {
		t.Fatalf("Harness.Hold is not set, so the sentence that an instant belongs to the list of its call cannot be tested: a sink that cannot hold frames back for a population has not passed it")
	}
	k := start(t, harness)
	a, b := k.pop(typeWidgets), k.pop("gadgets")
	k.snapshot(a, nameW0)
	k.snapshot(b, nameG0)
	k.flush()
	release := harness.Hold(t, k.b, b)
	defer release()
	k.pass()
	k.change(b, nameG0, "2")
	k.pass()
	k.change(a, nameW0, "2")
	k.eventually("the frame of the population that is not held to be committed", func() bool {
		return len(k.historySoFar([]graphhistory.Population{a}, a, nameW0).Versions) == twoVersions
	})
	result := k.history([]graphhistory.Population{a}, a, nameW0)
	if result.Settled != "" && micros(t, "Settled", result.Settled) < micros(t, "the start of the newest version", result.Versions[0].From) {
		t.Errorf("an answer for one population is held back to %s by a frame that is held for another one, and is not before its own last frame, %s", result.Settled, result.Versions[0].From)
	}
}

func sentencePromptnessDefault(t T, harness Harness) {
	k := start(t, harness)
	info, err := k.b.Info(k.ctx)
	k.must("Info", err)
	if info.Promptness != graphhistory.PromptnessLive {
		t.Errorf("a sink that was not told a level says %q, and not %q", info.Promptness, graphhistory.PromptnessLive)
	}
}

func sentencePromptnessSettable(t T, harness Harness) {
	k := start(t, harness)
	for _, level := range []graphhistory.Promptness{graphhistory.PromptnessEconomy, graphhistory.PromptnessLive, graphhistory.PromptnessEconomy} {
		k.must("SetPromptness", k.b.SetPromptness(level))
		info, err := k.b.Info(k.ctx)
		k.must("Info", err)
		if info.Promptness != level {
			t.Errorf("after SetPromptness(%q) Info says %q", level, info.Promptness)
		}
	}
}

func sentencePromptnessInvalid(t T, harness Harness) {
	k := start(t, harness)
	if err := k.b.SetPromptness("fast"); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Errorf("SetPromptness of a value that is not a level answered %v, and not ErrInvalid", err)
	}
	info, err := k.b.Info(k.ctx)
	k.must("Info", err)
	if info.Promptness != graphhistory.PromptnessLive {
		t.Errorf("a value that is not a level changed the level to %q", info.Promptness)
	}
}

func sentencePromptnessLosesNothing(t T, harness Harness) {
	k := start(t, harness)
	a, b := k.pop(typeWidgets), k.pop("gadgets")
	k.must("SetPromptness", k.b.SetPromptness(graphhistory.PromptnessEconomy))
	k.snapshot(a, nameW0)
	k.snapshot(b, nameG0)
	k.must("SetPromptness", k.b.SetPromptness(graphhistory.PromptnessLive))
	k.flush()
	if len(k.history([]graphhistory.Population{a}, a, nameW0).Versions) == 0 || len(k.history([]graphhistory.Population{b}, b, nameG0).Versions) == 0 {
		t.Errorf("a frame that was given while the sink was economical is lost after the level changed")
	}
}

func sentenceLiveCommitsWithoutAFlush(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	k.snapshot(a, nameW0)
	k.eventually("a live sink to commit a frame that nothing flushed", func() bool {
		return len(k.historySoFar([]graphhistory.Population{a}, a, nameW0).Versions) == 1 && k.events.namedSince(0, a)
	})
}

func sentenceObservationIsNamed(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	k.snapshot(a, nameW0)
	k.eventually("the first snapshot to name the population", func() bool { return k.events.namedSince(0, a) })
	k.quiet()
	mark := k.events.count()

	// A reset ends the observation of the population: what a read of its coverage returns changed, though no resource did.
	k.must("Reset", k.b.Reset(a, graphhistory.ResetStopped))
	k.flush()
	k.eventually("a reset to name its population", func() bool { return k.events.namedSince(mark, a) })
	k.quiet()
	mark = k.events.count()

	// A complete snapshot that says what the history holds begins the observation again, and opens no version.
	k.snapshot(a, nameW0)
	k.flush()
	k.eventually("a complete snapshot to name its population", func() bool { return k.events.namedSince(mark, a) })
}

// giveWhileHeld gives the frames of the slow handler's sentence: many commits of one population and then one commit of each of the late ones. It runs on a
// goroutine of its own and answers the first error, so that a sink whose frame calls wait for a handler that does not return is told from one that fails.
func giveWhileHeld(k *kit, busy graphhistory.Population, late []graphhistory.Population) error {
	for i := range heldCommits {
		if err := k.b.Update(busy, []graphhistory.Upsert{upsert("", "r-0", strconv.Itoa(i+firstHeldRevision))}, nil); err != nil {
			return fmt.Errorf("update: %w", err)
		}
		if err := k.b.Flush(k.ctx); err != nil {
			return fmt.Errorf("flush: %w", err)
		}
	}
	for _, population := range late {
		if err := k.b.BeginSnapshot(population); err != nil {
			return fmt.Errorf("begin the snapshot: %w", err)
		}
		if err := k.b.SnapshotPart(population, []graphhistory.Upsert{upsert("", "r-0", "1")}); err != nil {
			return fmt.Errorf("give a part of the snapshot: %w", err)
		}
		if err := k.b.EndSnapshot(population, true); err != nil {
			return fmt.Errorf("end the snapshot: %w", err)
		}
		if err := k.b.Flush(k.ctx); err != nil {
			return fmt.Errorf("flush: %w", err)
		}
	}
	return nil
}

func sentenceSlowHandlerLosesNoCommit(t T, harness Harness) {
	k := start(t, harness)
	busy := k.pop("busy")
	hold := make(chan struct{})
	var once, released sync.Once
	release := func() { released.Do(func() { close(hold) }) }
	defer release()
	k.events.onCommit = func(graphhistory.Event) {
		// The first event is the one the handler does not return from, until the sentence lets it.
		once.Do(func() { <-hold })
	}
	k.snapshot(busy, "r-0")
	k.eventually("the handler to be called", func() bool { return k.events.count() > 0 })

	// The frames are given while the handler is held up, from a goroutine of their own: a frame call that waited for the handler would never return.
	late := make([]graphhistory.Population, latePopulations)
	for i := range late {
		late[i] = k.pop("late-" + strconv.Itoa(i))
	}
	given := make(chan error, 1)
	go func() { given <- giveWhileHeld(k, busy, late) }()
	select {
	case err := <-given:
		if err != nil {
			t.Fatalf("a frame call failed while the handler was held up: %v", err)
		}
	case <-time.After(cmpOr(k.h.Timeout, eventuallyTimeout)):
		t.Fatalf("a frame call waited for a handler that does not return: the handler is called from goroutines of the sink, never from a frame call")
	}

	release()
	k.eventually("every population that was committed while the handler was held up to be named or its environment to overflow", func() bool {
		return !slices.ContainsFunc(late, func(population graphhistory.Population) bool { return !k.events.namedSince(0, population) })
	})
}
