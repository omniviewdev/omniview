package desktop_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/leftopen"
	"github.com/omniviewdev/omniview/backend/pkg/leftopen/desktop"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type windows struct{ own bool }

func (w windows) HostWindow(invocation.Principal) bool { return w.own }

func (windows) AdmitCaller(context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var identity invocation.WindowIdentity
	return identity, invocation.NewScope(invocation.KindWindow), nil
}

// A page of a plugin, a browser page and a remote window are no window that the host created.
func TestOnlyTheHostsOwnWindowReadsTheList(t *testing.T) {
	store := leftopen.Open(leftopen.Config{})
	t.Cleanup(store.Close)
	_, err := desktop.New(store, windows{own: false}).List(t.Context())
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(desktop.New(store, windows{own: false}).Dismiss(t.Context(), "x")))
	list, err := desktop.New(store, windows{own: true}).List(t.Context())
	require.NoError(t, err)
	require.Empty(t, list.Entries)
}
