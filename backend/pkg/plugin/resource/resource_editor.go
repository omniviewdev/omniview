package resource

import (
	"context"
	"embed"
	"io/fs"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	"github.com/omniviewdev/omniview/internal/applypolicy"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	maxResourceEditors       = 8
	maxWindowResourceEditors = 4
	maxEditorLayoutBytes     = 32 << 10
	resourceEditorBinding    = "resource.ResourceEditor"
	resourceEditorEvent      = "resource:editor-command"
)

// NativeResourceEditorAvailable requires sealed editor assets in a native build.
func NativeResourceEditorAvailable(assets embed.FS) bool {
	if !nativeResourceEditor {
		return false
	}
	entry, err := fs.Stat(assets, "dist/private-editor/index.html")
	return err == nil && entry.Mode().IsRegular() && entry.Size() > 0
}

// ConfigureResourceEditor installs only assets compiled into the executable.
// It is native startup composition, not a renderer service.
func ConfigureResourceEditor(ctrl Controller, assets embed.FS, policy *applypolicy.Store) {
	if c, ok := ctrl.(*controller); ok && NativeResourceEditorAvailable(assets) {
		c.editors.assets, _ = fs.Sub(assets, "dist/private-editor")
		c.editors.policy = policy
	}
}

type resourceEditorLayoutRequest struct {
	Open  *resourceEditorOpen  `json:"open,omitempty"`
	Rect  *resourceEditorRect  `json:"rect,omitempty"`
	Hide  *resourceEditorPlace `json:"hide,omitempty"`
	Close string               `json:"close,omitempty"`
}

type resourceEditorOpen struct {
	SessionID string             `json:"sessionId"`
	Root      ExtensionRootProof `json:"root"`
	Theme     string             `json:"theme,omitempty"`
}

type resourceEditorPlace struct {
	SessionID string `json:"sessionId"`
	Revision  uint32 `json:"revision"`
}

type resourceEditorRect struct {
	resourceEditorPlace
	X              float64 `json:"x"`
	Y              float64 `json:"y"`
	Width          float64 `json:"width"`
	Height         float64 `json:"height"`
	ViewportWidth  float64 `json:"viewportWidth"`
	ViewportHeight float64 `json:"viewportHeight"`
	Inspector      bool    `json:"inspector"`
	PanelHeight    float64 `json:"panelHeight"`
	Focus          bool    `json:"focus"`
}

// ResourceEditor controls only which admitted source occupies the inline slot.
// No public call can provide a draft, select a policy or approve a write.
func (s *ServiceWrapper) ResourceEditor(ctx context.Context, encoded string) error {
	c, _ := s.Ctrl.(*controller)
	return publicResourceChangeError(s.resourceEditorLayout(ctx, c, encoded))
}

func (s *ServiceWrapper) resourceEditorLayout(ctx context.Context, c *controller, encoded string) error {
	if !nativeResourceEditor || c == nil || c.editors.assets == nil {
		return resourcev2.NewError("UNSUPPORTED", "The native manifest editor is unavailable.")
	}
	window, _ := ctx.Value(application.WindowKey).(*application.WebviewWindow)
	if window == nil {
		return unavailableResourceChange()
	}
	if len(encoded) > maxEditorLayoutBytes {
		return errResourceReviewLimit
	}
	var request resourceEditorLayoutRequest
	if err := transportjson.Decode(encoded, &request); err != nil {
		return err
	}
	var count int
	for _, present := range [...]bool{request.Open != nil, request.Rect != nil, request.Hide != nil, request.Close != ""} {
		if present {
			count++
		}
	}
	if count != 1 {
		return resourcev2.NewError("INVALID_REQUEST", "Specify one editor layout operation.")
	}
	ctx, err := c.admit(s.realmContext(ctx), resourceEditorBinding, invocation.Target{})
	if err != nil {
		return err
	}
	principal, _ := invocation.FromContext(ctx)
	if principal.Principal().Origin() != invocation.TrustedUI {
		return unavailableResourceChange()
	}
	owner := principal.Principal().Owner()
	if request.Open != nil {
		if !validEditorID(request.Open.SessionID) {
			return resourcev2.NewError("INVALID_REQUEST", "Invalid editor session identity.")
		}
		return c.openResourceEditor(ctx, owner, window, *request.Open)
	}
	place := resourceEditorPlace{SessionID: request.Close}
	if request.Rect != nil {
		place = request.Rect.resourceEditorPlace
	} else if request.Hide != nil {
		place = *request.Hide
	}
	editor := c.editors.get(owner, place.SessionID)
	if editor == nil {
		if request.Close != "" || request.Hide != nil {
			return nil
		}
		return unavailableResourceChange()
	}
	if request.Close != "" {
		editor.cancel()
		return nil
	}
	return editor.place(place.Revision, request.Rect)
}

func validEditorID(s string) bool {
	if len(s) != 36 {
		return false
	}
	id, err := uuid.Parse(s)
	return err == nil && id.Version() == 4 && id.Variant() == uuid.RFC4122 && id.String() == s
}

type resourceEditorKey struct{ owner, id string }

type resourceEditors struct {
	assets fs.FS
	policy *applypolicy.Store

	mu       sync.Mutex
	sessions map[resourceEditorKey]*resourceEditorSession
}

func (r *resourceEditors) add(s *resourceEditorSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sessions) >= maxResourceEditors || r.sessions[s.key] != nil {
		return errResourceReviewLimit
	}
	var count int
	for key := range r.sessions {
		if key.owner == s.key.owner {
			count++
		}
	}
	if count >= maxWindowResourceEditors {
		return errResourceReviewLimit
	}
	if r.sessions == nil {
		r.sessions = make(map[resourceEditorKey]*resourceEditorSession)
	}
	r.sessions[s.key] = s
	return nil
}

func (r *resourceEditors) get(owner, id string) *resourceEditorSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessions[resourceEditorKey{owner, id}]
}

func (r *resourceEditors) remove(s *resourceEditorSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions[s.key] == s {
		delete(r.sessions, s.key)
	}
}

func (r *resourceEditors) retireOwner(owner string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, s := range r.sessions {
		if key.owner == owner {
			s.cancel()
		}
	}
}

func (r *resourceEditors) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.sessions {
		s.cancel()
	}
}

type resourceEditorSurface interface {
	place(*resourceEditorRect) bool
	send(any) bool
	close()
}

type resourceEditorTarget struct {
	Provider   string                  `json:"provider"`
	Connection string                  `json:"connection"`
	Type       string                  `json:"type"`
	Name       string                  `json:"name"`
	Scope      []resourcev2.ScopeEntry `json:"scope"`
}

type resourceEditorSession struct {
	key    resourceEditorKey
	ctrl   *controller
	emit   func(map[string]any)
	ctx    context.Context
	cancel context.CancelFunc
	watch  extensionRootWatch

	plan     resourceChangePlan
	baseline resourcev2.Value
	scope    applypolicy.Scope
	gvr      applypolicy.GVR
	initial  map[string]any
	surface  resourceEditorSurface
	packets  chan resourceEditorIncoming
	changed  chan struct{}

	// The native callback takes only mu. Never enter AppKit or the controller
	// while holding it; source-watch cancellation must also remain a leaf.
	mu      sync.Mutex
	lease   string
	focus   bool
	attempt *resourceEditorAttempt
	preview *resourceEditorPreview
	writing chan struct{} // kept through terminal notification after source withdrawal
	frozen  bool

	layoutMu sync.Mutex
	revision uint32
}

func (c *controller) openResourceEditor(ctx context.Context, owner string, window *application.WebviewWindow, request resourceEditorOpen) (retErr error) {
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &resourceEditorSession{
		key: resourceEditorKey{owner, request.SessionID}, ctrl: c, ctx: lifetime, cancel: cancel,
		emit:    func(payload map[string]any) { window.EmitEvent(resourceEditorEvent, payload) },
		watch:   extensionRootWatch{kind: extensionRootReview, lifetime: lifetime, cancel: cancel},
		packets: make(chan resourceEditorIncoming, 2), changed: make(chan struct{}, 1),
	}
	if err := c.editors.add(s); err != nil {
		cancel()
		return err
	}
	defer func() {
		if retErr != nil {
			s.cancel()
			s.dispose()
			c.editors.remove(s)
		}
	}()
	ctx, finish := context.WithTimeout(ctx, resourceChangeTimeout)
	defer finish()
	stop := context.AfterFunc(lifetime, finish)
	defer stop()
	var err error
	s.plan, err = c.resourceEditorPlan(ctx, request.Root, &s.watch)
	if err != nil {
		return err
	}
	s.baseline, err = c.readApplyBaseline(ctx, &s.plan)
	if err != nil {
		return err
	}
	check := s.plan
	check.request.Input = s.baseline
	if err := resourcev2.ValidateApplyRequest(check.request); err != nil {
		return err
	}
	_, operation, cleanup, err := c.admitResourceApply(ctx, &check)
	if err != nil {
		return err
	}
	cleanup()
	s.scope, s.gvr = resourceEditorPolicyTarget(&s.plan, operation.descriptor)
	policy := c.editors.policy.Current(ctx, s.scope, s.gvr)
	text, err := formatEditorYAML(ctx, s.baseline)
	if err != nil {
		return err
	}
	if _, err := c.extensionRootMember(ctx, s.plan.proof, &s.plan.member); err != nil {
		return err
	}
	address := s.plan.request.Reference.Address
	scope := make([]resourcev2.ScopeEntry, 0, len(address.Scope))
	for _, entry := range address.Scope {
		scope = append(scope, resourcev2.ScopeEntry{Dimension: safeReviewText(entry.Dimension), Value: safeReviewText(entry.Value)})
	}
	s.initial = map[string]any{
		"event": "session", "text": text, "editable": true,
		"target": resourceEditorTarget{Provider: safeReviewText(address.Provider), Connection: safeReviewText(s.plan.request.Route.Connection),
			Type: safeReviewText(address.Type), Name: safeReviewText(address.ID), Scope: scope},
		"requireReview": policy.RequireReview, "policyAvailable": policy.Editable, "directByDefault": policy.Enrolled,
	}
	if request.Theme == "light" || request.Theme == "dark" {
		s.initial["theme"] = request.Theme
	}
	s.layoutMu.Lock()
	s.surface = newResourceEditorSurface(window, c.editors.assets, s)
	s.layoutMu.Unlock()
	if s.surface == nil {
		return unavailableResourceChange()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	go s.run()
	return nil
}

func (s *resourceEditorSession) dispose() {
	s.visibility(false)
	s.layoutMu.Lock()
	if s.surface != nil {
		s.surface.close()
	}
	s.layoutMu.Unlock()
	if s.watch.view != nil {
		s.watch.detach()
	}
}

func (s *resourceEditorSession) place(revision uint32, rect *resourceEditorRect) error {
	s.layoutMu.Lock()
	defer s.layoutMu.Unlock()
	if s.ctx.Err() != nil || s.surface == nil {
		return unavailableResourceChange()
	}
	if revision <= s.revision {
		return nil
	}
	s.revision = revision
	if rect == nil {
		s.visibility(false)
	}
	if !s.surface.place(rect) {
		return unavailableResourceChange()
	}
	if rect != nil && rect.Focus {
		s.mu.Lock()
		s.focus = s.lease != ""
		s.mu.Unlock()
		s.signalVisibility()
	}
	return nil
}

func (s *resourceEditorSession) visibility(visible bool) {
	s.mu.Lock()
	if (s.lease != "") == visible {
		s.mu.Unlock()
		return
	}
	s.lease = ""
	s.focus = false
	if visible && s.ctx.Err() == nil {
		s.lease = uuid.NewString()
	}
	s.clearPreviewLocked()
	if s.attempt != nil {
		s.attempt.cancel()
	}
	s.mu.Unlock()
	s.signalVisibility()
}

func (s *resourceEditorSession) signalVisibility() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *resourceEditorSession) notify(command string) {
	s.emit(map[string]any{"sessionId": s.key.id, "command": command})
}

func (s *resourceEditorSession) sendVisibility() {
	s.mu.Lock()
	lease, focus := s.lease, s.focus
	s.focus = false
	s.mu.Unlock()
	s.surface.send(map[string]any{"event": "visibility", "lease": lease})
	if focus && lease != "" {
		s.surface.send(map[string]any{"event": "focus", "lease": lease})
	}
}

func (s *resourceEditorSession) resolveSchema() {
	ctx, finish := context.WithTimeout(s.ctx, resourceChangeTimeout)
	defer finish()
	plan := &s.plan
	ref := plan.request.Reference.Address
	schema, err := s.ctrl.ResolveTargetEditorSchema(ctx, plan.proof.Owner, TargetEditorSchemaRequest{
		Request: resourcev2.SchemaRequest{Route: plan.request.Route, Type: ref.Type,
			Target: resourcev2.SchemaTarget{Representation: &plan.request.Representation}},
		Provider: ref.Provider, Authority: ref.Authority, CatalogRevision: plan.member.catalogRevision,
	})
	if err != nil || schema.Document == nil || len(schema.Document.Schema) > maxResourceChangeBytes/2 {
		return
	}
	if _, err := s.ctrl.extensionRootMember(ctx, plan.proof, &plan.member); err == nil {
		s.surface.send(map[string]any{"event": "schema", "schema": schema.Document.Schema})
	}
}

func (s *resourceEditorSession) run() {
	defer s.withdraw()
	ready := false
	startup := time.NewTimer(resourceChangeTimeout)
	defer startup.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-startup.C:
			return
		case <-s.changed:
			if ready {
				s.sendVisibility()
			}
		case encoded := <-s.packets:
			if ready && encoded.encoded == "" && encoded.activated {
				// An oversized native packet carries no copied draft bytes.
				s.mu.Lock()
				lease := s.lease
				s.mu.Unlock()
				if lease != "" {
					s.result(lease, "RESOURCE_LIMIT")
				}
				continue
			}
			var packet resourceEditorPacket
			if transportjson.Decode(encoded.encoded, &packet) != nil || s.ctx.Err() != nil {
				continue
			}
			packet.activated = encoded.activated
			if !ready {
				if packet.Op != "ready" {
					continue
				}
				if !s.surface.send(s.initial) {
					return
				}
				s.initial = nil
				ready = true
				startup.Stop()
				s.sendVisibility()
				go s.resolveSchema()
				continue
			}
			s.handle(packet)
		}
	}
}

func (s *resourceEditorSession) withdraw() {
	s.cancel()
	s.dispose()
	s.mu.Lock()
	writing := s.writing
	s.mu.Unlock()
	// A successful write can withdraw its own row. Remove the native view
	// immediately, but let the terminal receipt reach the shell before withdrawal.
	if writing != nil {
		select {
		case <-writing:
		case <-time.After(resourceChangeTimeout):
		}
	}
	s.ctrl.editors.remove(s)
	s.notify("withdrawn")
}
