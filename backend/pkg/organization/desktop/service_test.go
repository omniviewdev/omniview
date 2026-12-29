package desktop_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/organization/desktop"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type windows struct{ kind invocation.Kind }

func (w windows) AdmitCaller(context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var identity invocation.WindowIdentity
	return identity, invocation.NewScope(w.kind), nil
}

func TestAWindowSaysWhatWasOpened(t *testing.T) {
	service, err := organization.Open(organization.Options{Dir: t.TempDir(), Channel: "stable", Logger: logging.NewNop()})
	require.NoError(t, err)
	t.Cleanup(service.Close)
	service.Listed("acme", []organization.Listed{{Connection: "a", Name: "a"}, {Connection: "b", Name: "b"}})

	require.NoError(t, desktop.New(service, windows{invocation.KindWindow}).Opened(t.Context(), "acme", "b"))
	assert.Equal(t, "b", service.Home().Apps[0].Last)
	require.NoError(t, desktop.New(service, windows{invocation.KindWindow}).Confirm(t.Context(), 1))

	service.Lay("acme", organization.Rows{Favourites: []string{"old"}}, nil)
	require.Equal(t, 1, service.Home().Favourites.Unlisted)
	require.NoError(t, desktop.New(service, windows{invocation.KindWindow}).PutAway(t.Context(), "acme", "old", true))
	assert.Zero(t, service.Home().Favourites.Unlisted)

	err = desktop.New(service, windows{invocation.KindWindow}).PutAway(t.Context(), "acme", "b", true)
	assert.Equal(t, "CONFLICT", resourcev2.ErrorCode(err), "one that is listed stays, and the window is told")

	for _, kind := range []invocation.Kind{invocation.KindAgent, invocation.KindPlugin} {
		err = desktop.New(service, windows{kind}).Opened(t.Context(), "acme", "a")
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), kind)
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(desktop.New(service, windows{kind}).PutAway(t.Context(), "acme", "old", false)), kind)
	}
	assert.Equal(t, "b", service.Home().Apps[0].Last)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(desktop.New(nil, windows{invocation.KindWindow}).Opened(t.Context(), "acme", "a")))
}
