package signals

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Config is what the hub stands on. The host builds it from its plugins, its access rules and the person's settings.
type Config struct {
	// Providers finds the provider that serves a plugin. It is required.
	Providers Providers
	// Policy says whether the rules let a caller read a connection. It is required.
	Policy Policy
	// Sources lists additional providers configured by the host for a subject connection. Each has its own
	// plugin and connection and needs its own permission. A nil function selects just the subject's provider.
	// Neither a request nor a provider's descriptor can add a route here. S4 supplies the saved settings.
	Sources func(access.Key) []access.Key
	// Lending says which other plugins define signals for the types of a connection (lent.go). It is optional: a hub
	// without it reads no definition of one plugin for another's subjects.
	Lending Lending
	// Preferences chooses the source of a signal that two claim. It is optional: a hub without it takes [NativeFirst].
	Preferences Preferences
	// Saved are the bindings and preferences that a person saved. It is optional: a hub without it has none, and saves none. It supplies Sources and Preferences
	// where those are not set.
	Saved *Saved
	// Approver asks a person before an operation on datasource settings that sends a credential or changes where one is sent. It is optional: a hub without it does
	// none of those.
	Approver ConfigApprover
	// Refuses is what a plugin that is built into the host says of a datasource that it would try nothing of, so that no question is put about one: a test of it, and nil
	// for one that it would try. It is optional, and nil for every other plugin, which says so only after the question.
	Refuses func(plugin string, source signals.Datasource) *signals.TestResult
}

// refusal is what a built-in refuses of a datasource before anything is asked or sent, and nil for none.
func (h *Hub) refusal(plugin string, source signals.Datasource) *signals.TestResult {
	if h.refuses == nil {
		return nil
	}
	return h.refuses(plugin, source)
}

// Hub is the one reader of signals. Every call names the principal it is made for, and the hub asks the rules of package access what that principal may read before it
// looks at a cache, a queue or a provider: a pair that a caller may not read is answered as denied, and nothing is read for it. That check is made for each call, so a cache
// and a coalesced read may be shared between principals, and a result is handed only to a caller that passed it for the pair. The hub imports no window, no plugin and no
// relay, so a headless caller reads as a window does.
//
// A Hub is safe for use by many goroutines.
type Hub struct {
	providers   Providers
	refuses     func(string, signals.Datasource) *signals.TestResult
	policy      Policy
	preferences Preferences
	sources     func(access.Key) []access.Key
	lending     Lending
	// bindings is saved when its bindings are the sources, and nil when the config says them.
	bindings *Saved
	saved    *Saved

	// retired is told of every retirement. It may be nil.
	retired func(plugin, connection string)

	// mu is the only lock. It guards admission, dispatch, retirement and both caches. Never call a port,
	// provider or sink under it. Published catalogs and pair results are immutable, even after eviction.
	mu         sync.Mutex
	closed     bool
	readers    map[*reader]bool
	requested  int
	shares     map[principalKey]*share
	background usage
	lastTurn   uint64
	catalogs   map[access.Key]*description
	demand     map[pairKey]*demand
	spans      map[pairKey][]*demand
	jobs       map[*job]bool
	cache      pairCache
	sequence   uint64
	nextStart  time.Time
	timer      *time.Timer
	wakeAt     time.Time
	pollers    map[*reader]*poll
	lastPoll   uint64
	workers    int
	cursors    cursors
	// live holds every session until its provider has let go of it, and liveShares counts them by holder. liveWork is what Close waits for.
	live       map[*Live]struct{}
	liveShares map[principalKey]int
	liveWork   sync.WaitGroup
	// untold are the ends that [Hub.RetireOffLock] leaves to be told, in their order, and telling says that a goroutine is telling them. idle is made with the first of
	// them and closed when none is left, and is nil when none is.
	untold  []*untoldEnd
	telling bool
	idle    chan struct{}
	// shutdown ends when the hub closes, and with it every wait for a provider that has not let go of a session.
	shutdown    context.Context //nolint:containedctx // The life of the hub, which its own goroutines wait under.
	endShutdown context.CancelFunc
	// work counts the goroutines that run a job or a poll, and the operations on settings, which Close waits for.
	work sync.WaitGroup
	// approver asks a person, and configuring is the operation on the settings of each connection that has one running.
	approver    ConfigApprover
	configuring map[access.Key]*configOp
	// signIns lends and binds the sign-ins of datasources, and is set once before any plugin starts. allowed are the yeses to sending a saved one.
	signIns SignIns
	allowed map[allowanceKey]allowance
	// health is what was heard of each source (health.go). healthTold is told of its changes, and healthTimer is armed
	// while one waits to be told.
	health      map[SourceID]*sourceRecord
	healthTold  func()
	healthTimer *time.Timer
}

// New returns a hub over the ports of config. It refuses a config that has no providers or no policy: a hub that cannot ask who may read would read for anyone.
func New(config Config) (*Hub, error) {
	if config.Providers == nil {
		return nil, errors.New("signals: the hub needs the providers of the host")
	}
	if config.Policy == nil {
		return nil, errors.New("signals: the hub needs a policy for who may read")
	}
	preferences, sources := config.Preferences, config.Sources
	var bindings *Saved
	if config.Saved != nil && sources == nil {
		bindings, sources = config.Saved, config.Saved.Sources
	}
	if config.Saved != nil && preferences == nil {
		preferences = config.Saved
	}
	if preferences == nil {
		preferences = NativeFirst{}
	}
	h := new(Hub)
	h.providers, h.policy, h.preferences, h.sources, h.saved = config.Providers, config.Policy, preferences, sources, config.Saved
	h.refuses, h.lending = config.Refuses, config.Lending
	h.bindings = bindings
	h.readers = make(map[*reader]bool)
	h.shares = make(map[principalKey]*share)
	h.catalogs = make(map[access.Key]*description)
	h.demand = make(map[pairKey]*demand)
	h.spans = make(map[pairKey][]*demand)
	h.jobs = make(map[*job]bool)
	h.pollers = make(map[*reader]*poll)
	h.cursors = newCursors()
	h.live = make(map[*Live]struct{})
	h.health = make(map[SourceID]*sourceRecord)
	h.liveShares = make(map[principalKey]int)
	h.approver, h.configuring = config.Approver, make(map[access.Key]*configOp)
	h.allowed = make(map[allowanceKey]allowance)
	h.shutdown, h.endShutdown = context.WithCancel(context.Background())
	return h, nil
}

// Diagnostics is a sample of live scheduler and cache state. QueuedJobs counts pending
// descriptions and demands before batching. NextWake is zero when no timer is armed.
// CacheBytes includes key text and the allowance for retained frame and index storage.
type Diagnostics struct {
	Interests, RequestedPairs int
	QueuedJobs, RunningJobs   int
	CacheEntries, CacheBytes  int
	CatalogEntries            int
	Pollers, PollWorkers      int
	LiveSessions              int
	NextWake                  time.Time
}

// Diagnostics samples state under the scheduler lock. S4 registers the sample with telemetry.
func (h *Hub) Diagnostics() Diagnostics {
	h.mu.Lock()
	defer h.mu.Unlock()
	var d Diagnostics
	d.Interests, d.RequestedPairs = len(h.readers), h.requested
	d.Pollers, d.PollWorkers, d.NextWake = len(h.pollers), h.workers, h.wakeAt
	d.LiveSessions = len(h.live)
	d.RunningJobs = len(h.jobs)
	d.CacheEntries, d.CacheBytes = len(h.cache.pairs), h.cache.bytes()
	for _, desc := range h.catalogs {
		if !desc.expires.IsZero() {
			d.CatalogEntries++
		} else if desc.job == nil {
			d.QueuedJobs++
		}
	}
	for _, p := range h.demand {
		if p.job == nil {
			d.QueuedJobs++
		}
	}
	return d
}

// Close stops the hub: every call after it is answered as unavailable, and every live session ends as closed. It returns when its goroutines for the providers' sessions
// have ended (a close is given [CloseDeadline], and one that has had it is waited for no longer) and when the calls that were inside a provider or a sink have returned
// and the ends that are told off a caller's lock have been told, or [DrainTimeout] after that: an end that is not told by then is never told. It is safe to call more
// than once, and must not be called from a sink.
func (h *Hub) Close() {
	for _, l := range h.shut() {
		l.sink.End(EndClosed)
	}
	h.liveWork.Wait()
	h.drain()
	h.giveUpUntold()
}

// shut closes the hub under the lock: it cancels every call, starts no other, and returns the sessions whose sinks are to be told.
func (h *Hub) shut() []*Live {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	h.endShutdown()
	var told []*Live
	for l := range h.live {
		if h.endLocked(l, EndClosed, byHost) {
			told = append(told, l)
		}
	}
	for r := range h.readers {
		h.retireReaderLocked(r, EndClosed)
	}
	for _, op := range h.configuring {
		op.retire()
	}
	clear(h.catalogs)
	h.cache.clear()
	if h.healthTimer != nil {
		h.healthTimer.Stop()
	}
	h.scheduleLocked()
	return told
}

// Retire invalidates the connection's catalogs, queued and running reads and completed pairs. An empty
// connection retires the entire plugin, and an empty plugin with it everything, which is what a caller says when anything
// may have changed. A provider ignoring cancellation keeps its slot until it returns.
// The live sessions that the connection serves or is the origin of end, as reconfigured, or as restarted for
// an entire plugin, and their sinks are told before Retire returns. It does not wait for their providers.
func (h *Hub) Retire(plugin, connection string) {
	h.forgetAllowed(plugin, connection)
	h.retireExcept(plugin, connection, nil, "")
}

func (h *Hub) forgetAllowed(plugin, connection string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.forgetAllowedLocked(plugin, connection)
}

// SignInChanged is [Hub.Retire] for a new sign-in: of a connection, or, with no connection, of one datasource of a plugin that reads its sign-ins at each request.
// Such a plugin is retired whole, and of what was heard of its sources only that datasource's is dropped.
func (h *Hub) SignInChanged(plugin, connection, datasource string) {
	// The bind of a set-up is not an end of the set-up that makes it.
	h.retireExcept(plugin, connection, h.settingUp(datasource), datasource)
}

// retiredBy is the cause that the sessions of a retired connection end with, and of a plugin when the connection is empty.
func retiredBy(connection string) EndCause {
	if connection == "" {
		return EndRestarted
	}
	return EndReconfigured
}

// retireExcept is Retire, which leaves the one operation on settings standing: the write that retires its connection. A datasource that is named is the only one that
// changed: the records of the health of the others stay.
func (h *Hub) retireExcept(plugin, connection string, writing *configOp, datasource string) {
	h.retireUntold(plugin, connection, writing, datasource)()
}

// retireUntold is retireExcept without the sinks, and answers what tells them. Nothing of what is retired is delivered once it returns, and it runs no code of a caller
// of the hub, so that it may be called under a lock of one.
func (h *Hub) retireUntold(plugin, connection string, writing *configOp, datasource string) func() {
	cause := retiredBy(connection)
	ended := h.retire(plugin, connection, cause, writing, datasource)
	return func() {
		for _, l := range ended {
			l.sink.End(cause)
		}
	}
}

// retires says whether a retirement of the plugin and connection is one of the key's. An empty name stands for all.
func retires(plugin, connection string, key access.Key) bool {
	return (plugin == "" || key.Plugin == plugin) && (connection == "" || key.Connection == connection)
}

// retire is Retire under the lock, and returns the sessions whose sinks are to be told.
func (h *Hub) retire(plugin, connection string, cause EndCause, writing *configOp, datasource string) []*Live {
	ended, told := h.retireHeld(plugin, connection, cause, writing, datasource)
	if told != nil {
		told(plugin, connection)
	}
	return ended
}

func (h *Hub) retireHeld(
	plugin, connection string, cause EndCause, writing *configOp, datasource string,
) ([]*Live, func(string, string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.retireLocked(plugin, connection, cause, writing, datasource), h.retired
}

func (h *Hub) retireLocked(plugin, connection string, cause EndCause, writing *configOp, datasource string) []*Live {
	matches := func(key access.Key) bool { return retires(plugin, connection, key) }
	for r := range h.readers {
		if p := h.pollers[r]; p != nil && p.matches(matches) {
			h.retireReaderLocked(r, cause)
			continue
		}
		for key := range r.catalogs {
			if matches(key) && !h.outlivesLocked(r, key) {
				h.retireReaderLocked(r, cause)
				break
			}
		}
	}
	for key := range h.catalogs {
		if matches(key) {
			delete(h.catalogs, key)
		}
	}
	for key := range h.cache.pairs {
		if matches(key.owner) || matches(key.provider) {
			h.cache.remove(key)
		}
	}
	h.retireConfigsLocked(matches, writing)
	h.forgetHealthLocked(matches, datasource)
	told := h.endMatchingLocked(matches, cause)
	h.scheduleLocked()
	return told
}

// Readers hold the exact descriptions they joined through delivery. These pointers are generation fences:
// an old completion cannot publish into a replacement, and no map of abandoned connections is needed.
func (h *Hub) invalidateLocked(key access.Key, keep *description) {
	for r := range h.readers {
		if d := r.catalogs[key]; d != nil && d != keep && !h.outlivesLocked(r, key) {
			h.retireReaderLocked(r, EndReconfigured)
		}
	}
	h.cache.invalidate(key)
}

// reach is the first thing every call of the hub does for a connection: it decides whether the caller may read its signals, and finds the provider that would serve them. It
// answers in a fixed order, so that what a caller learns is only what its rules let it:
//
//  1. the rule of the caller's kind: a kind with no rule is [ClassDenied];
//  2. the rules for this connection: a connection they refuse is [ClassDenied], with the same words as step 1;
//  3. check for close, validate the key and reserve a bounded reader before looking up the provider;
//  4. only a successful lookup may lead to a cache hit, a provider slot or a read.
//
// A connection that the caller may not read is the same answer whether or not it exists, and whether or not its plugin has a provider, because the rules come first and ask the
// host nothing. The provider serves the whole plugin, so it stays inside the hub: the grant is only for key.Connection.
func (h *Hub) reach(r *reader, key access.Key) (signals.Provider, error) {
	ctx, end := startOp(r.ctx, "signals.reach", telemetryutil.ConnectionID(key.Connection))
	provider, err := h.providerFor(r, key)
	if err == nil {
		// Only now is the plugin id the host's own: before the lookup it is whatever text the caller wrote.
		trace.SpanFromContext(ctx).SetAttributes(attribute.String("signals.plugin", key.Plugin))
	}
	end(&err)
	return provider, err
}

// permits says whether the reader may read a connection: by its own rules where the call gave some, and by the hub's
// policy otherwise.
func (h *Hub) permits(r *reader, key access.Key) bool {
	if r.rules != nil {
		return r.rules(key)
	}
	return h.policy.Permits(r.caller, key)
}

func (h *Hub) providerFor(r *reader, key access.Key) (signals.Provider, error) {
	if !h.permits(r, key) {
		return nil, denied()
	}
	// Register the authorized key before calling the registry. Retire can then fence a lookup in
	// progress, without holding the hub lock over a port or looking up a provider a second time.
	if err := h.reserve(r, key); err != nil {
		return nil, err
	}
	provider, found := h.providers.Provider(key.Plugin)
	if !found || provider == nil {
		h.mu.Lock()
		delete(r.catalogs, key)
		h.mu.Unlock()
		return nil, NewError(ClassUnavailable)
	}
	return provider, nil
}

// Prefer returns the index of the candidate that serves a signal of a connection when more than one source claims it: the preferences' choice, and [NativeFirst] when they
// make none that is one of the candidates. It is called with at least two candidates.
func (h *Hub) Prefer(key access.Key, signal string, candidates []signals.Source) int {
	return preferred(h.preferences, key, signal, candidates)
}

func preferred(preferences Preferences, key access.Key, signal string, candidates []signals.Source) int {
	if chosen := preferences.Prefer(key, signal, candidates); chosen >= 0 && chosen < len(candidates) {
		return chosen
	}
	return NativeFirst{}.Prefer(key, signal, candidates)
}

// preferencesNow is what one read asks which source serves a signal: the same for each signal of it.
func (h *Hub) preferencesNow() Preferences {
	if changing, ok := h.preferences.(PreferenceSnapshots); ok {
		return changing.Snapshot()
	}
	return h.preferences
}

// OnRetired has told of every retirement that follows, as [Hub.Retire] names it, before the sessions that it ended are
// told. It is called with no lock of the hub held and replaces what was registered before. It may be called under a
// lock of a caller of the hub, so told must wait for none.
func (h *Hub) OnRetired(told func(plugin, connection string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.retired = told
}
