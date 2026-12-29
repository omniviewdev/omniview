package derived

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// EventVisuals is the per-window topic of binding changes. The host emits it
// to one window at a time (the host's per-window convention), so every window
// subscribes to the same name before it calls Types.
const EventVisuals = "resource-visuals"

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[VisualsEvent](EventVisuals)
}

// Service bounds.
const (
	flushDelay       = 100 * time.Millisecond
	maxWatchedKeys   = 8192
	maxKeysPerCall   = 1024
	maxVisualKeySize = 4096
)

// VisualsEvent is one coalesced batch of a window's binding changes. A new
// epoch means: drop every binding and read Types again.
type VisualsEvent struct {
	Epoch string    `json:"epoch"`
	Set   []Binding `json:"set,omitempty"`
	Clear []string  `json:"clear,omitempty"`
}

// TypesSnapshot is every type, connection and folder binding, with the epoch
// and topic a window follows.
type TypesSnapshot struct {
	Epoch string                  `json:"epoch"`
	Topic string                  `json:"topic"`
	Types map[string]*VisualStyle `json:"types"`
}

// WindowRealm is the window realm as the service uses it.
type WindowRealm interface {
	AdmitWindow(application.Window) (*invocation.Scope, error)
	OnRetire(func(invocation.WindowIdentity))
}

// ResourceVisuals is the Wails service windows read visuals through: type
// styles, keys shown outside views, rule previews, the editor's catalog and
// image upload. Rules themselves are a setting.
type ResourceVisuals struct {
	engine *Engine
	realm  WindowRealm
	assets visualassets.Store
	epoch  string

	mu      sync.Mutex
	windows map[invocation.WindowIdentity]*visualWindow
	owners  map[string]*visualWindow
	watched map[string]map[*visualWindow]struct{}
	retire  sync.Once
}

type visualWindow struct {
	identity invocation.WindowIdentity
	window   application.Window
	owner    string
	keys     map[string]struct{}
	pending  map[string]*VisualStyle
	timer    *time.Timer
	emit     sync.Mutex
	// pins orders the window's engine pins and unpins with its retirement:
	// it is held from changing keys until the engine applied the change.
	pins sync.Mutex
	// described counts the keys of described things (DescribedKeyPrefix) among keys.
	described int
}

// NewResourceVisuals binds engine to windows of realm; it becomes the engine's sink.
func NewResourceVisuals(engine *Engine, realm WindowRealm, assets visualassets.Store) *ResourceVisuals {
	s := &ResourceVisuals{engine: engine, realm: realm, assets: assets, epoch: uuid.NewString(), mu: sync.Mutex{},
		windows: map[invocation.WindowIdentity]*visualWindow{}, owners: map[string]*visualWindow{}, watched: map[string]map[*visualWindow]struct{}{},
		retire: sync.Once{}}
	engine.SetSink(visualSink{s})
	return s
}

// ServiceStartup starts the engine's propagation worker.
func (s *ResourceVisuals) ServiceStartup(context.Context, application.ServiceOptions) error {
	s.engine.Start()
	return nil
}

// ServiceShutdown stops it.
func (s *ResourceVisuals) ServiceShutdown() error {
	s.engine.Stop()
	return nil
}

// window admits the calling window and returns its state.
func (s *ResourceVisuals) window(ctx context.Context) (*visualWindow, error) {
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok || window == nil || s.realm == nil {
		return nil, resourcev2.NewError("FORBIDDEN", "Resource visuals require an authenticated frontend window.")
	}
	scope, err := s.realm.AdmitWindow(window)
	if err != nil {
		if errors.Is(err, invocation.ErrWindowLimit) {
			return nil, err
		}
		return nil, resourcev2.NewError("FORBIDDEN", "Resource visuals require an authenticated frontend window.")
	}
	s.retire.Do(func() { s.realm.OnRetire(s.retireWindow) })
	identity := invocation.IdentityOf(window)
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.windows[identity]
	if held == nil {
		held = &visualWindow{identity: identity, window: window, owner: scope.Principal().Owner(), keys: map[string]struct{}{},
			pending: map[string]*VisualStyle{}, timer: nil, emit: sync.Mutex{}, pins: sync.Mutex{}, described: 0}
		s.windows[identity] = held
		s.owners[held.owner] = held
	}
	return held, nil
}

func (s *ResourceVisuals) retireWindow(identity invocation.WindowIdentity) {
	s.mu.Lock()
	held := s.windows[identity]
	if held == nil {
		s.mu.Unlock()
		return
	}
	delete(s.windows, identity)
	if s.owners[held.owner] == held {
		delete(s.owners, held.owner)
	}
	if held.timer != nil {
		held.timer.Stop()
	}
	keys := make([]string, 0, len(held.keys))
	for key := range held.keys {
		keys = append(keys, key)
		s.unwatchLocked(held, key)
	}
	s.mu.Unlock()
	// A Watch that added keys before the window left pins them before this unpins.
	held.pins.Lock()
	defer held.pins.Unlock()
	s.engine.Unpin(keys)
}

// Types answers the window's type, connection and folder bindings and starts
// its topic. Changes after the answer arrive on EventVisuals.
func (s *ResourceVisuals) Types(ctx context.Context) (TypesSnapshot, error) {
	if _, err := s.window(ctx); err != nil {
		return TypesSnapshot{}, err
	}
	return TypesSnapshot{Epoch: s.epoch, Topic: EventVisuals, Types: s.engine.TypeStyles()}, nil
}

// WatchAnswer is Watch's answer: the current binding of each key it follows
// (null: the default; a resource key also answers each part its entity has),
// and the keys it did not follow: empty, longer than 4096 bytes, past the
// first 1024 of the call, or past the window's 8192 watched keys or its 1024
// described ones (DescribedKeyPrefix). A skipped
// key is not watched; the window sends it again later.
type WatchAnswer struct {
	Bindings []Binding `json:"bindings"`
	Skipped  []string  `json:"skipped,omitempty"`
}

// Watch follows keys the window shows outside views (tab subjects, palette,
// problems): it answers their current bindings, and later changes arrive on
// the topic. A resource key covers its parts.
func (s *ResourceVisuals) Watch(ctx context.Context, keys []string) (WatchAnswer, error) {
	held, err := s.window(ctx)
	if err != nil {
		return WatchAnswer{}, err
	}
	held.pins.Lock()
	defer held.pins.Unlock()
	s.mu.Lock()
	if s.windows[held.identity] != held {
		s.mu.Unlock()
		return WatchAnswer{}, resourcev2.NewError("NOT_FOUND", "The window closed.")
	}
	var answer WatchAnswer
	accepted := make([]string, 0, min(len(keys), maxKeysPerCall))
	var added []string
	for i, key := range keys {
		if i >= maxKeysPerCall || key == "" || len(key) > maxVisualKeySize {
			answer.Skipped = append(answer.Skipped, key)
			continue
		}
		if _, ok := held.keys[key]; !ok {
			like := strings.HasPrefix(key, DescribedKeyPrefix)
			if len(held.keys) >= maxWatchedKeys || (like && held.described >= maxDescribedKeys) {
				answer.Skipped = append(answer.Skipped, key)
				continue
			}
			held.keys[key] = struct{}{}
			if like {
				held.described++
			}
			watchers := s.watched[key]
			if watchers == nil {
				watchers = map[*visualWindow]struct{}{}
				s.watched[key] = watchers
			}
			watchers[held] = struct{}{}
			added = append(added, key)
		}
		accepted = append(accepted, key)
	}
	s.mu.Unlock()
	s.engine.Pin(added)
	answer.Bindings = s.engine.Bindings(accepted)
	return answer, nil
}

// Unwatch stops following keys; a key the window does not watch is ignored.
func (s *ResourceVisuals) Unwatch(ctx context.Context, keys []string) error {
	held, err := s.window(ctx)
	if err != nil {
		return err
	}
	held.pins.Lock()
	defer held.pins.Unlock()
	s.mu.Lock()
	var removed []string
	for _, key := range keys {
		if _, ok := held.keys[key]; ok {
			s.unwatchLocked(held, key)
			removed = append(removed, key)
		}
	}
	s.mu.Unlock()
	s.engine.Unpin(removed)
	return nil
}

func (s *ResourceVisuals) unwatchLocked(held *visualWindow, key string) {
	delete(held.keys, key)
	if strings.HasPrefix(key, DescribedKeyPrefix) {
		held.described--
	}
	if watchers := s.watched[key]; watchers != nil {
		delete(watchers, held)
		if len(watchers) == 0 {
			delete(s.watched, key)
		}
	}
}

// Preview reports what a draft matches and how each match would look. It changes nothing.
func (s *ResourceVisuals) Preview(ctx context.Context, draft PreviewDraft) (PreviewResult, error) {
	if _, err := s.window(ctx); err != nil {
		return PreviewResult{}, err
	}
	return s.engine.Preview(draft), nil
}

// Catalog describes the store for the rule editor.
func (s *ResourceVisuals) Catalog(ctx context.Context) (CatalogResult, error) {
	if _, err := s.window(ctx); err != nil {
		return CatalogResult{}, err
	}
	return s.engine.Catalog(), nil
}

// PutAsset stores an uploaded PNG or SVG (base64) and answers its id and URL.
// The image is decoded, sanitized and re-encoded; a rule then names the id.
func (s *ResourceVisuals) PutAsset(ctx context.Context, name string, data string) (visualassets.Asset, error) {
	return s.putImage(ctx, name, data, visualassets.Side)
}

// PutPicture is PutAsset for a picture that no rule names, of a connection or a type: it is kept at 32, 64 and 128 pixels, and under a
// name that a release which does not know of it leaves alone.
func (s *ResourceVisuals) PutPicture(ctx context.Context, name string, data string) (visualassets.Asset, error) {
	return s.putImage(ctx, name, data, visualassets.PictureSide)
}

func (s *ResourceVisuals) putImage(ctx context.Context, name string, data string, side int) (visualassets.Asset, error) {
	if _, err := s.window(ctx); err != nil {
		return visualassets.Asset{}, err
	}
	if s.assets == nil {
		return visualassets.Asset{}, resourcev2.NewError("UNAVAILABLE", "Image storage is unavailable.")
	}
	if len(name) > 256 || base64.StdEncoding.DecodedLen(len(data)) > visualassets.MaxInputBytes+3 {
		return visualassets.Asset{}, resourcev2.NewError("RESOURCE_LIMIT", "The image is larger than 256 KB.")
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return visualassets.Asset{}, resourcev2.NewError("INVALID_REQUEST", "The image data is not base64.")
	}
	var asset visualassets.Asset
	if raw, err = visualassets.Untrusted(ctx, name, raw, side); err == nil {
		asset, err = s.assets.Put(ctx, "", raw, side)
	}
	switch {
	case err == nil:
		return asset, nil
	case errors.Is(err, visualassets.ErrTooLarge):
		return asset, resourcev2.NewError("RESOURCE_LIMIT", "The image is too large.")
	case errors.Is(err, visualassets.ErrUnsupported):
		return asset, resourcev2.NewError("INVALID_REQUEST", "Only PNG, JPEG, WebP, GIF and SVG images are accepted.")
	case errors.Is(err, visualassets.ErrUnsafe):
		return asset, resourcev2.NewError("INVALID_REQUEST", "The SVG has scripts, links or other active content.")
	case errors.Is(err, visualassets.ErrInvalidImage):
		return asset, resourcev2.NewError("INVALID_REQUEST", "The image cannot be read.")
	}
	return asset, resourcev2.NewError("UNAVAILABLE", "The image could not be stored.")
}

// visualSink is the engine's sink; it keeps Changed off the bound service.
type visualSink struct{ s *ResourceVisuals }

func (v visualSink) Changed(change Change) { v.s.changed(change) }

// changed queues the change for every window it concerns and flushes each
// window at most every flushDelay.
func (s *ResourceVisuals) changed(change Change) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if change.Shared {
		for _, held := range s.windows {
			s.queueLocked(held, change.Key, change.Style)
		}
		return
	}
	change.Owners(func(owner string) {
		if held := s.owners[owner]; held != nil {
			s.queueLocked(held, change.Key, change.Style)
		}
	})
	if change.Watched() {
		for held := range s.watched[change.Entity] {
			s.queueLocked(held, change.Key, change.Style)
		}
		if change.Key != change.Entity {
			for held := range s.watched[change.Key] {
				s.queueLocked(held, change.Key, change.Style)
			}
		}
	}
}

func (s *ResourceVisuals) queueLocked(held *visualWindow, key string, style *VisualStyle) {
	held.pending[key] = style
	if held.timer == nil {
		held.timer = time.AfterFunc(flushDelay, func() { s.flush(held) })
	}
}

// flush emits a window's pending changes. emit orders a window's flushes, so a
// slow emit is never overtaken by the next.
func (s *ResourceVisuals) flush(held *visualWindow) {
	held.emit.Lock()
	defer held.emit.Unlock()
	s.mu.Lock()
	pending := held.pending
	held.pending = map[string]*VisualStyle{}
	held.timer = nil
	live := s.windows[held.identity] == held
	s.mu.Unlock()
	if !live || len(pending) == 0 {
		return
	}
	event := VisualsEvent{Epoch: s.epoch, Set: nil, Clear: nil}
	for key, style := range pending {
		if style == nil {
			event.Clear = append(event.Clear, key)
		} else {
			event.Set = append(event.Set, Binding{Key: key, Style: style})
		}
	}
	held.window.EmitEvent(EventVisuals, event)
}
