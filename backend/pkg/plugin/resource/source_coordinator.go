package resource

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	defaultSourceMaxFrameBytes = resourcev2.MaxSourceFrameBytes
	// Full managedFields measurements: the 16 largest observed Pods plus
	// encoder scratch used ~195 MB of the 256 MiB transient pool; 32 used
	// ~260 MB. This is headroom, not a guarantee for arbitrary observations.
	defaultSourceMaxBatchItems = 16
	maxSourceSessionMembers    = 65536
	defaultSourceStagingBytes  = 128 << 20
	maxSourceSessionBytes      = 256 << 20
	maxSourceViews             = 4096
	sourceViewQueueItems       = 256
	sourceViewQueueBytes       = 32 << 20
	sourceViewChunkRecords     = 256
	sourceReopenWindow         = 60 * time.Second
	sourceCloseJoinTimeout     = 5 * time.Second
)

var sourceReopenBackoff = []time.Duration{time.Second, 5 * time.Second, 15 * time.Second}

type HostSourceViewRequest struct {
	TargetID string                `json:"targetId"`
	Target   resourcev2.ReadTarget `json:"target"`
	Updates  string                `json:"updates"`

	// RetainOnly pins a snapshot for finite queries without observing rows.
	RetainOnly bool `json:"retainOnly,omitempty"`
}
type HostSourceViewOpened struct {
	ViewID string `json:"viewId"`
	Topic  string `json:"topic"`
	Mode   string `json:"mode"`
}
type HostSourceStatus struct {
	State      string                             `json:"state"`
	Mode       string                             `json:"mode"`
	Continuity string                             `json:"continuity,omitempty"`
	Coverage   *resourcev2.SourceCoverage         `json:"coverage,omitempty"`
	Count      resourcev2.Count                   `json:"count"`
	Error      *resourcev2.ResourceOperationError `json:"error,omitempty"`
}

// The coordinator stores immutable source coverage. Consumers get their own
// mutable envelope and slice, without copying the immutable strings.
func (s HostSourceStatus) copyCoverage() HostSourceStatus {
	if s.Coverage != nil {
		coverage := *s.Coverage
		coverage.Limitations = slices.Clone(coverage.Limitations)
		s.Coverage = &coverage
	}
	return s
}

type HostRecordRemoval struct {
	Key        string `json:"key"`
	AddressKey string `json:"addressKey"`
}
type HostSourceViewReset struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}
type HostSourceViewEvent struct {
	ViewID         string               `json:"viewId"`
	ViewGeneration string               `json:"viewGeneration"`
	Sequence       string               `json:"sequence"`
	Kind           string               `json:"kind"`
	Records        []HostRecord         `json:"records,omitempty"`
	Upserts        []HostRecord         `json:"upserts,omitempty"`
	Removes        []HostRecordRemoval  `json:"removes,omitempty"`
	Status         *HostSourceStatus    `json:"status,omitempty"`
	Reset          *HostSourceViewReset `json:"reset,omitempty"`

	// Aligned with Records or Upserts. These native receipts are never part of the resource.
	MemberRevisions []string `json:"memberRevisions,omitempty"`

	// ViewSyncFailed marks a host delivery failure, not a provider status.
	ViewSyncFailed bool `json:"viewSyncFailed,omitempty"`
}
type HostSourceStates struct {
	Route resourcev2.AccessRoute      `json:"route"`
	Types map[string]HostSourceStatus `json:"types"`
}
type HostSourceStateEvent struct {
	PluginID string                 `json:"pluginID"`
	Route    resourcev2.AccessRoute `json:"route"`
	Type     string                 `json:"type"`
	Status   HostSourceStatus       `json:"status"`
}
type sourceStateKey struct {
	pluginID string
	route    resourcev2.AccessRoute
	kind     string
}

type sourceAggregate struct {
	sessions map[*sourceSession]HostSourceStatus
	selected *sourceSession
	status   HostSourceStatus
}

func sourceStateRank(state string) int {
	switch state {
	case "following":
		return 6
	case "finished":
		return 5
	case "snapshotting":
		return 4
	case "opening":
		return 3
	case "resetRequired":
		return 2
	case "failed":
		return 1
	default:
		return 0
	}
}

type sourceCoordinator struct {
	ctrl                *controller
	mu                  sync.Mutex
	sessions            map[string]*sourceSession
	views               map[string]*sourceView
	interests           map[string]*sourceInterest
	viewInterests       map[string]*sourceInterest
	connectionInterests map[string]*sourceInterest
	readViews           atomic.Int32
	readMetadata        sourceMemberLedger
	readScratch         sourceMemberLedger
	readRouteMu         sync.Mutex
	readRoutes          map[catalogAdmission]*sourceReadRoute
	now                 func() time.Time
	// Retired host-issued owners cannot regain interests through an in-flight open.
	retiredOwners  map[string]struct{}
	after          func(time.Duration) <-chan time.Time
	stateMu        sync.Mutex
	states         map[sourceStateKey]*sourceAggregate
	policyFailures map[sourceStateKey]HostSourceStatus
}

func newSourceCoordinator(c *controller) *sourceCoordinator {
	sc := new(sourceCoordinator)
	sc.ctrl, sc.now, sc.after = c, time.Now, time.After
	sc.sessions = make(map[string]*sourceSession)
	sc.views = make(map[string]*sourceView)
	sc.interests = make(map[string]*sourceInterest)
	sc.viewInterests = make(map[string]*sourceInterest)
	sc.connectionInterests = make(map[string]*sourceInterest)
	return sc
}
func (sc *sourceCoordinator) emitSourceState(s *sourceSession) {
	if !s.isolated.Load() {
		sc.publishSourceState(s, s.status)
	}
}

func (sc *sourceCoordinator) publishSourceState(s *sourceSession, publication HostSourceStatus) {
	key := sourceStateKey{pluginID: s.pluginID, route: s.target.Route, kind: s.target.Type}
	sc.stateMu.Lock()
	defer sc.stateMu.Unlock()
	aggregate := sc.states[key]
	if aggregate == nil {
		if publication.State == sourceStateClosed {
			return
		}
		if sc.states == nil {
			sc.states = make(map[sourceStateKey]*sourceAggregate)
		}
		aggregate = &sourceAggregate{sessions: make(map[*sourceSession]HostSourceStatus)}
		sc.states[key] = aggregate
	}
	previous, hadPrevious := aggregate.status, aggregate.selected != nil
	if publication.State == sourceStateClosed {
		delete(aggregate.sessions, s)
	} else {
		delete(sc.policyFailures, key)
		aggregate.sessions[s] = publication
	}
	selected := aggregate.selected
	status, ok := aggregate.sessions[selected]
	if !ok {
		selected = nil
	}
	for candidate, candidateStatus := range aggregate.sessions {
		if selected == nil || sourceStateRank(candidateStatus.State) > sourceStateRank(status.State) {
			selected, status = candidate, candidateStatus
		}
	}
	aggregate.selected = selected
	if selected == nil {
		status = publication
		if failure, hasFailure := sc.policyFailures[key]; hasFailure {
			status = failure
		}
		delete(sc.states, key)
	}
	aggregate.status = status
	if hadPrevious && reflect.DeepEqual(previous, status) {
		return
	}
	if emitter := sc.ctrl.emitter; emitter != nil {
		event := HostSourceStateEvent{PluginID: key.pluginID, Route: key.route, Type: key.kind, Status: status.copyCoverage()}
		emitter.Emit(key.pluginID+"/"+key.route.Connection+"/source/STATE", event)
		emitter.Emit(EventSourceState, event)
	}
}

func sourceKey(pluginID, owner string, target resourcev2.ReadTarget, mode string) string {
	scope := append(resourcev2.QueryScope(nil), target.Scope...)
	for i := range scope {
		if scope[i].Values != nil {
			values := append([]string(nil), (*scope[i].Values)...)
			sort.Strings(values)
			scope[i].Values = &values
		}
	}
	sort.Slice(scope, func(i, j int) bool { return scope[i].Dimension < scope[j].Dimension })
	target.Scope = scope
	b, err := json.Marshal([]any{pluginID, owner, target, mode, resourcev2.SourceAcquisitionEnumerate})
	if err != nil {
		logging.Default().Debugw(
			context.Background(),
			"source key encoding failed",
			"pluginID",
			pluginID,
			"errorClass",
			telemetryutil.ErrorClass(err),
		)
	}
	return string(b)
}

const openSourceViewOperation = "resource.OpenSourceView"

type sourceBindingKey struct{}

type sourceRecoveryFailureKey struct{}

type sourceRecoveryFailure struct {
	epoch   uint64
	message string
}

func sourceRecoveryError(ctx context.Context, epoch uint64) error {
	if failure, ok := ctx.Value(sourceRecoveryFailureKey{}).(sourceRecoveryFailure); ok && failure.epoch == epoch {
		return resourcev2.NewError("RESET_REQUIRED", failure.message)
	}
	return resourcev2.NewError("RESET_REQUIRED", "Source binding is being renewed.")
}

type sourceBinding struct {
	Representation  resourcev2.Representation
	Descriptor      resourcev2.ResourceType
	CatalogRevision string
	Epoch           sourceEpochSnapshot
}

func boundSourceKey(pluginID, owner string, target resourcev2.ReadTarget, mode string, binding sourceBinding) string {
	// Native identity and the selected body format form a stable lookup key.
	// SDK comparison below admits the exact operation/scope contract; unrelated
	// capabilities, defaults, presentation and catalog revisions are not keys.
	b, err := json.Marshal([]any{sourceKey(pluginID, owner, target, mode), binding.Representation, binding.Epoch})
	if err != nil {
		logging.Default().Debugw(
			context.Background(),
			"source binding key encoding failed",
			"pluginID",
			pluginID,
			"errorClass",
			telemetryutil.ErrorClass(err),
		)
	}
	return string(b)
}

// Recovery resolves provider, authority, and update mode again for the same route and type.
func recoveringSourceKey(pluginID, owner string, target resourcev2.ReadTarget) string {
	target.Provider = ""
	target.Authority = ""
	return sourceKey(pluginID, owner, target, "")
}

func (sc *sourceCoordinator) prepare(ctx context.Context, pluginID string, target resourcev2.ReadTarget, updates string) (resourcev2.SourceStreamOpener, *pluginState, context.Context, context.CancelFunc, string, string, error) {
	c := sc.ctrl
	if updates != "none" && updates != "ifSupported" && updates != "required" {
		return nil, nil, nil, nil, "", "", resourcev2.NewError("INVALID_REQUEST", "Invalid updates mode.")
	}
	if err := resourcev2.ValidateEnumerateRequest(resourcev2.EnumerateRequest{Target: target}); err != nil {
		return nil, nil, nil, nil, "", "", err
	}
	provider, generation, opctx, cleanup, err := c.operationGeneration(context.WithoutCancel(ctx), pluginID, target.Route)
	if err != nil {
		return nil, nil, nil, nil, "", "", err
	}
	fail := func(err error) (resourcev2.SourceStreamOpener, *pluginState, context.Context, context.CancelFunc, string, string, error) {
		cleanup()
		return nil, nil, nil, nil, "", "", err
	}
	features, err := c.providerFeatures(ctx, pluginID, provider)
	if err != nil {
		return fail(err)
	}
	opener, ok := provider.(resourcev2.SourceStreamOpener)
	nativeSource := features.Has(resourcev2.FeatureSourceSessions)
	if nativeSource && !ok {
		return fail(resourcev2.NewError("PROVIDER_ERROR", "Plugin advertised source sessions without a source transport."))
	}
	admission, catalog, err := c.routeCatalog(ctx, pluginID, target.Route)
	if err != nil {
		return fail(err)
	}
	if captured := captureCatalogAdmission(opctx, generation); captured != admission {
		return fail(resourcev2.NewError("RESET_REQUIRED", "Source admission changed during catalog acquisition."))
	}
	authority, err := c.resolveAuthority(ctx, pluginID, target.Route, catalog, admission, target.Type)
	if err != nil {
		return fail(err)
	}
	if catalog.Provider != target.Provider {
		return fail(resourcev2.NewError("INVALID_REQUEST", "Target provider is not bound to this route."))
	}
	if authority.Authority != target.Authority {
		return fail(resourcev2.NewError("RESET_REQUIRED", "Target authority is not current for this route."))
	}
	mode := resourcev2.SourceModeSnapshot
	var descriptor resourcev2.ResourceType
	if updates != "none" && nativeSource {
		if descriptor, err = resourcev2.AdmitCatalogOperation(catalog, target); err == nil {
			mode = resourcev2.SourceModeSnapshotAndUpdates
		}
	}
	if updates == "required" && mode != resourcev2.SourceModeSnapshotAndUpdates {
		return fail(resourcev2.NewError("UNSUPPORTED", "Source updates are no longer supported for the selected scope."))
	}
	if mode == resourcev2.SourceModeSnapshot {
		if descriptor, err = resourcev2.AdmitCatalogOperation(catalog, resourcev2.EnumerateRequest{Target: target}); err != nil {
			return fail(err)
		}
	}
	var representation resourcev2.Representation
	for _, candidate := range descriptor.Representations {
		if candidate.ID == target.Representation {
			representation = candidate
			break
		}
	}
	if representation.ID == "" {
		return fail(resourcev2.NewError("RESET_REQUIRED", "Source representation is no longer available."))
	}
	if !nativeSource {
		opener = newLegacySourceOpener(provider, descriptor)
	}
	binding := sourceBinding{Representation: representation, Descriptor: descriptor, CatalogRevision: catalog.Revision, Epoch: admission.epoch}
	if err = c.currentGeneration(opctx, pluginID, generation); err != nil {
		return fail(err)
	}
	opctx = context.WithValue(opctx, observationKey{}, nil)
	opctx = context.WithValue(opctx, sourceBindingKey{}, binding)
	req, _ := invocation.FromContext(ctx)
	return opener, generation, opctx, cleanup, mode, req.Principal().Owner(), nil
}

func (sc *sourceCoordinator) acquire(ctx context.Context, pluginID string, target resourcev2.ReadTarget, updates string) (*sourceInterest, error) {
	var demand sourceDemand
	return sc.acquireBound(ctx, pluginID, target, updates, demand)
}

type sourceDemand struct {
	viewID     string
	retainOnly bool
	queryOnly  bool
}

func (d sourceDemand) sourceLane() (string, bool) {
	switch {
	case d.retainOnly || d.viewID != "":
		return "\x00retained", true
	case d.queryOnly:
		return "\x00query", false
	default:
		return "", false
	}
}

// acquireBound never opens a source if a retained view was requested.
func (sc *sourceCoordinator) acquireBound(ctx context.Context, pluginID string, target resourcev2.ReadTarget, updates string, demand sourceDemand) (*sourceInterest, error) {
	interest, err := sc.reserveInterest(ctx, pluginID, target, demand)
	if err != nil {
		return nil, err
	}
	if err = sc.acquireSession(interest, pluginID, updates, demand); err != nil {
		sc.releaseInterest(interest)
		return nil, err
	}
	return interest, nil
}

func (sc *sourceCoordinator) acquireSession(interest *sourceInterest, pluginID, updates string, demand sourceDemand) error {
	ctx, target := interest.ctx, interest.target
	opener, generation, opctx, cancel, mode, owner, err := sc.prepare(ctx, pluginID, target, updates)
	if err != nil {
		return err
	}
	defer func() {
		if cancel != nil {
			cancel()
		}
	}()
	binding, _ := opctx.Value(sourceBindingKey{}).(sourceBinding)
	if demand.retainOnly {
		target, err = sc.admitRetainedTarget(interest, pluginID, target, binding.Descriptor)
		if err != nil {
			return err
		}
	}
	admission := captureCatalogAdmission(opctx, generation)
	lane, held := demand.sourceLane()
	key := boundSourceKey(pluginID, owner, target, mode, binding) + lane
	queryOnly := lane != ""
	isolated := queryOnly || !addressSidecarRepresentation(binding.Descriptor, target.Representation)
	var links linkAuthorities
	if !isolated && sc.ctrl.visuals != nil {
		links = sc.ctrl.linkAuthoritiesFor(pluginID, target.Route.Connection)
	}
retry:
	sc.mu.Lock()
	if err = sc.checkAcquisitionLocked(opctx, interest, pluginID, key, admission); err != nil {
		sc.mu.Unlock()
		return err
	}
	if existing := sc.sessions[key]; existing != nil {
		sc.mu.Unlock()
		joined, joinErr := sc.joinAcquisition(interest, existing, key, target, binding, admission)
		if !joined && joinErr == nil {
			goto retry
		}
		return joinErr
	}
	if err = sc.checkPriorBindingLocked(pluginID, owner, target, admission, queryOnly); err != nil {
		sc.mu.Unlock()
		return err
	}
	s := new(sourceSession)
	s.coordinator, s.key, s.pluginID, s.owner = sc, key, pluginID, owner
	s.target, s.mode, s.queryOnly, s.opener = target, mode, queryOnly, opener
	s.isolated.Store(isolated)
	s.retained = held
	s.pluginGeneration, s.ctx, s.cancel = generation, opctx, cancel
	cancel = nil // The session now owns producer cancellation.
	s.members = make(map[string]sourceMember)
	s.initDelivery(links)
	interest.session, interest.target, interest.readAdmission = s, target, admission
	s.status.State, s.status.Mode = "opening", mode
	s.updateCount()
	sc.sessions[key] = s
	sc.mu.Unlock()
	go s.run()
	return nil
}

func (s *sourceSession) initDelivery(links linkAuthorities) {
	if !s.queryOnly {
		s.views = make(map[string]*sourceView)
	}
	if !s.isolated.Load() {
		s.visuals, s.links = s.coordinator.ctrl.newVisualHolder(s.owner), links
	}
}

func (sc *sourceCoordinator) admitRetainedTarget(interest *sourceInterest, pluginID string, target resourcev2.ReadTarget, descriptor resourcev2.ResourceType) (resourcev2.ReadTarget, error) {
	var err error
	target.Scope, err = normalizeQueryScope(descriptor, target.Scope)
	if err != nil {
		return target, err
	}
	return target, sc.ctrl.checkFiniteSourceGrants(interest.ctx, pluginID, target, true)
}

func (sc *sourceCoordinator) reserveInterest(ctx context.Context, pluginID string, target resourcev2.ReadTarget, demand sourceDemand) (*sourceInterest, error) {
	request, ok := invocation.FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) {
		return nil, resourcev2.NewError("FORBIDDEN", "Source interests require an admitted original principal.")
	}
	target.Scope = append(resourcev2.QueryScope(nil), target.Scope...)
	for i := range target.Scope {
		if values := target.Scope[i].Values; values != nil {
			ownedValues := append([]string(nil), (*values)...)
			target.Scope[i].Values = &ownedValues
		}
	}
	interest := new(sourceInterest)
	interest.id, interest.owner = uuid.NewString(), request.Principal().Owner()
	interest.ctx, interest.operation = ctx, request.Operation()
	interest.target, interest.viewID, interest.retainOnly = target, demand.viewID, demand.retainOnly
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if _, retired := sc.retiredOwners[interest.owner]; retired {
		return nil, resourcev2.NewError("NOT_FOUND", "Source owner retired.")
	}
	if interest.viewID != "" {
		held := sc.interests[interest.viewID]
		if held == nil || !held.retainOnly || held.owner != interest.owner || held.session == nil || held.session.pluginID != pluginID {
			return nil, resourcev2.NewError("NOT_FOUND", "Retained source view not found.")
		}
	}
	if len(sc.interests) >= maxSourceViews {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Source interest limit reached.")
	}
	if sc.interests == nil {
		sc.interests = make(map[string]*sourceInterest)
	}
	sc.interests[interest.id] = interest
	return interest, nil
}

// Caller holds the coordinator lock.
func (sc *sourceCoordinator) checkAcquisitionLocked(opctx context.Context, interest *sourceInterest, pluginID, key string, admission catalogAdmission) error {
	if err := interest.ctx.Err(); err != nil {
		return err
	}
	if interest.closed {
		if _, retired := sc.retiredOwners[interest.owner]; retired {
			return resourcev2.NewError("NOT_FOUND", "Source owner retired.")
		}
		return errSourceReadClosed
	}
	if err := sc.ctrl.currentGeneration(opctx, pluginID, admission.generation); err != nil {
		return err
	}
	if interest.viewID != "" {
		held := sc.interests[interest.viewID]
		if held == nil || sc.sessions[key] != held.session || held.readAdmission != admission {
			return errSourceReadResetRequired
		}
	}
	return nil
}

func (sc *sourceCoordinator) joinAcquisition(interest *sourceInterest, s *sourceSession, key string, target resourcev2.ReadTarget, binding sourceBinding, admission catalogAdmission) (bool, error) {
	s.mu.Lock()
	var disablePublication, retireReset bool
	defer func() {
		if disablePublication {
			s.stopAddressPublicationLocked()
		}
		s.mu.Unlock()
		if retireReset {
			s.closeWithoutJoin()
		}
	}()
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.sessions[key] != s {
		return false, nil
	}
	if sc.ctrl.currentGeneration(s.ctx, s.pluginID, s.pluginGeneration) != nil {
		return false, sourceRecoveryError(s.ctx, admission.epoch.Epoch)
	}
	if interest.closed || interest.ctx.Err() != nil {
		return false, errSourceReadClosed
	}
	if interest.retainOnly && s.status.State == sourceStateResetRequired {
		// An explicit new hold may replace this terminal attempt. Existing
		// handles end with it and never move to the replacement.
		sc.retireSessionLocked(s, errSourceReadResetRequired)
		retireReset = true
		return false, nil
	}
	previous, _ := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	var request resourcev2.SourceOpenRequest
	request.Target, request.Mode = target, s.mode
	request.Acquisition.Kind = resourcev2.SourceAcquisitionEnumerate
	request.Binding.Representation = binding.Representation
	if !resourcev2.SourceOperationalContractEqual(previous.Descriptor, binding.Descriptor, request) {
		return false, resourcev2.NewError("RESET_REQUIRED", "Selected source operational contract changed.")
	}
	interest.session, interest.target, interest.readAdmission = s, target, admission
	disablePublication = !addressSidecarRepresentation(binding.Descriptor, target.Representation)
	return true, nil
}

// A retiring source still owns its logical key until recovery releases it.
// Caller holds the coordinator lock.
func (sc *sourceCoordinator) checkPriorBindingLocked(pluginID, owner string, target resourcev2.ReadTarget, admission catalogAdmission, queryOnly bool) error {
	logicalKey := recoveringSourceKey(pluginID, owner, target)
	for _, existing := range sc.sessions {
		oldBinding, ok := existing.ctx.Value(sourceBindingKey{}).(sourceBinding)
		if ok && existing.queryOnly == queryOnly && existing.pluginGeneration == admission.generation && oldBinding.Epoch.Epoch < admission.epoch.Epoch &&
			recoveringSourceKey(existing.pluginID, existing.owner, existing.target) == logicalKey {
			return sourceRecoveryError(existing.ctx, admission.epoch.Epoch)
		}
	}
	return nil
}

type sourceInterest struct {
	id, owner, operation, viewID string
	ctx                          context.Context
	target                       resourcev2.ReadTarget
	session                      *sourceSession
	closed                       bool
	retainOnly                   bool
	readAdmission                catalogAdmission // Fixed at acquisition.
	read                         *sourceInterestRead
}

// Caller holds sc.mu. A pending open is an interest before provider I/O.
func (sc *sourceCoordinator) hasInterestsLocked(s *sourceSession) bool {
	for _, interest := range sc.interests {
		if !interest.closed && interest.session == s {
			return true
		}
	}
	return false
}

func (sc *sourceCoordinator) releaseInterest(interest *sourceInterest) {
	if interest == nil {
		return
	}
	sc.releaseInterests([]*sourceInterest{interest})
}

func (sc *sourceCoordinator) releaseInterests(interests []*sourceInterest) {
	if len(interests) == 0 {
		return
	}
	sc.closeSessions(sc.detachInterests(interests))
}

// Detach the last owner and its lookup entry under one coordinator fence.
// Teardown never keeps a failed, unowned session available to an explicit open.
func (sc *sourceCoordinator) detachInterests(interests []*sourceInterest) []*sourceSession {
	if len(interests) == 0 {
		return nil
	}
	sc.mu.Lock()
	candidates := make(map[*sourceSession]struct{}, len(interests))
	var closedReads []*sourceInterest
	detach := func(interest *sourceInterest) {
		interest.closed = true
		delete(sc.interests, interest.id)
		if s := interest.session; s != nil {
			candidates[s] = struct{}{}
			closedReads = append(closedReads, interest)
		}
	}
	for _, interest := range interests {
		if interest == nil || interest.closed {
			continue
		}
		detach(interest)
		if interest.retainOnly {
			for _, dependent := range sc.interests {
				if dependent.viewID == interest.id {
					detach(dependent)
				}
			}
		}
	}
	for key, interest := range sc.connectionInterests {
		if interest.closed {
			delete(sc.connectionInterests, key)
		}
	}
	for _, interest := range sc.interests {
		delete(candidates, interest.session)
	}
	var closing []*sourceSession
	for s := range candidates {
		if sc.sessions[s.key] == s {
			delete(sc.sessions, s.key)
			closing = append(closing, s)
		}
	}
	sc.mu.Unlock()
	for _, interest := range closedReads {
		s := interest.session
		s.mu.Lock()
		s.endReadInterestLocked(interest, errSourceReadClosed)
		s.mu.Unlock()
	}
	return closing
}

func (sc *sourceCoordinator) closeConnectionInterests(pluginID, connectionID string) {
	sc.mu.Lock()
	var closing []*sourceInterest
	for key, interest := range sc.connectionInterests {
		if s := interest.session; s != nil && s.pluginID == pluginID && s.target.Route.Connection == connectionID {
			delete(sc.connectionInterests, key)
			closing = append(closing, interest)
		}
	}
	sc.mu.Unlock()
	sc.releaseInterests(closing)
}
func (sc *sourceCoordinator) invalidate(pluginID, connectionID string) {
	sc.mu.Lock()
	var candidates []*sourceSession
	for _, s := range sc.sessions {
		if s.pluginID == pluginID && (connectionID == "" || s.target.Route.Connection == connectionID) {
			candidates = append(candidates, s)
		}
	}
	sc.mu.Unlock()
	var closing []*sourceSession
	for _, s := range candidates {
		s.mu.Lock()
		sc.mu.Lock()
		sc.ctrl.pluginsMu.RLock()
		readErr := sc.ctrl.sourceReadRetirementLocked(pluginID, captureCatalogAdmission(s.ctx, s.pluginGeneration))
		sc.ctrl.pluginsMu.RUnlock()
		if sc.sessions[s.key] == s && s.pluginID == pluginID && (connectionID == "" || s.target.Route.Connection == connectionID) && readErr != nil {
			sc.retireSessionLocked(s, readErr)
			closing = append(closing, s)
		}
		sc.mu.Unlock()
		s.mu.Unlock()
	}
	sc.closeSessions(closing)
}

// Caller holds the session and coordinator locks.
func (sc *sourceCoordinator) retireSessionLocked(s *sourceSession, err error) {
	s.retireMembersLocked()
	s.discardStagingLocked()
	s.endReadEpochLocked(err)
	delete(sc.sessions, s.key)
	for id, interest := range sc.interests {
		if interest.session == s && (interest.read == nil || interest.retainOnly) {
			interest.closed = true
			delete(sc.interests, id)
		}
	}
	for key, interest := range sc.connectionInterests {
		if interest.session == s {
			delete(sc.connectionInterests, key)
		}
	}
	for id := range s.views {
		delete(sc.views, id)
		delete(sc.viewInterests, id)
	}
}
func (sc *sourceCoordinator) closeSessions(sessions []*sourceSession) {
	if len(sessions) == 0 {
		return
	}
	stopWaiting := make(chan struct{})
	defer close(stopWaiting)
	var wg sync.WaitGroup
	wg.Add(len(sessions))
	for _, s := range sessions {
		go func() {
			defer wg.Done()
			if done := s.closeWithoutJoin(); done != nil {
				select {
				case <-done:
				case <-stopWaiting:
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-sc.after(sourceCloseJoinTimeout):
	}
}

func (sc *sourceCoordinator) release(s *sourceSession, v *sourceView) {
	s.mu.Lock()
	sc.mu.Lock()
	delete(sc.views, v.id)
	delete(s.views, v.id)
	s.visualViewsLocked()
	interest := sc.viewInterests[v.id]
	delete(sc.viewInterests, v.id)
	sc.mu.Unlock()
	if len(s.views) == 0 {
		s.closeSearchSourceLocked()
	}
	s.mu.Unlock()
	v.close()
	sc.releaseInterest(interest)
}

// RetireSourceOwner is native-only. The caller supplies the host-issued window
// owner, never a browser-provided view or owner identifier. The window's scope
// value watches (scope_values_watch.go) end with its sources.
func (c *controller) RetireSourceOwner(owner string) {
	if owner == "" {
		return
	}
	sc := c.sources
	sc.mu.Lock()
	if sc.retiredOwners == nil {
		sc.retiredOwners = make(map[string]struct{})
	}
	sc.retiredOwners[owner] = struct{}{}
	c.searchObservations.dropActor(owner)
	for _, interest := range sc.interests {
		if interest.owner == owner {
			interest.closed = true
			delete(sc.interests, interest.id)
		}
	}
	for key, interest := range sc.connectionInterests {
		if interest.owner == owner {
			delete(sc.connectionInterests, key)
		}
	}
	var closing []*sourceSession
	for key, s := range sc.sessions {
		if s.owner == owner {
			delete(sc.sessions, key)
			closing = append(closing, s)
		}
	}
	for id, v := range sc.views {
		if v.owner == owner {
			delete(sc.views, id)
			delete(sc.viewInterests, id)
		}
	}
	sc.mu.Unlock()
	c.scopeWatches.retireOwner(owner)
	c.graphIngest.Load().retireInterests(owner)
	// Never acquire a session lock or join a stream while holding sc.mu.
	sc.closeSessions(closing)
}

//nolint:nonamedreturns // Deferred admission recheck clears a cancelled retained handle.
func (c *controller) OpenSourceView(ctx context.Context, pluginID string, request HostSourceViewRequest) (opened HostSourceViewOpened, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		openSourceViewOperation,
		attribute.String("plugin_id", pluginID),
		attribute.String("connection_id", request.Target.Route.Connection),
		attribute.String("resource_type", request.Target.Type),
	)
	defer end(&retErr)
	ctx, err := c.admit(ctx, openSourceViewOperation, readTarget(pluginID, request.Target))
	if err != nil {
		return HostSourceViewOpened{}, err
	}
	var retained *sourceInterest
	defer func() {
		finishResource(ctx, &retErr)
		if retErr != nil && retained != nil {
			c.sources.releaseInterest(retained)
			var empty HostSourceViewOpened
			opened = empty
		}
	}()
	if request.Updates != "none" && request.Updates != "ifSupported" {
		return HostSourceViewOpened{}, resourcev2.NewError("INVALID_REQUEST", "Invalid updates mode.")
	}
	if request.RetainOnly && request.Updates != "none" {
		return HostSourceViewOpened{}, resourcev2.NewError("INVALID_REQUEST", "A retained source view must be snapshot-only.")
	}
	if err = validateTargetLabel(request.TargetID); err != nil {
		return HostSourceViewOpened{}, err
	}
	demand := sourceDemand{viewID: "", retainOnly: request.RetainOnly, queryOnly: false}
	interest, err := c.sources.acquireBound(ctx, pluginID, request.Target, request.Updates, demand)
	if err != nil {
		return HostSourceViewOpened{}, err
	}
	if request.RetainOnly {
		retained = interest
		if err = c.sources.attachReadInterest(interest); err != nil {
			return HostSourceViewOpened{}, err
		}
		if err = c.checkFiniteSourceGrants(ctx, pluginID, interest.target, true); err != nil {
			return HostSourceViewOpened{}, err
		}
		return HostSourceViewOpened{ViewID: interest.id, Topic: "", Mode: resourcev2.SourceModeSnapshot}, nil
	}
	searchAllowed := !interest.session.isolated.Load() && c.allowSearchWatch(ctx, pluginID, request.Target)
	return c.attachSourceView(ctx, request.TargetID, interest, searchAllowed)
}

func (c *controller) attachSourceView(ctx context.Context, targetID string, interest *sourceInterest, searchAllowed bool) (HostSourceViewOpened, error) {
	s, owner := interest.session, interest.owner
	sc := c.sources
	s.mu.Lock()
	sc.mu.Lock()
	_, retired := sc.retiredOwners[owner]
	if err := ctx.Err(); err != nil || retired || interest.closed || len(sc.views) >= maxSourceViews || s.closed {
		sc.mu.Unlock()
		s.mu.Unlock()
		sc.releaseInterest(interest)
		if err != nil {
			return HostSourceViewOpened{}, err
		}
		return HostSourceViewOpened{}, resourcev2.NewError("RESOURCE_LIMIT", "Source view limit reached or source retired.")
	}
	id := uuid.NewString()
	v := newSourceView(s, id, owner, targetID)
	sc.views[id] = v
	if sc.viewInterests == nil {
		sc.viewInterests = make(map[string]*sourceInterest)
	}
	sc.viewInterests[id] = interest
	mode := s.mode
	s.views[id] = v
	s.visualViewsLocked()
	searchAttached := false
	if searchAllowed && !s.isolated.Load() && s.searchOwner == nil {
		principal, _ := invocation.FromContext(ctx)
		s.searchOwner = c.searchObservations.attach(principal.Principal())
		searchAttached = s.searchOwner != nil
	}
	sc.mu.Unlock()
	if searchAttached && s.hasSnapshot && (s.status.State == sourceStateFollowing || s.status.State == sourceStateFinished) {
		c.pluginsMu.RLock()
		s.publishSearchSnapshotLocked(s.ctx, true, false)
		c.pluginsMu.RUnlock()
	}
	s.mu.Unlock()
	go v.emitLoop()
	return HostSourceViewOpened{ViewID: id, Topic: "resource/source-view/" + id, Mode: mode}, nil
}
func (c *controller) sourceView(ctx context.Context, pluginID, id, operation string) (*sourceView, error) {
	c.sources.mu.Lock()
	v := c.sources.views[id]
	c.sources.mu.Unlock()
	if v == nil || v.session.pluginID != pluginID {
		return nil, nil
	}
	v.session.mu.Lock()
	target := v.session.target
	v.session.mu.Unlock()
	ctx, err := c.admit(ctx, operation, readTarget(pluginID, target))
	if err != nil {
		return nil, err
	}
	req, _ := invocation.FromContext(ctx)
	if req.Principal().Owner() != v.owner {
		return nil, nil
	}
	return v, nil
}

// Retained views are native read interests, never renderer delivery views.
func (c *controller) retainedSource(ctx context.Context, pluginID, id string) *sourceInterest {
	c.sources.mu.Lock()
	defer c.sources.mu.Unlock()
	interest := c.sources.interests[id]
	if interest == nil || !interest.retainOnly || interest.session == nil || interest.session.pluginID != pluginID {
		return nil
	}
	original, _ := invocation.FromContext(interest.ctx)
	if !original.OwnedBy(ctx) {
		return nil
	}
	return interest
}

//nolint:nonamedreturns // Deferred span completion observes the returned error.
func (c *controller) SyncSourceView(ctx context.Context, pluginID, id string) (retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.SyncSourceView", attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	v, err := c.sourceView(ctx, pluginID, id, "resource.SyncSourceView")
	if err != nil {
		return err
	}
	if v == nil {
		if c.retainedSource(ctx, pluginID, id) != nil {
			return resourcev2.NewError("UNSUPPORTED", "A retained source view does not deliver rows.")
		}
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	v.session.mu.Lock()
	defer v.session.mu.Unlock()
	v.syncLocked("resync")
	return ctx.Err()
}

//nolint:nonamedreturns // Deferred span completion observes the returned error.
func (c *controller) RefreshSourceView(ctx context.Context, pluginID, id string) (retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.RefreshSourceView", attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	v, err := c.sourceView(ctx, pluginID, id, "resource.RefreshSourceView")
	if err != nil {
		return err
	}
	if v == nil {
		held := c.retainedSource(ctx, pluginID, id)
		if held == nil {
			return resourcev2.NewError("NOT_FOUND", "Source view not found.")
		}
		return c.refreshRetainedSource(ctx, held)
	}
	if c.sources.retryBinding(v.session) {
		return ctx.Err()
	}
	v.session.refresh()
	return ctx.Err()
}

func (c *controller) refreshRetainedSource(ctx context.Context, interest *sourceInterest) error {
	s := interest.session
	// This session cannot rebind, so its target is immutable.
	if _, err := c.admit(ctx, "resource.RefreshSourceView", readTarget(s.pluginID, s.target)); err != nil {
		return err
	}
	if err := c.checkFiniteSourceGrants(ctx, s.pluginID, s.target, true); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c.sources.mu.Lock()
	closed := interest.closed
	c.sources.mu.Unlock()
	if closed || s.closed {
		return resourcev2.NewError("NOT_FOUND", "Retained source view not found.")
	}
	if err := c.currentGeneration(s.ctx, s.pluginID, s.pluginGeneration); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.refreshLocked(nil)
	return nil
}

//nolint:nonamedreturns // Deferred span completion observes the returned error.
func (c *controller) CloseSourceView(ctx context.Context, pluginID, id string) (retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.CloseSourceView", attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	v, err := c.sourceView(ctx, pluginID, id, "resource.CloseSourceView")
	if err != nil {
		return err
	}
	if v != nil {
		c.sources.release(v.session, v)
		return nil
	}
	// The original owner can relinquish this demand after read access is lost.
	c.sources.releaseInterest(c.retainedSource(ctx, pluginID, id))
	return nil
}
func (c *controller) GetSourceStates(
	ctx context.Context,
	pluginID string,
	route resourcev2.AccessRoute,
) (_ HostSourceStates, retErr error) { //nolint:nonamedreturns // Deferred span completion observes the returned error.
	ctx, end := h3StartOperation(
		ctx,
		"resource.GetSourceStates",
		attribute.String("plugin_id", pluginID),
		attribute.String("connection_id", route.Connection),
	)
	defer end(&retErr)
	out := HostSourceStates{Route: route, Types: map[string]HostSourceStatus{}}
	ctx, err := c.admit(ctx, "resource.GetSourceStates", invocation.Target{Provider: pluginID, Connection: route.Connection})
	if err != nil {
		return out, err
	}
	// State events use the same ordering when selecting a session per type.
	preferred := make(map[string]*sourceSession)
	c.sources.stateMu.Lock()
	for key, status := range c.sources.policyFailures {
		if key.pluginID == pluginID && key.route == route {
			out.Types[key.kind] = status
		}
	}
	for key, aggregate := range c.sources.states {
		if key.pluginID == pluginID && key.route == route {
			preferred[key.kind] = aggregate.selected
		}
	}
	c.sources.stateMu.Unlock()
	c.sources.mu.Lock()
	var sessions []*sourceSession
	for _, s := range c.sources.sessions {
		if !s.isolated.Load() && s.pluginID == pluginID && s.target.Route == route {
			sessions = append(sessions, s)
		}
	}
	c.sources.mu.Unlock()
	for _, s := range sessions {
		s.mu.Lock()
		if s.isolated.Load() {
			s.mu.Unlock()
			continue
		}
		status := s.status
		resourceType := s.target.Type
		if old, ok := out.Types[resourceType]; !ok || sourceStateRank(status.State) > sourceStateRank(old.State) || (sourceStateRank(status.State) == sourceStateRank(old.State) && preferred[resourceType] == s) {
			out.Types[resourceType] = status.copyCoverage()
		}
		s.mu.Unlock()
	}
	return out, ctx.Err()
}
func (c *controller) RetryConnectionSources(
	ctx context.Context,
	pluginID string,
	route resourcev2.AccessRoute,
) (retErr error) { //nolint:nonamedreturns // Deferred span completion observes the returned error.
	ctx, end := h3StartOperation(
		ctx,
		"resource.RetryConnectionSources",
		attribute.String("plugin_id", pluginID),
		attribute.String("connection_id", route.Connection),
	)
	defer end(&retErr)
	ctx, err := c.admit(ctx, "resource.RetryConnectionSources", invocation.Target{Provider: pluginID, Connection: route.Connection})
	if err != nil {
		return err
	}
	c.sources.mu.Lock()
	var sessions []*sourceSession
	for _, s := range c.sources.sessions {
		if !s.isolated.Load() && s.pluginID == pluginID && s.target.Route == route {
			sessions = append(sessions, s)
		}
	}
	c.sources.mu.Unlock()
	for _, s := range sessions {
		if !s.isolated.Load() && !c.sources.retryBinding(s) {
			s.refresh()
		}
	}
	return ctx.Err()
}
