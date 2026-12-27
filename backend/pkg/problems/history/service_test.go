package history_test

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/problems/history"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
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
		r.service = history.New(r.registry, r.windows, &host{})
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

// host says which connections are off, and of which the checks are turned off.
type host struct{ off, unchecked map[string]bool }

func (h *host) Connected(_, connection string) bool { return !h.off[connection] }

func (h *host) Serves(_, connection string) bool {
	return !h.off[connection] && !h.unchecked[connection]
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

func TestWhatResolvedIsServedAsTheOpenListServesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &host{off: map[string]bool{}, unchecked: map[string]bool{}}
		r := &rig{registry: problems.New(nil), windows: &windows{}}
		defer r.registry.Close()
		r.service = history.New(r.registry, r.windows, h)
		started := time.Now()
		for _, connection := range []string{"c1", "c2"} {
			source := problems.Source{Name: "checks", Plugin: "demo", Connection: connection}
			r.registry.Publish(source, []problems.Record{{Key: "f:1", Title: "of " + connection}, {Key: "f:2", Title: "of " + connection}}, nil)
			r.registry.Publish(source, nil, nil)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		served := func() ([]string, int) {
			var titles []string
			cursor := ""
			for {
				page := r.resolved(t, `{"limit":1,"cursor":"`+cursor+`"}`)
				for _, one := range page.Rows {
					titles = append(titles, one.Row.Title)
				}
				if cursor = page.Cursor; cursor == "" {
					return titles, page.Total
				}
			}
		}
		has := func() bool { return r.registry.HasResolved(started, desktop.AccessOf(h).Record) }

		titles, total := served()
		assert.Len(t, titles, 4)
		assert.Equal(t, 4, total)

		h.off["c1"] = true
		titles, total = served()
		assert.Equal(t, []string{"of c2", "of c2"}, titles, "one off and one on, page by page")
		assert.Equal(t, 2, total)

		h.off["c2"] = true
		titles, total = served()
		assert.Empty(t, titles)
		assert.Zero(t, total)
		assert.False(t, has())

		h.off = map[string]bool{}
		_, total = served()
		assert.Equal(t, 4, total, "back with the connection")
		assert.True(t, has())

		h.unchecked["c1"], h.unchecked["c2"] = true, true
		_, total = served()
		assert.Zero(t, total, "checks turned off")
		assert.False(t, has())
	})
}

func TestTheGapsOfAPageAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &rig{registry: problems.New(nil), windows: &windows{}}
		defer r.registry.Close()
		r.service = history.New(r.registry, r.windows, &host{})
		for i := range 600 {
			connection := strconv.Itoa(i)
			r.registry.Watching("demo", connection, problems.Watched, time.Now())
			r.registry.Watching("demo", connection, problems.NotConnected, time.Now())
			time.Sleep(time.Second)
		}
		// One that still lasts is kept, however long ago it began.
		for i := range 600 {
			if i != 0 {
				r.registry.Watching("demo", strconv.Itoa(i), problems.Watched, time.Now())
			}
		}
		synctest.Wait()
		total, lasting := 0, []string{}
		for _, one := range r.resolved(t, `{}`).Gaps {
			total += len(one.Gaps)
			for _, g := range one.Gaps {
				if g.To.IsZero() {
					lasting = append(lasting, one.Connection)
				}
			}
			assert.NotEqual(t, "1", one.Connection, "the oldest that are over go")
		}
		assert.Equal(t, 500, total)
		assert.Equal(t, []string{"0"}, lasting)
		assert.True(t, r.registry.HasGaps(time.Time{}), "Problems has gaps to say")
		assert.False(t, r.registry.HasResolved(time.Time{}, func(*problems.Record) bool { return true }), "and Home nothing")
	})
}

// What resolved together with its cause is one row, one in the total, and so is what one missing thing held up.
func TestAGroupThatResolvedIsOneRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &rig{registry: problems.New(nil), windows: &windows{}}
		defer r.registry.Close()
		r.service = history.New(r.registry, r.windows, &host{})
		source := problems.Source{Name: "checks", Plugin: "demo", Connection: "c1"}
		to := func(key string) problems.Ref { return problems.Ref{Source: source, Key: key} }
		missing := &problems.Thing{Key: "shop/pw", TypeName: "Setting", Name: "pw", State: "missing", Plugin: "demo", Connection: "c1"}
		records := []problems.Record{{Key: "node", Severity: severity.Warning, Title: "node"}}
		links := []problems.Link{}
		for i := range 100 {
			key := strconv.Itoa(i)
			records = append(records, problems.Record{Key: key, Severity: severity.Error, Title: key})
			links = append(links, problems.Link{To: to(key), From: to("node"), Kind: problems.LinkCauses})
		}
		for _, key := range []string{"x", "y"} {
			records = append(records, problems.Record{Key: key, Severity: severity.Error, Title: key})
			links = append(links, problems.Link{To: to(key), Thing: missing, Kind: problems.LinkCauses})
		}
		r.registry.Publish(source, records, nil)
		r.registry.Link(source, links, nil)
		r.registry.Publish(source, nil, nil)
		time.Sleep(time.Hour)
		synctest.Wait()

		answer := r.resolved(t, `{}`)
		assert.Equal(t, 2, answer.Total)
		require.Len(t, answer.Rows, 2)
		byName := map[string]desktop.Row{}
		for _, one := range answer.Rows {
			byName[one.Row.Title] = one.Row
		}
		assert.Equal(t, 100, byName["node"].Under)
		assert.Equal(t, 2, byName["pw"].Under)
		assert.Equal(t, &desktop.RowThing{TypeName: "Setting", State: "missing"}, byName["pw"].Thing)

		first := r.resolved(t, `{"limit":1}`)
		rest := r.resolved(t, `{"limit":1,"cursor":"`+first.Cursor+`"}`)
		require.Len(t, rest.Rows, 1)
		assert.NotEqual(t, first.Rows[0].Row.ID, rest.Rows[0].Row.ID)
		assert.Empty(t, rest.Cursor)
	})
}
