package signals_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// A current read that names no instant is of now, on a grid that lets the reads of one step share an answer: no provider
// is asked for the first instant there is.
func TestACurrentReadOfNoInstantIsOfNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		time.Sleep(7 * time.Second)
		q := current("a", "cpu")
		q.Window.Current.At = 0
		want := time.Now().Truncate(hub.CurrentStep).UnixMicro()

		mustQuery(t, h, q)
		time.Sleep(time.Second)
		_, err := h.Read(t.Context(), host(), hub.ReadRequest{QueryRequest: q})
		require.NoError(t, err)

		queries := fake.Queries()
		require.Len(t, queries, 1, "the reads of one step share the answer")
		assert.Equal(t, want, queries[0].Window.Current.At)
		assert.Zero(t, q.Window.Current.At, "what the caller holds is not changed")

		// An observation moves on from that instant.
		time.Sleep(hub.CacheTTL)
		from := time.Now().Truncate(hub.CurrentStep).UnixMicro()
		interest, answers := observe(t, h, host(), q, hub.PollFloor)
		defer interest.Close()
		<-answers
		<-answers
		queries = fake.Queries()
		require.Len(t, queries, 3)
		assert.Equal(t, from, queries[1].Window.Current.At)
		assert.Equal(t, from+hub.PollFloor.Microseconds(), queries[2].Window.Current.At)
	})
}

// A call that the host has gated itself is read under the rules that it gives in place of the caller's: another call of
// the same caller is held to the policy as ever.
func TestACallUnderItsOwnRulesReadsWhatTheyPermit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		fake.OnQuery(echo)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}})
		agent := invocation.ForAgent("session").Principal()
		ask := func(rules func(access.Key) bool) (hub.Answer, error) {
			q := current("a", "cpu")
			q.Rules = rules
			return h.Query(t.Context(), agent, q)
		}

		_, err := ask(nil)
		require.ErrorIs(t, err, hub.NewError(hub.ClassDenied))
		_, err = ask(func(access.Key) bool { return false })
		require.ErrorIs(t, err, hub.NewError(hub.ClassDenied))
		assert.Empty(t, fake.Calls())

		answer, err := ask(func(key access.Key) bool { return key == route(hubtest.Alpha, connection) })
		require.NoError(t, err)
		require.Len(t, answer.Frames, 1)
		assert.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
		_, err = h.Catalog(context.Background(), agent, hub.CatalogRequest{Subject: pods("a")[0]})
		require.ErrorIs(t, err, hub.NewError(hub.ClassDenied), "a catalog too")
	})
}
