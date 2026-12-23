package access

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Reach says what the caller may read of the connections the targets name, read in the order given. A target names a
// plugin as its Provider and a connection, and may narrow the connection to one resource type with ResourceType; its
// other fields are ignored. A call that names no target reads every connection the caller may read, in the order of
// plugin and connection, and then what the host records of itself when the caller's kind reads it.
//
// A target may name the host's own source, with [HostPlugin] and [HostConnection], as it names a connection: the host and a window the host created itself read it
// ([WithHostWindows]), and every other caller, a page of a browser or a session of the audit gateway included, is refused it as it is refused a connection, listed as
// [NotPermitted]. It is asked of [HostSource] and not of the sources, and the person's switch of the recording of a connection and the bound on connections do not apply to it.
// It is local, and waits on no plugin: it has no deadline of its own and no backoff, and the context of the call alone bounds it.
//
// A target that the caller's rules refuse is listed as [NotPermitted] and the host is not asked about it. Any other is
// asked of the host, and listed with why it reads nothing when it reads nothing: [NotConnected], [NotObserved] or
// [NeverRecorded]. A connection that reads is added to the union of populations. At most [MaxConnections] connections
// and [graphhistory.MaxAllow] populations are read, after the union: the first connection that would pass either bound,
// and every one after it, is listed as [Capped] and read no further. A connection named twice is read twice and counts
// twice, and what it holds is in the union once.
//
// An [AnchorTarget] in a connection of another plugin is the anchor of the call when the caller's kind may name one ([Anchors]) and its window may read the
// connection: the call reads the connections of its caller's own plugin as it would without it, every one of them when it names no other target, and the anchor besides, which [Reach.Anchor] returns
// apart from the populations that [Reach.Allow] lists. A call names at most one: a second target that names an object of another plugin's connection is refused as every connection of another plugin is.
//
// It fails with [ErrDenied] for a kind of caller that has no rule, and with the error of ctx when ctx ends while the host
// is asked. A connection whose own observation times out is [NotObserved] until it can be tried again.
func (p *Policy) Reach(ctx context.Context, caller invocation.Principal, targets []invocation.Target) (Reach, error) {
	var none Reach
	permit, err := p.ruleOf(caller)
	if err != nil {
		return none, err
	}
	anchor, targets := permit.anchorIn(targets)
	var reach Reach
	if len(targets) == 0 {
		reach, err = p.expanded(ctx, permit, nil, nil, "")
	} else {
		w := newWalk(p, len(targets))
		for _, target := range targets {
			key := Key{Plugin: target.Provider, Connection: target.Connection}
			w.list(key, permit.permits(key))
		}
		reach, err = w.reach(ctx, targets)
	}
	reach.bound = permit.extent == readsOwnPlugin || permit.extent == readsAllowed
	if err != nil || anchor == nil {
		return reach, err
	}
	return p.withAnchor(ctx, reach, *anchor)
}

// ExpandedWatch computes the reach of an admitted watch of every connection, repeating the boundary's admission
// for each connection before asking the host what it observes.
func (p *Policy) ExpandedWatch(ctx context.Context, request *invocation.Request) (Reach, error) {
	return p.ExpandedWhere(ctx, request, nil)
}

// ExpandedWhere checks every reader of each population before charging either bound. A nil filter admits all observed populations.
func (p *Policy) ExpandedWhere(ctx context.Context, request *invocation.Request, keep func(Location) bool) (Reach, error) {
	permit, err := p.ruleOf(request.Principal())
	if err != nil {
		return Reach{}, err
	}
	return p.expanded(ctx, permit, request, keep, "")
}

// ExpandedWatchOf is [Policy.ExpandedWatch] over the connections of one plugin alone, and the host's own source not at all: the bounds of one read are spent on them, so that nothing of another plugin's
// connections, not even how many there are, shows in what is read.
func (p *Policy) ExpandedWatchOf(ctx context.Context, request *invocation.Request, plugin string) (Reach, error) {
	permit, err := p.ruleOf(request.Principal())
	if err != nil {
		return Reach{}, err
	}
	return p.expanded(ctx, permit, request, nil, plugin)
}

// ruleOf is the rule of a caller's kind, with what the host records of itself narrowed to the callers that read it: the host's own loops, and a window that the realm saw the host
// create. The kind alone does not say it: a page of a browser and a session of the audit gateway are windows of the host too, and are refused. Every way a caller is asked what it
// may read, [Policy.Reach], [Policy.ExpandedWatch] and [Policy.Permits], takes its rule from here, so that they agree.
func (p *Policy) ruleOf(caller invocation.Principal) (rule, error) {
	permit, err := ruleOf(caller, p.agents)
	permit.host = permit.host && p.readsHost(caller)
	return permit, err
}

// readsHost says whether the caller may read what the host records of itself. The calls of a plugin's own views arrive as the window they run in, until the permissions phase tags
// them, so until then they read the host's own source as that window does.
func (p *Policy) readsHost(caller invocation.Principal) bool {
	if caller.Kind() == invocation.KindHost {
		return true
	}
	return p.hostWindows != nil && p.hostWindows.HostWindow(caller)
}

// expanded leaves connections the rule refuses out entirely. An admitted watch also lists what its boundary skipped. A caller whose kind reads what the host records of itself
// reads that last, when the host has a source of it: the boundary admits connections of plugins, and the host's own source is no connection, so the rule of the kind alone decides it.
func (p *Policy) expanded(ctx context.Context, permit rule, request *invocation.Request, keep func(Location) bool, only string) (Reach, error) {
	keys := p.sources.Connected()
	own := permit.host && p.host != nil && only == ""
	expected := len(keys)
	if own {
		expected++
	}
	w := newWalk(p, expected)
	w.keep = keep
	for _, key := range keys {
		if !permit.permits(key) || only != "" && key.Plugin != only {
			continue
		}
		if request != nil && !request.PermitsConnection(ctx, key.Plugin, key.Connection) {
			if err := ctx.Err(); err != nil {
				return Reach{}, err
			}
			w.list(key, false)
			continue
		}
		w.list(key, true)
	}
	if own {
		w.list(HostKey(), true)
	}
	return w.reach(ctx, nil)
}

// walk is a call that is being answered.
type walk struct {
	policy  *Policy
	keep    func(Location) bool
	retryAt time.Time
	// expected counts only permitted connections, the host's own source not among them. Others must not shorten an observation's deadline.
	expected    int
	connections []Connection
	readers     []reader
	// connected counts the readers that are connections: the host's own source is none, and the bound on connections does not count it.
	connected int
	allow     []graphhistory.Population
	// environments holds the environments that the readers so far observe in. A population can repeat only in an
	// environment that two connections share, so a connection whose environments are not in it adds all it holds. It is
	// nil for a call that looks at one connection.
	environments map[graphhistory.Environment]struct{}
	// capped is set by the first connection that would pass a bound: no connection after it is read.
	capped bool
	// stalled keeps a short local deadline from prompting a second probe in this walk.
	stalled map[Key]bool
}

func newWalk(policy *Policy, expected int) walk {
	w := walk{
		policy: policy, keep: nil, retryAt: time.Time{}, expected: 0, connections: make([]Connection, 0, expected), readers: nil, connected: 0, allow: nil,
		environments: nil, capped: false, stalled: nil,
	}
	if expected > 1 {
		w.environments = make(map[graphhistory.Environment]struct{}, min(expected, MaxConnections))
	}
	return w
}

func (w *walk) list(key Key, permitted bool) {
	reason := NotPermitted
	if permitted {
		reason = Reads
		if key != HostKey() {
			w.expected++
		}
	}
	w.connections = append(w.connections, Connection{Key: key, Reason: reason, Unobserved: nil})
}

func (w *walk) reach(ctx context.Context, targets []invocation.Target) (Reach, error) {
	for i := range w.connections {
		c := &w.connections[i]
		if c.Reason == NotPermitted {
			continue
		}
		only := ""
		if len(targets) > 0 {
			only = targets[i].ResourceType
		}
		if err := w.read(ctx, c, only); err != nil {
			return Reach{}, err
		}
	}
	if len(targets) == 0 {
		w.dropSilentHost()
	}
	return Reach{allow: w.allow, connections: w.connections, readers: w.readers, retryAt: w.retryAt, anchor: nil, bound: false}, nil
}

// dropSilentHost leaves the host's own source out of a call that names no target when it reads nothing of it: the call asked for no source by name, so a host that has nothing
// listed of itself yet, and one that cannot be read just now, are not told, and a window that reads every connection it may is told of none that it did not ask about. A cut by a
// bound is told.
func (w *walk) dropSilentHost() {
	last := len(w.connections) - 1
	if last < 0 || w.connections[last].Key != HostKey() {
		return
	}
	switch w.connections[last].Reason {
	case NotConnected, NotObserved, NeverRecorded:
		w.connections = w.connections[:last]
	case Reads, NotPermitted, Capped, Unlisted:
	}
}

// read asks the host what a connection observes, and adds what it reads, narrowed to one type when only names one.
func (w *walk) read(ctx context.Context, c *Connection, only string) error {
	own := c.Key == HostKey()
	// The host's own source is no connection: a call that passed the bound on connections still reads it, if its populations fit the bound of the union.
	if w.capped && !own {
		c.Reason = Capped
		return nil
	}
	if recording := w.policy.recording; !own && recording != nil && !recording(c.Plugin, c.Connection) {
		c.Reason = NotObserved
		return nil
	}
	observation, err := w.observe(ctx, c.Key)
	if err != nil {
		return unobservable(ctx, c, err)
	}
	types, reason := chosen(observation, only)
	c.Reason, c.Unobserved = reason, observation.Unobserved
	if reason == Reads && w.keep != nil {
		types = admittedTypes(c.Key, observation.Provider, types, w.keep)
		if len(types) == 0 {
			c.Reason = NotPermitted
			return ctx.Err()
		}
	}
	if reason == Reads && !w.admit(c.Key, observation.Provider, types) {
		w.capped = true
		c.Reason = Capped
	}
	return nil
}

const (
	// Leave time for the rest of a five-second read even if every observation stalls.
	observationBudget = 4 * time.Second
	deadlineDivisor   = 2
	retryMultiplier   = 2
	maxRetryDelay     = 5 * time.Second
)

type observationRetry struct {
	at    time.Time
	delay time.Duration
}

// observe gives each catalog its own deadline. A source change can invalidate a whole reach, but
// cannot take another worker for the same unresponsive connection while it is backing off. The host's own source is no catalog of a
// plugin: it is local, it waits on nothing a plugin does, and so it has neither a deadline of its own nor a backoff, and the context of the call alone bounds it.
func (w *walk) observe(ctx context.Context, key Key) (Observation, error) {
	if key == HostKey() {
		return w.observeHost(ctx)
	}
	var observation Observation
	var err error
	if !w.probe(ctx, key, func(part context.Context) {
		observation, err = w.policy.sources.Observe(part, key.Plugin, key.Connection)
	}) {
		return Observation{}, context.DeadlineExceeded
	}
	return observation, err
}

// probe gives every operation that may need the catalog the same deadline and backoff as observation.
func (w *walk) probe(ctx context.Context, key Key, run func(context.Context)) bool {
	if ctx.Err() != nil || w.stalled[key] {
		return false
	}
	if key == HostKey() {
		run(ctx)
		return ctx.Err() == nil
	}
	p := w.policy
	p.mu.Lock()
	retry := p.slow[key]
	p.mu.Unlock()
	if !retry.at.IsZero() && time.Now().Before(retry.at) {
		w.stall(key, retry.at)
		return false
	}
	wait := min(time.Second, observationBudget/time.Duration(max(1, w.expected)))
	if deadline, ok := ctx.Deadline(); ok {
		wait = min(wait, time.Until(deadline)/deadlineDivisor)
	}
	part, cancel := context.WithTimeout(ctx, wait)
	run(part)
	ended := part.Err()
	cancel()
	if ctx.Err() != nil {
		return false
	}
	if errors.Is(ended, context.DeadlineExceeded) {
		if wait == time.Second {
			w.stall(key, p.backoff(key, retry))
		} else {
			// A short caller deadline or a small share of a wide walk's budget is local to this walk.
			w.stall(key, time.Now().Add(time.Second))
		}
		return false
	}
	if !retry.at.IsZero() {
		p.mu.Lock()
		if p.slow[key] == retry {
			delete(p.slow, key)
		}
		p.mu.Unlock()
	}
	return true
}

// observeHost asks what the host records of itself. The host that has no source of its own is not connected.
func (w *walk) observeHost(ctx context.Context) (Observation, error) {
	if w.policy.host == nil {
		var none Observation
		return none, ErrNotConnected
	}
	return w.policy.host.ObserveHost(ctx)
}

func (w *walk) stall(key Key, at time.Time) {
	if w.stalled == nil {
		w.stalled = make(map[Key]bool)
	}
	w.stalled[key] = true
	if w.retryAt.IsZero() || at.Before(w.retryAt) {
		w.retryAt = at
	}
}

// backoff counts a concurrent round of failures once. The table is bounded even if a caller
// can supply arbitrary names. Forgetting a delay never grants a read: the source is asked again.
func (p *Policy) backoff(key Key, previous observationRetry) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	current, known := p.slow[key]
	if known && current != previous {
		return current.at
	}
	delay := min(maxRetryDelay, max(time.Second, previous.delay*retryMultiplier))
	now := time.Now()
	next := now.Add(delay)
	if p.slow == nil {
		p.slow = make(map[Key]observationRetry)
	}
	if len(p.slow) >= graphhistory.MaxAllow && !known {
		for other, retry := range p.slow {
			if !retry.at.After(now) {
				delete(p.slow, other)
				break
			}
		}
		if len(p.slow) >= graphhistory.MaxAllow {
			return next
		}
	}
	p.slow[key] = observationRetry{at: next, delay: delay}
	return next
}

// unobservable lists a connection the host could not observe. A connection that is not open is not connected; any other
// failure is the connection's own and says it cannot be read just now, unless the call itself has ended, which fails it.
func unobservable(ctx context.Context, c *Connection, err error) error {
	if ended := ctx.Err(); ended != nil {
		return ended
	}
	c.Reason = NotObserved
	if errors.Is(err, ErrNotConnected) {
		c.Reason = NotConnected
	}
	return nil
}

// chosen picks what a target reads of a connection that is open: all it observes, or the one type the target names. A
// type that the connection's plan holds and it does not observe now is one to ask again, and any other was never recorded.
func chosen(observation Observation, only string) ([]Observed, Reason) {
	if only == "" {
		if len(observation.Types) == 0 {
			return nil, NeverRecorded
		}
		return observation.Types, Reads
	}
	for i := range observation.Types {
		if observation.Types[i].Type == only {
			return observation.Types[i : i+1], Reads
		}
	}
	if slices.ContainsFunc(observation.Unobserved, func(unobserved Unobserved) bool { return unobserved.Type == only }) {
		return nil, NotObserved
	}
	return nil, NeverRecorded
}

// admit adds a connection that reads. It reports false, and adds nothing, when the connection would pass a bound.
func (w *walk) admit(key Key, provider string, types []Observed) bool {
	own := key == HostKey()
	if (!own && w.connected == MaxConnections) || !w.union(types) {
		return false
	}
	if w.readers == nil {
		w.readers = make([]reader, 0, min(w.expected, MaxConnections+1))
	}
	w.readers = append(w.readers, newReader(key, provider, types))
	if !own {
		w.connected++
	}
	w.remember(types)
	return true
}

// union adds the populations of a connection that the union does not hold, and reports false, leaving the union as it was,
// when it would then hold more than the history reads.
func (w *walk) union(types []Observed) bool {
	if w.allow == nil {
		// No earlier reader can share a population with the first. Check
		// the whole connection against the bound before allocating it.
		n := scopesOf(types)
		if n > graphhistory.MaxAllow {
			return false
		}
		readers := max(1, min(w.expected, MaxConnections))
		allow := make([]graphhistory.Population, n, min(graphhistory.MaxAllow, n*readers))
		at := 0
		for i := range types {
			observed := &types[i]
			for _, scope := range observed.Scopes {
				allow[at] = graphhistory.Population{Environment: observed.Environment, Type: observed.Type, Scope: scope}
				at++
			}
		}
		w.allow = allow
		return true
	}
	mark := len(w.allow)
	var environment graphhistory.Environment
	var shared bool
	for i := range types {
		observed := &types[i]
		if i == 0 || observed.Environment != environment {
			environment = observed.Environment
			_, shared = w.environments[environment]
		}
		for _, scope := range observed.Scopes {
			population := graphhistory.Population{Environment: environment, Type: observed.Type, Scope: scope}
			if shared && slices.Contains(w.allow[:mark], population) {
				continue
			}
			w.allow = append(w.allow, population)
			if len(w.allow) > graphhistory.MaxAllow {
				w.allow = w.allow[:mark]
				return false
			}
		}
	}
	return true
}

// remember notes the environments of a connection that was added.
func (w *walk) remember(types []Observed) {
	if w.environments == nil {
		return
	}
	var environment graphhistory.Environment
	for i := range types {
		if i == 0 || types[i].Environment != environment {
			environment = types[i].Environment
			w.environments[environment] = struct{}{}
		}
	}
}

// scopesOf counts the populations of the types of one connection.
func scopesOf(types []Observed) int {
	count := 0
	for i := range types {
		count += len(types[i].Scopes)
	}
	return count
}
