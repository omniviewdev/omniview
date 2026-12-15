package mcprelay

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// This file lets a client subscribe to a resource and tells it, with no content, that the resource changed. A subscription is
// not a read: the notification names a URI, the client reads again and is admitted again. What the relay promises about who is
// told is kept in four places:
//
//   - a subscription is admitted as a read of the URI is, and the admission and the record of the subscription are one step under
//     the relay's lock ([Relay.holdSubscription]), so that what the lists or the policy changed meanwhile is not missed;
//   - a change of the policy or of the lists ends the subscriptions that a read of their URI would no longer be admitted for, or
//     that another entry now serves ([subscriptions.revalidate]);
//   - every subscription is its own: its own watch of the provider, its own record of what it was told and when, its own window
//     (see [subscription]), so that what a session is told, and when, depends on what it subscribed to and on nothing that another
//     session did or was told;
//   - a notification leaves only for the subscription that is sending, to its own session, while the policy of that moment lets an
//     agent be told of the resource, all decided in one step under the relay's lock ([Relay.gateResourceUpdates]).

const (
	// resourceUpdatedMethod is the notification that tells a session that a resource it subscribed to changed.
	resourceUpdatedMethod = "notifications/resources/updated"
	// subscriptionsAckMethod is what the server sends once it holds the subscriptions that a subscriptions/listen asked for.
	subscriptionsAckMethod = "notifications/subscriptions/acknowledged"
	subscribeMethod        = "resources/subscribe"
	listenMethod           = "subscriptions/listen"
)

// resourceUpdateInterval is the least time between two notifications that tell one subscription that its resource changed.
const resourceUpdateInterval = time.Second

// What the relay holds of subscriptions. A subscription is a session and a URI. A session holds at most maxSessionSubscriptions;
// the relay holds at most maxSubscriptions; and once it holds maxSubscriptions-reservedSubscriptions, a session that holds
// fairShareSubscriptions or more is told that there are too many: the last reservedSubscriptions are for sessions that hold few,
// so that a client that opens many sessions cannot take them all (it can take what the others leave: the sessions of one bearer
// are not told apart). maxProviderCalls bounds the goroutines that run a provider's code for the table at one time.
const (
	maxSessionSubscriptions = 64
	maxSubscriptions        = 1024
	fairShareSubscriptions  = 8
	reservedSubscriptions   = 256
	maxSubscribedURIBytes   = 2 << 10
	maxProviderCalls        = 128
)

// What a client is told when its subscription is refused for a reason that is not the policy. They are fixed sentences.
const (
	subscribeUnwatchableSentence = "this resource cannot be watched"
	subscribeLimitSentence       = "too many subscriptions"
	subscribeURITooLongSentence  = "the resource URI is too long"
)

// The server keeps its list of subscriptions under the URI that a client subscribed to, and forgets it only when the client
// unsubscribes, and not when its session ends: a client that subscribes to URIs it makes up, and leaves, would make the list grow
// without end. The relay therefore gives the server a key of its own for each subscription, from a set that is as large as the
// subscriptions it allows and that it reuses, and puts the client's URI back in the notification.
const (
	subscriptionKeyPrefix = "omniview-subscription/"
	// noSubscriptionKey is what an unsubscribe names when the session holds no subscription for the URI: a key that nothing is under.
	noSubscriptionKey = subscriptionKeyPrefix + "none"
)

// errSubscriptionLimit says that a session, or the relay, holds as many subscriptions as it may.
var errSubscriptionLimit = errors.New("subscription limit reached")

// ResourceWatcher is a [ResourceProvider] whose resources change while a client holds them. The relay tells clients that they can
// subscribe only when a provider is one, and refuses a subscription to a resource of a provider that is not.
type ResourceWatcher interface {
	// Watch says to the relay, by calling updated, that the resource at uri changed after the call. uri is one that Resources
	// matches and that the policy lets an agent be told of. The relay calls Watch for each subscription, never for one on behalf
	// of another, so that what a session is told, and when, cannot show that another session subscribed. It calls the function that
	// Watch answers once, when the subscription ends: the session unsubscribes or ends, the policy no longer lets an agent be told
	// of the resource, the provider no longer serves it, or the relay stops. updated never blocks and may be called from any
	// goroutine, at any rate and from inside Watch: a change that it reports before Watch has returned is told once the server holds
	// the subscription, and the changes of an interval are told once. A call that comes after cancel is ignored.
	//
	// Watch is called with no lock of the relay held and within a deadline. One that panics, or does not return in time, is told to
	// the client as content that is unavailable, and the watch that a late return starts is cancelled at once. The relay allows a
	// bounded number of calls of the provider's watch functions to be outstanding: one more is refused as content that is
	// unavailable.
	Watch(uri string, updated func()) (cancel func())
}

// source says which entry of which provider serves a URI. A subscription holds the one that served its URI when it was admitted,
// and ends when another entry serves it: the watch of the first is not a watch of what the second serves.
type source struct {
	provider int
	entry    string
	plugin   string
}

func sourceOf(item listedResource) source {
	return source{provider: item.provider, entry: item.spec.URI + item.spec.URITemplate, plugin: item.spec.Plugin}
}

// subscription is the subscription of one session to one URI, from the admission to the end. The mutable fields belong to the
// table's lock.
type subscription struct {
	// key is what the server calls the subscription (see subscriptionKeyPrefix); slot is the number in it.
	key  string
	slot int
	uri  string
	// session is the one that the notifications are for.
	session *mcp.ServerSession
	source  source
	// ready is closed once the watch has started or failed; a request for the same subscription that comes meanwhile waits for it.
	ready chan struct{}
	// cancel stops the provider's watch, once it started and until the subscription ends.
	cancel func()
	// failure is why the watch did not start.
	failure error
	// ended says that the subscription is gone from the table: everything that finds it does nothing.
	ended bool
	// committed says that the watch started. established says that the server holds the subscription: until then nothing is told,
	// because the server would tell no one, and what the watch reports meanwhile waits.
	committed, established bool
	// The notification: whether a change waits to be told, whether one was ever told and when, the timer that ends the wait for
	// the interval, and whether a send runs. A send is for this subscription alone and a subscription has one at a time.
	owed, sent, sending bool
	at                  time.Time
	stop                func() bool
}

// sessionWatches are the subscriptions of one session, and the registration that ends them with the session.
type sessionWatches struct {
	subs map[string]*subscription
	// stop takes the registration back when the last of the subscriptions is given up.
	stop func() bool
}

// subscriptions is the relay's table of subscriptions. Its lock is a leaf of the relay's locks: the sweep of the policy and the
// gate of the notifications take it with the relay's held, and nothing takes the relay's while it is held. No call of a provider,
// of the server or of a callback of the clock runs under it: a watch is started from a goroutine that the request that asks for it
// waits on, and a watch is stopped from a goroutine of its own, as each send is. Provider code that runs for the table is counted
// and bounded.
type subscriptions struct {
	clock Clock
	// notify tells the server to send the notification of the subscription that has this key. It is never called under mu.
	notify func(key string)
	// fault says what a provider's function that panicked was: a class and a Go type for the log, never its text.
	fault func(err error)
	// abandon says how many calls of a provider's code had not returned when the table gave up waiting for them at its close.
	abandon      func(calls int)
	closeTimeout time.Duration

	mu     sync.Mutex
	closed bool
	// total is how many subscriptions are held.
	total     int
	nextSlot  int
	free      []int
	byKey     map[string]*subscription
	bySession map[*mcp.ServerSession]*sessionWatches
	// calls is how many goroutines run a provider's code for the table: a watch that starts and a watch that stops. idle is closed
	// when there is none.
	calls int
	idle  chan struct{}

	// sends counts the goroutines that ask the server to tell a subscription, which the relay waits for when it stops.
	sends sync.WaitGroup
}

func newSubscriptions(clock Clock, notify func(key string), fault func(err error), abandon func(calls int)) *subscriptions {
	return &subscriptions{
		clock: clock, notify: notify, fault: fault, abandon: abandon, closeTimeout: shutdownTimeout,
		mu: sync.Mutex{}, closed: false, total: 0, nextSlot: 0, free: nil,
		byKey:     map[string]*subscription{},
		bySession: map[*mcp.ServerSession]*sessionWatches{},
		calls:     0, idle: nil,
		sends: sync.WaitGroup{},
	}
}

func subscriptionKey(slot int) string { return subscriptionKeyPrefix + strconv.Itoa(slot) }

// reserve records the subscription of session to uri, which src serves, or answers the one that the session holds already
// (created is then false). owner is the authority's session for it: its end gives the subscription up. A subscription that cannot
// be held is not recorded. The caller starts the watch of a new subscription ([subscriptions.start]) and waits for the start of an
// old one ([subscriptions.await]), and gives the new one up when the call that made it does not complete ([subscriptions.end]).
func (s *subscriptions) reserve(session *mcp.ServerSession, owner *authoritySession, uri string, src source) (*subscription, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, false, errAuthority
	}
	held := s.bySession[session]
	count := 0
	if held != nil {
		if again, ok := held.subs[uri]; ok {
			return again, false, nil
		}
		count = len(held.subs)
	}
	if s.total >= maxSubscriptions || count >= maxSessionSubscriptions ||
		(count >= fairShareSubscriptions && s.total >= maxSubscriptions-reservedSubscriptions) {
		return nil, false, errSubscriptionLimit
	}
	slot, ok := s.takeSlotLocked()
	if !ok {
		return nil, false, errSubscriptionLimit
	}
	sub := new(subscription)
	sub.slot, sub.key, sub.uri, sub.session, sub.source = slot, subscriptionKey(slot), uri, session, src
	sub.ready = make(chan struct{})
	if held == nil {
		held = &sessionWatches{subs: map[string]*subscription{}, stop: nil}
		held.stop = context.AfterFunc(owner.ctx, func() { s.endSession(session) })
		s.bySession[session] = held
	}
	held.subs[uri] = sub
	s.byKey[sub.key] = sub
	s.total++
	return sub, true, nil
}

func (s *subscriptions) takeSlotLocked() (int, bool) {
	if n := len(s.free); n > 0 {
		slot := s.free[n-1]
		s.free = s.free[:n-1]
		return slot, true
	}
	if s.nextSlot < maxSubscriptions {
		slot := s.nextSlot
		s.nextSlot++
		return slot, true
	}
	return 0, false
}

// watchCall is one call of a provider's Watch, which the request that asks for it waits for until its deadline.
type watchCall struct {
	result chan watchResult
	mu     sync.Mutex
	// gone says that nobody waits for the result any more.
	gone bool
}

type watchResult struct {
	cancel func()
	err    error
}

// start calls the provider's watch of a new subscription within the deadline of ctx, and answers how it went. The subscription
// is held once it returns nil. Watch has no context to honour, so it is the wait that ends: a watch that returns after that is
// stopped by the goroutine that called it. At most maxProviderCalls goroutines run a provider's code for the table at one time.
func (s *subscriptions) start(ctx context.Context, sub *subscription, watch func(updated func()) func()) error {
	s.mu.Lock()
	if sub.ended {
		// It ended before the watch could start: the policy, the end of the session, or the stop of the relay.
		s.mu.Unlock()
		return s.finish(sub, nil, errAuthority)
	}
	if s.calls >= maxProviderCalls {
		s.mu.Unlock()
		return s.finish(sub, nil, ErrUnavailable)
	}
	s.calls++
	s.mu.Unlock()
	call := &watchCall{result: make(chan watchResult, 1), mu: sync.Mutex{}, gone: false}
	go s.runWatch(call, sub, watch)
	select {
	case outcome := <-call.result:
		return s.finish(sub, outcome.cancel, outcome.err)
	case <-ctx.Done():
		call.mu.Lock()
		select {
		case outcome := <-call.result: // It returned as the wait ended.
			call.mu.Unlock()
			return s.finish(sub, outcome.cancel, outcome.err)
		default:
		}
		call.gone = true
		call.mu.Unlock()
		return s.finish(sub, nil, context.Cause(ctx))
	}
}

// runWatch is the goroutine that calls the provider's Watch. The call is over, for the count of the table, when Watch returns, and
// before the request that waits for it is told: that request finds the call counted out. A watch that returns after nobody waits
// is stopped by a call of its own, which the count holds until it returns.
func (s *subscriptions) runWatch(call *watchCall, sub *subscription, watch func(updated func()) func()) {
	cancel, err := guarded(func() func() { return watch(func() { s.updated(sub) }) })
	call.mu.Lock()
	defer call.mu.Unlock()
	s.mu.Lock()
	gone := call.gone
	if gone {
		s.release(cancel)
	}
	s.endCallLocked()
	s.mu.Unlock()
	if !gone {
		call.result <- watchResult{cancel: cancel, err: err}
	} else if err != nil {
		s.fault(err)
	}
}

// finish records how the watch of sub started, wakes whoever waits for it, and answers it.
func (s *subscriptions) finish(sub *subscription, cancel func(), err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer close(sub.ready)
	switch {
	case err != nil:
		sub.failure = err
		s.release(cancel)
		s.release(s.endLocked(sub))
		return err
	case sub.ended:
		// The subscription ended while the watch started: the policy, the end of the session, or the stop of the relay.
		s.release(cancel)
		return errAuthority
	}
	sub.cancel, sub.committed = cancel, true
	s.dispatchLocked(sub)
	return nil
}

// await waits for the watch of a subscription that another request started, and answers how it went: a request for a
// subscription that the session holds already gets the outcome of the first, whether the watch starts or not.
func (s *subscriptions) await(ctx context.Context, sub *subscription) error {
	select {
	case <-sub.ready:
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case sub.failure != nil:
		return sub.failure
	case sub.ended:
		return errAuthority
	}
	return nil
}

// established says that the server holds the subscription that has this key, for the session: what its watch reported before is
// told now.
func (s *subscriptions) established(session *mcp.ServerSession, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub := s.byKey[key]; sub != nil && sub.session == session {
		s.establishLocked(sub)
	}
}

// establishedAll says that the server holds every subscription of the session that it has acknowledged.
func (s *subscriptions) establishedAll(session *mcp.ServerSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if held := s.bySession[session]; held != nil {
		for _, sub := range held.subs {
			s.establishLocked(sub)
		}
	}
}

func (s *subscriptions) establishLocked(sub *subscription) {
	if sub.ended {
		return
	}
	sub.established = true
	s.dispatchLocked(sub)
}

// updated is what the watch of a subscription calls when the resource changed. It never waits and calls nothing of the
// provider's. The change waits to be told until the server holds the subscription; then the first is told at once, and one inside
// the interval that the last told starts waits on the timer of the subscription, with the others that come meanwhile.
func (s *subscriptions) updated(sub *subscription) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub.ended {
		return
	}
	sub.owed = true
	s.dispatchLocked(sub)
}

// due is what the timer of a subscription runs when its interval ended.
func (s *subscriptions) due(sub *subscription) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub.stop = nil
	s.dispatchLocked(sub)
}

func (s *subscriptions) dispatchLocked(sub *subscription) {
	if s.takeLocked(sub) {
		s.sends.Add(1)
		go s.deliver(sub)
	}
}

// takeLocked decides whether the change that waits is told now. It marks the subscription as sending and answers true, or arms
// the timer for what is left of the interval that the last notification started and answers false. The window is the
// subscription's own: nothing that another subscription was told or is owed enters it.
func (s *subscriptions) takeLocked(sub *subscription) bool {
	if sub.ended || sub.sending || !sub.owed || !sub.committed || !sub.established {
		return false
	}
	now := s.clock.Now()
	if sub.sent {
		if wait := resourceUpdateInterval - now.Sub(sub.at); wait > 0 {
			if sub.stop == nil {
				sub.stop = s.clock.AfterFunc(wait, func() { s.due(sub) })
			}
			return false
		}
	}
	if sub.stop != nil {
		sub.stop()
		sub.stop = nil
	}
	sub.owed, sub.sent, sub.at, sub.sending = false, true, now, true
	return true
}

// deliver asks the server to tell a subscription, and again for what changed while it did, once the interval allows.
func (s *subscriptions) deliver(sub *subscription) {
	defer s.sends.Done()
	for {
		s.notify(sub.key)
		s.mu.Lock()
		sub.sending = false
		again := s.takeLocked(sub)
		if !again && sub.ended {
			s.freeSlotLocked(sub)
		}
		s.mu.Unlock()
		if !again {
			return
		}
	}
}

// target says, for the server that is about to send the notification of the subscription with this key to session, which URI the
// client subscribed to, and whether this is the subscription that is sending, and for that session. The server sends to every
// session that it holds under the key, and a session that held it before the relay ended its subscription is one of them.
func (s *subscriptions) target(session *mcp.ServerSession, key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub := s.byKey[key]
	if sub == nil || sub.session != session || !sub.sending || sub.ended {
		return "", false
	}
	return sub.uri, true
}

// leave gives up the subscription of session to uri, if it holds one, and answers the key that the server holds it under. It
// never refuses: giving up what a session holds is always allowed.
func (s *subscriptions) leave(session *mcp.ServerSession, uri string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.bySession[session]
	if held == nil {
		return "", false
	}
	sub := held.subs[uri]
	if sub == nil {
		return "", false
	}
	s.release(s.endLocked(sub))
	return sub.key, true
}

// end gives up a subscription that a request made and did not complete.
func (s *subscriptions) end(sub *subscription) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.release(s.endLocked(sub))
}

// endSession gives up every subscription of a session whose life ended.
func (s *subscriptions) endSession(session *mcp.ServerSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if held := s.bySession[session]; held != nil {
		for _, sub := range held.subs { // Ending a subscription deletes it from the map that this ranges over, which a range allows.
			s.release(s.endLocked(sub))
		}
	}
}

// endLocked ends a subscription: no timer, no notification that is not already sent, no place in the table. It answers the
// function that stops the provider's watch, for the caller to hand to [subscriptions.release]. A watch that is still starting is
// stopped by the call that starts it. The slot, and with it the key that the server holds the subscription under, is reused
// once the send that runs for it ends.
func (s *subscriptions) endLocked(sub *subscription) func() {
	if sub.ended {
		return nil
	}
	sub.ended, sub.owed = true, false
	if sub.stop != nil {
		sub.stop()
		sub.stop = nil
	}
	delete(s.byKey, sub.key)
	if held := s.bySession[sub.session]; held != nil && held.subs[sub.uri] == sub {
		delete(held.subs, sub.uri)
		if len(held.subs) == 0 {
			held.stop()
			delete(s.bySession, sub.session)
		}
	}
	s.total--
	if !sub.sending {
		s.freeSlotLocked(sub)
	}
	cancel := sub.cancel
	sub.cancel = nil
	return cancel
}

func (s *subscriptions) freeSlotLocked(sub *subscription) {
	if sub.slot >= 0 {
		s.free = append(s.free, sub.slot)
		sub.slot = -1
	}
}

// revalidate ends the subscriptions that a read of their URI would no longer be admitted for, or that another entry serves now,
// under the lists and the policy that the caller holds (the relay's lock): the plugin of a resource was switched off, the
// provider no longer serves the URI, or another entry does. served says which entry serves a URI now. A session whose
// subscription ended is not told; it subscribes again when it is admitted again.
func (s *subscriptions) revalidate(served func(uri string) (source, bool), lists *providerLists, cfg *Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sub := range s.byKey {
		if now, ok := served(sub.uri); !ok || now != sub.source || !lists.admits(sub.uri, cfg) {
			s.release(s.endLocked(sub))
		}
	}
}

// close ends every subscription and every watch, waits for the sends that run, and waits for the provider's code that still runs
// until the table's timeout: what has not returned by then is the provider's, holds nothing of the relay's, and is counted.
func (s *subscriptions) close() {
	s.mu.Lock()
	s.closed = true
	for _, sub := range s.byKey {
		s.release(s.endLocked(sub))
	}
	idle := s.idleLocked()
	s.mu.Unlock()
	s.sends.Wait()
	select {
	case <-idle:
		return
	default:
	}
	giveUp := make(chan struct{})
	stop := s.clock.AfterFunc(s.closeTimeout, func() { close(giveUp) })
	select {
	case <-idle:
		stop()
	case <-giveUp:
		s.mu.Lock()
		calls := s.calls
		s.mu.Unlock()
		s.abandon(calls)
	}
}

// release stops the watch of a provider from a goroutine of its own, with the table's lock held: the caller may hold the relay's
// lock as well, and the provider's function may wait for a lock of its own. The count is made under the lock so that whoever
// sees the subscription gone sees the stop owed.
func (s *subscriptions) release(cancel func()) {
	if cancel == nil {
		return
	}
	s.calls++
	go func() {
		defer s.endCall()
		if _, err := guarded(func() bool { cancel(); return true }); err != nil {
			s.fault(err)
		}
	}()
}

func (s *subscriptions) endCall() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endCallLocked()
}

func (s *subscriptions) endCallLocked() {
	s.calls--
	if s.calls == 0 && s.idle != nil {
		close(s.idle)
		s.idle = nil
	}
}

// idleLocked answers a channel that is closed when no goroutine runs a provider's code for the table.
func (s *subscriptions) idleLocked() <-chan struct{} {
	if s.calls == 0 {
		done := make(chan struct{})
		close(done)
		return done
	}
	if s.idle == nil {
		s.idle = make(chan struct{})
	}
	return s.idle
}

// surface.serving is the entry that the server holds for a read of uri, as the server decides it: the resource of that URI,
// else the first template, by the order of the templates, that the SDK's reading of it matches (see [sdkRoute]). It is what the SDK
// routes a read to, so that a subscription and a read of a URI that the policy keeps from agents, or that no entry serves, are
// told and audited alike: the server holds no entry for it. A URI that the wider [matchesPattern] reads as matching is not for this
// to decide: it holds a URI to the policy, and is not what serves it. All the entries that can match a URI are of one area, which
// one provider owns. Only the relay's lock reaches it.
func (s *surface) serving(uri string) (listedResource, bool) {
	if held, ok := s.resources[uri]; ok {
		return held.entry, true
	}
	for _, template := range slices.Sorted(maps.Keys(s.templates)) {
		if entry := s.templates[template].entry; entry.route != nil && entry.route.MatchString(uri) {
			return entry, true
		}
	}
	var none listedResource
	return none, false
}

// servedBy is the entry that the server holds for uri, and the plugins of every entry of the lists that can match it, which a
// read of it is held to (see [Authority.BindRead]). It labels the audit of a request: what decides a subscription is decided
// again, in one step with its record ([Relay.holdSubscription]).
func (r *Relay) servedBy(uri string) (listedResource, []string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.surface.serving(uri)
	if !ok {
		return item, nil, false
	}
	return item, r.lists.pluginsOf(uri), true
}

// servedSource says which entry serves uri now. The caller holds the relay's lock.
func (r *Relay) servedSource(uri string) (source, bool) {
	item, ok := r.surface.serving(uri)
	if !ok {
		var none source
		return none, false
	}
	return sourceOf(item), true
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

// watching says whether a registered resource provider can watch its resources.
func (r *Relay) watching() bool {
	for _, provider := range r.resourceProviders {
		if _, ok := provider.(ResourceWatcher); ok {
			return true
		}
	}
	return false
}

// wireSubscriptions makes the server bound the requests for subscriptions and hold back what is not for a session. It runs once,
// while New builds the relay.
func (r *Relay) wireSubscriptions() {
	if r.watching() {
		r.server.AddReceivingMiddleware(r.subscriptionRequests())
		r.server.AddSendingMiddleware(r.gateResourceUpdates())
	}
}

// subscriptionRequests bounds a request to listen before the server dispatches it, and says that the server holds a subscription
// once it has recorded it.
func (r *Relay) subscriptionRequests() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case listenMethod:
				if err := boundListen(req); err != nil {
					return nil, err
				}
			case subscribeMethod:
				result, err := next(ctx, method, req)
				if err == nil {
					r.establishSubscribed(req)
				}
				return result, err
			}
			return next(ctx, method, req)
		}
	}
}

// establishSubscribed says that the server holds the subscription that a request to subscribe asked for, which the server has
// recorded under the key that the relay gave it.
func (r *Relay) establishSubscribed(req mcp.Request) {
	session, isSession := req.GetSession().(*mcp.ServerSession)
	params, isParams := req.GetParams().(*mcp.SubscribeParams)
	if isSession && isParams {
		r.subs.established(session, params.URI)
	}
}

// boundListen removes the URIs that a request to listen names twice, and refuses a request that names more than a session may hold:
// the server calls the handler of a subscription for each name and keeps a deferred call for each, so a request with many
// names would cost much and hold nothing.
func boundListen(req mcp.Request) error {
	params, ok := req.GetParams().(*mcp.SubscriptionsListenParams)
	if !ok || params.Notifications == nil {
		return nil
	}
	notifications := params.Notifications
	unique := make([]string, 0, min(len(notifications.ResourceSubscriptions), maxSessionSubscriptions))
	seen := make(map[string]struct{}, cap(unique))
	for _, uri := range notifications.ResourceSubscriptions {
		if _, again := seen[uri]; again {
			continue
		}
		if len(unique) == maxSessionSubscriptions {
			return wire(jsonrpc.CodeInvalidParams, subscribeLimitSentence)
		}
		seen[uri] = struct{}{}
		unique = append(unique, uri)
	}
	notifications.ResourceSubscriptions = unique
	return nil
}

// gateResourceUpdates lets a notification that a resource changed leave only for the subscription that is sending, to its own
// session, while the policy of now lets an agent be told of the resource, and gives it the URI that the client subscribed to. The
// server keeps its own list of the sessions that it holds under a key and sends to all of them: this is the last place that
// decides who is told. It also says that the server holds the subscriptions that it acknowledges.
func (r *Relay) gateResourceUpdates() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case subscriptionsAckMethod:
				if session, ok := req.GetSession().(*mcp.ServerSession); ok {
					r.subs.establishedAll(session)
				}
			case resourceUpdatedMethod:
				session, isSession := req.GetSession().(*mcp.ServerSession)
				params, isUpdate := req.GetParams().(*mcp.ResourceUpdatedNotificationParams)
				if !isSession || !isUpdate {
					return nil, nil
				}
				uri, ok := r.deliverable(session, params.URI)
				if !ok {
					return nil, nil
				}
				told := new(mcp.ResourceUpdatedNotificationParams)
				told.URI, told.Meta = uri, params.Meta
				return next(ctx, method, &mcp.ServerRequest[*mcp.ResourceUpdatedNotificationParams]{Session: session, Params: told, Extra: nil})
			}
			return next(ctx, method, req)
		}
	}
}

// deliverable answers, in one step under the relay's lock, which URI a notification under key is for, when it may go to session:
// the subscription is the one that sends, and the policy of now lets an agent be told of the resource. The sweep of the policy
// takes the same lock, so a subscription that it ended is not found, however the policy changed back.
func (r *Relay) deliverable(session *mcp.ServerSession, key string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	uri, ok := r.subs.target(session, key)
	return uri, ok && r.lists.admits(uri, &r.cfg)
}

// sendResourceUpdated asks the server to tell the sessions that it holds under key that their resource changed. The key is that of
// one subscription, so that is one session; the notification names a URI and holds nothing else.
func (r *Relay) sendResourceUpdated(key string) {
	params := new(mcp.ResourceUpdatedNotificationParams)
	params.URI = key
	_ = r.server.ResourceUpdated(r.lifecycleCtx, params)
}

// subscriptionTarget is what the audit of a request to subscribe or to give up a subscription says of the URI: the registered area
// and plugin that serve it, else nothing that the client chose.
func (r *Relay) subscriptionTarget(operation ReadOperation, uri string) readTarget {
	target := readTarget{operation: operation, subject: unknownSubject, plugin: "", also: nil}
	if len(uri) > maxSubscribedURIBytes {
		return target
	}
	if item, also, listed := r.servedBy(uri); listed {
		target.subject, target.plugin, target.also = string(item.spec.Area), item.spec.Plugin, also
	}
	return target
}

// holdSubscription admits the subscription of a session to uri as a read of it is admitted, and records it, in one step under the
// relay's lock: which entry serves the URI, whether the policy of this moment lets an agent be told of it, and the record of the
// subscription. A change of the lists or of the policy that comes after it finds the subscription and ends it if it must; one that
// came before is seen by the admission. The watch is started after, with no lock held. It answers whether the subscription is new:
// a request for one that the session holds waits for how its watch starts and answers that.
func (r *Relay) holdSubscription(ctx context.Context, session *mcp.ServerSession, owner *authoritySession, uri string) (*subscription, bool, error) {
	if len(uri) > maxSubscribedURIBytes {
		return nil, false, invalidParams(subscribeURITooLongSentence)
	}
	r.mu.Lock()
	item, routed := r.surface.serving(uri)
	if !routed || !r.lists.admits(uri, &r.cfg) {
		r.mu.Unlock()
		return nil, false, ErrNotFound
	}
	watcher, _ := r.resourceProviders[item.provider].(ResourceWatcher)
	if watcher == nil {
		r.mu.Unlock()
		return nil, false, invalidParams(subscribeUnwatchableSentence)
	}
	sub, created, err := r.subs.reserve(session, owner, uri, sourceOf(item))
	r.mu.Unlock()
	switch {
	case errors.Is(err, errSubscriptionLimit):
		return nil, false, invalidParams(subscribeLimitSentence)
	case err != nil:
		return nil, false, err
	case !created:
		return sub, false, r.subs.await(ctx, sub)
	}
	return sub, true, r.subs.start(ctx, sub, func(updated func()) func() { return watcher.Watch(uri, updated) })
}

// subscribeResource is what the server runs for a request to subscribe to a resource. The subscription is a bound read of the
// URI, admitted and audited as a read of it is: the content of the plugin of every entry that can match the URI must be on, and a
// URI that the policy keeps from agents is told as the SDK tells a URI that no resource has. The server records the subscription
// under the key that this puts in the request, not under the URI.
func (r *Relay) subscribeResource(requestCtx context.Context, req *mcp.SubscribeRequest) error {
	uri := req.Params.URI
	var sub *subscription
	created := false
	err := r.serveRead(requestCtx, req.Session, r.subscriptionTarget(ResourcesSubscribe, uri), func(ctx context.Context, _ BoundRead) error {
		owner, ok := ctx.Value(authoritySessionKey{}).(*authoritySession)
		if !ok {
			return errAuthority
		}
		var holdErr error
		sub, created, holdErr = r.holdSubscription(ctx, req.Session, owner, uri)
		return holdErr
	})
	if err != nil {
		if created {
			r.subs.end(sub) // The read did not complete: the client was told so and holds nothing.
		}
		if errors.Is(err, ErrNotFound) {
			return mcp.ResourceNotFoundError(uri)
		}
		return err
	}
	req.Params.URI = sub.key
	return nil
}

// unsubscribeResource is what the server runs for a request to give a subscription up. What a session holds is given up first and
// whatever follows, because the server runs this when a stream that held subscriptions ends, with a context that is done. The
// request is admitted and audited as the others are, and it is told nothing of a URI that the policy keeps from agents: giving up
// what the session does not hold is not an error. The server forgets the subscription under the key that this puts in the request.
func (r *Relay) unsubscribeResource(requestCtx context.Context, req *mcp.UnsubscribeRequest) error {
	uri := req.Params.URI
	key, held := r.subs.leave(req.Session, uri)
	req.Params.URI = noSubscriptionKey
	if held {
		req.Params.URI = key
	}
	err := r.serveRead(requestCtx, req.Session, r.subscriptionTarget(ResourcesUnsubscribe, uri), func(context.Context, BoundRead) error { return nil })
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
