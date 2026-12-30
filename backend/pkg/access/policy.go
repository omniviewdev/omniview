package access

import (
	"context"
	"errors"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

var (
	// ErrDenied is what [Policy.Reach] answers for a kind of caller that has no rule: it reads nothing.
	ErrDenied = errors.New("access: this kind of caller reads no graph")
	// ErrNotPermitted is the error a reader can report when [Policy.Permits] is false. It reveals neither the rule nor whether the connection exists.
	ErrNotPermitted = errors.New("access: the rules do not let this caller read the connection")
	// ErrNotConnected is what [Sources.Observe] answers for a connection the host does not have open.
	ErrNotConnected = errors.New("access: the connection is not connected")
)

// Key names one connection: the plugin that serves it and its identifier.
type Key struct {
	Plugin     string
	Connection string
}

// The name under which the host is a source of populations of its own. No plugin serves them: they are what the host records of itself in the host environment, and a call
// names them as it names a connection, with this plugin and this connection. The plugin identifier is the host's, so a plugin that took it would be shadowed: no rule reads a
// connection under [HostKey] but the one of the host. It is the one reserved plugin id that every host action and tool is under ([ident.HostPlugin]).
const (
	HostPlugin     = ident.HostPlugin
	HostConnection = "host"
	// HostAuthority is the authority of the types of the host's own source. An address needs one, and no connection assigns it: the host does, for what it records of
	// itself.
	HostAuthority = "host"
)

// HostKey is the key of the host's own source.
func HostKey() Key { return Key{Plugin: HostPlugin, Connection: HostConnection} }

// Sources is what the host says of its connections: which it has open, and what the history reads of each. The ingest of
// the history implements it. Every method may be called from many goroutines.
type Sources interface {
	// Connected lists the connections the host has open, sorted by plugin and then by connection, without repeats. The
	// caller may keep the list but must not change it.
	Connected() []Key
	// Observe says what the history reads of one connection now. A connection that is not open is [ErrNotConnected]; any
	// other error says that the connection cannot be read just now, and the call is not failed by it. An observation is
	// read, never changed, by the policy, and the source must not change what it returned.
	Observe(ctx context.Context, plugin, connection string) (Observation, error)
}

// HostSource is what the host says of the populations it records of itself. It is a source of its own, and not a connection: the host has it whether or not a connection is
// open, no plugin serves it, and the person's switch of the recording of a connection says nothing of it. The ingest of the history implements it with [Sources].
type HostSource interface {
	// ObserveHost says what the history reads of the host's own populations now: the types the host has listed, in the environment the history named for the host, and of each
	// the scopes that a caller may read now. The host asks its own switches at each call and leaves out a scope that it no longer records, so that what is read of it ends at
	// once and not when it lists again. The host that records none, and a build with no history, answer [ErrNotConnected]; any other error says that they cannot be read just
	// now. An observation is read, never changed, by the policy, and the source must not change what it returned.
	ObserveHost(ctx context.Context) (Observation, error)
}

// Observation is what the history reads of one open connection now: a connection reads from the history only what it is
// itself observing now, whichever connection recorded it.
type Observation struct {
	// Provider is the provider of the connection's route: it names every resource of the connection.
	Provider string
	// Types lists the types the connection observes now, one entry for each type.
	Types []Observed
	// Unobserved lists the types of the connection's plan that it does not observe now, each with why: they are told as
	// ones to ask about again, where a type that is in neither list was never recorded.
	Unobserved []Unobserved
}

// Unobserved is a type of a connection's plan that the connection does not observe now, and why.
type Unobserved struct {
	Type   string
	Reason TypeReason
}

// TypeReason says why a type of a connection's plan is not observed now. It tells a type that nobody reads for the connection
// apart from one that the connection cannot list.
type TypeReason string

const (
	// Pending says that the type is not read yet or not just now: its listing is not taken, it is tried again after an
	// interruption, it was listed in part, or its connection stopped.
	Pending TypeReason = "pending"
	// Refused says that the provider answered the request to read the type with FORBIDDEN or UNAUTHORIZED: the connection
	// cannot list it, and the host does not try again until the connection is planned again.
	Refused TypeReason = "refused"
)

// Observed is a type a connection observes now.
type Observed struct {
	Type string
	// Authority is the authority the host assigns the type for this connection.
	Authority string
	// Environment is the environment the history recorded the type in. Two connections to one cluster share it.
	Environment graphhistory.Environment
	// Scopes lists the scope keys the connection listed, never none. The empty key means every scope of the type.
	Scopes []string
}

// AgentPolicy is the policy for the connections an agent may read, which the relay says of the session of the agent: the unit of an agent is its session, since each of its calls is a
// principal of its own. A session may read a connection when the relay is on, the session is the current one and has not ended, the plugin is switched on and the connection is allowed. It says
// nothing else: which of the connections a session may read are read, how much of each, and what of the host, links and stubs a read of an agent is given, are the rules of this package, and no
// answer of the port widens them.
type AgentPolicy interface {
	// SessionCurrent says whether this is a live session of the current relay epoch. Like Reads, it is a leaf.
	// A watch of global state names no connection and still needs a current session.
	SessionCurrent(session string) bool
	// Reads says whether the session of an agent may read the connection. It answers false for a session it does not know, one that ended and one of an earlier epoch of the relay. It
	// is asked for each connection of each call, at the moment of the call, and nothing of it is kept, so that a change of the relay's settings or the end of the session takes effect at
	// the next read. It is a leaf: this package holds no lock of its own when it asks, and the port must call nothing of this package.
	Reads(session, plugin, connection string) bool
}

// AgentCurrent says whether the relay still knows the session, independently of the connections it may read.
func (p *Policy) AgentCurrent(session string) bool {
	return p.agents != nil && session != "" && p.agents.SessionCurrent(session)
}

// AgentObserver receives invalidations after the relay has released its lock. A nonempty session
// has ended; an empty session asks the observer to check the current connection rules again.
type AgentObserver interface {
	AgentReachChanged(session string)
}

// AgentChanges is the notification port of a mutable [AgentPolicy]. The returned function detaches
// the observer. A change can race a read, so observers must still check Reads on each read.
type AgentChanges interface {
	ObserveAgents(observer AgentObserver) func()
}

// ObserveAgents connects a watch registry to the relay. A policy with no relay or a fixed set of
// permissions has no changes to observe and returns nil.
func (p *Policy) ObserveAgents(observer AgentObserver) func() {
	if changes, ok := p.agents.(AgentChanges); ok {
		return changes.ObserveAgents(observer)
	}
	return nil
}

// Windows is the transport that authenticates the windows of the host. [invocation.AuthenticatedWindows] implements it.
type Windows interface {
	// AdmitCaller returns the scope of the window a call comes from, or an error for a call that no authenticated
	// window made.
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
}

// Policy says what a caller may read. What is open and observed is the sources' alone: a policy only remembers
// the retry times of connections that timed out, never their observations. It is safe for use by many goroutines when its ports are.
type Policy struct {
	sources   Sources
	agents    AgentPolicy
	windows   Windows
	recording func(plugin, connection string) bool
	host      HostSource
	// hostWindows says which windows the host created itself, which the host environment is read by and no other window is.
	hostWindows invocation.HostWindows

	lenders Lenders

	mu   sync.Mutex
	slow map[Key]observationRetry
}

// Option sets a port of a [Policy] that it can do without.
type Option func(*Policy)

// WithAgents sets the policy for agents. Without it an agent reads nothing, and [Policy.Admits] and [Policy.Reach] answer [ErrDenied] for one. An agent that has no session reads nothing either,
// whatever the policy says.
func WithAgents(agents AgentPolicy) Option {
	return func(p *Policy) { p.agents = agents }
}

// WithRecording sets the person's switch of the recording of a connection. A connection it says is not recorded is listed as [NotObserved] and the host is not asked about
// it, so that what the history still holds of it until what records it has stopped is read by no call, whether the call names the connection or not. Without it every
// connection is recorded.
func WithRecording(recording func(plugin, connection string) bool) Option {
	return func(p *Policy) { p.recording = recording }
}

// WithWindows sets the transport that authenticates windows. Without it no call is an authenticated window.
func WithWindows(windows Windows) Option {
	return func(p *Policy) { p.windows = windows }
}

// WithHost sets what the host says of the populations it records of itself. Without it the host has none, and a call that names [HostKey] reads nothing of it.
func WithHost(host HostSource) Option {
	return func(p *Policy) { p.host = host }
}

// WithHostWindows sets the realm that says which windows the host created itself. The host's own source is read by the host and by those windows: the page of a browser and the
// session of the audit gateway are windows too, and read none of it. Without it no window reads the host's own source.
func WithHostWindows(windows invocation.HostWindows) Option {
	return func(p *Policy) { p.hostWindows = windows }
}

// New returns the policy over the connections of sources.
func New(sources Sources, options ...Option) *Policy {
	policy := &Policy{
		sources: sources, agents: nil, windows: nil, recording: nil, host: nil, hostWindows: nil, lenders: nil,
		mu: sync.Mutex{}, slow: nil,
	}
	for _, option := range options {
		option(policy)
	}
	return policy
}

// Admits says whether the kind of a caller reads any graph, and answers [ErrDenied] for one that reads none: a kind that has no rule, an agent while the host gave the
// policy no policy for agents, and an agent that has no session. It asks the host and the policy for agents nothing and names no connection, so a call is refused for its kind before
// anything is done for it; which connections an agent's session reads is the reach's to say.
func (p *Policy) Admits(caller invocation.Principal) error {
	_, err := ruleOf(caller, p.agents)
	return err
}

// Permits says, from the rules alone, whether a caller may read a connection. It asks the host nothing: it does not ask what the connection observes, whether it is open or whether
// the person records it, so it costs no catalog of a plugin and answers the same for a connection that exists and one that does not. It is [Policy.Reach] turned around for one
// connection: a caller that Permits says no to is listed as [NotPermitted] by a Reach that names the connection, and one it says yes to never is, whatever else the host says of the
// connection. A kind that reads nothing, and an agent while the host gave the policy no policy for agents or one that has no session, may read no connection; an agent's session reads what the
// policy for agents says of it, which is asked for the connection and not whether it is open; and an automation reads the one connection of its grant. It says nothing of how much of a connection is
// read, which is the reach's: a caller that is permitted a connection may still read nothing of it.
func (p *Policy) Permits(caller invocation.Principal, key Key) bool {
	rule, err := p.ruleOf(caller)
	return err == nil && rule.permits(key)
}

// AuthenticatedWindow returns the principal of the window a call comes from when the transport authenticated it: a
// native window with the transport's id stamp, or a browser page whose events socket is mapped. A call from anything
// else, a remote audit session included, is not one.
func (p *Policy) AuthenticatedWindow(ctx context.Context) (invocation.Principal, bool) {
	var none invocation.Principal
	if p.windows == nil {
		return none, false
	}
	_, scope, err := p.windows.AdmitCaller(ctx)
	if err != nil {
		return none, false
	}
	return scope.Principal(), true
}
