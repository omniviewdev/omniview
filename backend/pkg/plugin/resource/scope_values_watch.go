package resource

import (
	"context"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// maxScopeValuesInterestsPerOwner bounds what one window can ask the host to watch.
const maxScopeValuesInterestsPerOwner = 16

// ScopeValuesChangedPayload is what EventScopeValuesChanged carries: which values changed, never the values.
type ScopeValuesChangedPayload struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
	Dimension    string `json:"dimension"`
}

type scopeValuesKey struct {
	pluginID  string
	route     resourcev2.AccessRoute
	dimension string
}

type scopeValuesWatch struct {
	key  scopeValuesKey
	done chan struct{}
}

type scopeValuesInterest struct {
	id    string
	owner string
	watch *scopeValuesWatch
}

type scopeValuesWatches struct {
	ctrl      *controller
	after     func(time.Duration) <-chan time.Time
	mu        sync.Mutex
	watches   map[scopeValuesKey]*scopeValuesWatch
	interests map[string]*scopeValuesInterest
}

func newScopeValuesWatches(c *controller) *scopeValuesWatches {
	return &scopeValuesWatches{ctrl: c, after: time.After, watches: make(map[scopeValuesKey]*scopeValuesWatch), interests: make(map[string]*scopeValuesInterest)}
}

func (w *scopeValuesWatches) stopAll() {}

func (w *scopeValuesWatches) retireOwner(string) {}

// deliverScopeValuesChanged is a stub: no window is told yet.
func (c *controller) deliverScopeValuesChanged(context.Context, scopeValuesKey, *pluginState) {}

// scopeValuesTarget is what an admission of a watch of a dimension of a connection names: the same target the read of its values (ScopeValues) is admitted with.
func scopeValuesTarget(pluginID string, route resourcev2.AccessRoute, dimension string) invocation.Target {
	return invocation.Target{Provider: pluginID, Connection: route.Connection, Scope: map[string]string{"dimension": dimension}}
}

// WatchScopeValues is a stub that refuses: no watch is opened yet.
func (c *controller) WatchScopeValues(ctx context.Context, pluginID string, route resourcev2.AccessRoute, dimension string) (_ string, retErr error) {
	ctx, err := c.admit(ctx, "resource.WatchScopeValues", scopeValuesTarget(pluginID, route, dimension))
	if err != nil {
		return "", err
	}
	defer finishResource(ctx, &retErr)
	return "", resourcev2.NewError("UNSUPPORTED", "Scope value watching is not implemented.")
}

// CloseScopeValuesWatch is a stub.
func (c *controller) CloseScopeValuesWatch(context.Context, string, string) error { return nil }
