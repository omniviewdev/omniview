package resource

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	deletePropagationFact = "delete.propagation"
	deleteFinalizersFact  = "delete.finalizers"
	deleteWarningsFact    = "delete.warnings"
	deleteEvidenceItems   = 16
	deleteEvidenceBytes   = 256
	// One budget for all targets. Stop opening and waiting for listings early enough to verify the completed snapshots and recheck their roots.
	deleteReadTimeout = 30 * time.Second
	deleteProofTime   = 3 * time.Second
	// deleteYesReadLimit is how long the read of a target may take once the person said yes: what is read then stands between the yes and the DELETE.
	deleteYesReadLimit = 10 * time.Second
	// deleteEvidenceLimited is what the review says when what it lists, or what it could not list, is not the whole of what the provider and the graph hold of the resource.
	deleteEvidenceLimited = "Some provider deletion evidence could not be shown."
)

// A failed read can contain a resource name or a private provider diagnostic. Log only its kind, the host's reason and a bounded error class.
func (c *controller) logDeleteGap(typ, reason string, err error) {
	if c.logger != nil {
		c.logger.Debugw(context.Background(), "delete review incomplete", "resourceType", typ, "reason", reason, "errorClass", telemetryutil.ErrorClass(err))
	}
}

func deleteRepresentation(descriptor resourcev2.ResourceType) string {
	if descriptor.DefaultRepresentation != "" {
		return descriptor.DefaultRepresentation
	}
	if len(descriptor.Representations) == 1 {
		return descriptor.Representations[0].ID
	}
	return ""
}

// A target that is no longer the object the person chose. The incarnation decides that, never the version. The window knows the two by their titles, and says
// them of the object by its name.
var (
	errDeleteGone = &resourcev2.ResourceOperationError{
		Code: hostGraphNotFoundCode, Title: "Resource gone", Message: "This resource is gone. It was not deleted.", Suggestions: nil, Fields: nil, Err: nil,
	}
	errDeleteReplaced = &resourcev2.ResourceOperationError{
		Code: scopeCodeResetRequired, Title: "Resource replaced", Message: "This resource was replaced by another one with the same name. It was not deleted.", Suggestions: nil, Fields: nil, Err: nil,
	}
)

// observeDeleteRecord reads one target. After the yes a read with no answer in time ends the delete: nothing is sent.
func (c *controller) observeDeleteRecord(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType, mutation resourcev2.MutationRequest) (resourcev2.Record, error) {
	if !actions.AfterYes(ctx) {
		return c.readDeleteTarget(ctx, source, catalog, descriptor, mutation)
	}
	limited, cancel := context.WithTimeout(ctx, deleteYesReadLimit)
	defer cancel()
	record, err := c.readDeleteTarget(limited, source, catalog, descriptor, mutation)
	if errors.Is(limited.Err(), context.DeadlineExceeded) {
		return resourcev2.Record{}, actions.ErrNoAnswer()
	}
	return record, err
}

// The native record says whether the selected object is still there. Delete-only grants still use the provider's exact mutation preconditions.
func (c *controller) readDeleteTarget(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType, mutation resourcev2.MutationRequest) (resourcev2.Record, error) {
	var record resourcev2.Record
	getter, ok := source.provider.(resourcev2.Getter)
	representation := deleteRepresentation(descriptor)
	if !ok || representation == "" {
		return record, nil
	}
	request := resourcev2.GetRequest{Route: mutation.Route, Reference: mutation.Reference, Representation: representation}
	if _, err := resourcev2.AdmitCatalogOperation(catalog, request); err != nil {
		return record, optionalDeleteReadError(err)
	}
	ctx, err := c.admit(ctx, "resource.Get", referenceTarget(source.plugin, request.Route, request.Reference))
	if err != nil {
		return record, optionalDeleteReadError(err)
	}
	target, err := exactReadTarget(request, descriptor)
	if err != nil {
		return record, err
	}
	ctx, err = c.boundary.Reauthorize(ctx, referenceQueryTarget(source.plugin, target, request.Reference))
	if err != nil {
		return record, optionalDeleteReadError(err)
	}
	if err = invocation.Recheck(ctx); err != nil {
		return record, optionalDeleteReadError(err)
	}
	if err = source.current(ctx); err != nil {
		return record, err
	}
	observed, err := getter.Get(ctx, request)
	if err != nil {
		switch apperror.ForResource(err, "").Code {
		case hostGraphNotFoundCode:
			return record, errDeleteGone
		case scopeCodeResetRequired:
			return record, errDeleteReplaced
		}
		return record, optionalDeleteReadError(err)
	}
	if err = invocation.Recheck(ctx); err != nil {
		return record, optionalDeleteReadError(err)
	}
	if err = source.current(ctx); err != nil {
		return record, err
	}
	if observed.Reference.Incarnation == nil || *observed.Reference.Incarnation != *mutation.Reference.Incarnation {
		return record, errDeleteReplaced
	}
	if err = resourcev2.ValidateOperationResult(request, observed, descriptor); err != nil {
		return record, err
	}
	return observed, nil
}

// errDeleteReadRefused is what an optional read of the review returns when the plugin or the caller's permission refused it. An optional read grants no mutation permission and
// fails nothing, and what it would have shown is missing from the review, which says so: it never reads as a resource with nothing to show.
var errDeleteReadRefused = errors.New("optional deletion read refused")

func optionalDeleteReadError(err error) error {
	switch apperror.ForResource(err, "").Code {
	case scopeCodeUnsupported, forbiddenCode:
		return errDeleteReadRefused
	default:
		return err
	}
}

type deleteReview struct {
	source      actionCatalogSource
	catalog     resourcev2.Catalog
	descriptor  resourcev2.ResourceType
	observation Observation
}

type deletePreview struct {
	actions.DeleteEvidence
	request   *resourcev2.MutationRequest
	limited   bool
	cited     map[string]struct{}
	inspected int
	// lost is why the target is no longer the object that was chosen.
	lost error
}

// loses keeps err as the reason the target is lost, where it is one.
func (p *deletePreview) loses(err error) bool {
	if err == errDeleteGone || err == errDeleteReplaced { //nolint:errorlint // the two values themselves: the host's own, never wrapped.
		p.lost = err
		return true
	}
	return false
}

// read groups the targets in first-seen scope order. Each root is checked before its scope is listed and again before using the listing; the consent stays in request order.
// The verified evidence (the record reads and the ownership walk) is read first, exactly as it always was, under the whole of the review's deadline. Every target then carries the graph's count
// of what depends on it, read last and all of them together under one bound of what is left of the review's time: the review always says either the count or that the graph gave none, and the
// advisory count never takes time that the evidence needs. A target that is gone or replaced fails nothing here: it is returned as lost, by its place.
func (r *deleteReview) read(ctx context.Context, requests []resourcev2.MutationRequest) (actions.DeleteRecheck, error) {
	proof, cancel := context.WithTimeout(ctx, deleteReadTimeout)
	defer cancel()
	read, stop := context.WithTimeout(proof, deleteReadTimeout-deleteProofTime)
	defer stop()
	previews := make([]deletePreview, len(requests))
	for _, group := range deleteScopes(requests, previews) {
		if err := r.readScope(proof, read, group); err != nil {
			return actions.DeleteRecheck{}, err
		}
	}
	r.countDependents(proof, previews)
	result := actions.DeleteRecheck{Evidence: make([]*actions.DeleteEvidence, len(previews)), Lost: nil}
	for i := range previews {
		p := &previews[i]
		if p.limited {
			p.Warnings, p.Limited = append(p.Warnings, deleteEvidenceLimited), true
		}
		result.Evidence[i] = &p.DeleteEvidence
		if p.lost != nil {
			if result.Lost == nil {
				result.Lost = make(map[int]error)
			}
			result.Lost[i] = p.lost
		}
	}
	return result, ctx.Err()
}

// All targets already share a route, authority and type; only exact scopes may differ.
func deleteScopes(requests []resourcev2.MutationRequest, previews []deletePreview) [][]*deletePreview {
	var groups [][]*deletePreview
	byScope := make(map[string]int)
	for i := range requests {
		previews[i].request = &requests[i]
		key := access.ScopeKey(requests[i].Reference.Address.Scope)
		group, found := byScope[key]
		if !found {
			group = len(groups)
			byScope[key] = group
			groups = append(groups, nil)
		}
		groups[group] = append(groups[group], &previews[i])
	}
	return groups
}

func (r *deleteReview) readScope(proof, read context.Context, group []*deletePreview) error {
	roots := group[:0]
	for _, preview := range group {
		if read.Err() != nil {
			preview.limited, preview.Unrecorded = true, true
			continue
		}
		graph, err := r.record(read, preview)
		if err != nil {
			return err
		}
		if graph {
			roots = append(roots, preview)
		}
	}
	if len(roots) == 0 {
		return nil
	}
	return r.relationships(proof, read, roots)
}

// countDependents reads the graph's count of what depends on each root, as the window that deletes them, in request order and under one bound that the deadline of the review also holds. A
// count that did not finish, and one that the review had no time left for, is the answer that the graph gave none.
func (r *deleteReview) countDependents(ctx context.Context, previews []deletePreview) {
	targets := make([]actions.DependentTarget, len(previews))
	for i := range previews {
		targets[i] = actions.DependentTarget{Route: previews[i].request.Route, Reference: previews[i].request.Reference}
	}
	// The count is a courtesy: the question waits a moment for it, and after the yes, when nothing is compared with it, it is not read at all.
	read := r.source.ctrl.EvidenceEach
	if actions.AfterYes(ctx) {
		read = r.source.ctrl.LinksEach
	} else {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, actions.CountWait)
		defer cancel()
	}
	evidence := read(ctx, r.source.plugin, targets)
	for i := range previews {
		previews[i].DependentCounts, previews[i].LinkedEvidence = &evidence[i].Counts, evidence[i].Linked
	}
}

func (r *deleteReview) record(ctx context.Context, p *deletePreview) (bool, error) {
	graph := offersRelationships(r.source)
	c := r.source.ctrl
	record, err := c.observeDeleteRecord(ctx, r.source, r.catalog, r.descriptor, *p.request)
	switch {
	case p.loses(err):
	case missingDeleteRead(ctx, err):
		c.logDeleteGap(r.descriptor.Type, "root read refused or timed out", err)
		p.limited, p.Unrecorded = true, true
	case err != nil:
		return false, err
	case record.SourceRevision == nil:
		// A record without a revision cannot be taken for the selected resource.
		p.limited, p.Unrecorded = graph, true
		if p.limited {
			c.logDeleteGap(r.descriptor.Type, "missing root revision", nil)
		}
	default:
		c.readDeleteRoot(r.descriptor, record, p)
		return graph, nil
	}
	return false, nil
}

func missingDeleteRead(ctx context.Context, err error) bool {
	const timeoutCode = "TIMEOUT"
	return errors.Is(err, errDeleteReadRefused) || (err != nil && ctx.Err() == context.DeadlineExceeded && apperror.ForResource(err, "").Code == timeoutCode)
}

// offersRelationships says whether the host lists the dependents that a deletion takes with the resource from its ownership walk: a plugin that offers relationships has one. A plugin that
// offers none has no rule that names dependents, and nothing is missing from its review when there are none to show. The graph's count of what depends on the target is read for every plugin
// (see [deleteReview.countDependents]).
func offersRelationships(source actionCatalogSource) bool {
	_, relationships := source.provider.(resourcev2.RelationshipProvider)
	return relationships
}

// readDeleteRoot puts what a read of the root says of it into the review, in place of what an earlier read said. What the walk found of its dependents is not the record's and stays.
func (c *controller) readDeleteRoot(descriptor resourcev2.ResourceType, record resourcev2.Record, p *deletePreview) {
	p.Propagation, p.Finalizers, p.Warnings, p.FinalizersCut, p.WarningsCut = "", nil, nil, false, false
	p.PropagationDigest, p.FinalizersDigest, p.WarningsDigest = actions.Digest{Count: 0, Sum: 0}, actions.Digest{Count: 0, Sum: 0}, actions.Digest{Count: 0, Sum: 0}
	c.addDerivedDeleteEvidence(descriptor, record.Derived, p)
	p.addRepresentationFinalizers(record)
}

// addDerivedDeleteEvidence adds what the plugin gave with its record: its facts. The evidence is the plugin's to give for the types that declare it, and one fact that the type does not
// declare makes all of it invalid: none of it is shown, and the review says that it is missing.
func (c *controller) addDerivedDeleteEvidence(descriptor resourcev2.ResourceType, derived *resourcev2.DerivedFacts, preview *deletePreview) {
	if derived == nil {
		return
	}
	if err := resourcev2.ValidateDerivedFacts(descriptor, *derived); err != nil {
		c.logDeleteGap(descriptor.Type, "invalid derived facts", err)
		preview.limited = true
		// What they warned of is not taken with them, and that something warned is said.
		preview.WarningsCut = preview.WarningsCut || len(derived.Facts[deleteWarningsFact].Strings) > 0
		return
	}
	preview.addFacts(derived.Facts)
}

// addRepresentationFinalizers adds the finalizers that the representation of a record names. Kubernetes already declares its versioned representation, which supplies finalizers
// without requiring a new SDK field or copying source bodies. What the plugin gave as facts is what is shown; these are compared all the same.
func (p *deletePreview) addRepresentationFinalizers(record resourcev2.Record) {
	if !strings.HasPrefix(record.Representation.ID, "kubernetes.object.v1/") {
		return
	}
	shown := len(p.Finalizers) == 0
	p.addFinalizers(record.Body.Map["metadata"], shown)
	if record.Body.Map["kind"].String == "Namespace" {
		p.addFinalizers(record.Body.Map["spec"], shown)
	}
}

func (p *deletePreview) addFacts(facts map[string]resourcev2.FactValue) {
	if propagation := facts[deletePropagationFact].String; propagation != nil {
		p.PropagationDigest.Add(*propagation)
		p.Propagation = p.publicText(*propagation)
	}
	for _, text := range facts[deleteFinalizersFact].Strings {
		p.addFinalizer(text)
	}
	for _, text := range facts[deleteWarningsFact].Strings {
		p.WarningsDigest.Add(text)
		p.appendText(&p.Warnings, text)
		p.WarningsCut = p.WarningsCut || !slices.Contains(p.Warnings, text)
	}
}

func (p *deletePreview) addFinalizers(object resourcev2.Value, shown bool) {
	for _, value := range object.Map["finalizers"].List {
		switch {
		case value.Kind != valueKindString:
			p.limited = true
		case shown:
			p.addFinalizer(value.String)
		default:
			p.FinalizersDigest.Add(value.String)
		}
	}
}

// addFinalizer compares every finalizer and shows as many as a question lists.
func (p *deletePreview) addFinalizer(text string) {
	p.FinalizersDigest.Add(text)
	p.appendText(&p.Finalizers, text)
	p.FinalizersCut = p.FinalizersCut || !slices.Contains(p.Finalizers, text)
}

func (p *deletePreview) appendText(values *[]string, text string) {
	if len(*values) >= deleteEvidenceItems {
		p.limited = true
		return
	}
	if public := p.publicText(text); public != "" && !slices.Contains(*values, public) {
		*values = append(*values, public)
	}
}

func (p *deletePreview) publicText(text string) string {
	if len(text) <= deleteEvidenceBytes {
		if clean, ok := apperror.PublicText(text, deleteEvidenceBytes); ok && clean == text {
			return text
		}
	}
	p.limited = true
	return ""
}

// relationships lists each ownership population once for all the selected roots of the scope. Only verified members of complete snapshots are evidence.
func (r *deleteReview) relationships(proof, read context.Context, roots []*deletePreview) error {
	live := r.source.ctrl.live.Load()
	var walk *liveWalk
	if live != nil && r.observation.admission.generation != nil && read.Err() == nil {
		proof = WithObservation(proof, r.observation)
		var err error
		// The walk holds all it can, past what the review lists: the next review is compared with all of it.
		walk, err = live.ownership(proof, WithObservation(read, r.observation), r.source.plugin, r.source.route, roots[0].request.Reference, graphquery.MaxNeighbourhoodNodes-1)
		if err == nil {
			defer walk.close()
		} else {
			r.source.ctrl.logDeleteGap(r.descriptor.Type, "ownership projection", err)
		}
	} else {
		r.source.ctrl.logDeleteGap(r.descriptor.Type, "ownership read unavailable", read.Err())
	}
	for _, p := range roots {
		if walk == nil || proof.Err() != nil {
			p.limited, p.DependentsUnread = true, true
			continue
		}
		if err := r.checkRoot(proof, walk, p); err != nil {
			return err
		}
	}
	return nil
}

// A replacement can have members under the same name. Do not show those as the selected object's dependents.
func (r *deleteReview) checkRoot(ctx context.Context, walk *liveWalk, p *deletePreview) error {
	c := r.source.ctrl
	again, err := c.observeDeleteRecord(ctx, r.source, r.catalog, r.descriptor, *p.request)
	if missingDeleteRead(ctx, err) || (err == nil && again.SourceRevision == nil) {
		c.logDeleteGap(r.descriptor.Type, "root recheck unavailable", err)
		p.limited, p.RecheckFailed, p.DependentsUnread = true, true, true
		return nil
	}
	if p.loses(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// What the second read says of the object replaces what the first said.
	c.readDeleteRoot(r.descriptor, again, p)
	owned, complete := walk.owned(ctx, again.Reference)
	p.limited = p.limited || !complete
	// The walk holds so many nodes, the root included: a full one that is not complete has more behind it, and any other that is not complete was not read.
	p.DependentsCut = !complete && len(owned) >= graphquery.MaxNeighbourhoodNodes-1
	p.DependentsUnread = !complete && !p.DependentsCut
	p.Owned = make([]uint64, len(owned))
	for i, reference := range owned {
		p.Owned[i] = actions.DependentFingerprint(reference)
	}
	for _, reference := range owned {
		if !c.addDeleteDependent(ctx, r.source, r.catalog, p, reference, "") {
			break
		}
	}
	return nil
}

func (c *controller) addDeleteDependent(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, preview *deletePreview, reference resourcev2.ResourceReference, uid string) bool {
	if preview.inspected >= deleteEvidenceItems {
		preview.limited = true
		return false
	}
	preview.inspected++
	if reference.Incarnation == nil && uid != "" {
		reference.Incarnation = new(uid)
	}
	key, err := resourcev2.AddressKey(reference.Address)
	if err != nil || reference.Incarnation == nil {
		c.logDeleteGap(reference.Address.Type, "invalid dependent identity", err)
		preview.limited = true
		return true
	}
	if _, seen := preview.cited[key]; seen {
		return true
	}
	if !c.admitDeleteDependent(ctx, source, catalog, reference) {
		c.logDeleteGap(reference.Address.Type, "dependent admission", nil)
		preview.limited = true
		return true
	}
	if preview.cited == nil {
		preview.cited = make(map[string]struct{})
	}
	preview.cited[key] = struct{}{}
	preview.Dependents = append(preview.Dependents, reference)
	return true
}

func (c *controller) admitDeleteDependent(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, reference resourcev2.ResourceReference) bool {
	c.pluginsMu.RLock()
	current := c.referenceCurrentLocked(source.plugin, source.route, reference)
	c.pluginsMu.RUnlock()
	if !current {
		return false
	}
	var representation string
	for _, candidate := range catalog.Types {
		if candidate.Type == reference.Address.Type {
			representation = deleteRepresentation(candidate)
			break
		}
	}
	request := resourcev2.GetRequest{Route: source.route, Reference: reference, Representation: representation}
	descriptor, err := resourcev2.AdmitCatalogOperation(catalog, request)
	if err != nil {
		return false
	}
	ctx, err = c.admit(ctx, "resource.Get", referenceTarget(source.plugin, request.Route, request.Reference))
	if err != nil {
		return false
	}
	target, err := exactReadTarget(request, descriptor)
	if err != nil {
		return false
	}
	ctx, err = c.boundary.Reauthorize(ctx, referenceQueryTarget(source.plugin, target, reference))
	return err == nil && invocation.Recheck(ctx) == nil
}
