package evidence

import (
	"context"
	"errors"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
)

var (
	ErrInvalidBinding = errors.New("invalid evidence approval")
	ErrBindingLimit   = errors.New("evidence approval limit reached")
	errRevoked        = errors.New("evidence approval retired")
)

type grantKey struct {
	principal invocation.Principal
	route     Route
}

type grant struct {
	key       grantKey
	binding   Binding
	stop      [4]func() bool
	dropEpoch func()
	retired   State // guarded by Service.mu
}

type readCall struct {
	grant  *grant
	prior  *continuation
	ctx    context.Context
	cancel context.CancelCauseFunc
	stop   context.CancelFunc
	lives  [2]context.Context // guarded by Service.mu; owner, then adapter
}

type Service struct {
	options Options

	mu      sync.Mutex
	grants  map[grantKey]*grant
	active  map[invocation.Principal]*readCall
	cursors map[string]*continuation
	order   uint64
}

func NewService(options Options) *Service {
	s := &Service{
		options: options,
		mu:      sync.Mutex{},
		grants:  make(map[grantKey]*grant),
		active:  make(map[invocation.Principal]*readCall),
		cursors: make(map[string]*continuation),
		order:   0,
	}
	if options.Realm != nil {
		options.Realm.OnScopeRetire(func(_ invocation.WindowIdentity, scope *invocation.Scope) {
			if scope != nil {
				s.retire(func(g *grant) bool { return g.key.principal == scope.Principal() })
			}
		})
	}
	return s
}

// Bind records an explicit native approval for a current window principal. It
// is not a renderer method and does not discover any remote data. Replacement
// retires the old grant even when all the visible approval fields are equal.
func (s *Service) Bind(principal invocation.Principal, b Binding) error {
	if principal.Origin() != invocation.TrustedUI || principal.Owner() == "" || !validBinding(b) {
		return ErrInvalidBinding
	}
	b = cloneBinding(b)
	key := grantKey{principal: principal, route: b.Route}
	var notify func()
	s.mu.Lock()
	if b.lifeRetired() || s.options.Epochs == nil {
		s.mu.Unlock()
		return ErrInvalidBinding
	}
	prior := s.grants[key]
	if prior == nil && len(s.grants) >= maxGrants {
		s.mu.Unlock()
		return ErrBindingLimit
	}
	dropEpoch, ok := s.options.Epochs.hold(b.Route, b.Epoch)
	if !ok {
		s.mu.Unlock()
		return ErrInvalidBinding
	}
	if b.lifeRetired() {
		dropEpoch()
		s.mu.Unlock()
		return ErrInvalidBinding
	}
	if prior != nil {
		notify = s.retireLocked(prior)
	}
	g := &grant{key: key, binding: b, stop: [4]func() bool{}, dropEpoch: dropEpoch, retired: ""}
	s.grants[key] = g
	for i, life := range [...]context.Context{b.Epoch.Context(), b.OwnerLife, b.ProviderLife, b.ViewLife} {
		if life != nil {
			g.stop[i] = context.AfterFunc(life, func() { s.retireGrant(g) })
		}
	}
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
	return nil
}

func (s *Service) Revoke(principal invocation.Principal, route Route) {
	s.revokeView(principal, route, "")
}

// RevokeView retires only this view's current grant. A stale close cannot
// invalidate a replacement approval.
func (s *Service) RevokeView(principal invocation.Principal, route Route, viewID string) {
	if viewID != "" {
		s.revokeView(principal, route, viewID)
	}
}

func (s *Service) revokeView(principal invocation.Principal, route Route, viewID string) {
	var notify func()
	s.mu.Lock()
	if g := s.grants[grantKey{principal: principal, route: route}]; g != nil && (viewID == "" || viewID == g.binding.ViewID) {
		notify = s.retireLocked(g)
	}
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// RevokeRoute retires approvals and in-flight calls for this owner connection.
func (s *Service) RevokeRoute(route Route) {
	s.retire(func(g *grant) bool { return g.key.route == route })
}

// RevokeProvider fences owner and adapter unload, including a same-build reload.
func (s *Service) RevokeProvider(pluginID string) {
	s.retire(func(g *grant) bool {
		return g.key.route.PluginID == pluginID || g.binding.ProviderID == pluginID
	})
}

func (s *Service) retire(match func(*grant) bool) {
	var notifications []func()
	s.mu.Lock()
	for _, g := range s.grants {
		if match(g) {
			if notify := s.retireLocked(g); notify != nil {
				notifications = append(notifications, notify)
			}
		}
	}
	s.mu.Unlock()
	for _, notify := range notifications {
		notify()
	}
}

func (s *Service) retireGrant(g *grant) {
	var notify func()
	s.mu.Lock()
	if s.grants[g.key] == g {
		notify = s.retireLocked(g)
	}
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
}

func (s *Service) retireLocked(g *grant) func() {
	// Releasing the grant can end an otherwise current epoch's last hold.
	// Capture the retirement reason before relinquishing it.
	g.retired = StateRevoked
	if !g.binding.Epoch.Current() {
		g.retired = StateResetRequired
	}
	delete(s.grants, g.key)
	for _, stop := range g.stop {
		if stop != nil {
			stop()
		}
	}
	if c := s.active[g.key.principal]; c != nil && c.grant == g {
		c.cancel(errRevoked)
	}
	for token, cursor := range s.cursors {
		if cursor.grant == g {
			s.dropCursorLocked(token, cursor)
		}
	}
	g.dropEpoch()
	return g.binding.OnRetire
}

func stateResult(state State) Result { return Result{State: state, Page: nil} }

// Read returns one owned page. A stalled provider cannot delay cancellation at
// the caller or create replacement workers. Its reservation remains charged
// until the provider returns and its acquired lease is released.
func (s *Service) Read(ctx context.Context, r Request) Result {
	if ctx == nil || s.options.Realm == nil || s.options.Boundary == nil || s.options.ResolveOwner == nil || s.options.ResolveProvider == nil {
		return stateResult(StateUnavailable)
	}
	mode, state := checkRequest(r)
	if state != StateOK {
		return stateResult(state)
	}
	window, _ := ctx.Value(application.WindowKey).(application.Window)
	scope, err := s.options.Realm.AdmitWindow(window)
	if errors.Is(err, invocation.ErrWindowLimit) {
		return stateResult(StateResourceLimit)
	}
	if err != nil {
		return stateResult(StateForbidden)
	}
	if stop := ctx.Err(); stop != nil {
		return stateResult(rpcState(stop))
	}
	target := invocationTarget(r, mode)
	ctx, err = s.options.Boundary.Admit(scope.Context(ctx), ReadOperation, target)
	if err != nil {
		if stop := ctx.Err(); stop != nil {
			return stateResult(rpcState(stop))
		}
		return stateResult(StateForbidden)
	}
	request, ok := invocation.FromContext(ctx)
	if !ok || request.Principal() != scope.Principal() || request.Principal().Origin() != invocation.TrustedUI || !request.OwnedBy(ctx) {
		return stateResult(StateForbidden)
	}

	c, state := s.reserve(ctx, request.Principal(), r, mode)
	if state != StateOK {
		return stateResult(state)
	}
	r = cloneRequest(r)
	reply := make(chan readOutcome)
	go func() {
		var proof readProof
		proof.service, proof.call, proof.request = s, c, request
		proof.window, proof.scope, proof.target = window, scope, target
		out := proof.checkDelivery(proof.read(r, mode))
		if proof.owner.Release != nil {
			proof.owner.Release()
		}
		out.proof = &proof
		select {
		case reply <- out:
		case <-c.ctx.Done():
			proof.finish()
		}
	}()
	select {
	case <-c.ctx.Done():
		state = s.stopped(c)
		if state == StateRevoked {
			s.retireGrant(c.grant)
		}
		return stateResult(state)
	case out := <-reply:
		defer out.proof.finish()
		return s.disclose(out)
	}
}

func (s *Service) reserve(ctx context.Context, p invocation.Principal, r Request, mode audit.Mode) (*readCall, State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.grants[grantKey{principal: p, route: r.Route}]
	var cursor *continuation
	if r.Cursor != "" {
		cursor = s.cursors[r.Cursor]
		if cursor == nil || cursor.grant != g {
			return nil, StateResetRequired
		}
	}
	if g == nil {
		return nil, StateNotConfigured
	}
	if !g.binding.Epoch.Current() {
		return nil, StateResetRequired
	}
	if g.binding.ViewID != r.ViewID || g.binding.lifeRetired() {
		return nil, StateRevoked
	}
	if state := g.binding.accepts(r, mode); state != StateOK {
		return nil, state
	}
	if len(s.active) == maxReads || s.active[p] != nil {
		return nil, StateResourceLimit
	}
	deadline, stop := context.WithTimeout(ctx, readTimeout)
	ctx, cancel := context.WithCancelCause(deadline)
	c := &readCall{grant: g, prior: cursor, ctx: ctx, cancel: cancel, stop: stop, lives: [2]context.Context{}}
	s.active[p] = c
	return c, StateOK
}

func (s *Service) finish(c *readCall) {
	c.stop()
	c.cancel(nil)
	s.mu.Lock()
	delete(s.active, c.grant.key.principal)
	s.mu.Unlock()
}

func (s *Service) stopped(c *readCall) State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stoppedLocked(c)
}

func (s *Service) stoppedLocked(c *readCall) State {
	if c.grant.retired != "" {
		return c.grant.retired
	}
	b := &c.grant.binding
	if !b.Epoch.Current() {
		return StateResetRequired
	}
	if errors.Is(context.Cause(c.ctx), errRevoked) {
		return StateRevoked
	}
	if b.lifeRetired() {
		return StateRevoked
	}
	for _, life := range c.lives {
		if life != nil && life.Err() != nil {
			return StateRevoked
		}
	}
	if errors.Is(c.ctx.Err(), context.DeadlineExceeded) {
		return StateTimeout
	}
	if c.ctx.Err() != nil {
		return StateCanceled
	}
	return StateOK
}

func (b *Binding) lifeRetired() bool {
	for _, life := range [...]context.Context{b.OwnerLife, b.ProviderLife, b.ViewLife} {
		if life != nil && life.Err() != nil {
			return true
		}
	}
	return false
}

// Release drops an owned continuation without invoking either plugin. Window
// retirement, grant changes, lifecycle retirement and expiry also release it.
func (s *Service) Release(ctx context.Context, token string) {
	if ctx == nil || s.options.Realm == nil || !validToken(token) {
		return
	}
	window, _ := ctx.Value(application.WindowKey).(application.Window)
	scope := s.options.Realm.ScopeForWindow(window)
	if scope == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cursors[token]
	if c != nil && c.grant.key.principal == scope.Principal() {
		s.dropCursorLocked(token, c)
	}
}
