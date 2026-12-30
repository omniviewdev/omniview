package resource

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// hangingPage gives an owner n views, each of a source of its own whose plugin does not end the read when it is asked to.
func hangingPage(t *testing.T, ctrl *controller, owner, page string, n int) []string {
	t.Helper()
	sc := ctrl.sources
	ids := make([]string, 0, n)
	for i := range n {
		key := fmt.Sprintf("%s-%d", page, i)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		t.Cleanup(func() { close(done) })
		s := &sourceSession{
			coordinator: sc, key: key, pluginID: "p1", target: resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: "conn"}},
			ctx: ctx, cancel: cancel, done: done, views: make(map[string]*sourceView),
		}
		interest := &sourceInterest{id: key, owner: owner, window: true, ctx: ctx, session: s}
		v := newSourceView(s, key, owner, "target")
		require.NoError(t, sc.delivery.TakeView(owner))
		sc.mu.Lock()
		sc.sessions[key], sc.interests[key] = s, interest
		s.addOwnerLocked(interest)
		s.views[v.id], sc.views[v.id], sc.viewInterests[v.id] = v, v, interest
		sc.mu.Unlock()
		ids = append(ids, v.id)
	}
	return ids
}

func TestAPluginThatHangsHoldsBackNoPageAndAnEndTouchesNothingOfALaterPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl := &controller{}
		ctrl.sources = newSourceCoordinator(ctrl)
		ctrl.scopeWatches = newScopeValuesWatches(ctrl)
		held := func() (int, int, int) {
			sc := ctrl.sources
			sc.mu.Lock()
			defer sc.mu.Unlock()
			return len(sc.views), len(sc.interests), len(sc.sessions)
		}
		started := time.Now()
		hangingPage(t, ctrl, "other", "other", 2)
		hangingPage(t, ctrl, "owner", "first", 6)

		ctrl.EndSourcePage("owner")
		views, _, _ := held()
		require.Equal(t, 2, views, "the views of the page are out of the books when the next one is answered")
		hangingPage(t, ctrl, "owner", "second", 6)
		time.Sleep(time.Second)
		ctrl.EndSourcePage("owner")
		third := hangingPage(t, ctrl, "owner", "third", 6)
		require.Equal(t, time.Second, time.Since(started), "neither page waited for the plugin")

		time.Sleep(time.Minute)
		synctest.Wait()

		views, interests, sessions := held()
		assert.Equal(t, 8, views)
		assert.Equal(t, 8, interests)
		assert.Equal(t, 8, sessions)
		for _, id := range third {
			v := ctrl.sources.views[id]
			require.NotNil(t, v)
			assert.False(t, v.detached.Load())
			assert.False(t, v.closed)
			require.NoError(t, v.session.ctx.Err(), "its source reads on")
		}
	})
}
