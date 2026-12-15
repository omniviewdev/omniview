package access

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Reach says what the caller may read of the connections the targets name, read in the order given. A target names a
// plugin as its Provider and a connection, and may narrow the connection to one resource type with ResourceType; its
// other fields are ignored. A call that names no target reads every connection the caller may read, in the order of
// plugin and connection.
//
// A target that the caller's rules refuse is listed as [NotPermitted] and the host is not asked about it. Any other is
// asked of the host, and listed with why it reads nothing when it reads nothing: [NotConnected], [NotObserved] or
// [NeverRecorded]. A connection that reads is added to the union of populations. At most [MaxConnections] connections
// and [graphhistory.MaxAllow] populations are read, after the union: the first connection that would pass either bound,
// and every one after it, is listed as [Capped] and read no further. A connection named twice is read twice and counts
// twice, and what it holds is in the union once.
//
// It fails with [ErrDenied] for a kind of caller that has no rule, and with the error of ctx when ctx ends while the host
// is asked. A connection that reads nothing is no failure. It is pure, and takes one call of the host for each target it
// reads: a caller may ask again in the same call.
func (p *Policy) Reach(ctx context.Context, caller invocation.Principal, targets []invocation.Target) (Reach, error) {
	var none Reach
	permit, err := ruleOf(caller, p.agents)
	if err != nil {
		return none, err
	}
	if len(targets) == 0 {
		return p.expanded(ctx, permit, nil)
	}
	w := newWalk(p.sources, p.recording, len(targets))
	for _, target := range targets {
		key := Key{Plugin: target.Provider, Connection: target.Connection}
		if !permit.permits(key) {
			w.list(key, NotPermitted)
			continue
		}
		if err = w.read(ctx, key, target.ResourceType); err != nil {
			return none, err
		}
	}
	return w.reach(), nil
}

// ExpandedWatch computes the reach of an admitted watch of every connection, repeating the boundary's admission
// for each connection before asking the host what it observes.
func (p *Policy) ExpandedWatch(ctx context.Context, request *invocation.Request) (Reach, error) {
	permit, err := ruleOf(request.Principal(), p.agents)
	if err != nil {
		return Reach{}, err
	}
	return p.expanded(ctx, permit, request)
}

// expanded leaves connections the rule refuses out entirely. An admitted watch also lists what its boundary skipped.
func (p *Policy) expanded(ctx context.Context, permit rule, request *invocation.Request) (Reach, error) {
	keys := p.sources.Connected()
	w := newWalk(p.sources, p.recording, len(keys))
	for _, key := range keys {
		if !permit.permits(key) {
			continue
		}
		if request != nil && !request.PermitsConnection(ctx, key.Plugin, key.Connection) {
			if err := ctx.Err(); err != nil {
				return Reach{}, err
			}
			w.list(key, NotPermitted)
			continue
		}
		if err := w.read(ctx, key, ""); err != nil {
			var none Reach
			return none, err
		}
	}
	return w.reach(), nil
}

// walk is a call that is being answered.
type walk struct {
	sources Sources
	// recording says whether the person records a connection. It is nil when every connection is recorded.
	recording func(plugin, connection string) bool
	// expected is the number of connections the call looks at, which sizes what it builds.
	expected    int
	connections []Connection
	readers     []reader
	allow       []graphhistory.Population
	// environments holds the environments that the readers so far observe in. A population can repeat only in an
	// environment that two connections share, so a connection whose environments are not in it adds all it holds. It is
	// nil for a call that looks at one connection.
	environments map[graphhistory.Environment]struct{}
	// capped is set by the first connection that would pass a bound: no connection after it is read.
	capped bool
}

func newWalk(sources Sources, recording func(plugin, connection string) bool, expected int) walk {
	w := walk{
		sources: sources, recording: recording, expected: expected, connections: make([]Connection, 0, expected), readers: nil, allow: nil,
		environments: nil, capped: false,
	}
	if expected > 1 {
		w.environments = make(map[graphhistory.Environment]struct{}, min(expected, MaxConnections))
	}
	return w
}

func (w *walk) reach() Reach {
	return Reach{allow: w.allow, connections: w.connections, readers: w.readers}
}

func (w *walk) list(key Key, reason Reason) {
	w.listing(key, reason, nil)
}

// listing lists a connection the host was asked about, with the types of its plan that it does not observe now.
func (w *walk) listing(key Key, reason Reason, unobserved []Unobserved) {
	w.connections = append(w.connections, Connection{Key: key, Reason: reason, Unobserved: unobserved})
}

// read asks the host what a connection observes, and adds what it reads, narrowed to one type when only names one.
func (w *walk) read(ctx context.Context, key Key, only string) error {
	if w.recording != nil && !w.recording(key.Plugin, key.Connection) {
		w.list(key, NotObserved)
		return nil
	}
	if w.capped {
		w.list(key, Capped)
		return nil
	}
	observation, err := w.sources.Observe(ctx, key.Plugin, key.Connection)
	if err != nil {
		return w.unobservable(ctx, key, err)
	}
	types, reason := chosen(observation, only)
	switch {
	case reason != Reads:
		w.listing(key, reason, observation.Unobserved)
	case w.admit(key, observation.Provider, types):
		w.listing(key, Reads, observation.Unobserved)
	default:
		w.capped = true
		w.listing(key, Capped, observation.Unobserved)
	}
	return nil
}

// unobservable lists a connection the host could not observe. A connection that is not open is not connected; any other
// failure is the connection's own and says it cannot be read just now, unless the call itself has ended, which fails it.
func (w *walk) unobservable(ctx context.Context, key Key, err error) error {
	if errors.Is(err, ErrNotConnected) {
		w.list(key, NotConnected)
		return nil
	}
	if ended := ctx.Err(); ended != nil {
		return ended
	}
	w.list(key, NotObserved)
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
	if len(w.readers) == MaxConnections || !w.union(types) {
		return false
	}
	if w.readers == nil {
		w.readers = make([]reader, 0, min(w.expected, MaxConnections))
	}
	w.readers = append(w.readers, reader{key: key, provider: provider, types: types})
	w.remember(types)
	return true
}

// union adds the populations of a connection that the union does not hold, and reports false, leaving the union as it was,
// when it would then hold more than the history reads.
func (w *walk) union(types []Observed) bool {
	if w.allow == nil {
		w.allow = make([]graphhistory.Population, 0, min(graphhistory.MaxAllow, scopesOf(types)*min(w.expected, MaxConnections)))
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
