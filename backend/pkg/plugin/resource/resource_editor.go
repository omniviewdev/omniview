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
// It also configures policy retirement independently of the UI bundle.
func ConfigureResourceEditor(ctrl Controller, assets embed.FS, policy *applypolicy.Store) {
	if c, ok := ctrl.(*controller); ok {
		c.editors.policy = policy
		if NativeResourceEditorAvailable(assets) {
			c.editors.assets, _ = fs.Sub(assets, "dist/private-editor")
		}
	}
}

type resourceEditorLayoutRequest struct {
	Open   *resourceEditorOpen   `json:"open,omitempty"`
	Rebind *resourceEditorRebind `json:"rebind,omitempty"`
	Rect   *resourceEditorRect   `json:"rect,omitempty"`
	Hide   *resourceEditorPlace  `json:"hide,omitempty"`
	Close  string                `json:"close,omitempty"`
}

type resourceEditorRebind struct {
	SessionID string             `json:"sessionId"`
	Root      ExtensionRootProof `json:"root"`
}

type resourceEditorOpen struct {
	resourceEditorRebind
	Theme string `json:"theme,omitempty"`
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
}

// ResourceEditor controls only which admitted source occupies the inline slot.
// No public call can provide a draft, select a policy or approve a write.
func (s *ServiceWrapper) ResourceEditor(ctx context.Context, encoded string) error {
	c, _ := s.Ctrl.(*controller)
	return publicResourceChangeError(s.resourceEditorLayout(ctx, c, encoded))
}

func (s *ServiceWrapper) admitResourceEditor(ctx context.Context, c *controller, operation string) (context.Context, *application.WebviewWindow, string, error) {
	if !nativeResourceEditor || c == nil || c.editors.assets == nil {
		return ctx, nil, "", resourcev2.NewError("UNSUPPORTED", "The native manifest editor is unavailable.")
	}
	window, _ := ctx.Value(application.WindowKey).(*application.WebviewWindow)
	if window == nil {
		return ctx, nil, "", unavailableResourceChange()
	}
	ctx, err := c.admit(s.realmContext(ctx), operation, invocation.Target{})
	if err != nil {
		return ctx, nil, "", err
	}
	principal, _ := invocation.FromContext(ctx)
	if principal.Principal().Origin() != invocation.TrustedUI {
		return ctx, nil, "", unavailableResourceChange()
	}
	return ctx, window, principal.Principal().Owner(), nil
}

func (s *ServiceWrapper) resourceEditorLayout(ctx context.Context, c *controller, encoded string) error {
	ctx, window, owner, err := s.admitResourceEditor(ctx, c, resourceEditorBinding)
	if err != nil {
		return err
	}
	if len(encoded) > maxEditorLayoutBytes {
		return errResourceReviewLimit
	}
	var request resourceEditorLayoutRequest
	if err := transportjson.Decode(encoded, &request); err != nil {
		return err
	}
	var count int
	for _, present := range [...]bool{request.Open != nil, request.Rebind != nil, request.Rect != nil, request.Hide != nil, request.Close != ""} {
		if present {
			count++
		}
	}
	if count != 1 {
		return resourcev2.NewError("INVALID_REQUEST", "Specify one editor layout operation.")
	}
	if request.Open != nil {
		if !validEditorID(request.Open.SessionID) {
			return resourcev2.NewError("INVALID_REQUEST", "Invalid editor session identity.")
		}
		return c.openResourceEditor(ctx, owner, window, *request.Open)
	}
	place := resourceEditorPlace{SessionID: request.Close}
	switch {
	case request.Rect != nil:
		place = request.Rect.resourceEditorPlace
	case request.Hide != nil:
		place = *request.Hide
	case request.Rebind != nil:
		place.SessionID = request.Rebind.SessionID
	}
	editor := c.editors.get(owner, place.SessionID)
	if editor == nil {
		if request.Close != "" || request.Hide != nil {
			return nil
		}
		return unavailableResourceChange()
	}
	switch {
	case request.Close != "":
		editor.cancel()
		return nil
	case request.Rebind != nil:
		return editor.rebind(ctx, request.Rebind.Root)
	default:
		return editor.place(place.Revision, request.Rect)
	}
}

func validEditorID(s string) bool {
	if len(s) != 36 {
		return false
	}
	id, err := uuid.Parse(s)
	return err == nil && id.Version() == 4 && id.Variant() == uuid.RFC4122 && id.String() == s
}

type resourceEditorKey struct{ owner, id string }

type resourceEditorPolicyStore interface {
	Current(context.Context, applypolicy.Scope, applypolicy.GVR) applypolicy.Decision
	IfCurrent(context.Context, applypolicy.Scope, applypolicy.GVR, applypolicy.Decision, func() error) error
	SetRule(context.Context, applypolicy.Scope, applypolicy.GVR, applypolicy.Decision, applypolicy.RuleMode) error
	SetDefault(context.Context, applypolicy.Scope, applypolicy.GVR, applypolicy.Decision, bool) error
	Invalidate(context.Context, applypolicy.Scope) error
}

type resourceEditors struct {
	assets fs.FS
	policy resourceEditorPolicyStore

	mu       sync.Mutex
	sessions map[resourceEditorKey]*resourceEditorSession
	windows  map[string]*resourceEditorWindow
	logs     map[resourceEditorKey]*resourceEditorLog
}

func (r *resourceEditors) policyStore() resourceEditorPolicyStore {
	if r.policy == nil {
		return (*applypolicy.Store)(nil)
	}
	return r.policy
}

// Window selection tracks native document instances, not renderer-supplied IDs.
// It survives public close and persists until the invoking native window retires.
type resourceEditorWindow struct {
	mu       sync.Mutex
	next     uint64
	count    int
	seen     bool
	selected uint64

	// Guarded by resourceEditors.mu, independent of native selection.
	expired    [maxResourceEditorTombstones]resourceEditorTombstone
	expireNext int
	expireGap  bool
}

func (w *resourceEditorWindow) inspect(id uint64, firstPresentation bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if firstPresentation && !w.seen {
		w.seen = true
		if w.count == 1 {
			w.selected = id
		}
	}
	return w.selected == id
}

func (r *resourceEditors) add(s *resourceEditorSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLogsLocked()
	if len(r.sessions) >= maxResourceEditors || r.logs[s.key] != nil {
		return errResourceReviewLimit
	}
	if r.sessions == nil {
		r.sessions = make(map[resourceEditorKey]*resourceEditorSession)
		r.windows = make(map[string]*resourceEditorWindow)
		r.logs = make(map[resourceEditorKey]*resourceEditorLog)
	}
	w := r.windows[s.key.owner]
	if w != nil && w.tombstone(s.key.id) != nil {
		return errResourceReviewLimit
	}
	if w == nil {
		w = &resourceEditorWindow{}
		r.windows[s.key.owner] = w
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.count >= maxWindowResourceEditors {
		return errResourceReviewLimit
	}
	w.count++
	w.next++
	s.window, s.visit = w, w.next
	s.log = &resourceEditorLog{}
	r.logs[s.key] = s.log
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
		s.window.mu.Lock()
		s.window.count--
		s.window.mu.Unlock()
		s.log.retired = time.Now()
	}
}

func (r *resourceEditors) retireOwner(owner string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.windows, owner)
	for key := range r.logs {
		if key.owner == owner {
			delete(r.logs, key)
		}
	}
	for key, s := range r.sessions {
		if key.owner == owner {
			s.cancel()
		}
	}
}

func (r *resourceEditors) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.windows)
	clear(r.logs)
	for _, s := range r.sessions {
		s.cancel()
	}
}

type resourceEditorSurface interface {
	place(*resourceEditorRect) int // 1: placed, 2: independently verified native focus change
	send(any, func() bool) bool // optional authorization checked on the native delivery turn
	close()
}

type resourceEditorTarget struct {
	Provider   string                  `json:"provider"`
	Connection string                  `json:"connection"`
	Type       string                  `json:"type"`
	Name       string                  `json:"name"`
	Scope      []resourcev2.ScopeEntry `json:"scope"`
	APIVersion string                  `json:"apiVersion,omitempty"`
}

type resourceEditorSession struct {
	key    resourceEditorKey
	ctrl   *controller
	wake   func()
	ctx    context.Context
	cancel context.CancelFunc
	window *resourceEditorWindow
	visit  uint64
	log    *resourceEditorLog
	theme  string
	root   extensionRootDocument

	surface resourceEditorSurface
	packets chan resourceEditorIncoming
	changed chan struct{}

	// Source fences may take mu and then the window selection lock. Neither
	// lock enters AppKit, the policy store, or the source coordinator.
	mu                  sync.Mutex
	snapshot            *resourceEditorSnapshot
	policy              resourceEditorPolicyView
	sentSchema          string
	lease, revokedLease string
	revokedAttempt      uint32
	lastRequest         uint32
	focus               bool
	attempt             *resourceEditorAttempt
	preview             *resourceEditorPreview
	writing             chan struct{}
	frozen, rebinding   bool
	readDenied          bool

	layoutMu sync.Mutex
	revision uint32
	initial  map[string]any
	ready    bool
}

func (c *controller) openResourceEditor(ctx context.Context, owner string, window *application.WebviewWindow, request resourceEditorOpen) (retErr error) {
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &resourceEditorSession{
		key: resourceEditorKey{owner, request.SessionID}, ctrl: c, ctx: lifetime, cancel: cancel, theme: request.Theme,
		wake:    func() { window.EmitEvent(resourceEditorEvent) },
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
	snapshot, initial, policy, err := s.loadSnapshot(ctx, request.Root, nil)
	if err != nil {
		return err
	}
	s.layoutMu.Lock()
	s.mu.Lock()
	s.snapshot, s.policy, s.initial = snapshot, policy, initial
	s.mu.Unlock()
	s.surface = newResourceEditorSurface(window, c.editors.assets, s)
	s.layoutMu.Unlock()
	if s.surface == nil || snapshot.ctx.Err() != nil {
		return unavailableResourceChange()
	}
	s.watchSnapshot(snapshot)
	go s.run()
	return nil
}

func (s *resourceEditorSession) dispose() {
	s.layoutMu.Lock()
	defer s.layoutMu.Unlock()
	s.visibility(false)
	if s.surface != nil {
		s.surface.close()
	}
	s.mu.Lock()
	b := s.snapshot
	s.mu.Unlock()
	if b != nil {
		b.release()
	}
	s.root.detach()
}

func (s *resourceEditorSession) place(revision uint32, rect *resourceEditorRect) error {
	s.layoutMu.Lock()
	defer s.layoutMu.Unlock()
	if s.ctx.Err() != nil || s.surface == nil {
		return unavailableResourceChange()
	}
	if revision <= s.revision {
		if rect != nil {
			return unavailableResourceChange()
		}
		return nil
	}
	s.revision = revision
	if rect == nil {
		s.visibility(false)
	} else {
		s.mu.Lock()
		usable := !s.rebinding && s.snapshotCurrentLocked(s.snapshot)
		s.mu.Unlock()
		if !usable {
			return unavailableResourceChange()
		}
	}
	flags := s.surface.place(rect)
	if flags&1 == 0 {
		s.mu.Lock()
		usable := !s.rebinding && s.snapshotCurrentLocked(s.snapshot)
		s.mu.Unlock()
		if rect != nil && usable {
			return errResourceEditorLayoutUnsupported
		}
		return unavailableResourceChange()
	}
	if flags&2 != 0 {
		s.mu.Lock()
		s.focus = s.lease != ""
		s.mu.Unlock()
		s.signalVisibility()
	}
	return nil
}

func (s *resourceEditorSession) visibility(visible bool) {
	s.mu.Lock()
	visible = visible && !s.rebinding && s.snapshotCurrentLocked(s.snapshot)
	if (s.lease != "") == visible {
		s.mu.Unlock()
		return
	}
	if s.preview != nil {
		s.revokedLease, s.revokedAttempt = s.preview.lease, s.preview.attempt
	}
	s.lease = ""
	s.focus = false
	if visible {
		s.window.inspect(s.visit, true)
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

func (s *resourceEditorSession) sendVisibility() {
	s.mu.Lock()
	lease, focus, revoked, attempt := s.lease, s.focus, s.revokedLease, s.revokedAttempt
	selected := lease != "" && s.window.inspect(s.visit, false)
	policy := s.policy
	s.focus, s.revokedLease, s.revokedAttempt = false, "", 0
	s.mu.Unlock()
	s.surface.send(map[string]any{"event": "visibility", "lease": lease, "selected": selected}, nil)
	if revoked != "" {
		s.sendResult(revoked, attempt, "REVIEW_CANCELLED")
	}
	if lease != "" {
		s.sendPolicy(lease, policy)
		if focus {
			s.surface.send(map[string]any{"event": "focus", "lease": lease}, nil)
		}
	}
}

func (s *resourceEditorSession) resolveSchema(b *resourceEditorSnapshot) {
	ctx, finish := context.WithTimeout(b.ctx, resourceChangeTimeout)
	defer finish()
	plan := &b.plan
	ref := plan.request.Reference.Address
	schema, err := s.ctrl.ResolveTargetEditorSchema(ctx, plan.proof.Owner, TargetEditorSchemaRequest{
		Request: resourcev2.SchemaRequest{Route: plan.request.Route, Type: ref.Type,
			Target: resourcev2.SchemaTarget{Representation: &plan.request.Representation}},
		Provider: ref.Provider, Authority: ref.Authority, CatalogRevision: plan.member.catalogRevision,
	})
	if err != nil || schema.Document == nil || len(schema.Document.Schema) > maxResourceChangeBytes/2 {
		return
	}
	if _, err := s.ctrl.extensionRootMember(ctx, plan.proof, &plan.member); err == nil &&
		s.sendSnapshot(b, map[string]any{"event": "schema", "snapshotId": b.id, "schemaKey": b.schemaKey, "schema": schema.Document.Schema}) {
		s.mu.Lock()
		if s.snapshot == b {
			s.sentSchema = b.schemaKey
		}
		s.mu.Unlock()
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
					s.sendResult(lease, 0, "RESOURCE_LIMIT")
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
				s.layoutMu.Lock()
				s.mu.Lock()
				b := s.snapshot
				s.mu.Unlock()
				initial := s.initial
				s.initial, s.ready = nil, true
				s.layoutMu.Unlock()
				if b.ctx.Err() == nil && !s.sendSnapshot(b, initial) && s.snapshotCurrent(b) {
					return
				}
				ready = true
				startup.Stop()
				s.sendVisibility()
				go s.resolveSchema(b)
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
	// A terminal receipt can follow source withdrawal. Remove the native
	// view immediately and keep the matching notification log until it settles.
	if writing != nil {
		select {
		case <-writing:
		case <-time.After(resourceChangeTimeout):
		}
	}
	s.notify("withdrawn")
	s.ctrl.editors.remove(s)
}
