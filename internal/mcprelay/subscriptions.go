package mcprelay

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// This file lets a client subscribe to a resource and tells it, with no content, that the resource changed. A subscription is
// not a read: the notification names a URI, the client reads again and is admitted again. What the relay promises about
// who is told is kept in three places: a subscription is admitted as a read of the URI is ([Relay.subscribeResource]);
// a change of the policy or of the lists ends the subscriptions that a read of their URI would no longer be admitted for
// ([subscriptions.revalidate]); and a notification leaves only to a session that holds a live subscription to its URI while the
// policy still admits the URI ([Relay.gateResourceUpdates]).

// resourceUpdatedMethod is the notification that tells a session that a resource it subscribed to changed.
const resourceUpdatedMethod = "notifications/resources/updated"

// resourceUpdateInterval is the least time between two notifications about one resource, whatever the number of sessions that
// subscribed to it and of the changes that it made: what the sessions can learn of when it changed is the grid of this
// interval, and a resource that floods is told once for each.
const resourceUpdateInterval = time.Second

// What the relay holds of subscriptions. A subscription is a session and a URI: sessions that hold the same URI share its
// watch. The numbers are what a client that watches a page of resources needs, and what keeps the memory and the watches of
// the providers that a client can make the relay hold within a bound.
const (
	maxSessionSubscriptions = 64
	maxSubscriptions        = 1024
	maxSubscribedURIBytes   = 2 << 10
)

// What a client is told when its subscription is refused for a reason that is not the policy. They are fixed sentences.
const (
	subscribeUnwatchableSentence = "this resource cannot be watched"
	subscribeLimitSentence       = "too many subscriptions"
	subscribeURITooLongSentence  = "the resource URI is too long"
)

// errSubscriptionLimit says that a session, or the relay, holds as many subscriptions as it may.
var errSubscriptionLimit = errors.New("subscription limit reached")

// ResourceWatcher is a [ResourceProvider] whose resources change while a client holds them. The relay tells clients that they can
// subscribe only when a provider is one, and refuses a subscription to a resource of a provider that is not.
type ResourceWatcher interface {
	// Watch says to the relay, by calling updated, that the resource at uri changed. uri is one that Resources matches, and
	// that the policy lets an agent be told of. The relay calls Watch when the first session subscribes to uri, and the function
	// that Watch answers once, when the last session is gone, when the policy no longer lets an agent be told of the resource,
	// or when the relay stops. updated never blocks and may be called from any goroutine, at any rate and from inside Watch:
	// the relay tells the sessions once for the changes of an interval. A call that comes after cancel is ignored.
	//
	// Watch is called with no lock of the relay held and within a deadline. One that panics, or does not return in time, is told
	// to the client as content that is unavailable, and the watch that a late return starts is cancelled at once.
	Watch(uri string, updated func()) (cancel func())
}

// watchFunc starts the watch of a provider for a URI, calling updated for each change.
type watchFunc func(ctx context.Context, updated func()) (cancel func(), err error)

// watchedURI is what the relay holds for one URI that a session subscribed to.
type watchedURI struct {
	uri string
	// sessions are the sessions that hold a subscription to the URI.
	sessions map[*mcp.ServerSession]struct{}
	// ready is closed once the watch of the first session has started or failed; a session that joined meanwhile waits for it.
	ready chan struct{}
	// cancel stops the provider's watch, once it has started and until the entry ends.
	cancel func()
	// failure is why the watch did not start.
	failure error
	// ended says that the entry is gone from the table: every call that finds it does nothing.
	ended bool
	// The notification: when the last was sent, whether one was, whether a change waits for the interval to end, and the timer
	// that ends the wait. A send that runs is the only one for the URI, and one more is owed to it when a change came meanwhile.
	sent    bool
	at      time.Time
	pending bool
	stop    func() bool
	sending bool
	owed    bool
}

// sessionWatches are the URIs that one session holds a subscription to, and the registration that ends them with the session.
type sessionWatches struct {
	uris map[string]struct{}
	// stop takes the registration back when the last of the subscriptions is given up.
	stop func() bool
}

// subscriptions is the relay's table of subscriptions. Its lock is a leaf of the relay's locks: the sweep of the policy takes it
// with the relay's held, and nothing takes the relay's while it is held. No call of a provider, of the server or of a callback of
// the clock runs under it: a watch is started from a goroutine that the request that asks for it waits on, and a watch is stopped
// from a goroutine of its own, as each send is.
type subscriptions struct {
	clock Clock
	// notify tells the sessions that hold uri that it changed. It is the relay's server, and it is never called under mu.
	notify func(uri string)
	// fault says what a provider's function that panicked was: a class and a Go type for the log, never its text.
	fault func(err error)

	mu        sync.Mutex
	closed    bool
	total     int
	byURI     map[string]*watchedURI
	bySession map[*mcp.ServerSession]*sessionWatches

	// sends counts the goroutines that tell the sessions, which the relay waits for when it stops. cancelling counts the ones that
	// stop a provider's watch: the relay does not wait on a provider's code.
	sends      sync.WaitGroup
	cancelling sync.WaitGroup
}

func newSubscriptions(clock Clock, notify func(uri string), fault func(err error)) *subscriptions {
	return &subscriptions{
		clock: clock, notify: notify, fault: fault,
		mu: sync.Mutex{}, closed: false, total: 0,
		byURI:     map[string]*watchedURI{},
		bySession: map[*mcp.ServerSession]*sessionWatches{},
		sends:     sync.WaitGroup{}, cancelling: sync.WaitGroup{},
	}
}

// subscribe records that session holds a subscription to uri and, for the first session to hold one, starts the provider's watch
// with watch. owner is the authority's session for it: its end gives the subscription up. It answers whether the session held none
// before. It is the caller's to give the subscription up when the call that made it does not complete (see [subscriptions.leave]).
// A subscription that cannot be held is not recorded.
func (s *subscriptions) subscribe(ctx context.Context, session *mcp.ServerSession, owner *authoritySession, uri string, watch watchFunc) (bool, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false, errAuthority
	}
	held := s.bySession[session]
	if held != nil {
		if _, again := held.uris[uri]; again {
			s.mu.Unlock()
			return false, nil
		}
	}
	if s.total >= maxSubscriptions || (held != nil && len(held.uris) >= maxSessionSubscriptions) {
		s.mu.Unlock()
		return false, errSubscriptionLimit
	}
	e := s.byURI[uri]
	starter := e == nil
	if starter {
		e = new(watchedURI)
		e.uri, e.sessions, e.ready = uri, map[*mcp.ServerSession]struct{}{}, make(chan struct{})
		s.byURI[uri] = e
	}
	if held == nil {
		held = &sessionWatches{uris: map[string]struct{}{}, stop: nil}
		held.stop = context.AfterFunc(owner.ctx, func() { s.endSession(session) })
		s.bySession[session] = held
	}
	held.uris[uri] = struct{}{}
	e.sessions[session] = struct{}{}
	s.total++
	s.mu.Unlock()
	if starter {
		return true, s.start(ctx, e, watch)
	}
	return true, s.join(ctx, session, e)
}

// start runs the watch of the first session of an entry. The sessions that joined while it ran get its outcome.
func (s *subscriptions) start(ctx context.Context, e *watchedURI, watch watchFunc) error {
	cancel, err := watch(ctx, func() { s.updated(e) })
	s.mu.Lock()
	defer s.mu.Unlock()
	defer close(e.ready)
	switch {
	case err != nil:
		e.failure = err
		s.endEntryLocked(e)
		s.release(cancel)
		return err
	case e.ended:
		// The entry ended while the watch started: the policy, the end of every session that held it, or the stop of the relay.
		s.release(cancel)
		return errAuthority
	}
	e.cancel = cancel
	return nil
}

// join waits for the watch that another session started, and gives up what it recorded if it does not complete.
func (s *subscriptions) join(ctx context.Context, session *mcp.ServerSession, e *watchedURI) error {
	select {
	case <-e.ready:
	case <-ctx.Done():
		s.leave(session, e.uri)
		return context.Cause(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case e.failure != nil:
		return e.failure
	case e.ended:
		return errAuthority
	}
	return nil
}

// leave gives up the subscription of session to uri, if it holds one, and ends the watch when it was the last. It never
// refuses and tells nothing: giving up what a session holds is always allowed.
func (s *subscriptions) leave(session *mcp.ServerSession, uri string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.release(s.leaveLocked(session, uri))
}

func (s *subscriptions) leaveLocked(session *mcp.ServerSession, uri string) func() {
	if !s.forgetLocked(session, uri) {
		return nil
	}
	e := s.byURI[uri]
	if e == nil {
		return nil
	}
	delete(e.sessions, session)
	if len(e.sessions) > 0 {
		return nil
	}
	return s.endEntryLocked(e)
}

// forgetLocked takes the subscription of session to uri out of the account of the session, and says whether it held one.
func (s *subscriptions) forgetLocked(session *mcp.ServerSession, uri string) bool {
	held := s.bySession[session]
	if held == nil {
		return false
	}
	if _, subscribed := held.uris[uri]; !subscribed {
		return false
	}
	delete(held.uris, uri)
	s.total--
	if len(held.uris) == 0 {
		held.stop()
		delete(s.bySession, session)
	}
	return true
}

// endEntryLocked ends an entry: no timer, no send that is not already started, no session. It answers the function that stops the
// provider's watch, for the caller to hand to [subscriptions.release]. A watch that is still starting is stopped by the call that
// starts it.
func (s *subscriptions) endEntryLocked(e *watchedURI) func() {
	if e.ended {
		return nil
	}
	e.ended, e.pending = true, false
	if e.stop != nil {
		e.stop()
		e.stop = nil
	}
	if s.byURI[e.uri] == e {
		delete(s.byURI, e.uri)
	}
	for session := range e.sessions {
		s.forgetLocked(session, e.uri)
	}
	e.sessions = nil
	cancel := e.cancel
	e.cancel = nil
	return cancel
}

// endSession gives up every subscription of a session whose life ended.
func (s *subscriptions) endSession(session *mcp.ServerSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if held := s.bySession[session]; held != nil {
		for uri := range held.uris {
			s.release(s.leaveLocked(session, uri))
		}
	}
}

// revalidate ends the subscriptions that a read of their URI would no longer be admitted for, under the lists and the policy that
// the caller holds (the relay's lock): the plugin of a resource was switched off, or the provider no longer serves the URI. A
// session whose subscription ended is not told; it subscribes again when it is admitted again.
func (s *subscriptions) revalidate(lists *providerLists, cfg *Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.byURI {
		if !lists.admits(e.uri, cfg) {
			s.release(s.endEntryLocked(e))
		}
	}
}

// close ends every subscription and every watch, and waits for the sends that run. It does not wait for a provider's code: a
// watch that does not stop is the provider's, and holds nothing of the relay's.
func (s *subscriptions) close() {
	s.mu.Lock()
	s.closed = true
	for _, e := range s.byURI {
		s.release(s.endEntryLocked(e))
	}
	s.mu.Unlock()
	s.sends.Wait()
}

// release stops the watch of a provider from a goroutine of its own, with the table's lock held: the caller may hold the relay's
// lock as well, and the provider's function may wait for a lock of its own. The count is made under the lock so that whoever
// sees the entry gone sees the stop owed.
func (s *subscriptions) release(cancel func()) {
	if cancel == nil {
		return
	}
	s.cancelling.Add(1)
	go func() {
		defer s.cancelling.Done()
		if _, err := guarded(func() bool { cancel(); return true }); err != nil {
			s.fault(err)
		}
	}()
}

// live says whether session holds a subscription to uri.
func (s *subscriptions) live(session *mcp.ServerSession, uri string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byURI[uri]
	if e == nil {
		return false
	}
	_, subscribed := e.sessions[session]
	return subscribed
}

// updated is what the watch of an entry calls when the resource changed. It never waits and calls nothing of the provider's. The
// first change after a quiet interval is told at once; one inside an interval arms the timer for what is left of it, and the
// changes that come while it is armed are that one.
func (s *subscriptions) updated(e *watchedURI) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.ended || e.pending {
		return
	}
	now := s.clock.Now()
	if e.sent {
		if wait := resourceUpdateInterval - now.Sub(e.at); wait > 0 {
			e.pending = true
			e.stop = s.clock.AfterFunc(wait, func() { s.due(e) })
			return
		}
	}
	s.sendLocked(e, now)
}

// due is what the timer of an entry runs when the interval ended: it tells the change that waited.
func (s *subscriptions) due(e *watchedURI) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.ended || !e.pending {
		return
	}
	e.pending, e.stop = false, nil
	s.sendLocked(e, s.clock.Now())
}

// sendLocked starts the send of an entry on a goroutine of its own, or owes one to the send that runs: a client that does not
// read holds up the sends for its URIs and no others.
func (s *subscriptions) sendLocked(e *watchedURI, now time.Time) {
	e.sent, e.at = true, now
	if e.sending {
		e.owed = true
		return
	}
	e.sending = true
	s.sends.Add(1)
	go s.deliver(e)
}

// deliver tells the sessions of an entry, and again for what changed while it did.
func (s *subscriptions) deliver(e *watchedURI) {
	defer s.sends.Done()
	for {
		s.notify(e.uri)
		s.mu.Lock()
		more := e.owed && !e.ended
		e.owed, e.sending = false, more
		s.mu.Unlock()
		if !more {
			return
		}
	}
}

// admits says whether an agent may be told of the resource at uri: an entry of the lists serves it, and the content of the plugin
// of every entry that can match it is on, which is what [Authority.BindRead] holds a read to (see [providerLists.pluginsOf]). It
// holds nothing of the call that asked, so that the policy of now decides.
func (l *providerLists) admits(uri string, cfg *Config) bool {
	listed := false
	if plugin, ok := l.exact[uri]; ok {
		if !cfg.contentOn(plugin) {
			return false
		}
		listed = true
	}
	for _, item := range l.templates {
		if matchesPattern(item.pattern, uri) {
			if !cfg.contentOn(item.spec.Plugin) {
				return false
			}
			listed = true
		}
	}
	return listed
}

// serving is the entry that the server holds for a read of uri: the resource of that URI, else the first template that can stand
// for it, in the relay's reading of a template (see [matchesPattern]). It is what the SDK routes a read to, so that a
// subscription and a read of a URI that the policy keeps from agents are told and audited alike: the server holds no entry for
// it. All the entries that can match a URI are of one area, which one provider owns. Only the relay's lock reaches it.
func (s *surface) serving(uri string) (listedResource, bool) {
	if held, ok := s.resources[uri]; ok {
		return held.entry, true
	}
	for _, held := range s.templates {
		if matchesPattern(held.entry.pattern, uri) {
			return held.entry, true
		}
	}
	var none listedResource
	return none, false
}

// servedBy is the entry that the server holds for uri, and the plugins of every entry of the lists that can match it, which a
// read of it is held to (see [Authority.BindRead]).
func (r *Relay) servedBy(uri string) (listedResource, []string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.surface.serving(uri)
	if !ok {
		return item, nil, false
	}
	return item, r.lists.pluginsOf(uri), true
}

// mayBeToldOf says whether the policy of now lets an agent be told of the resource at uri.
func (r *Relay) mayBeToldOf(uri string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lists.admits(uri, &r.cfg)
}

// watching says whether a registered resource provider can watch its resources.
func (r *Relay) watching() bool {
	for _, provider := range r.resourceProviders {
		if _, ok := provider.(ResourceWatcher); ok {
			return true
		}
	}
	return false
}

// wireSubscriptions makes the server hold back what is not for a session. It runs once, while New builds the relay.
func (r *Relay) wireSubscriptions() {
	if r.watching() {
		r.server.AddSendingMiddleware(r.gateResourceUpdates())
	}
}

// gateResourceUpdates lets a notification that a resource changed leave only to a session that holds a live subscription to
// its URI while the policy lets an agent be told of the resource. The server keeps its own list of the sessions that
// subscribed and sends to all of them: this is the last place that decides, so that a session whose subscription ended
// (its plugin was switched off, its provider stopped serving the URI) is not told when another session subscribes to the same
// URI later.
func (r *Relay) gateResourceUpdates() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != resourceUpdatedMethod {
				return next(ctx, method, req)
			}
			session, isSession := req.GetSession().(*mcp.ServerSession)
			params, isUpdate := req.GetParams().(*mcp.ResourceUpdatedNotificationParams)
			if !isSession || !isUpdate || !r.subs.live(session, params.URI) || !r.mayBeToldOf(params.URI) {
				return nil, nil
			}
			return next(ctx, method, req)
		}
	}
}

// sendResourceUpdated tells the sessions that subscribed to uri that it changed: the notification names the URI and holds nothing
// else.
func (r *Relay) sendResourceUpdated(uri string) {
	params := new(mcp.ResourceUpdatedNotificationParams)
	params.URI = uri
	_ = r.server.ResourceUpdated(r.lifecycleCtx, params)
}

// startWatch calls the watch of a provider within the deadline of ctx. Watch has no context to honour, so the wait for it is
// what ends: a watch that returns after that is cancelled as it comes.
func startWatch(ctx context.Context, watcher ResourceWatcher, uri string, updated func()) (func(), error) {
	type started struct {
		cancel func()
		err    error
	}
	done := make(chan started, 1)
	go func() {
		cancel, err := guarded(func() func() { return watcher.Watch(uri, updated) })
		done <- started{cancel: cancel, err: err}
	}()
	select {
	case result := <-done:
		return result.cancel, result.err
	case <-ctx.Done():
		go func() {
			if result := <-done; result.cancel != nil {
				_, _ = guarded(func() bool { result.cancel(); return true })
			}
		}()
		return nil, context.Cause(ctx)
	}
}

// subscribeResource is what the server runs for a request to subscribe to a resource. The subscription is a bound read of the
// URI, admitted and audited as a read of it is: the content of the plugin of every entry that can match the URI must be on, and
// a URI that the policy keeps from agents is told as the SDK tells a URI that no resource has.
func (r *Relay) subscribeResource(requestCtx context.Context, req *mcp.SubscribeRequest) error {
	uri := req.Params.URI
	target := readTarget{operation: ResourcesSubscribe, subject: unknownSubject, plugin: "", also: nil}
	var watcher ResourceWatcher
	var listed bool
	if len(uri) <= maxSubscribedURIBytes {
		var item listedResource
		item, target.also, listed = r.servedBy(uri)
		if listed {
			target.subject, target.plugin = string(item.spec.Area), item.spec.Plugin
			watcher, _ = r.resourceProviders[item.provider].(ResourceWatcher)
		}
	}
	added := false
	err := r.serveRead(requestCtx, req.Session, target, func(ctx context.Context, _ BoundRead) error {
		session, ok := ctx.Value(authoritySessionKey{}).(*authoritySession)
		switch {
		case !ok:
			return errAuthority
		case len(uri) > maxSubscribedURIBytes:
			return invalidParams(subscribeURITooLongSentence)
		case !listed:
			return ErrNotFound
		case watcher == nil:
			return invalidParams(subscribeUnwatchableSentence)
		}
		var subscribeErr error
		added, subscribeErr = r.subs.subscribe(ctx, req.Session, session, uri, func(watchCtx context.Context, updated func()) (func(), error) {
			return startWatch(watchCtx, watcher, uri, updated)
		})
		if errors.Is(subscribeErr, errSubscriptionLimit) {
			return invalidParams(subscribeLimitSentence)
		}
		return subscribeErr
	})
	if err != nil && added {
		r.subs.leave(req.Session, uri) // The read did not complete: the client was told so and holds nothing.
	}
	if errors.Is(err, ErrNotFound) {
		return mcp.ResourceNotFoundError(uri)
	}
	return err
}

// unsubscribeResource is what the server runs for a request to give a subscription up. What a session holds is given up first and
// whatever follows, because the server runs this when a stream that held subscriptions ends, with a context that is done. The
// request is admitted and audited as the others are, and it is told nothing of a URI that the policy keeps from agents: giving up
// what the session does not hold is not an error.
func (r *Relay) unsubscribeResource(requestCtx context.Context, req *mcp.UnsubscribeRequest) error {
	uri := req.Params.URI
	r.subs.leave(req.Session, uri)
	target := readTarget{operation: ResourcesUnsubscribe, subject: unknownSubject, plugin: "", also: nil}
	if len(uri) <= maxSubscribedURIBytes {
		if item, also, listed := r.servedBy(uri); listed {
			target.subject, target.plugin, target.also = string(item.spec.Area), item.spec.Plugin, also
		}
	}
	err := r.serveRead(requestCtx, req.Session, target, func(context.Context, BoundRead) error { return nil })
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
