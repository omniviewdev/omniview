package signals

import (
	"context"
	"errors"
	"sync/atomic"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Config is what the hub stands on. The host builds it from its plugins, its access rules and the person's settings.
type Config struct {
	// Providers finds the provider that serves a plugin. It is required.
	Providers Providers
	// Policy says whether the rules let a caller read a connection. It is required.
	Policy Policy
	// Preferences chooses the source of a signal that two claim. It is optional: a hub without it takes [NativeFirst].
	Preferences Preferences
}

// Hub is the one reader of signals. Every call names the principal it is made for, and the hub asks the rules of package access what that principal may read before it
// looks at a cache, a queue or a provider: a pair that a caller may not read is answered as denied, and nothing is read for it. That check is made for each call, so a cache
// and a coalesced read may be shared between principals, and a result is handed only to a caller that passed it for the pair. The hub imports no window, no plugin and no
// relay, so a headless caller reads as a window does.
//
// A Hub is safe for use by many goroutines.
type Hub struct {
	providers   Providers
	policy      Policy
	preferences Preferences
	closed      atomic.Bool
}

// New returns a hub over the ports of config. It refuses a config that has no providers or no policy: a hub that cannot ask who may read would read for anyone.
func New(config Config) (*Hub, error) {
	if config.Providers == nil {
		return nil, errors.New("signals: the hub needs the providers of the host")
	}
	if config.Policy == nil {
		return nil, errors.New("signals: the hub needs a policy for who may read")
	}
	preferences := config.Preferences
	if preferences == nil {
		preferences = NativeFirst{}
	}
	return &Hub{providers: config.Providers, policy: config.Policy, preferences: preferences, closed: atomic.Bool{}}, nil
}

// Close stops the hub: every call after it is answered as unavailable. It is safe to call more than once.
func (h *Hub) Close() { h.closed.Store(true) }

// deniedMessage is the one sentence of every refusal of the rules, so that a caller learns nothing from it about a connection it may not read: whether the kind has no rule or
// the rule refuses the connection, and whether the connection exists, it is the same words.
const deniedMessage = "the caller may not read the signals of this connection"

// Reach is the first thing every call of the hub does for a connection: it decides whether the caller may read its signals, and finds the provider that would serve them. It
// answers in a fixed order, so that what a caller learns is only what its rules let it:
//
//  1. the rule of the caller's kind: a kind with no rule is [ClassDenied];
//  2. the rules for this connection: a connection they refuse is [ClassDenied], with the same words as step 1;
//  3. availability: a hub that is closed, or a plugin that has no provider now, is [ClassUnavailable];
//  4. only then may a call look at a cache, take a slot or read.
//
// A connection that the caller may not read is the same answer whether or not it exists, and whether or not its plugin has a provider, because the rules come first and ask the
// host nothing. The provider that it returns is the one to read through.
func (h *Hub) Reach(ctx context.Context, caller invocation.Principal, key access.Key) (signals.Provider, error) {
	_, end := startOp(ctx, "signals.reach", attribute.String("signals.plugin", key.Plugin), attribute.String("signals.connection", key.Connection))
	provider, err := h.reach(caller, key)
	end(&err)
	return provider, err
}

func (h *Hub) reach(caller invocation.Principal, key access.Key) (signals.Provider, error) {
	if !h.policy.Permits(caller, key) {
		return nil, &Error{Class: ClassDenied, Message: deniedMessage, cause: access.ErrNotPermitted}
	}
	if h.closed.Load() {
		return nil, NewError(ClassUnavailable, "the hub is closed")
	}
	provider, found := h.providers.Provider(key.Plugin)
	if !found || provider == nil {
		return nil, NewError(ClassUnavailable, "the plugin has no provider of signals now")
	}
	return provider, nil
}

// Prefer returns the index of the candidate that serves a signal of a connection when more than one source claims it: the preferences' choice, and [NativeFirst] when they
// make none that is one of the candidates. It is called with at least two candidates.
func (h *Hub) Prefer(key access.Key, signal string, candidates []signals.Source) int {
	if chosen := h.preferences.Prefer(key, signal, candidates); chosen >= 0 && chosen < len(candidates) {
		return chosen
	}
	return NativeFirst{}.Prefer(key, signal, candidates)
}
