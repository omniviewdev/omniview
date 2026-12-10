package resource

import (
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A view receipt consists of a UUID, a colon and a decimal member revision.
const maxExtensionViewReceiptBytes = 36 + len(":") + maxSourceMemberRevisionDigits

// ExtensionRootProof is private broker input, not a capability or a Wails service.
// Owner names the point's plugin. The window principal must come from the native invocation.
type ExtensionRootProof struct {
	Owner          string                       `json:"owner"`
	Connection     string                       `json:"connection"`
	Reference      resourcev2.ResourceReference `json:"reference"`
	ViewID         string                       `json:"viewId"`
	ViewGeneration string                       `json:"viewGeneration"`
	RowKey         string                       `json:"rowKey"`
}

type extensionRootMember struct {
	header           *sourceMemberHeader // immutable revision; do not pin a source body or view
	sourceGeneration string
	admission        catalogAdmission
	catalogRevision  string
	window           invocation.Request
	route            resourcev2.AccessRoute
	targetID         string
}

type extensionRootWatchKind int

const (
	extensionRootRead extensionRootWatchKind = iota
	extensionRootReview
	extensionRootWatchKinds
)

// Related reads and manifest reviews have independent slots. Neither acquires a new source.
type extensionRootWatch struct {
	view       *sourceView
	header     *sourceMemberHeader
	kind       extensionRootWatchKind
	lifetime   context.Context
	cancel     context.CancelFunc
	advance    context.CancelFunc // optional: same exact editor resource changed revision
	document   *extensionRootDocument
	stopSource func() bool
}

// A retained private document can outlive one member receipt, never its
// original source view, incarnation, representation or access generation.
type extensionRootDocument struct {
	view       *sourceView
	header     *sourceMemberHeader
	lifetime   context.Context
	cancel     context.CancelFunc
	stopSource func() bool
}

func (d *extensionRootDocument) detach() {
	if v := d.view; v != nil {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.rootDocument == d {
			v.rootDocument = nil
			d.stopSource()
		}
	}
}

func (v *sourceView) cancelRootDocumentLocked() {
	if d := v.rootDocument; d != nil {
		v.rootDocument = nil
		d.stopSource()
		d.cancel()
	}
}

func rootDocumentContinues(prior, next *sourceMemberHeader) bool {
	return next != nil && next.coverage.Kind == "complete" &&
		next.representation == prior.representation && exactRootReference(next.reference, prior.reference)
}

func (c *controller) watchExtensionRoot(ctx context.Context, owner string, proof ExtensionRootProof, cancel context.CancelFunc) (func(), error) {
	if proof.Owner != owner || cancel == nil {
		return nil, unavailableExtensionRoot()
	}
	watch := &extensionRootWatch{kind: extensionRootRead, lifetime: ctx, cancel: cancel}
	if _, err := c.lookupExtensionRoot(ctx, proof, nil, watch, nil); err != nil {
		return nil, err
	}
	return watch.detach, nil
}

func (w *extensionRootWatch) detach() {
	v := w.view
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.rootWatches[w.kind] == w {
		v.rootWatches[w.kind] = nil
		w.stopSource()
	}
}

// Called under view.mu; invoke only native cancellation, never callbacks or provider I/O.
func (v *sourceView) cancelRootWatchLocked(kind extensionRootWatchKind, next *sourceMemberHeader) {
	if w := v.rootWatches[kind]; w != nil {
		v.rootWatches[kind] = nil
		w.stopSource()
		if w.advance != nil && rootDocumentContinues(w.header, next) {
			w.advance()
		} else {
			w.cancel()
		}
	}
}

func (v *sourceView) cancelRootWatchesLocked() {
	for kind := range extensionRootWatchKinds {
		v.cancelRootWatchLocked(kind, nil)
	}
}

func unavailableExtensionRoot() error {
	return resourcev2.NewError("UNAVAILABLE", "No current authorized extension root is available.")
}

func exactRootReference(a, b resourcev2.ResourceReference) bool {
	return a.Address.Provider == b.Address.Provider && a.Address.Authority == b.Address.Authority &&
		a.Address.Type == b.Address.Type && a.Address.ID == b.Address.ID && slices.Equal(a.Address.Scope, b.Address.Scope) &&
		sameIncarnation(a.Incarnation, b.Incarnation)
}

// extensionRootMember resolves one indexed view and one indexed member. Rechecks compare the immutable
// member header, not just its UID: a result admitted before a same-incarnation update must not publish.
func (c *controller) extensionRootMember(ctx context.Context, proof ExtensionRootProof, expected *extensionRootMember) (extensionRootMember, error) {
	return c.lookupExtensionRoot(ctx, proof, expected, nil, nil)
}

// A native fence can publish or consume a review under the same locks as member validation.
// The fence must not call the controller or do provider I/O.
func (c *controller) lookupExtensionRoot(ctx context.Context, proof ExtensionRootProof, expected *extensionRootMember, watch *extensionRootWatch, fence func() error) (extensionRootMember, error) {
	var zero extensionRootMember
	if ctx == nil || proof.Owner == "" || proof.Connection == "" || proof.ViewID == "" || len(proof.ViewGeneration) > maxExtensionViewReceiptBytes ||
		proof.RowKey == "" || proof.Reference.Incarnation == nil || *proof.Reference.Incarnation == "" {
		return zero, unavailableExtensionRoot()
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	viewGeneration, memberRevision, ok := strings.Cut(proof.ViewGeneration, ":")
	if !ok || memberRevision == "" || len(memberRevision) > maxSourceMemberRevisionDigits {
		return zero, unavailableExtensionRoot()
	}
	sc := c.sources
	sc.mu.Lock()
	v := sc.views[proof.ViewID]
	sc.mu.Unlock()
	if v == nil || v.session.pluginID != proof.Owner {
		return zero, unavailableExtensionRoot()
	}
	s := v.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.followsExtensionRootLocked(proof.Connection) {
		return zero, unavailableExtensionRoot()
	}

	// Reject foreign/released windows even if they saw the same broadcast event and every wire field.
	// Match the original native invocation, not an owner string sent by JavaScript. Release acquires
	// the session before the coordinator; never wait for a session under the coordinator lock.
	sc.mu.Lock()
	defer sc.mu.Unlock()
	window, owned := sc.extensionRootWindowLocked(ctx, v)
	if !owned {
		return zero, unavailableExtensionRoot()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || !v.synced || v.snapshotStatus != nil || v.generation != viewGeneration {
		return zero, unavailableExtensionRoot()
	}
	return c.bindExtensionRootMemberLocked(v, window, &proof, memberRevision, expected, watch, fence)
}

func (s *sourceSession) followsExtensionRootLocked(connection string) bool {
	return !s.closed && s.hasSnapshot && s.status.State == sourceStateFollowing && s.status.Error == nil &&
		s.mode == resourcev2.SourceModeSnapshotAndUpdates && s.pluginGeneration != nil && s.target.Route.Connection == connection && s.generation != ""
}

func (sc *sourceCoordinator) extensionRootWindowLocked(ctx context.Context, v *sourceView) (invocation.Request, bool) {
	s := v.session
	interest := sc.viewInterests[v.id]
	if sc.views[v.id] != v || sc.sessions[s.key] != s || s.views[v.id] != v || interest == nil || interest.closed || interest.session != s {
		var noWindow invocation.Request
		return noWindow, false
	}
	window, ok := invocation.FromContext(interest.ctx)
	return window, ok && window.OwnedBy(ctx) && window.Principal().Origin() == invocation.TrustedUI && window.Principal().Owner() == v.owner && s.owner == v.owner
}

// The caller holds the session, coordinator and view locks, in that order.
func (c *controller) bindExtensionRootMemberLocked(v *sourceView, window invocation.Request, proof *ExtensionRootProof, memberRevision string, expected *extensionRootMember, watch *extensionRootWatch, fence func() error) (extensionRootMember, error) {
	var zero extensionRootMember
	s := v.session

	var key string
	if expected == nil {
		row, addressKey, err := rowIdentity(s.pluginGeneration.generationID, v.owner, v.targetID, s.target, proof.Reference)
		if err != nil || row != proof.RowKey {
			return zero, unavailableExtensionRoot()
		}
		key = addressKey
	} else {
		key = expected.header.key
	}
	member := s.members[key]
	if member.header == nil || member.ref == nil || member.admission == nil || member.admission != s.admission ||
		s.admissionContext != s.ctx || member.admission.generation != s.generation || member.header.key != key || member.header.memberRevision != memberRevision ||
		!exactRootReference(member.header.reference, proof.Reference) {
		return zero, unavailableExtensionRoot()
	}
	binding, _ := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	admission := captureCatalogAdmission(s.ctx, s.pluginGeneration)
	if admission.epoch.Connection != proof.Connection || (expected != nil &&
		(expected.header != member.header || expected.sourceGeneration != s.generation || expected.admission != admission ||
			expected.catalogRevision != binding.CatalogRevision)) {
		return zero, unavailableExtensionRoot()
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if err := c.currentGenerationLocked(s.ctx, proof.Owner, s.pluginGeneration); err != nil {
		return zero, err
	}
	if !c.referenceCurrentLocked(proof.Owner, s.target.Route, member.header.reference) {
		return zero, unavailableExtensionRoot()
	}
	if watch != nil {
		if current := v.rootWatches[watch.kind]; current != nil {
			if current.lifetime.Err() == nil {
				return zero, unavailableExtensionRoot()
			}
			v.cancelRootWatchLocked(watch.kind, nil)
		}
		if err := watch.lifetime.Err(); err != nil {
			return zero, err
		}
		if d := watch.document; d != nil && v.rootDocument != d {
			if d.view != nil || v.rootDocument != nil && v.rootDocument.lifetime.Err() == nil {
				return zero, unavailableExtensionRoot()
			}
			d.view, d.header = v, member.header
			d.stopSource = context.AfterFunc(s.ctx, d.cancel)
			v.rootDocument = d
		}
		watch.view, watch.header = v, member.header
		watch.stopSource = context.AfterFunc(s.ctx, watch.cancel)
		v.rootWatches[watch.kind] = watch
	}
	if fence != nil {
		if err := fence(); err != nil {
			return zero, err
		}
	}
	return extensionRootMember{header: member.header, sourceGeneration: s.generation, admission: admission,
		catalogRevision: binding.CatalogRevision, window: window, route: s.target.Route, targetID: v.targetID}, nil
}

// AdmitExtensionRoot never turns list membership alone into Get permission. Check the exact resource under
// the current caller before dispatch and again before delivery. A finite/finished or retained view does
// not attest an object. Only the native reference and route leave this helper, never the body or the view.
func (c *controller) AdmitExtensionRoot(ctx context.Context, owner string, proof ExtensionRootProof) (resourcev2.ResourceReference, resourcev2.AccessRoute, func(context.Context) error, error) {
	var noRef resourcev2.ResourceReference
	var noRoute resourcev2.AccessRoute
	if proof.Owner != owner {
		return noRef, noRoute, nil, unavailableExtensionRoot()
	}
	member, lookupErr := c.extensionRootMember(ctx, proof, nil)
	if lookupErr != nil {
		return noRef, noRoute, nil, lookupErr
	}
	// Capture only native identity, independent of mutable input and of the caller's returned containers.
	proof.Reference = member.header.reference
	authorize := func(ctx context.Context) error {
		result, err := c.getExpected(extensionread.WithReplyLimit(ctx, maxEvidenceReplyBytes), owner, HostGetRequest{TargetID: member.targetID, Request: resourcev2.GetRequest{
			Route: member.route, Reference: copySourceReference(member.header.reference), Representation: member.header.representation.ID,
		}}, &member.admission)
		if err != nil {
			return err
		}
		size, err := resourcev2.RecordWireSize(result.Record)
		if err != nil || size > maxEvidenceReplyBytes {
			return unavailableExtensionRoot()
		}
		if result.Key != proof.RowKey || !exactRootReference(result.Record.Reference, member.header.reference) {
			return unavailableExtensionRoot()
		}
		_, err = c.extensionRootMember(ctx, proof, &member)
		return err
	}
	if err := authorize(ctx); err != nil {
		return noRef, noRoute, nil, err
	}
	guard := func(ctx context.Context) error {
		if _, err := c.extensionRootMember(ctx, proof, &member); err != nil {
			return err
		}
		return authorize(ctx)
	}
	return copySourceReference(member.header.reference), member.route, guard, nil
}
