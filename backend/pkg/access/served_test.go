package access_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// ServedBy names the plugin of a type in an environment from every connection that is open: no rule of a caller, no switch of recording and no bound of a call narrows it. It never names the
// host's own source, which is no connection and no plugin's.
func TestServedByNamesThePluginOfATypeFromEveryOpenConnection(t *testing.T) {
	const acmeEnv, globexEnv, hostEnv = graphhistory.Environment("E-ACME"), graphhistory.Environment("E-GLOBEX"), graphhistory.Environment("E-HOST")
	sources := accesstest.NewSources(
		accesstest.Observing("acme", "c1", acmeEnv, "gadgets"),
		accesstest.Observing("globex", "g1", globexEnv, "widgets", "gizmos"),
	)
	policy := access.New(sources,
		access.WithRecording(func(plugin, _ string) bool { return plugin != "globex" }),
		access.WithHost(accesstest.Hosted(hostEnv, "connections")),
	)
	ctx := context.Background()

	plugin, found := policy.ServedBy(ctx, globexEnv, "widgets")
	assert.True(t, found)
	assert.Equal(t, "globex", plugin, "a connection that the person does not record still serves its types")

	plugin, found = policy.ServedBy(ctx, acmeEnv, "gadgets")
	assert.True(t, found)
	assert.Equal(t, "acme", plugin)

	_, found = policy.ServedBy(ctx, acmeEnv, "widgets")
	assert.False(t, found, "a type is served in an environment, and another plugin's environment does not serve it")
	_, found = policy.ServedBy(ctx, hostEnv, "connections")
	assert.False(t, found, "what the host records of itself is no plugin's")
	_, found = policy.ServedBy(ctx, "E-NOBODY", "gadgets")
	assert.False(t, found)

	ended, cancel := context.WithCancel(ctx)
	cancel()
	failing := access.New(failingSources{Sources: sources})
	_, found = failing.ServedBy(ended, acmeEnv, "gadgets")
	assert.False(t, found, "a call that ended names nothing")
}

// failingSources says that every connection fails to be observed, as a plugin that does not answer does.
type failingSources struct{ *accesstest.Sources }

func (s failingSources) Observe(ctx context.Context, _, _ string) (access.Observation, error) {
	return access.Observation{}, ctx.Err()
}
