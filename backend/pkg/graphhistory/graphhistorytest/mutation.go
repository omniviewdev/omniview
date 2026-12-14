package graphhistorytest

// mutation is a way for the reference to break one sentence of the contract. The kit is tested by running it against the reference as it
// is, which must pass every sentence, and against each mutation, which must fail the sentence that it breaks: a sentence that nothing can
// make fail tests nothing. A mutation changes one rule of the reference and leaves every other as the contract has it.
type mutation int

const (
	mutNone mutation = iota
	mutNoEvent
	mutEventBeforeCommit
	mutMissesPopulation
	mutNamesNoChange
	mutNoOverflow
	mutSettledIsClock
	mutSettledGoesBack
	mutSettledAfterClock
	mutSettledOverAll
	mutSettledNotCanonical
	mutPromptnessIgnored
	mutInvalidAccepted
	mutDropsHeldOnSwitch
	mutLiveNeedsFlush
	mutNoFrameBeforeSettled
	mutDropsPastBound
	mutObservationNotNamed
	mutActionSkipDenied
	mutActionLeakyLinks
	mutActionForgetOnReconnect
	mutActionPageTiesReverse
	mutActionKeepsExpired
	mutActionClearExposesPartial
	mutActionClearAcceptsOldFence
	mutActionUsesWallStart
	mutActionIgnoresPageBytes

	// The mutations of the read semantics.
	mutHistoryOldestFirst
	mutHistoryPageRepeats
	mutNeighbourhoodStoredDirection
	mutNeighbourhoodIgnoresRelationships
	mutNeighbourhoodNoCauses
	mutNeighbourhoodAlwaysLive
	mutFindFoldsCase
	mutFindIgnoresType
	mutFindPageRepeats
	mutFindHidesRemoved
	mutFindShowsRemoved
	mutChangesFromInclusive
	mutChangesKindsBlurred
	mutChangesPageRepeats
	mutChangesPageSkips
	mutStatementVersion
	mutStatementNoRef
	mutStatementWrites
	mutStatementIgnoresMaxRows
	mutCoverageNoGaps
	mutCoverageGapBeforeFirst
	mutCoverageNeverPartial
	mutCatalogCountsRemoved
	mutSettledGoesBackInReads

	// The mutations of reach: a read that ignores the allow list.
	mutLeakHistory
	mutLeakNeighbourhood
	mutLeakFind
	mutLeakChanges
	mutLeakCoverage
	mutLeakCatalog
	mutLeakStatement
	mutOutsideRootIsEmpty
	mutLeakUnobserved

	// The mutations of the listings, the relationships and the incarnations of what the frames carry.
	mutPartsWaitForEnd
	mutPartsNotNamed
	mutChangesNotNamed
	mutEndWithNothingOpenCloses
	mutResetKeepsListingOpen
	mutEdgeKeyHasOrigin
	mutRecreationKeepsEdges
	mutEmptyIncarnationIsAClaim

	// The mutations of the instant a read is complete up to that only a comparison of one read with another notices.
	mutSettledLagsInCatalog

	// The mutations of the meta and the marks of a statement.
	mutStatementCompleteIgnoresPartial
	mutStatementNoEndGap
	mutStatementEdgesUnmarked

	// The mutations that the review of the kit added, each of them a way of being wrong that a sentence did not notice before.
	mutChangesRepeatsInWindow
	mutCatalogRepeatsEntries
	mutFindNeverEnds
	mutFindFreezes
	mutHistoryNeverEnds
	mutHistoryNotFoundAfterChange
	mutHistoryOverstatesSettled
	mutStatementWritesThenRefuses
	mutExpireCountsNothing
	mutAbandonForgetsFence
	mutAbandonRestoresRuns

	// The mutations that the review of the reference added, each of them a way of being wrong that the reference had.
	mutChangesEndAtStartIsEmpty
	mutFindRemovedKeepsQuiet
	mutHistoryCountsExpiredGaps
	mutScopedAllowLosesWideGap
	mutStatementIgnoresUnknownProps
	mutStatementStartNeedsEnv
	mutStatementCoverageOfNodesOnly
	mutStatementBoundsBeforeCount
	mutNeighbourhoodDepthPerSweep
	mutCoverageEndWraps
	mutFramesIgnoreScope
	mutWaitsForHandler
	mutExpireAdmitsQueuedFrames

	// The mutations of maintenance: what an expiry and a clear do to the graph, and what a read sees while a pass is under way.
	mutExpireKeepsGraph
	mutClearKeepsGraph
	mutClearReadsDuringPass

	// mutCount is the number of mutations, which the test that holds the table to them reads: a mutation is added above it.
	mutCount
)

// is reports whether the reference is broken in the way a mutation says.
func (r *Reference) is(m mutation) bool { return r.mutation == m }
