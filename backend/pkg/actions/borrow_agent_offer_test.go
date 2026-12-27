package actions

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A borrowed action that the grant could never serve is not offered to agents. One whose owner does not run stays listed.
func TestAgentsKeepTheBorrowedActionsOfAStoppedOwner(t *testing.T) {
	r := newBorrowRig(t)
	lending := &fakeBorrowing{}
	r.hub.SetBorrowing(lending)
	offered := func(code string) bool {
		lending.set(func() {
			lending.may = func(sdkaction.Descriptor) error { return resourcev2.NewError(code, "no") }
		})
		list, _, err := r.hub.ObserveAgentActions(invocation.HostContext(t.Context()), borrowConsumer,
			resourcev2.AccessRoute{Connection: borrowedRoute1})
		require.NoError(t, err)
		return slices.ContainsFunc(list, func(d sdkaction.Descriptor) bool { return d.ID == "borrow" })
	}

	require.True(t, offered("OWNER_UNAVAILABLE"))
	require.False(t, offered("GRANT_DENIED"))
}
