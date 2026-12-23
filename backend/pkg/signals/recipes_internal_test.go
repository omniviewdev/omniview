package signals

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

func invocationHost() invocation.Principal {
	return invocation.NewScope(invocation.KindHost).Principal()
}

// A poll that waits for its next instant keeps the keys of what it read, and no claim that was derived for it.
func TestAWaitingPollKeepsNoDerivedClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		fake.SetCatalog(signals.Catalog{
			Epoch:      "1",
			Evaluators: []signals.Evaluator{{Name: "eval", Source: signals.Source{PluginID: hubtest.Alpha, DatasourceUID: "ds-1"}}},
			Descriptors: []signals.Descriptor{{
				ID: "cpu", Kind: signals.KindSeries, Unit: unit.None, Source: signals.Source{PluginID: hubtest.Alpha, ProviderID: "recipes"},
				Applies: signals.Applies{Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
				Recipe:  &signals.Recipe{ID: "cpu", Evaluator: "eval", Expression: "a", Unit: unit.None},
			}},
		})
		h, err := New(Config{Providers: hubtest.Providers{hubtest.Alpha: fake}, Policy: hubtest.Policy(nil)})
		require.NoError(t, err)
		t.Cleanup(h.Close)
		query := QueryRequest{
			Subjects: []signals.QuerySubject{hubtest.Subject(hubtest.Alpha, "c1", "pods", "a")}, Signals: []string{"cpu"},
			Window: signals.ReadWindow{Current: &signals.CurrentRead{At: time.Now().UnixMicro()}},
		}
		answered := make(chan struct{}, 8)
		interest, err := h.Observe(
			invocationHost(), ObserveRequest{QueryRequest: query, Interval: time.Minute},
			func(context.Context, Answer) { answered <- struct{}{} },
		)
		require.NoError(t, err)
		defer interest.Close()
		<-answered
		synctest.Wait()

		h.mu.Lock()
		defer h.mu.Unlock()
		require.Len(t, h.pollers, 1)
		for r := range h.pollers {
			for _, route := range r.routes {
				require.Nil(t, route.derived)
			}
		}
	})
}
