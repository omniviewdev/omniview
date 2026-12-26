package history_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/history"
)

func (r *rig) resolved(t *testing.T, request string) *history.ResolvedAnswer {
	t.Helper()
	answer, err := r.service.Resolved(context.Background(), request)
	require.NoError(t, err)
	return answer
}

func TestResolvedIsReadInPagesTheLatestFirstWithItsGaps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		r := &rig{registry: problems.New(nil), windows: &windows{}}
		defer r.registry.Close()
		r.service = history.New(r.registry, r.windows)
		source := problems.Source{Name: "alerts", Plugin: "demo", Connection: "c1"}
		r.registry.Watching("demo", "c1", problems.Watched, time.Now())
		for _, key := range []string{"a", "b", "c"} {
			time.Sleep(time.Hour)
			r.registry.Publish(source, []problems.Record{{Key: key, Title: "title " + key}}, nil)
			r.registry.Publish(source, nil, nil)
			time.Sleep(time.Hour)
		}
		r.registry.Watching("demo", "c1", problems.NotConnected, time.Now())
		// A connection that was never read has no line.
		r.registry.Watching("demo", "idle", problems.NotConnected, time.Now())
		synctest.Wait()

		first := r.resolved(t, `{"limit":2}`)
		require.Len(t, first.Rows, 2)
		assert.Equal(t, []string{"title c", "title b"}, []string{first.Rows[0].Row.Title, first.Rows[1].Row.Title})
		assert.Empty(t, first.Rows[0].Row.State, "it is not clearing any more")
		assert.Equal(t, 1, first.Rows[0].Times)
		assert.Equal(t, 3, first.Total)
		assert.True(t, first.Since.Equal(started), "since the application started")
		rest := r.resolved(t, `{"limit":2,"cursor":"`+first.Cursor+`"}`)
		require.Len(t, rest.Rows, 1)
		assert.Equal(t, "title a", rest.Rows[0].Row.Title)
		assert.Empty(t, rest.Cursor)
		require.Len(t, first.Gaps, 1)
		assert.Equal(t, "c1", first.Gaps[0].Connection)
		require.Len(t, first.Gaps[0].Gaps, 1)
		assert.Equal(t, "not connected", first.Gaps[0].Gaps[0].Why)

		later := r.resolved(t, `{"since":"`+first.Rows[0].At.Add(time.Minute+time.Second).Format(time.RFC3339Nano)+`"}`)
		assert.Zero(t, later.Total)

		r.windows.refuse = assert.AnError
		_, err := r.service.Resolved(context.Background(), `{}`)
		require.Error(t, err)
	})
}

type windows struct{ refuse error }

func (w *windows) AdmitCaller(context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var identity invocation.WindowIdentity
	return identity, invocation.NewScope(invocation.KindWindow), w.refuse
}

func (w *windows) OnScopeRetire(func(invocation.WindowIdentity, *invocation.Scope)) {}

type rig struct {
	registry *problems.Registry
	windows  *windows
	service  *history.Service
}
