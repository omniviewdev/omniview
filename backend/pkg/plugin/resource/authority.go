package resource

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	maxAuthorityBindings   = 65536
	maxAuthorityStoreBytes = 32 << 20
)

// AuthorityResolution is host identity evidence, never authorization or permission
// to share bodies, caches, or projections. Changed requires acquisition invalidation.
type AuthorityResolution struct {
	Authority   string
	Continuity  string
	Limitations []string
	Changed     bool
}

type authorityConnection struct{ plugin, connection string }
type authorityType struct{ provider, resourceType string }

type authorityBinding struct {
	Authority string
	HasHint   bool
	Hint      resourcev2.NativeAuthorityHint
}

// authorityMutex lets a queued caller leave without transferring writer
// ownership to another goroutine. Its zero value is ready to use.
type authorityMutex struct {
	once sync.Once
	held chan struct{}
}

func (m *authorityMutex) channel() chan struct{} {
	m.once.Do(func() { m.held = make(chan struct{}, 1) })
	return m.held
}

func (m *authorityMutex) Lock() {
	m.channel() <- struct{}{}
}

func (m *authorityMutex) LockContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case m.channel() <- struct{}{}:
		// A canceled waiter must not proceed if release and cancellation raced.
		if err := ctx.Err(); err != nil {
			m.Unlock()
			return err
		}
		return nil
	}
}

func (m *authorityMutex) TryLock() bool {
	select {
	case m.channel() <- struct{}{}:
		return true
	default:
		return false
	}
}

func (m *authorityMutex) Unlock() {
	<-m.held
}

type authorityRoute struct {
	key   authorityConnection
	name  string
	users int // protected by AuthorityResolver.mu

	catalogCommitMu authorityMutex
	mu              authorityMutex
	published       atomic.Pointer[authoritySnapshot]
	cold            *authoritySnapshot // loaded for restart proof, not yet admitted
	pending         *authorityPendingWrite
	abandonedStage  bool // retains the slot until the stage can be reclaimed
}

type authoritySnapshot struct {
	bindings    map[authorityType]authorityBinding
	publication *authorityPublication
}

// A certificate can retain this token without keeping the old bindings alive.
type authorityPublication struct{ _ byte }

// AuthorityResolver owns one plugin-scoped set of route files. The controller
// retains one resolver per store; separate resolvers must not write concurrently.
// A type can share identity only with a surviving equal hint on the same route.
// No native scheme is reviewed for continuity across routes or source epochs.
type AuthorityResolver struct {
	initializeMu authorityMutex
	ready        atomic.Bool
	openRoot     func() (*appstate.ScopedRoot, error)
	publishMu    *sync.Mutex
	root         authorityFileStore
	dirReady     atomic.Bool

	mu     sync.Mutex
	routes map[authorityConnection]*authorityRoute
	legacy map[authorityConnection]map[authorityType]authorityBinding
	disk   map[string]authorityFileInfo
	usage  authorityUsage // includes bounded unread counts and in-flight reservations
}

func newAuthorityResolver(openRoot func() (*appstate.ScopedRoot, error), publishMu *sync.Mutex) *AuthorityResolver {
	r := new(AuthorityResolver)
	r.openRoot, r.publishMu = openRoot, publishMu
	return r
}

func NewAuthorityResolver(root *appstate.ScopedRoot) (*AuthorityResolver, error) {
	if root == nil {
		return nil, errors.New("authority: nil plugin store")
	}
	r := newAuthorityResolver(func() (*appstate.ScopedRoot, error) { return root, nil }, nil)
	if err := r.initialize(context.Background()); err != nil {
		return nil, err
	}
	return r, nil
}

// route pins a slot until releaseRoute. Waiters and writers must share its locks
// even if another caller retires the bindings while they hold a reference.
func (r *AuthorityResolver) route(ctx context.Context, key authorityConnection) (*authorityRoute, error) {
	if key.plugin == "" || key.connection == "" || !utf8.ValidString(key.plugin) || !utf8.ValidString(key.connection) {
		return nil, errors.New("authority: explicit UTF-8 plugin and connection required")
	}
	if err := r.initialize(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if route := r.routes[key]; route != nil {
		route.users++
		return route, nil
	}
	if len(r.routes) == maxAuthorityBindings {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Authority route limit reached.")
	}
	route := new(authorityRoute)
	route.key, route.name, route.users = key, authorityRouteFilename(key), 1
	r.routes[key] = route
	return route, nil
}

func (r *AuthorityResolver) releaseRoute(route *authorityRoute) {
	r.mu.Lock()
	defer r.mu.Unlock()
	route.users--
	// Each user unlocks before release, so the slot has no writers at zero users.
	if route.users != 0 || route.pending != nil || route.abandonedStage {
		return
	}
	snapshot := route.published.Load()
	if snapshot == nil {
		snapshot = route.cold
	}
	if snapshot == nil || len(snapshot.bindings) == 0 {
		delete(r.routes, route.key)
	}
}

func (r *AuthorityResolver) snapshot(pluginID, connectionID string) *authoritySnapshot {
	if r == nil || !r.ready.Load() {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if route := r.routes[authorityConnection{pluginID, connectionID}]; route != nil {
		return route.published.Load()
	}
	return nil
}

func (r *AuthorityResolver) publishRouteLocked(route *authorityRoute, snapshot *authoritySnapshot) *authoritySnapshot {
	route.cold = nil
	if snapshot != nil {
		snapshot.publication = new(authorityPublication)
	}
	if r.publishMu != nil {
		r.publishMu.Lock()
		defer r.publishMu.Unlock()
	}
	route.published.Store(snapshot)
	return snapshot
}

// Bound reads the immutable assignment of an already loaded route without disk IO.
func (r *AuthorityResolver) Bound(pluginID, connectionID, provider, resourceType string) (string, bool) {
	snapshot := r.snapshot(pluginID, connectionID)
	if snapshot == nil {
		return "", false
	}
	binding, ok := snapshot.bindings[authorityType{provider, resourceType}]
	return binding.Authority, ok
}

// ObserveCatalog durably updates membership for one route. Only an active
// catalog member with the same typed hint can justify reusing a cohort ID.
func (r *AuthorityResolver) ObserveCatalog(pluginID, connectionID string, catalog resourcev2.Catalog) (map[string]AuthorityResolution, error) {
	if err := resourcev2.ValidateCatalog(catalog); err != nil {
		return nil, err
	}
	route, err := r.route(context.Background(), authorityConnection{pluginID, connectionID})
	if err != nil {
		return nil, err
	}
	defer r.releaseRoute(route)
	route.mu.Lock()
	defer route.mu.Unlock()
	base, err := r.loadRouteLocked(route)
	if err != nil {
		return nil, err
	}
	bindings, resolved, err := planAuthorityCatalog(base.bindings, catalog)
	if err != nil || bindings == nil {
		return resolved, err
	}
	if _, err = r.persistRouteLocked(route, bindings, nil); err != nil {
		return nil, err
	}
	return resolved, nil
}

type authorityHintGroup struct {
	hint        resourcev2.NativeAuthorityHint
	hasHint     bool
	unknownType string
}

func planAuthorityCatalog(previous map[authorityType]authorityBinding, catalog resourcev2.Catalog) (map[authorityType]authorityBinding, map[string]AuthorityResolution, error) {
	if len(catalog.Types) > maxAuthorityBindings {
		return nil, nil, errors.New("authority: binding limit exceeded")
	}
	groups := make(map[authorityHintGroup][]string)
	for _, descriptor := range catalog.Types {
		group := authorityHintGroup{hint: resourcev2.NativeAuthorityHint{Scheme: "", ID: "", Continuity: ""}, hasHint: false, unknownType: descriptor.Type}
		if descriptor.NativeAuthorityHint != nil {
			group = authorityHintGroup{hint: *descriptor.NativeAuthorityHint, hasHint: true, unknownType: ""}
		}
		groups[group] = append(groups[group], descriptor.Type)
	}
	next := make(map[authorityType]authorityBinding, len(catalog.Types))
	resolved := make(map[string]AuthorityResolution, len(catalog.Types))
	for group, types := range groups {
		id, err := cohortAuthority(previous, catalog.Provider, group, types)
		if err != nil {
			return nil, nil, err
		}
		for _, typ := range types {
			key := authorityType{catalog.Provider, typ}
			next[key] = authorityBinding{Authority: id, HasHint: group.hasHint, Hint: group.hint}
			old, existed := previous[key]
			resolved[typ] = authorityResult(id, existed && old.Authority != id)
		}
	}
	if maps.Equal(previous, next) {
		return nil, resolved, nil
	}
	return next, resolved, nil
}

func cohortAuthority(previous map[authorityType]authorityBinding, provider string, group authorityHintGroup, types []string) (string, error) {
	var authority string
	for _, typ := range types {
		old, exists := previous[authorityType{provider, typ}]
		if !exists || old.HasHint != group.hasHint || old.Hint != group.hint {
			continue
		}
		if authority == "" {
			authority = old.Authority
		} else if authority != old.Authority {
			authority = ""
			break
		}
	}
	if authority != "" {
		return authority, nil
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return "", fmt.Errorf("authority: issue ID: %w", err)
	}
	return "local:" + id.String(), nil
}

func authorityResult(id string, changed bool) AuthorityResolution {
	return AuthorityResolution{Authority: id, Continuity: resourcev2.ContinuityConnectionLocal, Changed: changed, Limitations: []string{
		"Connection-local identity only; equal hints share only within the current catalog and aliases remain isolated.",
		"Continuity requires this local store; unreported retargeting cannot be detected.",
	}}
}

// InvalidateConnection retires the route's bindings durably before publishing
// their absence. It never takes another route's commit lock.
func (r *AuthorityResolver) InvalidateConnection(pluginID, connectionID string) error {
	return r.invalidateConnection(context.Background(), authorityConnection{pluginID, connectionID}, nil)
}

func (r *AuthorityResolver) invalidateConnection(ctx context.Context, key authorityConnection, guard func() error) error {
	route, err := r.route(ctx, key)
	if err != nil {
		return err
	}
	defer r.releaseRoute(route)
	if err = route.mu.LockContext(ctx); err != nil {
		return err
	}
	defer route.mu.Unlock()
	if guard != nil {
		if err = guard(); err != nil {
			return err
		}
	}
	load := r.peekRouteLocked
	recovering := route.pending != nil
	if recovering {
		load = r.recoverRouteLocked
	}
	base, err := load(route)
	if err != nil {
		return err
	}
	if len(base.bindings) != 0 {
		var commit func(func() error) error
		if guard != nil {
			commit = func(mutate func() error) error {
				if guardErr := guard(); guardErr != nil {
					return guardErr
				}
				return mutate()
			}
		}
		_, err = r.persistRouteLocked(route, nil, commit)
		return err
	}
	if !recovering && route.abandonedStage {
		// Retry stage cleanup separately from durable retirement. Stages
		// are not authority evidence; a failed cleanup keeps the slot pinned.
		_ = r.removeAuthorityStageLocked(route, authorityRouteDir+"/"+route.name+".tmp")
	}
	return nil
}

// Matches checks durable membership without issuing identity. A cold route is
// read on demand; admission hot paths use Bound under their existing fences.
func (r *AuthorityResolver) Matches(pluginID, connectionID, provider, resourceType, authority string) bool {
	if r == nil || authority == "" {
		return false
	}
	snapshot := r.snapshot(pluginID, connectionID)
	if snapshot == nil {
		route, err := r.route(context.Background(), authorityConnection{pluginID, connectionID})
		if err != nil {
			return false
		}
		defer r.releaseRoute(route)
		route.mu.Lock()
		snapshot, err = r.peekRouteLocked(route)
		route.mu.Unlock()
		if err != nil {
			return false
		}
	}
	return snapshot.bindings[authorityType{provider, resourceType}].Authority == authority
}
