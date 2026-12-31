package resource

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

// The words a session says of its state are the data plane's (viewdata.SessionState), written once: the table that maps them onto a reader's state (viewdata.StateOfSession)
// reads the status that this package keeps, and reads a word exactly as it is written here.
const (
	sourceStateFailed             = string(viewdata.SessionFailed)
	sourceStateFollowing          = string(viewdata.SessionFollowing)
	sourceStateOpening            = string(viewdata.SessionOpening)
	sourceStateSnapshotting       = string(viewdata.SessionSnapshotting)
	sourceStateFinished           = string(viewdata.SessionFinished)
	sourceStateResetRequired      = string(viewdata.SessionResetRequired)
	sourceCountUnknown            = "unknown"
	sourceCountExact              = "exact"
	maxSourceMemberRevisionDigits = 20 // Longest decimal representation of a uint64.
	sourceStaleMapCompactRatio    = 4  // Rebuild only when the surviving table is at most a quarter full.
)

type sourceSession struct {
	coordinator   *sourceCoordinator
	key, pluginID string
	// audience is whom the session is shared with: the key of the session holds it, and every owner that reads the session is of it.
	audience access.Audience
	// selection is what of its readers' binding the session is of (sessionSelection), across acquisition and recovery. Object bindings also select one exact reference within the
	// admitted collection.
	selection viewdata.Key
	object    *sourceObject
	// principal is the principal the session runs under: its own, issued when the first reader opened the session, with no window. ctx carries it, so that no call
	// of the session runs as a reader, whose principal ends when its window does. A reader's principal is checked at its own attach and nowhere else.
	principal invocation.Principal
	// owners is the set of owners that read the session, with the interests each holds (source_owners.go). It changes under the coordinator's lock.
	owners atomic.Pointer[sourceOwners]
	// idle is the place of the session among those that have no reader and are kept for one that may come back (source_idle.go), in the order they lost their last; zero while it
	// has readers. It changes under the coordinator's lock.
	idle atomic.Uint64
	// idleStop cancels the end of an idle session of one object (source_idle.go). It changes under the coordinator's lock.
	idleStop func() bool
	// warm says that the session holds a committed snapshot: the rows that a reader that joins it is given at once. It is hasSnapshot, which the session's lock guards, where the
	// coordinator can read it under its own lock alone, to decide whether a session that lost its last reader is worth keeping.
	warm atomic.Bool
	// failed says that the status of the session is a failure, where the coordinator can read it under its own lock alone.
	failed atomic.Bool
	// removed says that the coordinator has let the session go: it takes no frame from then on, though it may not be closed
	// yet and may have let go of what a frame would be put in.
	removed atomic.Bool
	// superseded says that a session of a newer contract has the key that readers ask for. It changes under the coordinator's lock.
	superseded bool
	// confirmed is when the session last read its snapshot to its end, as nanoseconds of the coordinator's clock: when the host last confirmed the rows it holds. It is the time that
	// a reader is told its data stands as of (viewdata.DataState.AsOf); zero while the session has read none. The replacement of a snapshot sets it, and a view's worker reads it
	// without the session's lock.
	confirmed atomic.Int64
	// readAt is when the session last began to read its source again (refreshLocked), for the reads that a reader asks for: a re-read that began a short while ago serves a reader that
	// asks now. The session's lock guards it.
	readAt time.Time
	// asking is held while the source is asked for a reader, asks counts the questions, answer is that to the last one, askFailed why it could not be put, and undated says that the answer before the read under way named no revision of the source (source_ask.go). refusals
	// are the values of the dimension divided that were refused: they are not read. narrowed says that the source told all of the others. The session's lock guards all after asks.
	asking             authorityMutex
	asks               atomic.Uint64
	askFailed          error
	answer             sourceAnswer
	undated            bool
	divided            string
	refusals           sourceRefusals
	narrowed           bool
	target             resourcev2.ReadTarget
	mode               string
	opener             resourcev2.SourceStreamOpener
	pluginGeneration   *pluginState
	ctx                context.Context
	cancel             context.CancelFunc
	mu                 sync.Mutex
	closed             bool
	views              map[string]*sourceView
	members            map[string]sourceMember
	stale              map[string]sourceMember // Never used for publication or reference authority.
	memberPeak         int
	stalePeak          int
	provenance         *sourceMemberProvenance // Latest committed source coverage, even with zero members.
	hasSnapshot        bool
	memberRevision     uint64
	graphRevision      uint64
	readEpoch          string
	readers            map[*sourceInterest]struct{}
	readCurrentStale   bool
	readFailureCode    string
	readBindingRetired bool
	objectRetired      bool // Written under both the session's and the coordinator's lock (retireObjectReadLocked): nothing opens the session again.
	readObservedAt     time.Time
	readLastRefreshAt  time.Time
	memberBytes        int
	memberLedger       sourceMemberLedger
	transientLedger    sourceTransientLedger
	admission          *sourceMemberAdmission
	admissionContext   context.Context
	// Source receipt and all session views each have a 256 MiB scratch pool
	// (512 MiB combined per session), independent of retained/staging budgets
	// and SDK in-flight wire limits.
	viewTransientLedger sourceTransientLedger
	viewScratch         map[string]*sourceWindowScratch // Guarded by viewTransientLedger.mu.
	staging             map[string]sourceMember
	stagingBytes        int
	status              viewdata.HostSourceStatus
	generation          string
	sessionID           string
	generationCancel    context.CancelFunc
	stream              resourcev2.SourceStream
	done                chan struct{}
	attempts            []time.Time
	attemptParent       trace.SpanContext
	autoReopening       bool
	// How the host opens the session again after it failed (source_retry.go): retry numbers the attempts, so that only the last one that was asked for is made, retries counts the failures
	// in a row, retrying says that an attempt runs, and followed is since when the session follows its source.
	retry    uint64
	retries  int
	retrying bool
	followed time.Time
	// quiet says that the server behind the source has stopped answering (connectionHeard), and answered when it did last.
	quiet    bool
	answered time.Time
	// opened is when the session last opened its source.
	opened time.Time
	// changedAt is when the source last told a changed row while it knew its coverage, as nanoseconds of the coordinator's clock. The coordinator reads it under its own lock alone.
	changedAt atomic.Int64
	// visuals is the session's membership in the derived store (nil without one).
	visuals *derived.Holder
	// links binds its members' derived links to their target types' authorities.
	links linkAuthorities
	// visualLinks counts the controller types its members link to (visual_demand.go).
	visualLinks        map[string]int
	visualLinksChanged bool
	visualDemandSeen   bool
	// Search retains only admitted names and exact references, not source rows. Each window that reads the session has a store of its own, an actor, and the
	// session publishes what it observes to each of them, by owner.
	searchActors   map[string]*observedSearchActor
	searchCatalog  observedSearchCatalog
	searchKindName string
	// searchNamed says that the type's descriptor was read and is not sensitive: until then a member is told by its id and not
	// by the name the plugin chose.
	searchNamed bool
	// catalogDescribed says that a catalog newer than the current stream described the session.
	catalogDescribed bool
	searchResnapshot bool
	// ticket is what the host answered of the owners of the session, for the critical section that took the lock with lockAdmitted (source_readers.go).
	ticket readerTicket
	// What the session is owed after runs (source_run_refresh.go). The coordinator lock guards it, including while a
	// worker is blocked on this session's lock or on reader admission.
	runOwedFrom time.Time       // A read is owed that begins no earlier than this; zero where none is.
	runOwedNext time.Time       // The same for the read after that one, the second of a batch.
	runReadAt   time.Time       // When a read was last begun for what is owed.
	runRetry    bool            // The read of a change is made once more if it fails.
	runTimer    *sourceRunTimer // Until the read that is owed may be made.
	runBatches  map[string]int  // How many objects that the session reads each batch that goes on has written.
	runQueued   bool
	runWoken    bool // Queued again while a worker had it.
	// stagedOrder is the order in which the rows of the first snapshot arrived, for the views that are told them while it is read (source_loading_rows.go).
	stagedOrder []*sourceMemberHeader
}

func (s *sourceSession) updateCount() {
	// A denied population remains unknown until a new snapshot commits.
	if !s.hasSnapshot && s.status.Count.Kind == sourceCountUnknown {
		return
	}
	count := strconv.Itoa(len(s.members))
	s.status.Count = resourcev2.Count{Kind: sourceCountExact, Value: &count}
}
func (s *sourceSession) emitStateLocked() {
	s.updateCount()
	s.coordinator.emitSourceState(s)
}

func releaseSourceMembers(members map[string]sourceMember) {
	for _, member := range members {
		member.release()
	}
}

func (s *sourceSession) discardStagingLocked() {
	s.stagedOrder = nil
	for _, v := range s.views {
		v.restartStreamed("sourceReset", "Source snapshot was read again.")
	}
	releaseSourceMembers(s.staging)
	s.staging = nil
	s.stagingBytes = 0
}

func (s *sourceSession) retireMembersLocked() {
	s.visualDetachLocked()
	s.lostLeftOpenLocked()
	releaseSourceMembers(s.members)
	releaseSourceMembers(s.stale)
	s.stale = nil
	s.memberPeak, s.stalePeak = 0, 0
	s.provenance.release()
	s.provenance = nil
	s.members = nil
	s.memberBytes = 0
	s.hasSnapshot = false
	s.warm.Store(false)
	s.confirmed.Store(0)
	s.admission = nil
	s.admissionContext = nil
	s.status.Coverage, s.status.HeldEnumeration = nil, ""
	s.status.Continuity = ""
}

func (s *sourceSession) statusLocked(state string, err error) {
	s.advanceReadLocked()
	s.publishStatusLocked(state, err)
}

func (s *sourceSession) publishStatusLocked(state string, err error) {
	lostContinuity := s.status.State == sourceStateFollowing && (state == sourceStateFailed || state == sourceStateResetRequired)
	s.status.State = state
	s.failed.Store(state == sourceStateFailed)
	if state == sourceStateFailed {
		s.discardStagingLocked()
	}
	s.status.Error = nil
	accessLost := false
	s.readFailureCode = ""
	if err != nil {
		code, denied := sourceFailureClass(err)
		accessLost = state == sourceStateFailed && denied
		s.readFailureCode = sourceReadFailureCode(err)
		// Provider error details can contain credentials or resource payloads.
		// Export only the bounded host classification and host-generated text.
		s.status.Error = &resourcev2.ResourceOperationError{
			Err: nil, Code: code, Title: "", Message: "Source session failed.", Suggestions: nil,
		}
	}
	if accessLost {
		s.denySearchSourceLocked()
		// Fence every worker before replacing the view generation. An empty
		// failed boundary clears the client without claiming an empty population.
		for _, v := range s.views {
			v.resetLocked("sourceReset", "Source access was lost.")
		}
		s.retireMembersLocked()
		s.endReadEpochLocked(sourceReadFailure(s.readFailureCode))
		s.status.Count = resourcev2.Count{Kind: sourceCountUnknown, Value: nil}
		for _, v := range s.views {
			v.syncLocked("")
			v.stood()
			// The page might never pull again. Release the revoked generation's
			// charges now, after the view lock has been dropped.
			s.coordinator.delivery.Cancel(v)
		}
	} else if lostContinuity {
		s.dropSearchSourceLocked()
		s.staleReadRowsLocked()
	}
	if err != nil && s.coordinator != nil && s.coordinator.ctrl != nil && s.coordinator.ctrl.logger != nil {
		logCtx := s.ctx
		if logCtx == nil {
			logCtx = context.Background()
		}
		s.coordinator.ctrl.logger.Warnw(
			logCtx,
			"source session failed",
			"pluginID",
			s.pluginID,
			"errorClass",
			s.status.Error.Code,
		)
	}
	s.emitStateLocked()
	s.notifyReadLocked()
	s.tellRunsLocked(state, accessLost)
	if state == sourceStateFailed && s.idle.Load() != 0 {
		go s.coordinator.settleIdle(s, true)
	}
	if accessLost {
		s.retrying = false
		return
	}
	switch state {
	case sourceStateOpening, sourceStateSnapshotting:
		if s.retrying {
			// The readers are told what comes of the attempt, and not that it runs.
			return
		}
	case sourceStateFollowing:
		s.retrying, s.followed = false, s.coordinator.now()
	case sourceStateFinished:
		s.retrying = false
	case sourceStateFailed:
		s.retrying = false
		s.retryLaterLocked()
		if apperror.ClassOf(s.readFailureCode) == apperror.ClassOffline {
			s.coordinator.ctrl.healthSuspect(s.pluginID, s.target.Route.Connection)
		}
	}
	for _, v := range s.views {
		v.statusLocked()
	}
}

func (s *sourceSession) run() {
	s.mu.Lock()
	s.startLocked()
	s.mu.Unlock()
}

func (s *sourceSession) startLocked() {
	// A retired object session is never opened again, even by a start delayed past its retirement.
	if s.closed || s.objectRetired {
		return
	}
	s.retireAttemptLocked()
	if s.stream != nil {
		// Of an attempt that the source never answered.
		s.stream.Close()
		s.stream = nil
	}
	s.openAttemptLocked(nil)
	s.tellReadBegunLocked()
}

// tellReadBegunLocked is runReadBegunLocked for a caller that holds the session's lock alone.
func (s *sourceSession) tellReadBegunLocked() {
	s.coordinator.mu.Lock()
	defer s.coordinator.mu.Unlock()
	s.runReadBegunLocked(s.opened)
}

func (s *sourceSession) retireAttemptLocked() {
	s.readAt = time.Time{}
	if s.generationCancel != nil {
		s.generationCancel()
	}
	s.dropSearchSourceLocked()
	s.generation = ""
	s.discardStagingLocked()
}

func (s *sourceSession) openAttemptLocked(refresh *sourceSearchRefresh) {
	s.searchCatalog.revision, s.searchCatalog.changes = "", 0
	s.catalogDescribed = false
	s.searchResnapshot = refresh != nil
	generation := uuid.NewString()
	s.generation = generation
	s.opened = s.coordinator.now()
	s.admission = nil
	s.admissionContext = nil
	s.staging = make(map[string]sourceMember)
	ctx, cancel := context.WithCancel(s.ctx)
	s.generationCancel = cancel
	if s.attemptParent.IsValid() {
		ctx = trace.ContextWithSpanContext(ctx, s.attemptParent)
	}
	if refresh != nil {
		ctx = context.WithValue(ctx, sourceSearchRefreshKey{}, refresh)
	}
	done := make(chan struct{})
	s.done = done
	s.status.Continuity = ""
	s.status.Coverage = nil
	s.statusLocked("opening", nil)
	binding := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	req := s.sourceOpenRequest(binding, uuid.NewString(), generation)
	s.sessionID = req.SessionID
	go s.receive(ctx, req, done, s.opener, s.pluginGeneration)
}

func (s *sourceSession) sourceOpenRequest(binding sourceBinding, sessionID, generation string) resourcev2.SourceOpenRequest {
	return resourcev2.SourceOpenRequest{
		SessionID: sessionID, Generation: generation, Target: s.readTargetLocked(), Mode: s.mode,
		Acquisition: resourcev2.SourceAcquisition{Kind: resourcev2.SourceAcquisitionEnumerate, Language: "", Query: nil},
		Limits:      resourcev2.SourceLimits{MaxFrameBytes: defaultSourceMaxFrameBytes, MaxBatchItems: defaultSourceMaxBatchItems},
		Binding:     resourcev2.RepresentationBinding{Representation: binding.Representation},
		Point:       s.object.pointAddress(),
	}
}

func (s *sourceSession) sourceCatalog(ctx context.Context, request resourcev2.SourceOpenRequest, binding sourceBinding) (resourcev2.Catalog, resourcev2.ResourceType, error) {
	c := s.coordinator.ctrl
	target := request.Target
	admission, catalog, err := c.routeCatalog(ctx, s.pluginID, target.Route)
	if err != nil {
		return resourcev2.Catalog{}, resourcev2.ResourceType{}, err
	}
	if policyErr := s.coordinator.observeConnectionPolicies(ctx, s.pluginID, target.Route, catalog, admission.catalogAdmission); policyErr != nil {
		return resourcev2.Catalog{}, resourcev2.ResourceType{}, policyErr
	}
	accepted := resourcev2.WithCatalogRevision(ctx, binding.CatalogRevision)
	selected := validatedTypeCatalog(catalog, target.Type)
	if !s.object.readsAsCatalog(selected, target.Type) || !s.objectReadCurrent() {
		return resourcev2.Catalog{}, resourcev2.ResourceType{}, errObjectReadChanged
	}
	if err = resourcev2.CheckSourceCatalog(accepted, selected, request, binding.Descriptor); err != nil {
		return resourcev2.Catalog{}, resourcev2.ResourceType{}, err
	}
	authority, err := c.resolveAuthority(ctx, s.pluginID, target.Route, catalog, admission, target.Type)
	if err != nil {
		return resourcev2.Catalog{}, resourcev2.ResourceType{}, err
	}
	if catalog.Provider != target.Provider || authority.Authority != target.Authority {
		return resourcev2.Catalog{}, resourcev2.ResourceType{}, resourcev2.NewError("RESET_REQUIRED", "Source authority changed.")
	}
	var descriptor resourcev2.ResourceType
	if request.Point != nil {
		descriptor, err = resourcev2.AdmitPointRead(selected, request)
		return catalog, descriptor, err
	}
	var operation any = resourcev2.EnumerateRequest{Target: target}
	if request.Mode == resourcev2.SourceModeSnapshotAndUpdates {
		operation = target
	}
	descriptor, err = resourcev2.AdmitCatalogOperation(selected, operation)
	return catalog, descriptor, err
}

func (s *sourceSession) receive(ctx context.Context, request resourcev2.SourceOpenRequest, done chan struct{}, opener resourcev2.SourceStreamOpener, expected *pluginState) {
	defer close(done)
	s.mu.Lock()
	attemptNumber := len(s.attempts) + 1
	s.mu.Unlock()
	attempt := ctx
	ctx, snapshot := tracer.Start(ctx, telemetrykeys.SpanResourceSourceSnapshot)
	snapshot.SetAttributes(telemetrykeys.AttrAttempt.Int(attemptNumber))
	// End at the snapshot boundary, not when a long-lived watch closes.
	// A later terminal failure gets a separate, short span on the same trace.
	var failure, stage string
	// Capture liveness before handling the failure, not when the deferred span ends.
	var liveFailure bool
	recordFailure := func(code, at string) {
		failure, stage, liveFailure = code, at, attempt.Err() == nil
	}
	defer func() {
		if snapshot == nil {
			if failure == "" {
				return
			}
			_, snapshot = tracer.Start(attempt, telemetrykeys.SpanResourceSourceSnapshot)
			snapshot.SetAttributes(telemetrykeys.AttrAttempt.Int(attemptNumber))
		} else if failure == "" {
			failure = sourceCanceledCode
		}
		if stage != "" {
			snapshot.SetAttributes(telemetrykeys.AttrStage.String(stage))
			// A canceled upstream read can fail a live page. Keep that trace,
			// unlike a normal close or a superseded attempt.
			if _, kind := sourceTraceFailure(failure); kind == telemetrykeys.ErrorTypeCanceled && liveFailure {
				snapshot.SetStatus(codes.Error, kind)
			}
		}
		endSourceSpan(snapshot, failure)
	}()
	c := s.coordinator.ctrl
	epoch, ok := ctx.Value(sourceEpochKey{}).(sourceEpochSnapshot)
	if !ok || c.currentGeneration(ctx, s.pluginID, expected) != nil {
		return
	}
	admission := catalogAdmission{generation: expected, epoch: epoch}
	_, _, operationCtx, cleanup, err := c.operationGenerationExpected(ctx, s.pluginID, request.Target.Route, &admission)
	if err != nil {
		recordFailure(sourceTraceError(err), "admission")
		if c.currentGeneration(ctx, s.pluginID, expected) == nil {
			s.receiveError(request.Generation, err)
		}
		return
	}
	defer cleanup()
	binding := ctx.Value(sourceBindingKey{}).(sourceBinding)
	ctx, descriptor, searchCatalog, err := s.sourceStreamCatalog(operationCtx, request, expected, binding)
	s.mu.Lock()
	if s.closed || s.generation != request.Generation {
		s.mu.Unlock()
		return
	}
	// A denial before the snapshot must still be bound to this attempt.
	s.searchCatalog = searchCatalog
	searchResnapshot := s.searchResnapshot
	s.mu.Unlock()
	if err != nil {
		recordFailure(sourceTraceError(err), "catalog")
		switch {
		case errors.Is(err, errObjectReadChanged):
			s.retireObjectRead(request.Generation)
		case !searchResnapshot && resourcev2.ErrorCode(err) == scopeCodeResetRequired:
			s.invalidateBinding(request.Generation, expected, binding.Epoch)
		default:
			s.receiveError(request.Generation, err)
		}
		return
	}
	// The plugin is asked only as the last check of who reads the session, and of how its object is read, allows.
	stream, made, err := s.admitOpen(ctx, request.Generation, func(admitted context.Context) (resourcev2.SourceStream, error) {
		openCtx, openSpan := tracer.Start(admitted, telemetrykeys.SpanResourceSourceOpen)
		openSpan.SetAttributes(telemetrykeys.AttrAttempt.Int(attemptNumber))
		opened, openErr := opener.OpenSourceStream(openCtx, request)
		code := ""
		if openErr != nil {
			code = sourceTraceError(openErr)
		}
		endSourceSpan(openSpan, code)
		return opened, openErr
	})
	if !made {
		return
	}
	if err != nil {
		recordFailure(sourceTraceError(err), "open")
		if resourceplugin.IsFatalSourceTransportError(err) {
			go s.coordinator.ctrl.retireFatalSourceTransport(s.pluginID, expected, err)
			return
		}
		s.receiveError(request.Generation, err)
		return
	}
	s.mu.Lock()
	if s.closed || s.generation != request.Generation {
		s.mu.Unlock()
		stream.Close()
		return
	}
	s.stream = stream
	s.mu.Unlock()
	defer stream.Close()
	closeReason := "normal"
	defer func() {
		if s.coordinator.ctrl.logger != nil {
			s.coordinator.ctrl.logger.Debugw(
				ctx,
				"source stream closed",
				"pluginID",
				s.pluginID,
				"connectionID",
				request.Target.Route.Connection,
				"resourceType",
				request.Target.Type,
				"closeReason",
				closeReason,
			)
		}
	}()
	tracker := resourcev2.NewCatalogBoundSourcePhaseTracker(request, descriptor)
	defer tracker.Close()
	firstFrame := true
	for {
		frame, err := stream.Recv()
		if err != nil {
			switch {
			case ctx.Err() != nil:
				closeReason = resourceOutcomeCanceled
			case errors.Is(err, io.EOF):
				closeReason = "peer"
				if snapshot != nil {
					recordFailure(sourceReadUnavailableCode, "receive")
				}
			default:
				recordFailure(sourceTraceError(err), "receive")
				closeReason = resourceOutcomeError
				telemetry.RecordPluginStreamEvent(ctx, s.pluginID, "source", "closed_error")
			}
			if resourceplugin.IsFatalSourceTransportError(err) {
				go s.coordinator.ctrl.retireFatalSourceTransport(s.pluginID, expected, err)
				return
			}
			s.receiveError(request.Generation, err)
			return
		}
		if firstFrame {
			firstFrame = false
			if s.coordinator.ctrl.logger != nil {
				s.coordinator.ctrl.logger.Debugw(
					ctx,
					"source stream received first frame",
					"pluginID",
					s.pluginID,
					"connectionID",
					request.Target.Route.Connection,
					"resourceType",
					request.Target.Type,
				)
			}
		}
		givesRows := frame.SnapshotEnd != nil || frame.Changes != nil || frame.Reset != nil || frame.Failed != nil
		searchable := searchCatalog.revision != "" && (frame.SnapshotEnd != nil || frame.Changes != nil)
		if !s.lockAdmitted(givesRows, searchable) {
			// Every reader of the session is refused: nobody is left to read it.
			return
		}
		if !s.receivingLocked(request.Generation) {
			s.unlockAdmitted()
			return
		}
		// Reserve frame and tracker scratch before constructing the wire tree.
		frameBytes, err := sourceFrameTransientEstimate(frame, maxSourceTransientBytes)
		if err != nil || !s.transientLedger.reserve(frameBytes) {
			telemetry.RecordPluginStreamEvent(ctx, s.pluginID, "source", "overflow")
			if s.coordinator.ctrl.logger != nil {
				s.coordinator.ctrl.logger.Warnw(
					ctx,
					"source frame exceeds transient budget",
					"pluginID",
					s.pluginID,
					"connection_id",
					request.Target.Route.Connection,
					"resourceType",
					request.Target.Type,
				)
			}
			recordFailure(sourceSyncFailedCode, "frame_budget")
			s.statusLocked("failed", resourcev2.NewError("RESOURCE_LIMIT", "Source frame transient exceeds host limits."))
			s.unlockAdmitted()
			return
		}
		terminal, rebind := func() (bool, bool) {
			defer s.transientLedger.release(frameBytes)
			if err := tracker.Admit(frame); err != nil {
				recordFailure(sourceTraceError(err), "validate")
				var operationErr *resourcev2.ResourceOperationError
				if errors.As(err, &operationErr) && operationErr.Code == "RESET_REQUIRED" && operationErr.Message == "source binding changed" {
					return true, true
				}
				s.statusLocked("failed", err)
				return true, false
			}
			if frame.Reset != nil && frame.Reset.Reason == resourcev2.SourceResetBindingChanged {
				return true, true
			}
			frameContext := sourceFrameContext{
				ctx: ctx, target: request.Target, descriptor: &descriptor, frameReserved: frameBytes, search: s.ticket.search,
			}
			if frame.Failed != nil {
				recordFailure(frame.Failed.Code, "provider_failure")
			}
			terminal, applyErr := s.applyLocked(frame, frameContext)
			if applyErr != nil {
				recordFailure(sourceTraceError(applyErr), "apply")
				if errors.Is(applyErr, errSourceReadTransition) {
					return true, true
				}
				if errors.Is(applyErr, errObjectReadChanged) {
					// A catalog committed since the session read its own changed how its object reads: the frame applied nothing, and the session is retired.
					s.coordinator.mu.Lock()
					s.retireObjectReadLocked()
					s.coordinator.mu.Unlock()
					return true, false
				}
				s.statusLocked("failed", applyErr)
				return true, false
			}
			return terminal, false
		}()
		checkBinding := rebind && !s.searchResnapshot
		if rebind {
			s.retireMismatchedBindingLocked("Source binding does not match the current catalog.")
		}
		s.unlockAdmitted()
		if snapshot != nil && frame.SnapshotEnd != nil && failure == "" && !rebind {
			endSourceSpan(snapshot, "")
			snapshot = nil
		}
		if rebind {
			if checkBinding {
				s.checkBindingMismatch(operationCtx, request, expected, binding)
			}
			return
		}
		if terminal {
			return
		}
	}
}

// checkBindingMismatch confirms a provider-reported mismatch against the catalog
// before retiring connection-wide authority and source state.
func (s *sourceSession) checkBindingMismatch(ctx context.Context, request resourcev2.SourceOpenRequest, expected *pluginState, binding sourceBinding) {
	_, _, err := s.sourceCatalog(ctx, request, binding)
	if err == nil {
		return
	}
	if resourcev2.ErrorCode(err) == scopeCodeResetRequired {
		s.invalidateBinding(request.Generation, expected, binding.Epoch)
		return
	}
	s.receiveError(request.Generation, err)
}

// invalidateBinding retires only the route epoch that observed the mismatch.
func (s *sourceSession) invalidateBinding(generation string, expected *pluginState, epoch sourceEpochSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.generation != generation || s.pluginGeneration != expected {
		return
	}
	c := s.coordinator.ctrl
	c.pluginsMu.Lock()
	if c.plugins[s.pluginID] != expected || expected.provider == nil || expected.sourceEpoch[epoch.Connection] != epoch.Epoch {
		c.pluginsMu.Unlock()
		return
	}
	now := s.coordinator.now()
	recent := s.attempts[:0]
	for _, attempt := range s.attempts {
		if now.Sub(attempt) < sourceReopenWindow {
			recent = append(recent, attempt)
		}
	}
	s.attempts = recent
	if len(s.attempts) >= len(sourceReopenBackoff) {
		c.pluginsMu.Unlock()
		s.retireMismatchedBindingLocked("Source reconnect limit reached.")
		return
	}
	s.attempts = append(s.attempts, now)
	err := c.invalidateSourceRoutesLocked(s.pluginID, []string{epoch.Connection}, false)
	c.pluginsMu.Unlock()
	if err != nil {
		s.statusLocked("failed", err)
	}
}

func (s *sourceSession) retireMismatchedBindingLocked(detail string) {
	s.dropSearchSourceLocked()
	s.readBindingRetired = true
	for _, v := range s.views {
		v.resetLocked("sourceReset", "Source binding changed.")
	}
	s.retireMembersLocked()
	s.discardStagingLocked()
	s.endReadEpochLocked(errSourceReadTransition)
	s.status.Count = resourcev2.Count{Kind: sourceCountUnknown, Value: nil}
	s.statusLocked(sourceStateFailed, resourcev2.NewError(scopeCodeResetRequired, detail))
	for _, v := range s.views {
		v.syncLocked("")
	}
}

// receivingLocked says whether the session still takes what the stream of this generation sends. One that the coordinator let go takes nothing more.
func (s *sourceSession) receivingLocked(generation string) bool {
	return !s.closed && !s.removed.Load() && s.generation == generation
}

func (s *sourceSession) receiveError(generation string, err error) {
	// A reset sends the snapshot the session holds again, to the owners that the host admits.
	if !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if !s.receivingLocked(generation) {
		return
	}
	if s.ctx.Err() != nil {
		return
	}
	if errors.Is(err, io.EOF) && s.status.State == "finished" {
		return
	}
	code := resourcev2.ErrorCode(err)
	if code == "RESET_REQUIRED" {
		if denial := sourceTransportDenial(err); denial != nil {
			if s.divideRefusalLocked(generation, denial) {
				return
			}
			s.statusLocked(sourceStateFailed, denial)
			return
		}
	}
	if !s.searchResnapshot && (code == "RESET_REQUIRED" || errors.Is(err, io.EOF) || s.autoReopening && sourceTransientError(code)) {
		s.resetLocked("Source continuity lost.")
		return
	}
	if s.divideRefusalLocked(generation, err) {
		return
	}
	s.statusLocked("failed", err)
}

// After Begin, the SDK wraps an RPC close in RESET_REQUIRED. A classified
// denial inside that wrapper revokes the old rows, not just continuity.
func sourceTransportDenial(err error) error {
	var reset *resourcev2.ResourceOperationError
	if !errors.As(err, &reset) || reset.Err == nil {
		return nil
	}
	cause := reset.Err
	if _, ok := status.FromError(cause); ok {
		cause = resourceplugin.ResourceDomainError(cause)
	}
	if _, denied := sourceFailureClass(cause); denied {
		return cause
	}
	return nil
}

func sourceFailureClass(err error) (string, bool) {
	switch code := resourcev2.ErrorCode(err); code {
	case errorCodeForbidden, errorCodeDenied, unauthorizedCode, sourceGrantCode, sourceDelegationCode:
		return code, true
	default:
		// Also recognize normalized host and transport errors.
		code = telemetryutil.ErrorClass(err)
		return code, code == errorCodeForbidden || code == unauthorizedCode
	}
}

func sourceTransientError(code string) bool {
	return code == "UNAVAILABLE" || code == "CONNECTION_ERROR" || code == "TIMEOUT"
}
func (s *sourceSession) resetLocked(message string) {
	if s.retrying {
		s.statusLocked(sourceStateFailed, resourcev2.NewError(scopeCodeResetRequired, message))
		return
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	telemetry.RecordPluginStreamEvent(ctx, s.pluginID, "source", "reset")
	if s.coordinator != nil && s.coordinator.ctrl != nil && s.coordinator.ctrl.logger != nil {
		s.coordinator.ctrl.logger.Warnw(
			ctx,
			"source continuity reset",
			"pluginID",
			s.pluginID,
			"connection_id",
			s.target.Route.Connection,
			"resourceType",
			s.target.Type,
		)
	}
	s.discardStagingLocked()
	s.statusLocked("resetRequired", nil)
	for _, v := range s.views {
		v.resetLocked("sourceReset", message)
	}
	s.deliverSnapshotLocked("")
	s.reopenLaterLocked()
}

// reopenLaterLocked waits to open a stream that broke again, and fails the session when its attempts are used up. The caller holds the session's lock.
func (s *sourceSession) reopenLaterLocked() {
	now := s.coordinator.now()
	recent := s.attempts[:0]
	for _, t := range s.attempts {
		if now.Sub(t) < sourceReopenWindow {
			recent = append(recent, t)
		}
	}
	s.attempts = recent
	if len(s.attempts) >= len(sourceReopenBackoff) {
		s.retries = max(s.retries, len(s.attempts))
		s.statusLocked("failed", resourcev2.NewError("RESET_REQUIRED", "Source reconnect limit reached."))
		return
	}
	delay := sourceReopenBackoff[len(s.attempts)]
	s.attempts = append(s.attempts, now)
	s.reopenLocked(delay, false)
}

// reopenLocked opens a stream that broke again after the delay, and in its turn when the end of an outage woke it. The caller holds the session's lock.
func (s *sourceSession) reopenLocked(delay time.Duration, woken bool) {
	generation := s.generation
	sessionCtx := s.ctx
	connection := s.target.Route.Connection
	go func() {
		if woken {
			if !s.coordinator.waitTurn(sessionCtx, delay, healthKey{s.pluginID, connection}) {
				return
			}
		} else {
			select {
			case <-s.coordinator.after(delay):
			case <-sessionCtx.Done():
				return
			}
		}
		standing := s.coordinator.ctrl.healthNow(s.pluginID, connection)
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed && s.generation == generation {
			if standing == healthFails {
				// The check of the connection asks for all of its sessions (source_retry.go).
				s.reopenLaterLocked()
				return
			}
			telemetry.RecordPluginStreamEvent(sessionCtx, s.pluginID, "source", "reconnect")
			if s.coordinator.ctrl.logger != nil {
				s.coordinator.ctrl.logger.Debugw(
					sessionCtx,
					"source reconnecting",
					"pluginID",
					s.pluginID,
					"attempt",
					len(s.attempts),
					"backoffMs",
					delay.Milliseconds(),
				)
			}
			s.autoReopening = true
			s.startLocked()
		}
	}()
}
func (s *sourceSession) refresh(ctx context.Context) error {
	if !s.lockAdmitted(true, false) {
		return ctx.Err()
	}
	defer s.unlockAdmitted()
	return s.refreshBoundLocked(ctx)
}

// restartFailed reads the source again for a reader that joined the session after it failed, and asks again for the part of it that was refused: the readers it already has wait for somebody to
// ask, and this one just did.
func (s *sourceSession) restartFailed(ctx context.Context) error {
	s.mu.Lock()
	reading := s.ctx
	failed, denied, divided := s.status.State == sourceStateFailed, isDenialCode(s.readFailureCode), len(s.refusals) > 0
	s.mu.Unlock()
	if !failed {
		if divided {
			// It has the rows of the others at once. An answer that fails changes nothing for it.
			go func() { _, _ = s.askForReader(reading, nil) }()
		}
		return ctx.Err()
	}
	if denied {
		// The plugin may serve what was refused from a watch that somebody else holds. With no answer the refusal stands, and the reader is told of it.
		if settled, err := s.askForReader(ctx, nil); settled || err != nil {
			return ctx.Err()
		}
	}
	if !s.lockAdmitted(true, false) {
		return ctx.Err()
	}
	defer s.unlockAdmitted()
	if s.status.State != sourceStateFailed {
		return ctx.Err()
	}
	return s.refreshBoundLocked(ctx)
}

// refreshBoundLocked reads the source again for somebody who asked, and its readers are told that it loads. Caller holds the session lock.
func (s *sourceSession) refreshBoundLocked(ctx context.Context) error {
	s.retrying = false
	return s.readBoundLocked(ctx)
}

// Caller holds the session lock.
func (s *sourceSession) readBoundLocked(ctx context.Context) error {
	if s.closed {
		return ctx.Err()
	}
	c := s.coordinator.ctrl
	generation, connection := s.pluginGeneration, s.target.Route.Connection
	captured := captureCatalogAdmission(s.ctx, generation)
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if captured.epoch.Connection != connection {
		return errSourceReadTransition
	}
	c.pluginsMu.RLock()
	epoch, err := c.currentSourceEpochLocked(ctx, s.pluginID, generation, connection)
	c.pluginsMu.RUnlock()
	if err != nil {
		return err
	}
	if captured.epoch.Epoch != epoch {
		go s.coordinator.recoverBindingSession(s, generation, epoch)
		return ctx.Err()
	}
	if err = s.refreshLocked(ctx, nil); err != nil {
		return err
	}
	s.tellReadBegunLocked()
	return ctx.Err()
}

func (s *sourceSession) refreshLocked(ctx context.Context, refresh *sourceSearchRefresh) error {
	if s.objectRetired {
		return errObjectReadChanged
	}
	c := s.coordinator.ctrl
	if !s.retrying {
		// Only somebody who asks lifts the limit of the resets (reopenLaterLocked, invalidateBinding).
		s.attempts = nil
	}
	s.autoReopening = false
	s.retireAttemptLocked()
	if s.stream != nil {
		s.stream.Close()
		s.stream = nil
	}
	if !s.retrying {
		for _, v := range s.views {
			v.resetLocked("sourceReset", "Source refreshed.")
		}
		s.deliverSnapshotLocked("")
	}
	// Closing the stream and rebuilding view snapshots may block. Recheck
	// under the source fence before publishing a new opening state.
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	admission := captureCatalogAdmission(s.ctx, s.pluginGeneration)
	var expected *observedSearchCatalog
	if refresh != nil {
		expected = &refresh.catalog
	}
	if _, err := c.catalogStateLocked(s.ctx, s.pluginID, admission, expected); err != nil {
		return err
	}
	s.readAt = s.coordinator.now()
	// Keep the session's authority and lifetime, not the refreshing window's.
	if refresh == nil {
		s.attemptParent = trace.SpanContextFromContext(ctx)
	}
	s.openAttemptLocked(refresh)
	return nil
}

// Caller holds both coordinator and session locks.
func (s *sourceSession) rebindLocked(target resourcev2.ReadTarget, opener resourcev2.SourceStreamOpener, generation *pluginState, ctx context.Context, cancel context.CancelFunc, mode string) {
	s.cancel()
	s.retrying = false
	s.retireAttemptLocked()
	if s.stream != nil {
		s.stream.Close()
		s.stream = nil
	}
	s.forgetRefusalsLocked()
	changed := target.Provider != s.target.Provider || target.Authority != s.target.Authority || target.Route != s.target.Route
	s.target = target
	s.opener = opener
	s.pluginGeneration = generation
	s.ctx = ctx
	s.cancel = cancel
	s.mode = mode
	s.status.Mode = mode
	s.readBindingRetired = false
	s.retireMembersLocked()
	s.endReadEpochLocked(errSourceReadTransition)
	for _, v := range s.views {
		if changed {
			v.reopenLocked(target, mode)
		} else {
			v.resetLocked("sourceReset", "Source binding changed.")
		}
	}
	s.openAttemptLocked(nil)
	s.runReadBegunLocked(s.opened)
}

// Caller holds both coordinator and session locks.
func (s *sourceSession) rebindFailedLocked(err error) {
	s.cancelRunRefreshLocked()
	s.dropSearchSourceLocked()
	if s.generationCancel != nil {
		s.generationCancel()
	}
	if s.stream != nil {
		s.stream.Close()
		s.stream = nil
	}
	s.generation = uuid.NewString()
	s.retireMembersLocked()
	s.endReadEpochLocked(errSourceReadTransition)
	for _, v := range s.views {
		v.resetLocked("sourceReset", "Source binding changed.")
	}
	s.statusLocked("failed", err)
}

func (s *sourceSession) close() {
	done := s.closeWithoutJoin()
	if done != nil {
		select {
		case <-done:
		case <-s.coordinator.after(sourceCloseJoinTimeout):
		}
	}
}

func (s *sourceSession) closeWithoutJoin() <-chan struct{} {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.cancel()
	if s.generationCancel != nil {
		s.generationCancel()
	}
	stream := s.stream
	done := s.done
	s.dropSearchSourceLocked()
	s.retireMembersLocked()
	s.discardStagingLocked()
	s.endReadEpochLocked(errSourceReadClosed)
	s.status.State = "closed"
	s.emitStateLocked()
	for _, v := range s.views {
		v.close()
	}
	s.views = nil
	s.mu.Unlock()
	if stream != nil {
		stream.Close()
	}
	return done
}
func sameIncarnation(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

type sourceFrameContext struct {
	ctx           context.Context
	target        resourcev2.ReadTarget
	descriptor    *resourcev2.ResourceType
	frameReserved int
	// search are the window owners whose search stores the frame may be published to: the owners that the host admits to observe the source, asked of each one's own
	// principal (frameAdmission).
	search readerSet
}

// searches says that the frame may be published to the search store of the owner.
func (f sourceFrameContext) searches(owner string) bool { return f.search.has(owner) }

// prevalidateFrameReference checks generation and authority before a complete
// snapshot or change batch may replace committed membership.
func (s *sourceSession) prevalidateFrameReference(frame sourceFrameContext, ref resourcev2.ResourceReference) error {
	c := s.coordinator.ctrl
	if frame.descriptor == nil {
		return c.validateReference(s.ctx, s.pluginID, s.target.Route, ref)
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if err := c.currentGenerationLocked(frame.ctx, s.pluginID, s.pluginGeneration); err != nil {
		return err
	}
	if !c.referenceCurrentLocked(s.pluginID, frame.target.Route, ref) {
		return resourcev2.NewError("CANCELLED", "observation route authority retired")
	}
	return nil
}

func sourceRepresentationMatches(ref, binding resourcev2.Representation) bool {
	return ref == binding
}

// Validate the complete observation while its admitted input is available.
// Later transaction preflight needs only the immutable certificate and headers.
func (s *sourceSession) validateFrameObservation(frame sourceFrameContext, observation resourcev2.SourceObservation) error {
	if frame.descriptor != nil {
		if err := resourcev2.ValidateSourceObservation(frame.target, frame.target.Representation, observation); err != nil {
			return err
		}
		if err := resourcev2.ValidateAddress(observation.Record.Reference.Address, frame.descriptor.IdentityDimensions); err != nil {
			return err
		}
	}
	binding := s.ctx.Value(sourceBindingKey{}).(sourceBinding).Representation
	if !sourceRepresentationMatches(observation.Record.Representation, binding) {
		return errSourceReadTransition
	}
	return resourcev2.ValidateRecord(resourcev2.Record{
		Reference: observation.Record.Reference, Body: observation.Record.Body, Representation: binding,
		Coverage: observation.Record.Coverage, SourceRevision: observation.Record.SourceRevision,
	})
}

func (s *sourceSession) memberAdmission() *sourceMemberAdmission {
	if s.admission == nil || s.admissionContext != s.ctx || s.admission.generation != s.generation {
		s.admission = &sourceMemberAdmission{generation: s.generation}
		s.admissionContext = s.ctx
	}
	return s.admission
}

func (s *sourceSession) prevalidateFrameMember(frame sourceFrameContext, key string, member sourceMember) error {
	if member.header == nil || member.admission == nil || member.admission != s.admission ||
		s.admissionContext != s.ctx || member.admission.generation != s.generation {
		return resourcev2.NewError("PROVIDER_ERROR", "Source member admission is not current.")
	}
	headerBytes := member.retainedHeaderBytes()
	if member.header.key != key || member.size < headerBytes || len(member.body) > member.size-headerBytes {
		return resourcev2.NewError("PROVIDER_ERROR", "Source member identity or accounting changed.")
	}
	binding := s.ctx.Value(sourceBindingKey{}).(sourceBinding).Representation
	if !sourceRepresentationMatches(member.header.representation, binding) {
		return errSourceReadTransition
	}
	if frame.descriptor != nil {
		if err := resourcev2.ValidateAddress(member.header.reference.Address, frame.descriptor.IdentityDimensions); err != nil {
			return err
		}
	}
	return s.prevalidateFrameReference(frame, member.header.reference)
}

func (s *sourceSession) commitSnapshotLocked(frame sourceFrameContext, end *resourcev2.SourceSnapshotEnd) error {
	exhausted := end.Coverage.Enumeration == resourcev2.EnumerationExhausted
	if err := s.prevalidateSnapshotLocked(frame, exhausted); err != nil {
		return err
	}
	identity := sourceProvenanceIdentity{
		bindingKey: s.key, pluginGeneration: s.pluginGeneration.generationID, sessionID: s.sessionID, generation: s.generation,
	}
	provenance, err := reserveSourceProvenance(&s.memberLedger, identity, s.coverageOfLocked(end.Coverage))
	if err != nil {
		return err
	}
	c := s.coordinator.ctrl
	ctx := s.ctx
	if frame.descriptor != nil {
		ctx = frame.ctx
	}
	c.pluginsMu.RLock()
	if err = c.currentGenerationLocked(ctx, s.pluginID, s.pluginGeneration); err != nil {
		c.pluginsMu.RUnlock()
		provenance.release()
		return err
	}
	if !s.objectReadFencedLocked() {
		c.pluginsMu.RUnlock()
		provenance.release()
		return errObjectReadChanged
	}
	if s.object != nil {
		exhausted = s.selectObjectSnapshotLocked(exhausted)
	}
	previous := s.provenance
	defer previous.release()
	s.advanceReadLocked()
	s.trackReadReplacementLocked(exhausted, provenance)
	replaced := s.visualReplaceLocked()
	held := s.members
	s.replaceSnapshotLocked(exhausted, provenance)
	s.searchResnapshot = false
	s.observeSearchSnapshotLocked(frame)
	c.pluginsMu.RUnlock()
	s.visualSnapshotLocked(replaced, exhausted)
	var removed []resourcev2.ResourceReference
	if exhausted { // The rows of a refused value were let go before, and are not in held.
		removed = s.removedByListing(held)
	}
	s.tellLeftOpenLocked(nil, removed)
	s.status.Coverage, s.status.HeldEnumeration = &provenance.coverage, provenance.coverage.Enumeration
	s.status.Continuity = end.Continuity
	s.readObservedAt = s.coordinator.now()
	s.readLastRefreshAt = s.readObservedAt
	if s.mode == resourcev2.SourceModeSnapshot {
		s.publishStatusLocked("finished", nil)
	} else {
		s.publishStatusLocked(sourceStateFollowing, nil)
	}
	s.deliverSnapshotLocked("resync")
	s.stagedOrder = nil
	return nil
}

// Validate the staged rows and bound the resulting committed population in one pass.
func (s *sourceSession) prevalidateSnapshotPopulationLocked(frame sourceFrameContext, exhausted bool) error {
	if s.stagingBytes > defaultSourceStagingBytes {
		return resourcev2.NewError("RESOURCE_LIMIT", "Source membership exceeds host limits.")
	}
	nextItems := len(s.staging)
	if !exhausted {
		nextItems += len(s.members) + len(s.stale)
	}
	validatedBytes := 0
	for key, member := range s.staging {
		if member.size < 0 || member.size > s.stagingBytes-validatedBytes {
			return resourcev2.NewError("PROVIDER_ERROR", "Source membership accounting changed.")
		}
		if err := s.prevalidateFrameMember(frame, key, member); err != nil {
			return err
		}
		validatedBytes += member.size
		// Incomplete enumeration preserves unseen committed addresses.
		if !exhausted {
			if _, current := s.members[key]; current {
				nextItems--
			} else if _, stale := s.stale[key]; stale {
				nextItems--
			}
		}
	}
	if validatedBytes != s.stagingBytes {
		return resourcev2.NewError("PROVIDER_ERROR", "Source membership accounting changed.")
	}
	if nextItems > s.memberLedger.populationItemLimit() {
		return resourcev2.NewError("RESOURCE_LIMIT", "Source membership exceeds host limits.")
	}
	return nil
}

func (s *sourceSession) prevalidateSnapshotLocked(frame sourceFrameContext, exhausted bool) error {
	if err := s.prevalidateSnapshotPopulationLocked(frame, exhausted); err != nil {
		return err
	}
	if exhausted {
		for key, member := range s.members {
			if _, ok := s.staging[key]; ok {
				continue
			}
			if member.header == nil {
				return resourcev2.NewError("PROVIDER_ERROR", "Source removal has no admitted identity.")
			}
			if err := s.prevalidateFrameReference(frame, member.header.reference); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *sourceSession) replaceSnapshotLocked(exhausted bool, provenance *sourceMemberProvenance) {
	for _, member := range s.staging {
		member.stamp(provenance)
	}
	if exhausted {
		releaseSourceMembers(s.members)
		releaseSourceMembers(s.stale)
		s.stale = nil
		s.stalePeak = 0
	} else {
		s.keepUnseenSnapshotLocked()
	}
	s.provenance = provenance
	s.members = s.staging
	s.readCurrentStale = false
	s.readBindingRetired = false
	s.memberPeak = len(s.members)
	s.memberBytes = s.stagingBytes
	s.staging = nil
	s.stagingBytes = 0
	s.hasSnapshot = true
	s.quiet = false
	s.warm.Store(true)
	if !s.undated || s.confirmed.Load() == 0 {
		s.confirmed.Store(s.coordinator.now().UnixNano())
	}
	s.undated = false
	s.autoReopening = false
}

// confirmedAt is when the session last read its snapshot to its end: the time the rows it holds stand as of, and the zero time while it has read none.
func (s *sourceSession) confirmedAt() time.Time {
	nanos := s.confirmed.Load()
	if nanos == 0 {
		return time.Time{}
	}
	return time.Unix(0, nanos).UTC()
}

func (s *sourceSession) keepUnseenSnapshotLocked() {
	// Reuse the old table only if it will not be mostly empty. When replacing
	// nearly all current rows, do not insert them into the stale table at all.
	reuse := len(s.stale) == 0 && len(s.members)-len(s.staging) >= (s.memberPeak+1)/2
	if reuse {
		s.stale = s.members
		s.stalePeak = s.memberPeak
	}
	for key := range s.staging {
		s.stale[key].release()
		delete(s.stale, key)
	}
	if !reuse {
		for key, member := range s.members {
			if _, seen := s.staging[key]; seen {
				member.release()
				continue
			}
			if s.stale == nil {
				s.stale = make(map[string]sourceMember)
			}
			s.stale[key] = member
		}
	}
	switch {
	case len(s.stale) == 0:
		s.stale = nil
		s.stalePeak = 0
	case len(s.stale)*sourceStaleMapCompactRatio <= s.stalePeak:
		// Delete does not shrink Go maps. Compact the survivors at a snapshot
		// boundary, never while applying a sparse changes batch.
		stale := make(map[string]sourceMember, len(s.stale))
		maps.Copy(stale, s.stale)
		s.stale, s.stalePeak = stale, len(stale)
	default:
		s.stalePeak = max(s.stalePeak, len(s.stale))
	}
}

func (s *sourceSession) sourceRemovalApplies(touched map[string]*sourceMember, key string, incarnation *string) (bool, error) {
	prior, seen := touched[key]
	if !seen {
		old, exists := s.members[key]
		if !exists {
			old, exists = s.stale[key]
		}
		if exists {
			prior = &old
		}
	}
	if prior == nil {
		if !seen && s.object != nil && s.object.replacement != nil {
			return sameIncarnation(incarnation, s.object.replacement), nil
		}
		return true, nil
	}
	if prior.header == nil {
		return false, resourcev2.NewError("PROVIDER_ERROR", "Source removal has no admitted identity.")
	}
	oldIncarnation := prior.header.reference.Incarnation
	return oldIncarnation == nil || sameIncarnation(incarnation, oldIncarnation), nil
}

func (s *sourceSession) applyLocked(frame resourcev2.SourceFrame, frames ...sourceFrameContext) (bool, error) {
	// A point read keeps none of the plugin's limitation text, and its frame is charged as the transport holds it: the reservation the frame was received under
	// (frameReserved) counted the plugin's frame, so each estimate here counts it too.
	transport := frame
	if s.object != nil && s.object.point {
		frame = pointFrame(frame)
	}
	var frameContext sourceFrameContext
	if len(frames) != 0 {
		frameContext = frames[0]
	}
	// A session of an object keeps its one row below.
	var named []string
	if s.object == nil && frameContext.descriptor != nil {
		named = namedIDs(s.target.Scope, frameContext.descriptor)
	}
	// The receipt is independent of provider versions, names and UIDs. An unchanged sibling
	// retains its receipt. A replacement at the same address and UID cannot replay its predecessor.
	var receipt string
	if (frame.Snapshot != nil && len(frame.Snapshot.Observations) > 0 || frame.Changes != nil && len(frame.Changes.Changes) > 0) &&
		s.mode == resourcev2.SourceModeSnapshotAndUpdates {
		if s.memberRevision == ^uint64(0) {
			return true, resourcev2.NewError("RESOURCE_LIMIT", "Source member revision exhausted.")
		}
		s.memberRevision++
		receipt = strconv.FormatUint(s.memberRevision, 10)
	}
	switch {
	case frame.Begin != nil:
		s.statusLocked("snapshotting", nil)
	case frame.Snapshot != nil:
		// Reserve every new member before constructing any key or wire tree.
		// Existing members remain charged until their replacements are installed.
		if frame.Changes != nil {
			return true, resourcev2.NewError("INVALID_REQUEST", "Source frame has multiple member payloads.")
		}
		if !s.hasSnapshot && frameContext.descriptor != nil {
			// The rows of a first snapshot are told while it is read (loadingRows), so what withholds a name is known before the first of them.
			s.describeStreamLocked(*frameContext.descriptor)
		}
		var costs [resourcev2.MaxSourceBatchItems]sourceMemberCost
		reserved := s.stagingBytes
		frameBytes, err := sourceFrameEnvelopeTransientEstimate(transport, maxSourceTransientBytes)
		if err != nil {
			return true, err
		}
		maxEncoding := 0
		for i, o := range frame.Snapshot.Observations {
			size, estimateErr := sourceMemberEstimate(o, defaultSourceStagingBytes)
			if estimateErr != nil || size > defaultSourceStagingBytes-reserved {
				return true, resourcev2.NewError("RESOURCE_LIMIT", "Source snapshot exceeds host limits.")
			}
			transient, estimateErr := sourceMemberTransientEstimate(o, defaultSourceStagingBytes)
			if estimateErr != nil || transient > maxSourceTransientBytes-frameBytes {
				return true, resourcev2.NewError("RESOURCE_LIMIT", "Source snapshot transient exceeds host limits.")
			}
			costs[i] = sourceMemberCost{retained: size, transient: transient}
			if transient > maxEncoding {
				maxEncoding = transient
			}
			reserved += size
			frameBytes += transient
		}
		if maxEncoding > maxSourceTransientBytes-frameBytes {
			return true, resourcev2.NewError("RESOURCE_LIMIT", "Source snapshot transient exceeds host limits.")
		}
		extra := frameBytes + maxEncoding - frameContext.frameReserved
		if extra < 0 || !s.transientLedger.reserve(extra) {
			return true, resourcev2.NewError("RESOURCE_LIMIT", "Source snapshot transient exceeds host limits.")
		}
		defer s.transientLedger.release(extra)
		unassigned := reserved - s.stagingBytes
		unassignedItems := len(frame.Snapshot.Observations)
		if !s.memberLedger.reserveMembers(unassigned, unassignedItems) {
			return true, resourcev2.NewError("RESOURCE_LIMIT", "Source membership exceeds host limits.")
		}
		defer func() { s.memberLedger.releaseMembers(unassigned, unassignedItems) }()
		stagingLimit := s.memberLedger.populationItemLimit()
		for i, o := range frame.Snapshot.Observations {
			if err = s.validateFrameObservation(frameContext, o); err != nil {
				return true, err
			}
			if id := o.Record.Reference.Address.ID; s.object != nil && id != s.object.grant.Object || named != nil && !slices.Contains(named, id) {
				continue
			}
			member, key, err := makeSourceMember(o, costs[i])
			if err != nil {
				return true, err
			}
			member.facts = s.memberFacts(o, s.priorFacts(key, nil), frameContext)
			old, exists := s.staging[key]
			if !exists && len(s.staging) >= stagingLimit {
				return true, resourcev2.NewError("RESOURCE_LIMIT", "Source snapshot exceeds host limits.")
			}
			if s.object != nil && key != s.object.key {
				continue
			}
			member.admission = s.memberAdmission()
			member.header.memberRevision = receipt
			member.attachReserved(&s.memberLedger)
			unassigned -= member.size
			unassignedItems--
			old.release()
			s.staging[key] = member
			s.stagingBytes += member.size - old.size
			s.stageRowLocked(member.header)
		}
		for _, v := range s.views {
			v.offerRowsLocked()
		}
	case frame.SnapshotEnd != nil:
		if err := s.commitSnapshotLocked(frameContext, frame.SnapshotEnd); err != nil {
			return true, err
		}
		return s.mode == resourcev2.SourceModeSnapshot, nil
	case frame.Changes != nil:
		// Reserve the full batch before any address key or packed member is
		// built. Old members remain live through prevalidation and commit.
		var costs [resourcev2.MaxSourceBatchItems]sourceMemberCost
		reserved := s.memberBytes
		unassignedItems := 0
		transient, err := sourceFrameEnvelopeTransientEstimate(transport, maxSourceTransientBytes)
		if err != nil {
			return true, err
		}
		for i, change := range frame.Changes.Changes {
			if change.Observation == nil {
				continue
			}
			size, estimateErr := sourceMemberEstimate(*change.Observation, maxSourceSessionBytes)
			if estimateErr != nil || size > maxSourceSessionBytes-reserved {
				return true, resourcev2.NewError("RESOURCE_LIMIT", "Source membership exceeds host limits.")
			}
			cost, estimateErr := sourceMemberTransientEstimate(*change.Observation, maxSourceTransientBytes)
			if estimateErr != nil || cost > (maxSourceTransientBytes-transient)/2 {
				return true, resourcev2.NewError("RESOURCE_LIMIT", "Source changes transient exceeds host limits.")
			}
			costs[i] = sourceMemberCost{retained: size, transient: cost}
			reserved += size
			unassignedItems++
			// The admitted frame and all newly packed members coexist.
			transient += 2 * cost
		}
		extra := transient - frameContext.frameReserved
		if extra < 0 || !s.transientLedger.reserve(extra) {
			return true, resourcev2.NewError("RESOURCE_LIMIT", "Source changes transient exceeds host limits.")
		}
		defer s.transientLedger.release(extra)
		unassigned := reserved - s.memberBytes
		if !s.memberLedger.reserveMembers(unassigned, unassignedItems) {
			return true, resourcev2.NewError("RESOURCE_LIMIT", "Source membership exceeds host limits.")
		}
		defer func() { s.memberLedger.releaseMembers(unassigned, unassignedItems) }()
		// Resolve operation order only at the touched addresses. A remove
		// can retire stale evidence, but a different known incarnation cannot.
		touched := make(map[string]*sourceMember)
		// Only a remove of an earlier same-frame upsert needs extra
		// evidence. Keep its revision, not the discarded row or body.
		var removedRevisions map[string]*string
		var searchRemoves []observedSearchRemoval
		for i, change := range frame.Changes.Changes {
			var key string
			var next *sourceMember
			if change.Observation != nil {
				if id := change.Observation.Record.Reference.Address.ID; s.object != nil && id != s.object.grant.Object || named != nil && !slices.Contains(named, id) {
					continue
				}
				member, k, err := makeSourceMember(*change.Observation, costs[i])
				if err != nil {
					return true, err
				}
				member.facts = s.memberFacts(*change.Observation, s.priorFacts(k, touched), frameContext)
				member.header.memberRevision = receipt
				key = k
				next = &member
			} else if change.Reference != nil {
				k, err := sourceReferenceKey(*change.Reference)
				if err != nil {
					return true, err
				}
				key = k
			} else {
				continue
			}
			if s.object != nil && key != s.object.key {
				continue
			}
			if change.Reference != nil && change.Reference.Incarnation != nil {
				matches, removeErr := s.sourceRemovalApplies(touched, key, change.Reference.Incarnation)
				if removeErr != nil {
					return true, removeErr
				}
				if !matches {
					continue
				}
			}
			if next == nil && len(s.readers) != 0 {
				if prior := touched[key]; prior != nil {
					if removedRevisions == nil {
						removedRevisions = make(map[string]*string)
					}
					removedRevisions[key] = prior.header.sourceRevision
				}
			}
			// Deletions also invalidate finite and retained watch hits when
			// the source has no list view to publish new observations.
			if change.Reference != nil && len(frameContext.search) != 0 {
				searchRemoves = append(searchRemoves, observedSearchRemoval{addressKey: key, incarnation: change.Reference.Incarnation})
			}
			touched[key] = next
		}
		// Validate every input, including an upsert replaced again within this
		// batch, before issuing certificates or changing committed membership.
		for _, change := range frame.Changes.Changes {
			if change.Observation != nil {
				if err := s.validateFrameObservation(frameContext, *change.Observation); err != nil {
					return true, err
				}
			}
		}
		nextBytes := s.memberBytes
		nextItems := len(s.members) + len(s.stale)
		for key, next := range touched {
			old, existed := s.members[key]
			if existed {
				nextBytes -= old.size
			} else {
				old, existed = s.stale[key]
			}
			if existed {
				nextItems--
				if old.header == nil {
					return true, resourcev2.NewError("PROVIDER_ERROR", "Source removal has no admitted identity.")
				}
				if err := s.prevalidateFrameReference(frameContext, old.header.reference); err != nil {
					return true, err
				}
			}
			if next != nil {
				nextItems++
				nextBytes += next.size
				next.admission = s.memberAdmission()
				if err := s.prevalidateFrameMember(frameContext, key, *next); err != nil {
					return true, err
				}
			}
		}
		if nextBytes > defaultSourceStagingBytes || nextItems > s.memberLedger.populationItemLimit() {
			return true, resourcev2.NewError("RESOURCE_LIMIT", "Source membership exceeds host limits.")
		}
		headerScratch := 0
		for key := range touched {
			if old, exists := s.members[key]; exists {
				if old.headerTransient < 0 || old.headerTransient > maxSourceTransientBytes-transient-headerScratch {
					return true, resourcev2.NewError("RESOURCE_LIMIT", "Source changes header transient exceeds host limits.")
				}
				headerScratch += old.headerTransient
			}
		}
		if !s.transientLedger.reserve(headerScratch) {
			return true, resourcev2.NewError("RESOURCE_LIMIT", "Source changes header transient exceeds host limits.")
		}
		defer s.transientLedger.release(headerScratch)
		transient += headerScratch
		// Header handles and removal envelopes remain bounded independently
		// of deferred body decoding in each view's delivery worker.
		preparedBytes := len(touched) * 512
		if preparedBytes > maxSourceTransientBytes-transient || !s.transientLedger.reserve(preparedBytes) {
			return true, resourcev2.NewError("RESOURCE_LIMIT", "Source changes transient exceeds host limits.")
		}
		defer s.transientLedger.release(preparedBytes)
		var upserts []sourceMember
		var removes []resourcev2.ResourceReference
		provenance, narrowed := s.provenance, s.narrowed
		if claimed := frame.Changes.Coverage; claimed != nil {
			if coverage := s.coverageOfLocked(*claimed); !provenance.matches(coverage) {
				provenance, err = reserveSourceProvenance(&s.memberLedger, provenance.sourceProvenanceIdentity, coverage)
				if err != nil {
					return true, err
				}
			}
		}
		previous := s.provenance
		wasUnknown := s.status.Coverage != nil && s.status.Coverage.Enumeration == resourcev2.EnumerationUnknown
		var gone []string
		c := s.coordinator.ctrl
		c.pluginsMu.RLock()
		ctx := s.ctx
		if frameContext.descriptor != nil {
			ctx = frameContext.ctx
		}
		if err := c.currentGenerationLocked(ctx, s.pluginID, s.pluginGeneration); err != nil {
			c.pluginsMu.RUnlock()
			if provenance != previous {
				provenance.release()
			}
			return true, err
		}
		if !s.objectReadFencedLocked() {
			c.pluginsMu.RUnlock()
			if provenance != previous {
				provenance.release()
			}
			return true, errObjectReadChanged
		}
		if s.object != nil {
			nextBytes -= s.object.selectChanges(touched)
		}
		readPublishing := provenance != previous
		if readPublishing {
			s.advanceReadLocked()
		}
		for key, next := range touched {
			old, existed := s.members[key]
			stale := s.stale[key]
			changed := next != nil || existed || stale.header != nil
			if changed && !readPublishing {
				s.advanceReadLocked()
				readPublishing = true
			}
			if changed && len(s.readers) != 0 {
				s.recordReadUpdateLocked(key, old, stale, next, provenance, removedRevisions)
			}
			stale.release()
			delete(s.stale, key)
			s.visualLinkDeltaLocked(existed, old, next)
			if existed && (next == nil || !sameIncarnation(old.header.reference.Incarnation, next.header.reference.Incarnation)) {
				removes = append(removes, copySourceReference(old.header.reference))
			}
			if next == nil {
				if existed {
					old.release()
					delete(s.members, key)
					gone = append(gone, key)
				}
			} else {
				next.attachReserved(&s.memberLedger)
				next.stamp(provenance)
				unassigned -= next.size
				unassignedItems--
				if existed {
					old.release()
				}
				s.members[key] = *next
				s.memberPeak = max(s.memberPeak, len(s.members))
				upserts = append(upserts, *next)
			}
		}
		if len(s.stale) == 0 {
			s.stale = nil
			s.stalePeak = 0
		}
		if provenance != previous {
			defer previous.release()
			s.provenance = provenance
		}
		if nextBytes > s.memberBytes && s.idle.Load() != 0 {
			go s.coordinator.settleIdle(s, false)
		}
		s.memberBytes = nextBytes
		s.observeSearchChangesLocked(frameContext, upserts, touched, searchRemoves)
		c.pluginsMu.RUnlock()
		s.visualChangesLocked(touched, gone)
		s.tellLeftOpenLocked(touched, removes)
		if frame.Changes.Coverage != nil {
			s.status.Coverage = &provenance.coverage
			// What the rows were is kept while the source no longer knows: it is what was last confirmed of them.
			if provenance.coverage.Enumeration != resourcev2.EnumerationUnknown {
				s.status.HeldEnumeration = provenance.coverage.Enumeration
			}
		}
		if readPublishing {
			s.readObservedAt = s.coordinator.now()
			s.notifyReadLocked()
		}
		s.emitStateLocked()
		if s.object == nil || len(touched) != 0 || provenance != previous {
			s.deliverChangesLocked(upserts, removes)
		}
		if provenance != previous || narrowed != s.narrowed {
			// The changes tell a reader the rows, and only a status tells the coverage. A source that no longer knows it may have lost its server.
			for _, v := range s.views {
				v.statusLocked()
			}
			switch known := provenance.coverage.Enumeration != resourcev2.EnumerationUnknown; {
			case !known:
				s.coordinator.ctrl.healthSuspect(s.pluginID, s.target.Route.Connection)
			case wasUnknown:
				s.coordinator.ctrl.healthReturned(s.pluginID, s.target.Route.Connection)
			}
		}
		if len(touched) != 0 && s.status.Coverage != nil && s.status.Coverage.Enumeration != resourcev2.EnumerationUnknown {
			s.changedAt.Store(s.coordinator.now().UnixNano())
		}
	case frame.Reset != nil:
		if frame.Reset.Reason == resourcev2.SourceResetContinuityLost {
			s.coordinator.ctrl.healthSuspect(s.pluginID, s.target.Route.Connection)
		}
		s.resetLocked("Source continuity lost.")
		return true, nil
	case frame.Failed != nil:
		if s.autoReopening && sourceTransientError(frame.Failed.Code) {
			s.resetLocked("Source continuity lost.")
		} else if failure := resourcev2.NewError(frame.Failed.Code, "Source session failed."); !s.divideRefusalLocked(s.generation, failure) {
			s.statusLocked("failed", failure)
		}
		return true, nil
	}
	return false, nil
}
