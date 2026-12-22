package signals

import (
	"cmp"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Providers is where the hub finds the provider that serves a plugin. The host's implementation is the signals controller (backend/pkg/plugin/signalsprovider), whose Retiring
// wrapper tells the hub, with [Hub.Retire], of every start, stop and crash of a plugin; the hub imports no plugin. It may be called from many goroutines, and it answers false for a
// plugin that has no provider now, which the hub tells a caller as unavailable.
type Providers interface {
	Provider(plugin string) (signals.Provider, bool)
}

// Policy says whether the rules let a caller read the signals of a connection. [access.Policy] implements it.
// The hub asks before a cache, queue or provider and again on delivery. It holds no rule of its own.
type Policy interface {
	Permits(caller invocation.Principal, key access.Key) bool
}

var _ Policy = (*access.Policy)(nil)

// Preferences says which source serves a signal of a connection when more than one claims it. The person's choice is S4's to persist; a hub with none takes [NativeFirst].
type Preferences interface {
	// Prefer returns the index of the candidate that serves the signal of the connection. The candidates are the sources that claim it, at least two, and the answer is an
	// index into them. An answer that is not one is taken as a refusal to choose, and the hub falls back to [NativeFirst].
	Prefer(key access.Key, signal string, candidates []signals.Source) int
}

// NativeFirst is the choice of a hub that has no preferences: a native source before any other, then the plugin id, then the datasource, in the order of the texts. Two
// candidates that are alike in every one of them are chosen between by position, so the choice does not depend on the order that a map was walked.
type NativeFirst struct{}

// Prefer returns the index of the first candidate in the order above.
func (NativeFirst) Prefer(_ access.Key, _ string, candidates []signals.Source) int {
	best := -1
	var chosen *signals.Source
	for i := range candidates {
		if chosen == nil || nativeBefore(&candidates[i], chosen) {
			best, chosen = i, &candidates[i]
		}
	}
	return best
}

func nativeBefore(a, b *signals.Source) bool {
	if a.Native != b.Native {
		return a.Native
	}
	order := slices.Compare(
		[]string{a.PluginID, a.ProviderID, a.DatasourceKind, a.DatasourceUID},
		[]string{b.PluginID, b.ProviderID, b.DatasourceKind, b.DatasourceUID},
	)
	return cmp.Less(order, 0)
}
