package resource

import (
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The sessions the host follows for itself (source_follow.go). No page waits for them, so they count in the background
// allowance (source_coordinator.go) and can use up none of the pages'.

func followTest(t *testing.T, ctrl *controller, target ResolvedTarget) (*sourceInterest, error) {
	t.Helper()
	route := resourcev2.AccessRoute{Connection: target.Target.Route.Connection}
	_, _, work, cleanup, err := ctrl.operationGeneration(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	defer cleanup()
	_, catalog, err := ctrl.routeCatalog(work, "p1", route)
	require.NoError(t, err)
	interest, _, err := ctrl.followSource(t.Context(), sourceFollow{
		pluginID: "p1", connection: route.Connection, typ: target.Target.Type, target: target.Target,
		revision: catalog.Revision, updates: "required",
	})
	return interest, err
}

// fillAllowance holds every interest of one allowance, and returns a function that takes them out again.
func fillAllowance(ctrl *controller, background bool) func() {
	sc := ctrl.sources
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.interests == nil {
		sc.interests = make(map[string]*sourceInterest)
	}
	for i := range maxSourceViews {
		id := "held-" + strconv.Itoa(i)
		sc.interests[id] = &sourceInterest{id: id, background: background}
	}
	return func() {
		sc.mu.Lock()
		defer sc.mu.Unlock()
		for i := range maxSourceViews {
			delete(sc.interests, "held-"+strconv.Itoa(i))
		}
	}
}

func TestAFollowCanUseUpNoneOfThePagesAllowance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		release := fillAllowance(ctrl, true)
		defer release()

		_, err := followTest(t, ctrl, target)
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "a follow is background work")
		require.Empty(t, provider.opens, "the plugin was asked for nothing")

		window := newWindow()
		opened, err := ctrl.openView(windowContext(window), "p1",
			HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err, "a window is not refused for what is read in the background")
		require.NoError(t, ctrl.closeView(windowContext(window), "p1", opened.ViewID))
	})
}

func TestAFollowOpensWhenThePagesAllowanceIsUsed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		defer fillAllowance(ctrl, false)()

		interest, err := followTest(t, ctrl, target)
		require.NoError(t, err)
		synctest.Wait()
		require.Len(t, provider.opens, 1)
		ctrl.sources.releaseInterest(interest)
	})
}

func TestAFollowJoinsASessionThatIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		first, err := followTest(t, ctrl, target)
		require.NoError(t, err)
		defer ctrl.sources.releaseInterest(first)
		synctest.Wait()

		second, err := followTest(t, ctrl, target)

		require.NoError(t, err)
		require.Same(t, first.session, second.session)
		require.Len(t, provider.opens, 1, "no second watch")
		ctrl.sources.releaseInterest(second)
	})
}
