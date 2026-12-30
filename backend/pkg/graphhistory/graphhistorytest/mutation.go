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
	mutActionLosesOrigin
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
	mutStatementBeforeStartIsAnswered
	mutStatementCoverageOfNodesOnly
	mutStatementCoverageOfRowsOnly
	mutStatementStartOfHiddenEnvironment
	mutStatementLinksUnasked
	mutStatementLinksIgnored
	mutStatementLinkNoVia
	mutStatementBoundsBeforeCount
	mutNeighbourhoodDepthPerSweep
	mutNeighbourhoodCutInOrder
	mutChangesCutInOrder
	mutNeighbourhoodLinksCutInOrder
	mutCoverageEndWraps
	mutCoverageStartWraps
	mutFramesIgnoreScope
	mutWaitsForHandler
	mutExpireAdmitsQueuedFrames

	// The mutations of maintenance: what an expiry and a clear do to the graph, and what a read sees while a pass is under way.
	mutExpireKeepsGraph
	mutClearKeepsGraph
	mutClearReadsDuringPass

	// The mutations of the language of a statement: it has no environment, a node that names a resource is one, a plan reads nothing, no answer shows a handle, and a refusal says
	// what is wrong and where.
	mutStatementReadsEnvironment
	mutStatementAmbiguityIgnored
	mutStatementAmbiguityOutsideTheList
	mutStatementExplainReads
	mutStatementRowNamesEnvironment
	mutStatementPlanNamesEnvironment
	mutStatementNoticeNamesEnvironment
	mutRefusalNoCode
	mutRefusalNoPlace
	mutRefusalNoEnd
	mutRefusalEndBeforeStart

	// The mutations of the keys that resources carry: the complete set that an upsert gives, and what ends a key.
	mutKeysOnlyGrow
	mutKeysRepeated
	mutKeysSurviveRecreation
	mutKeysSurviveRemoval

	// The mutations of the rules and of the links that keys make.
	mutRulesAppend
	mutRulesAcceptInvalid
	mutRulesNoEvent
	mutRulesKeepFirst
	mutRulesNotRequired
	mutKeysNoLinks
	mutKeysLinkByKind
	mutKeysNoReverse
	mutKeysSelfLink
	mutKeysLinkIgnoresIntervals
	mutKeysLinkNeverEnds
	mutKeysLinkNoSense
	mutKeysLinkNoVia
	mutKeysLinkNoStrength

	// The mutations of the reads that cross links and tell keys: changes, diffs and paths.
	mutChangesLinksIgnored
	mutChangesKeyLinksUnasked
	mutChangesNoKeys
	mutChangesDropSense
	mutChangesNoDepth
	mutChangesDepthUnsigned
	mutChangesDepthFarthest
	mutDiffReportsTransient
	mutDiffSwapped
	mutDiffNoKeys
	mutDiffNoBeforeStart
	mutPathIgnoresSense
	mutPathNotShortest
	mutPathNoHopBound
	mutPathIgnoresRelationships
	mutPathIgnoresInstant
	mutPathIgnoresLinks
	mutLinksStartOfRootOnly
	mutLinksStartOfEveryEnvironment

	// The mutations of the feeds: the changes of populations, the key changes and the action runs of populations.
	mutFeedIgnoresPopulations
	mutFeedFromInclusive
	mutFeedEndFollowsClock
	mutKeyFeedIgnoresKinds
	mutKeyFeedMissesRemovals
	mutKeyFeedDependsOnReturnedKeys
	mutKeyFeedScanEndsTheList
	mutKeyFeedScanUnnamed
	mutActionPopulationsIgnoresPopulations
	mutActionPopulationsLeakyLinks
	mutActionPopulationsFromInclusive
	mutActionPopulationsNewestFirst
	mutActionPopulationsWindowOnFinished
	mutActionSettledIgnoresRuns
	mutActionEventAtBeforeRecorded
	mutActionPopulationsEndFollowsClock

	// The mutations of a find by key, labels and name.
	mutFindIgnoresKey
	mutFindLabelsAny
	mutFindIgnoresName
	mutFindKeyIgnoresInstant
	mutFindRemovedLosesKeys
	mutFindCursorLosesType

	// The mutations of the instant of a commit, the plan of a statement, the sense of an edge and the history cap.
	mutEventNoAt
	mutEventAtBeforeChange
	mutEventAtAfterClock
	mutStatementCostMissing
	mutStatementCostRowsLow
	mutStatementCostFromData
	mutStatementCostIgnoresHops
	mutSenseNotIdentity
	mutSenseSymmetricIsForward
	mutHistoryOldCap

	// The mutations of reach for the reads that are new: a read that ignores the allow list.
	mutLeakKeyLinks
	mutLeakPath
	mutLeakDiff
	mutLeakFeed
	mutLeakKeyFeed
	mutLeakFindKeys
	mutLeakActionPopulations

	// The mutations of the size cap of an environment.
	mutCapIgnored
	mutCapRefusesWrites
	mutCapExpiresNewest
	mutCapExpiresLive
	mutCapTouchesOthers
	mutCapSilent
	mutCapNeverOver
	mutCapNotReported
	mutCapRemovalKeeps
	mutCapAcceptsInvalid

	// The mutations that the second review of the kit added, each of them a way of being wrong that a sentence had no mutation for: the scope that a find must name, the
	// level a sink starts at, what a read of the list reaches, and what Info says of an environment that is being cleared.
	mutFindNeedsNoScope
	mutFindScopeNeedsNoType
	mutDefaultsToEconomy
	mutLeakFindByLabelsAndName
	mutLeakPathThrough
	mutClearListsUsage
	mutRulesAlwaysTold
	mutStartOfHiddenPopulations

	// The mutations of what a history keeps when it is closed and opened again.
	mutRulesForgottenOnReopen
	mutCapForgottenOnReopen

	// The mutations of the joins that keys v3 adds: two holders of one exclusive value, a pair of kinds, the conflict of two holders, the cap on what a reference joins, the
	// links to what lies outside the list, the references that nothing holds, and the keys that a resource may carry.
	mutHoldersIgnored
	mutHoldersBothWays
	mutHoldersWriteKeys
	mutPairEitherKind
	mutPairNoSecondKey
	mutPairGreatest
	mutConflictAtStart
	mutWeakAlways
	mutDanglingByKind
	mutFanOutCountsHidden
	mutFanOutNameFirst
	mutFanOutSkipsSymmetric
	mutFanOutOneEndpoint
	mutBeyondOneNode
	mutConflictNeverMarked
	mutConflictAlwaysMarked
	mutConflictHidesTheLink
	mutFanOutUncapped
	mutFanOutLastHolders
	mutFanOutCapsTheReverse
	mutFanOutNoCount
	mutFanOutNoCause
	mutBeyondUnasked
	mutBeyondIgnored
	mutBeyondDeclaredEdges
	mutDanglingNotCounted
	mutDanglingIgnoresReach
	mutKeysUnbounded
	mutKeysFoldValues

	// Recorded facts and version counts.
	mutProjectionAll
	mutProjectionNull
	mutProjectionInventsFacts
	mutProjectionUnchecked
	mutProjectionUnresolved
	mutProjectionRepeat
	mutNeighbourhoodLatestFacts
	mutFindLatestFacts
	mutHistoryLatestFacts
	mutHistoryCountWhole
	mutHistoryCountPage
	mutHistoryCountExact
	mutHistoryCountEarly
	mutHistoryCountFiltered
	mutHistoryCountCursor

	// Population counts and walks that count before they list.
	mutLeakCount
	mutCountIgnoresScope
	mutCountZeros
	mutCountNow
	mutCountAlwaysExact
	mutCountRepeated
	mutCountSorted
	mutCountEarly
	mutCountRecordedOnly
	mutCountUnboundedScan
	mutCountDropsUnknown
	mutCountUnstartedZero
	mutWalkSkipsUnresolved
	mutWalkAllCoverage
	mutWalkSkipsFarCoverage
	mutWalkSkipsRootCoverage
	mutLeakTally
	mutTallyNow
	mutTallyFirstHop
	mutTallyAllKinds
	mutTallyDropsMissing
	mutTallyNodeLimit
	mutTallyUnbounded
	mutTallyEdgesExact
	mutTallyInvalidAttribute
	mutTallyTooManyKinds
	mutTallyUnboundedScan
	mutTallyReencodes
	mutTallyNullMissing
	mutTallyEmptyRoot
	mutTallyEarly
	mutTallyCountsPaths
	mutTallyTurns
	mutTallyUpWins
	mutTallyRelationshipOrder
	mutTallyAttributeOrder
	mutLeakLinkedRoot
	mutLeakLinkedFar
	mutLinkedNow
	mutLinkedAllKinds
	mutLinkedSeparateReads
	mutLinkedIgnoresLimit
	mutLinkedCountsListed
	mutLinkedEdgesExact
	mutLinkedNeedsNoKinds
	mutLinkedTooManyRoots
	mutLinkedTooManyNodes
	mutLinkedUnboundedScan
	mutLinkedPerRootScan
	mutLinkedNoState
	mutLinkedEarly
	mutLinkedExtraLink

	// The order and the snapshot of a read extend across all its steps.
	mutLinkedStorageOrder
	mutWalkForgetsPage
	mutTallyEarlyFrontier
	mutWalkFreeClosed
	mutWalkFreeFiltered
	mutCountFreeDead
	mutCountOneScopePage
	mutWalkIncidentCoverage
	mutCountNoLeadingStart
	mutTallyCompactsFact
	mutLinkedSplitSnapshot

	// Edge attributes: part of what an edge is, returned by the reads that return links, slim in the reads that tell changes, and held to a bound.
	mutEdgeAttributesNotIdentity
	mutEdgeAttributesRepeatReopens
	mutEdgeAttributesDropped
	mutEdgeAttributesInvented
	mutEdgeAttributesInChanges
	mutDiffIgnoresEdgeAttributes
	mutEdgeAttributesUnbounded
	mutEdgeAttributesAnyValue
	mutEdgeAttributesNotSaid
	mutEdgeAttributesTieIgnored
	mutEdgeAttributesUnordered
	mutLinkedIgnoresLinks
	mutLinkedAlwaysLinks
	mutLinkedGreatestLink
	mutLinkedStartOfRootOnly
	mutLinkedFreeLinks
	mutLinkedFanOutAtLeast
	mutStatementRunsProcedures
	mutStatementRunsExplainedProcedures
	mutStatementRefusesTheWordCall
	mutStatementWriteNotTold
	mutStatementForeachNotAWrite
	mutStatementIgnoresRest
	mutStatementStopsAtComment
	mutFindNoIncarnation
	mutFindLiveIncarnation
	mutLinkedChargesEndedLinks
	mutLinkedFreeExcludedLinks
	mutLinkedKindsBeforeCap
	mutStatementReusesPlans
	mutStatementReadsBeforeRefusing
	mutStatementWriteBehindProfile
	mutEdgeAttributesInStatement
	mutEdgeAttributesNotCounted
	mutRedactKeepsEdgeAttributes

	// mutCount is the number of mutations, which the test that holds the table to them reads: a mutation is added above it.
	mutCount
)

// is reports whether the reference is broken in the way a mutation says.
func (r *Reference) is(m mutation) bool { return r.mutation == m }
