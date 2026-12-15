package resource

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

var _ actions.RunHistory = (*GraphIngest)(nil)

// graphActionSource identifies the admitted native interest behind a listing,
// not a connection name, display name, or guessed environment fingerprint.
type graphActionSource struct {
	interest *sourceInterest
	binding  string
	identity []resourcev2.Dimension
}

func (s *ingestSource) bindActionSource(catalog resourcev2.Catalog, interest *sourceInterest) {
	// resolveAuthority already admitted the revision and type before acquire.
	binding, _ := resourcev2.CatalogBindingEpoch(catalog.Revision)
	index := slices.IndexFunc(catalog.Types, func(t resourcev2.ResourceType) bool { return t.Type == s.typ.typ })
	identity := slices.Clone(catalog.Types[index].IdentityDimensions)
	slices.SortFunc(identity, func(a, b resourcev2.Dimension) int { return cmp.Compare(a.Name, b.Name) })
	s.watching.Lock()
	s.observed.action = graphActionSource{interest: interest, binding: binding, identity: identity}
	s.watching.Unlock()
}

func (s *ingestSource) unbindActionSource() {
	var none graphActionSource
	s.watching.Lock()
	s.observed.action = none
	s.watching.Unlock()
}

type graphActionObserved struct {
	graphActionSource
	units []string
}

func (s *ingestSource) observeForAction() (graphActionObserved, bool) {
	var none graphActionObserved
	if !s.alive() || s.ctx.Err() != nil {
		return none, false
	}
	s.watching.Lock()
	action, units, following := s.observed.action, s.observed.units, s.observed.following
	s.watching.Unlock()
	if !following || len(units) == 0 || action.interest == nil || action.interest.readEnd() != nil {
		return none, false
	}
	return graphActionObserved{graphActionSource: action, units: units}, true
}

// graphActionProof is the admission fence for new receipts. It does not keep
// the source session, plugin state, caller context or request alive.
type graphActionProof struct {
	generation  string
	epoch       uint64
	binding     string
	catalog     observedSearchCatalog
	authorities uint64
}

func (proof graphActionProof) current(c *controller, key ingestConnectionKey) bool {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	generation := c.plugins[key.pluginID]
	if generation == nil || generation.generationID != proof.generation || generation.provider == nil || generation.ctx.Err() != nil ||
		generation.sourceTransitioning(key.connection) || generation.sourceEpoch[key.connection] != proof.epoch {
		return false
	}
	state := generation.catalogBindings[key.connection]
	return state.active == proof.binding && proof.catalog.matches(state) &&
		!state.authorityWriting && state.authorityChanges == proof.authorities
}

type graphActionType struct {
	token    string
	identity []resourcev2.Dimension
	units    []string
}

func actionTypeMatches(a graphActionObserved, b graphActionObserved) bool {
	return a.binding == b.binding && a.interest.readAdmission == b.interest.readAdmission && a.interest.target.Provider == b.interest.target.Provider
}

type graphActionTarget struct {
	typ, provider, authority string
}

func graphActionTargetOf(request *resourcev2.ActionRequest) graphActionTarget {
	if target := request.TypeTarget; target != nil {
		return graphActionTarget{typ: target.Type, provider: target.Provider, authority: target.Authority}
	}
	address := request.Reference.Address
	return graphActionTarget{typ: address.Type, provider: address.Provider, authority: address.Authority}
}

type graphActionBinding struct {
	held        *ingestConnection
	environment graphhistory.Environment
	proof       graphActionProof
	allowed     map[string]graphActionType
}

// BindActionRun pins the graph evidence of an owned attempt before dispatch.
// It uses the route's observed sources and cached authorities only. It does
// not ask a provider to rediscover a target or retain the request or its input.
func (g *GraphIngest) BindActionRun(ctx context.Context, start actions.RunStart) actions.RunObserver {
	if g == nil || g.ctrl == nil || g.ctx.Err() != nil {
		return nil
	}
	request := &start.Request
	key := ingestConnectionKey{pluginID: start.PluginID, connection: request.Route.Connection}
	target := graphActionTargetOf(request)
	if target.typ == "" || key.connection == "" || !g.actionRecordingEnabled(key) {
		return nil
	}
	bind := graphActionBind{key: key, environment: "", runID: start.RunID, reserved: false}
	defer g.releaseActionBind(&bind)
	reportMissing := func() {
		if g.actionBindLive(&bind) && g.ctrl.graphActionTargetCurrent(ctx, key, target.provider, target.typ, target.authority) {
			g.reportGraphActionLoss(key.pluginID, start.RunID, graphhistory.ErrUnavailable)
		}
	}
	bound := g.bindObservedAction(ctx, &bind, target, reportMissing)
	if bound.held == nil {
		return nil
	}
	intended, resultTarget, valid := graphActionIntended(request, bound.environment, bound.allowed[target.typ])
	if !valid {
		return nil
	}

	// Clear compares the sink's logical admission stamp, not Activity's
	// wall-clock start time. A wall-clock rollback must not revive an old run
	// or exclude a new one after clear.
	run := graphhistory.ActionRun{
		Environment: bound.environment, RunID: start.RunID, PluginID: bound.held.key.pluginID, ActionID: request.Action,
		DescriptorDigest: start.DescriptorDigest, ParamsHash: start.ParamsHash, ActorKind: start.ActorKind, SessionLabel: start.SessionLabel,
		RetryOf: start.RetryOf, ParentID: start.ParentID, Started: graphhistory.InstantOf(start.Started), Admitted: g.sink.Clock(),
		Outcome: "", Finished: "", Links: nil, Origin: nil,
		Incomplete: request.TypeTarget == nil && request.Reference.Incarnation != nil && intended.Role == "",
	}
	if start.Origin != nil {
		run.Origin = new(graphhistory.ActionOrigin(*start.Origin))
	}
	bytes, err := graphActionHeaderBytes(run)
	if err != nil {
		g.reportGraphActionLoss(run.PluginID, run.RunID, err)
		return nil
	}
	if intended.Role != "" {
		run.Links = []graphhistory.ActionLink{intended}
		bytes += intended.EncodedBytes()
	}
	run.SessionLabel = strings.Clone(run.SessionLabel)
	observer := &graphActionRun{
		ingest: g, key: bound.held.key, environment: bound.environment, proof: bound.proof, connection: bound.held.ctx,
		allowed: bound.allowed, resultTarget: resultTarget, affected: nil, run: run, bytes: bytes,
		awaitingFinal: false, reserved: "", revokedOutcome: start.RevokedOutcome, discarded: false,
	}
	if !g.trackActionRun(observer, &bind) {
		return nil
	}
	return observer
}

func (g *GraphIngest) bindObservedAction(ctx context.Context, bind *graphActionBind, address graphActionTarget, reportMissing func()) graphActionBinding {
	var none graphActionBinding
	key := bind.key
	held := g.connection(key.pluginID, key.connection)
	if held == nil {
		reportMissing()
		return none
	}
	if held.removing.Load() {
		return none
	}
	plan, handles, sources := held.decided()
	index, found := slices.BinarySearchFunc(plan.types, address.typ, func(t ingestType, typ string) int { return cmp.Compare(t.typ, typ) })
	if !found {
		if plan.revision == "" {
			reportMissing() // No plan yet, rather than a type the plan excludes.
		}
		return none
	}
	environment := handles[address.typ]
	bind.environment = environment
	if !g.reserveActionBind(bind) {
		return none
	}
	targetSource := sources[address.typ]
	if targetSource == nil || held.planOutdated() || !targetSource.sameAs(plan.types[index], environment) {
		reportMissing()
		return none
	}
	target, observed := targetSource.observeForAction()
	if !observed || target.interest.target.Provider != address.provider || target.interest.target.Authority != address.authority {
		reportMissing()
		return none
	}
	var candidates [maxGraphIngestTypes]graphActionObserved
	seen := append(candidates[:0], target)
	for _, planned := range plan.types {
		source := sources[planned.typ]
		if source == nil || source == targetSource || source.env != environment || !source.sameAs(planned, handles[planned.typ]) {
			continue
		}
		if observed, ok := source.observeForAction(); ok && actionTypeMatches(observed, target) {
			seen = append(seen, observed)
		}
	}
	proof, allowed := g.ctrl.graphActionAuthority(ctx, held.key, address.typ, plan.revision, target, seen)
	if allowed == nil || targetSource.ctx.Err() != nil || held.planOutdated() || g.connection(key.pluginID, key.connection) != held {
		reportMissing()
		return none
	}
	return graphActionBinding{held: held, environment: environment, proof: proof, allowed: allowed}
}

// graphActionResultTarget holds a vetted instance address whose submitted UID
// was absent. A successful native result may complete it, never replace it.
type graphActionResultTarget struct {
	node      graphhistory.Ref
	provider  string
	authority string
}

func graphActionIntended(request *resourcev2.ActionRequest, environment graphhistory.Environment, bound graphActionType) (graphhistory.ActionLink, graphActionResultTarget, bool) {
	var noLink graphhistory.ActionLink
	var noResult graphActionResultTarget
	if request.TypeTarget != nil {
		return noLink, noResult, true
	}
	address := request.Reference.Address
	node, valid := graphActionNode(environment, address.ID, address.Scope, bound)
	if !valid {
		return noLink, noResult, false
	}
	uid := request.Reference.Incarnation
	if uid == nil {
		node.Name = strings.Clone(node.Name)
		return noLink, graphActionResultTarget{
			node: node, provider: strings.Clone(address.Provider), authority: strings.Clone(address.Authority),
		}, true
	}
	if *uid == "" || !graphhistory.ValidText(*uid) {
		return noLink, noResult, true
	}
	node.Name = strings.Clone(node.Name)
	return graphhistory.ActionLink{Node: node, Incarnation: strings.Clone(*uid), Role: graphhistory.ActionRoleTarget, Disposition: ""}, noResult, true
}

// graphActionStateLocked checks request provenance without a catalog read. The
// caller holds pluginsMu. A cancelled caller may still have valid provenance.
func (c *controller) graphActionStateLocked(ctx context.Context, key ingestConnectionKey, route resourcev2.AccessRoute, provider string) (catalogAdmission, catalogBindingState, bool) {
	var none catalogAdmission
	var empty catalogBindingState
	generation := c.plugins[key.pluginID]
	// Activity already admitted the attempt. Check the native lease, not the
	// caller's cancellation; use ctx below only to compare provenance values.
	epoch, err := c.currentSourceEpochLocked(context.Background(), key.pluginID, generation, key.connection)
	if err != nil {
		return none, empty, false
	}
	admission := catalogAdmission{generation: generation, epoch: sourceEpochSnapshot{Connection: key.connection, Epoch: epoch}}
	state := generation.catalogBindings[key.connection]
	if state.active == "" || state.authorityWriting {
		return none, empty, false
	}
	if pinned, ok := ctx.Value(sourceEpochKey{}).(sourceEpochSnapshot); ok && pinned != admission.epoch {
		return none, empty, false
	}
	if pinned, ok := resourcev2.CatalogRevisionForRouteFromContext(ctx, provider, route); ok && pinned != state.revision {
		return none, empty, false
	}
	if retained, ok := ctx.Value(observationKey{}).(Observation); ok {
		if retained.plugin != key.pluginID || retained.route != route || retained.admission != admission ||
			(retained.discovery != nil && (retained.discovery.controller != c || !retained.discovery.stamp.matches(state) || retained.discovery.authorityChanges != state.authorityChanges)) {
			return none, empty, false
		}
	}
	return admission, state, true
}

// Missing source coverage for an admitted target loses graph observation.
// A stale or unmatched target does not establish that any history was lost.
func (c *controller) graphActionTargetCurrent(ctx context.Context, key ingestConnectionKey, provider, typ, authority string) bool {
	route := resourcev2.AccessRoute{Connection: key.connection}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	_, _, current := c.graphActionStateLocked(ctx, key, route, provider)
	return current && c.authorityCurrentLocked(key.pluginID, route, provider, typ, authority)
}

// graphActionAuthority compares observed sources with live request provenance
// and the published, in-memory assignments. A source kept over a catalog
// revision must still match its selected plan and authority.
func (c *controller) graphActionAuthority(ctx context.Context, key ingestConnectionKey, typ, revision string, target graphActionObserved, seen []graphActionObserved) (graphActionProof, map[string]graphActionType) {
	var none graphActionProof
	route, provider := target.interest.target.Route, target.interest.target.Provider
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	admission, state, current := c.graphActionStateLocked(ctx, key, route, provider)
	if !current || admission != target.interest.readAdmission || state.active != target.binding || state.revision != revision {
		return none, nil
	}
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	snapshot := c.finite.authorities[key.pluginID].snapshot(key.pluginID, route.Connection)
	if snapshot == nil || snapshot.bindings[authorityType{provider, typ}].Authority != target.interest.target.Authority {
		return none, nil
	}
	allowed := make(map[string]graphActionType, len(seen))
	for _, observed := range seen {
		bound := observed.interest.target
		if snapshot.bindings[authorityType{provider, bound.Type}].Authority == bound.Authority {
			allowed[bound.Type] = graphActionType{token: bound.Type, identity: observed.identity, units: observed.units}
		}
	}
	return graphActionProof{
		generation: admission.generation.generationID, epoch: admission.epoch.Epoch, binding: state.active,
		catalog: state.stamp(), authorities: state.authorityChanges,
	}, allowed
}

type graphActionScopeEntry interface {
	resourcev2.ScopeEntry | sdkaction.AffectedScope
}

func graphActionNode[S graphActionScopeEntry](environment graphhistory.Environment, id string, scope []S, bound graphActionType) (graphhistory.Ref, bool) {
	var none graphhistory.Ref
	if id == "" || !graphhistory.ValidText(id) {
		return none, false
	}
	key, valid := graphActionScopeKey(scope, bound.identity)
	if !valid {
		return none, false
	}
	if _, all := slices.BinarySearch(bound.units, ""); !all {
		if _, observed := slices.BinarySearch(bound.units, key); !observed {
			return none, false
		}
	}
	return graphhistory.Ref{Environment: environment, Type: bound.token, Scope: key, Name: id}, true
}

func graphActionScopeKey[S graphActionScopeEntry](scope []S, identity []resourcev2.Dimension) (string, bool) {
	if len(scope) != len(identity) {
		return "", false
	}
	if len(scope) == 0 {
		return "", true
	}
	entries := make([]graphhistory.ScopeEntry, len(scope))
	var bytes int
	for i, entry := range scope {
		e := graphhistory.ScopeEntry(entry)
		bytes += len(e.Dimension) + len(e.Value) + 1
		if bytes > graphhistory.MaxNameBytes {
			return "", false
		}
		entries[i] = e
	}
	slices.SortFunc(entries, func(a, b graphhistory.ScopeEntry) int { return cmp.Compare(a.Dimension, b.Dimension) })
	for i, entry := range entries {
		dimension := identity[i]
		if entry.Dimension != dimension.Name || (entry.Value == "" && !dimension.AllowEmpty) || !graphhistory.ValidText(entry.Value) {
			return "", false
		}
	}
	key := graphhistory.ScopeKey(entries)
	return key, graphhistory.ValidText(key)
}

// Budget the header once, using the longest terminal outcome and instant, and
// the longest instant for the stamp that the sink adds when it records the run
// (ActionRun.Recorded): the stamp is part of the run once it is kept, and a run
// built to the bound without it would be over the bound by then. A nil link
// list uses two more bytes than an empty JSON array.
func graphActionHeaderBytes(run graphhistory.ActionRun) (int, error) {
	run.Outcome = string(sdkaction.OutcomeSucceeded)
	run.Finished = "9223372036854775807"
	run.Recorded = "9223372036854775807"
	if err := run.Validate(); err != nil {
		return 0, err
	}
	header, err := json.Marshal(run)
	return len(header), err
}

type graphActionIdentity struct {
	node graphhistory.Ref
	uid  string
}

type graphActionRun struct {
	ingest      *GraphIngest
	key         ingestConnectionKey
	environment graphhistory.Environment
	proof       graphActionProof
	connection  context.Context // The observed connection's cancellation only.

	// Protected by the recorder lock until the worker takes the terminal row.
	allowed        map[string]graphActionType
	resultTarget   graphActionResultTarget
	affected       map[graphActionIdentity]int
	run            graphhistory.ActionRun
	bytes          int
	awaitingFinal  bool // Data started a receipt sequence that has not reached a watermark.
	reserved       sdkaction.Outcome
	revokedOutcome func() sdkaction.Outcome
	discarded      bool
}

// BindResultReference fills an omitted target UID from a host-validated
// successful native mutation. It cannot create an affected-resource receipt.
func (a *graphActionRun) BindResultReference(reference resourcev2.ResourceReference) {
	uid := reference.Incarnation
	if uid == nil || *uid == "" || !graphhistory.ValidText(*uid) ||
		a.connection.Err() != nil || !a.proof.current(a.ingest.ctrl, a.key) {
		return
	}
	r := &a.ingest.actions
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.discarded || a.reserved != "" || a.run.Outcome != "" || a.ingest.clearing(a.environment) {
		return
	}
	target, address := a.resultTarget, reference.Address
	if target.node.Name == "" || address.Provider != target.provider || address.Authority != target.authority ||
		address.Type != target.node.Type || address.ID != target.node.Name {
		return
	}
	key, valid := graphActionScopeKey(address.Scope, a.allowed[address.Type].identity)
	if !valid || key != target.node.Scope {
		return
	}
	var noResult graphActionResultTarget
	a.resultTarget = noResult
	link := graphhistory.ActionLink{Node: target.node, Incarnation: *uid, Role: graphhistory.ActionRoleTarget, Disposition: ""}
	if a.reserveLink(link) {
		link.Incarnation = strings.Clone(link.Incarnation)
		a.run.Links = append(a.run.Links, link)
	}
}

func (a *graphActionRun) releaseBinding() {
	var noResult graphActionResultTarget
	a.allowed, a.resultTarget, a.affected, a.revokedOutcome = nil, noResult, nil, nil
}

// Affected receives only validated, sequenced frames from the action stream.
// The fence applies to new receipts; retirement never discards earlier ones.
func (a *graphActionRun) Affected(frame *sdkaction.AffectedFrame) {
	current := a.connection.Err() == nil && a.proof.current(a.ingest.ctrl, a.key)
	r := &a.ingest.actions
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.discarded || a.reserved != "" || a.run.Outcome != "" {
		return
	}
	if !current {
		a.run.Incomplete = true
		return
	}
	a.awaitingFinal = !frame.Final
	for _, resource := range frame.Resources {
		a.addAffected(resource)
	}
}

func (a *graphActionRun) addAffected(resource sdkaction.AffectedResource) {
	bound, allowed := a.allowed[resource.Type]
	if !allowed || resource.Incarnation == "" || !graphhistory.ValidText(resource.Incarnation) {
		a.run.Incomplete = true
		return
	}
	node, valid := graphActionNode(a.environment, resource.ID, resource.Scope, bound)
	if !valid {
		a.run.Incomplete = true
		return
	}
	key := graphActionIdentity{node: node, uid: resource.Incarnation}
	if i, exists := a.affected[key]; exists {
		// A later uncertainty cannot undo a known acceptance.
		if resource.Disposition == sdkaction.DispositionAccepted && a.run.Links[i].Disposition == graphhistory.ActionDispositionUncertain {
			a.run.Links[i].Disposition = graphhistory.ActionDispositionAccepted
			a.bytes -= len(graphhistory.ActionDispositionUncertain) - len(graphhistory.ActionDispositionAccepted)
		}
		return
	}
	disposition := graphhistory.ActionDispositionUncertain
	if resource.Disposition == sdkaction.DispositionAccepted {
		disposition = graphhistory.ActionDispositionAccepted
	}
	link := graphhistory.ActionLink{Node: node, Incarnation: resource.Incarnation, Role: graphhistory.ActionRoleAffected, Disposition: disposition}
	if !a.reserveLink(link) {
		return
	}
	// Own just the identity strings. An in-process provider can use substrings
	// of a much larger allocation when building a frame.
	link.Node.Name = strings.Clone(link.Node.Name)
	link.Incarnation = strings.Clone(link.Incarnation)
	if a.affected == nil {
		a.affected = make(map[graphActionIdentity]int)
	}
	a.affected[graphActionIdentity{node: link.Node, uid: link.Incarnation}] = len(a.run.Links)
	a.run.Links = append(a.run.Links, link)
}

func (a *graphActionRun) reserveLink(link graphhistory.ActionLink) bool {
	size := link.EncodedBytes()
	if len(a.run.Links) != 0 {
		size++
	}
	if len(a.run.Links) == graphhistory.MaxActionLinks || size > graphhistory.MaxActionRunBytes-a.bytes {
		a.run.Incomplete = true
		return false
	}
	a.bytes += size
	return true
}

// ReserveFinish pins a known terminal outcome before Activity persistence.
// Shutdown can publish it even if that independent storage has not returned.
func (a *graphActionRun) ReserveFinish(outcome sdkaction.Outcome) {
	r := &a.ingest.actions
	r.mu.Lock()
	defer r.mu.Unlock()
	if !a.discarded && a.run.Outcome == "" && a.reserved == "" {
		a.reserved = outcome
		a.setFinishedTime()
	}
}

func (a *graphActionRun) setFinishedTime() {
	finished := max(a.ingest.clock.Now().UnixMicro(), instantMicros(a.run.Started))
	a.run.Finished = graphhistory.InstantFromMicros(finished)
}

func (a *graphActionRun) Finish(outcome sdkaction.Outcome) {
	r := &a.ingest.actions
	r.mu.Lock()
	defer r.mu.Unlock()
	a.ingest.finishActionRunLocked(a, outcome, false)
}
