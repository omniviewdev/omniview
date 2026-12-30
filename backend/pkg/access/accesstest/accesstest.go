// Package accesstest is the test double of package access: a fake host with a fixed list of connections, the types each
// observes and the environments it records them in, a fake policy for agents and a fake transport for windows. The tests
// of every reader of access (the hub, signals, views, agent context) build their [access.Policy] from it, so there is
// one fake.
package accesstest

import (
	"cmp"
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

var (
	_ access.Sources     = (*Sources)(nil)
	_ access.HostSource  = (*HostSource)(nil)
	_ access.AgentPolicy = (*Agents)(nil)
	_ access.Windows     = (*Windows)(nil)
)

// Connection is what the fake host holds of one open connection.
type Connection struct {
	Key access.Key
	// Provider is the provider of the connection's route.
	Provider string
	// Observed is what the connection observes now.
	Observed []access.Observed
	// Unobserved is the types of the connection's plan that it does not observe now, each with why.
	Unobserved []access.Unobserved
}

// Observing returns an open connection of a plugin that observes each of the types, in every scope, in one environment.
// Its provider is the plugin, and the authority of its types is its own: "authority-of-" and the connection.
func Observing(plugin, connection string, environment graphhistory.Environment, types ...string) Connection {
	observed := make([]access.Observed, len(types))
	for i, typ := range types {
		observed[i] = access.Observed{Type: typ, Authority: "authority-of-" + connection, Environment: environment, Scopes: []string{""}}
	}
	slices.SortFunc(observed, func(a, b access.Observed) int { return cmp.Compare(a.Type, b.Type) })
	return Connection{Key: access.Key{Plugin: plugin, Connection: connection}, Provider: plugin, Observed: observed, Unobserved: nil}
}

// Sources is a fixed list of open connections. It implements [access.Sources].
type Sources struct {
	connected []access.Key
	held      map[access.Key]Connection
}

// NewSources returns the sources of the connections. A connection named twice is the last of them.
func NewSources(connections ...Connection) *Sources {
	s := &Sources{connected: make([]access.Key, 0, len(connections)), held: make(map[access.Key]Connection, len(connections))}
	for _, connection := range connections {
		if _, repeated := s.held[connection.Key]; !repeated {
			s.connected = append(s.connected, connection.Key)
		}
		s.held[connection.Key] = connection
	}
	slices.SortFunc(s.connected, func(a, b access.Key) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
	})
	return s
}

// Connected lists the open connections, sorted. The list is the fake's own: it must not be changed.
func (s *Sources) Connected() []access.Key { return s.connected }

// Observe says what a connection observes, and answers [access.ErrNotConnected] for one the fake does not hold.
func (s *Sources) Observe(_ context.Context, plugin, connection string) (access.Observation, error) {
	held, open := s.held[access.Key{Plugin: plugin, Connection: connection}]
	if !open {
		var none access.Observation
		return none, access.ErrNotConnected
	}
	return access.Observation{Provider: held.Provider, Types: held.Observed, Unobserved: held.Unobserved}, nil
}

// HostSource is a fixed answer for the host's own source: what the host records of itself, in the environment its history named. It implements [access.HostSource].
type HostSource struct {
	observation access.Observation
	err         error
}

// Hosted returns the host's own source observing each of the types, in every scope, in one environment. Its provider is the host's own ([access.HostPlugin]) and the
// authority of its types is the host's ([access.HostAuthority]): no plugin serves them.
func Hosted(environment graphhistory.Environment, types ...string) *HostSource {
	observed := make([]access.Observed, len(types))
	for i, typ := range types {
		observed[i] = access.Observed{Type: typ, Authority: access.HostAuthority, Environment: environment, Scopes: []string{""}}
	}
	slices.SortFunc(observed, func(a, b access.Observed) int { return cmp.Compare(a.Type, b.Type) })
	return &HostSource{observation: access.Observation{Provider: access.HostPlugin, Types: observed, Unobserved: nil}, err: nil}
}

// HostFailing returns the host's own source that answers err: [access.ErrNotConnected] for a host that records none, any other for one that cannot be read just now.
func HostFailing(err error) *HostSource {
	return &HostSource{observation: access.Observation{Provider: "", Types: nil, Unobserved: nil}, err: err}
}

// ObserveHost says what the host records of itself, or the error the source was made with.
func (h *HostSource) ObserveHost(context.Context) (access.Observation, error) {
	return h.observation, h.err
}

// Agents is the policy of a fake relay: it lets each session it was made with read the connections it was given, and no other, and it lets a session it was not made with read nothing, as the relay does for
// a session that it does not know. It implements [access.AgentPolicy].
type Agents struct {
	allowed map[string]map[access.Key]struct{}
}

// NewAgents returns the policy that lets the session read the connections.
func NewAgents(session string, allowed ...access.Key) *Agents {
	agents := &Agents{allowed: make(map[string]map[access.Key]struct{})}
	return agents.Also(session, allowed...)
}

// Also lets another session read the connections, and returns the policy. A session that is named again keeps what it was given and is given these besides.
func (a *Agents) Also(session string, allowed ...access.Key) *Agents {
	if a.allowed[session] == nil {
		a.allowed[session] = make(map[access.Key]struct{}, len(allowed))
	}
	for _, key := range allowed {
		a.allowed[session][key] = struct{}{}
	}
	return a
}

// SessionCurrent reports whether the session belongs to this relay, even if it can read no connections.
func (a *Agents) SessionCurrent(session string) bool { return a.allowed[session] != nil }

// Reads says whether the policy lets the session read the connection.
func (a *Agents) Reads(session, plugin, connection string) bool {
	_, allowed := a.allowed[session][access.Key{Plugin: plugin, Connection: connection}]
	return allowed
}

// Windows is a fake transport that authenticates the calls whose context it marked, as one window, and no other. It
// implements [access.Windows].
type Windows struct {
	scope *invocation.Scope
}

// NewWindows returns a transport of one window.
func NewWindows() *Windows {
	return &Windows{scope: invocation.NewScope(invocation.KindWindow)}
}

// Authenticate returns a context the transport admits as a call of its window.
func (w *Windows) Authenticate(ctx context.Context) context.Context {
	return context.WithValue(ctx, w, struct{}{})
}

// Principal is the principal of the window of the transport.
func (w *Windows) Principal() invocation.Principal { return w.scope.Principal() }

// CallerCurrent says whether ctx is a call of the transport's window and principal is its own.
func (w *Windows) CallerCurrent(ctx context.Context, principal invocation.Principal) bool {
	return ctx.Value(w) != nil && principal == w.Principal()
}

// AdmitCaller admits a context that [Windows.Authenticate] returned, and refuses every other.
func (w *Windows) AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var none invocation.WindowIdentity
	if ctx.Value(w) == nil {
		return none, nil, invocation.ErrWindowUnavailable
	}
	return none, w.scope, nil
}
