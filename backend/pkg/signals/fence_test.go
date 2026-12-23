package signals_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// restarting is the providers of a host whose plugin restarts while the hub looks its provider up: what admitted the
// subjects of the call is gone, and the provider that the hub is handed is the one that replaced it.
type restarting struct {
	provider signals.Provider
	gone     atomic.Bool
}

func (r *restarting) Provider(string) (signals.Provider, bool) {
	r.gone.Store(true)
	return r.provider, true
}

func (r *restarting) current() error {
	if r.gone.Load() {
		return errors.New("the run that admitted the subjects is over")
	}
	return nil
}

func boxes() []signals.QuerySubject {
	return []signals.QuerySubject{hubtest.Subject(hubtest.Alpha, connection, "box", "one")}
}

// A caller admits its subjects before it calls. Whatever replaces what admitted them before the hub has the provider is
// told nothing about them.
func TestAReadWhoseAdmissionIsGoneAsksNoProvider(t *testing.T) {
	calls := map[string]func(*hub.Hub, hub.QueryRequest) error{
		"query": func(h *hub.Hub, q hub.QueryRequest) error {
			_, err := h.Query(context.Background(), host(), q)
			return err
		},
		"read": func(h *hub.Hub, q hub.QueryRequest) error {
			_, err := h.Read(context.Background(), host(), hub.ReadRequest{QueryRequest: q})
			return err
		},
		"catalog": func(h *hub.Hub, q hub.QueryRequest) error {
			_, err := h.Catalog(context.Background(), host(), hub.CatalogRequest{Subject: q.Subjects[0], Current: q.Current, Window: nil, Live: false})
			return err
		},
		"observe": func(h *hub.Hub, q hub.QueryRequest) error {
			interest, err := h.Observe(host(), hub.ObserveRequest{QueryRequest: q}, func(context.Context, hub.Answer) {})
			if err != nil {
				return err
			}
			select {
			case <-interest.Done():
				return hub.NewError(hub.ClassUnavailable)
			case <-time.After(time.Minute):
				interest.Close()
				return nil
			}
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := hubtest.NewFake()
				fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
				fake.OnQuery(echo)
				providers := &restarting{provider: fake}
				h := configured(t, hub.Config{Providers: providers})

				err := call(h, hub.QueryRequest{
					Subjects: boxes(), Signals: []string{"cpu"}, Current: providers.current,
					Window: signals.ReadWindow{Current: &signals.CurrentRead{At: micro(0)}},
				})

				require.Equal(t, hub.ClassUnavailable, hub.ClassOf(err), "%v", err)
				assert.Empty(t, fake.Queries())
				require.Zero(t, h.Diagnostics().Interests, "nothing is kept of the call")
			})
		})
	}
}

// The plugin id of a subject is the caller's text until the host has a provider for it.
func TestTheReachSpanNamesOnlyAPluginThatHasAProvider(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	synctest.Test(t, func(t *testing.T) {
		h, _ := setup(t, "cpu")
		unknown := hubtest.Subject("caller-text", connection, "box", "one")

		_, err := h.Catalog(t.Context(), host(), hub.CatalogRequest{Subject: unknown})
		require.Equal(t, hub.ClassUnavailable, hub.ClassOf(err))
		_, err = h.Catalog(t.Context(), host(), hub.CatalogRequest{Subject: boxes()[0]})
		require.NoError(t, err)
	})

	var plugins []string
	for _, span := range recorder.Ended() {
		for _, attribute := range span.Attributes() {
			assert.NotContains(t, attribute.Value.String(), "caller-text", "%s %s", span.Name(), attribute.Key)
			if attribute.Key == "signals.plugin" {
				plugins = append(plugins, attribute.Value.AsString())
			}
		}
	}
	assert.Equal(t, []string{hubtest.Alpha}, plugins)
}

// closing runs a query whose provider does not return until the test releases it, whatever becomes of its context, and
// closes the hub while the call is inside the provider. It returns when Close was called, what releases the call and
// what closes when Close returns.
func closing(t *testing.T) (time.Time, func(), <-chan struct{}) {
	t.Helper()
	held := make(chan struct{})
	entered := make(chan struct{}, 1)
	h, fake := setup(t, "cpu")
	fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
		entered <- struct{}{}
		<-held
		return signals.QueryResponse{}, nil
	})
	answered := make(chan error, 1)
	go func() {
		_, err := h.Query(context.Background(), host(), hub.QueryRequest{
			Subjects: boxes(), Signals: []string{"cpu"}, Window: signals.ReadWindow{Current: &signals.CurrentRead{At: micro(0)}},
		})
		answered <- err
	}()
	<-entered
	done := make(chan struct{})
	started := time.Now()
	go func() {
		h.Close()
		close(done)
	}()
	require.Equal(t, hub.ClassUnavailable, hub.ClassOf(<-answered), "the reader is answered at once")
	synctest.Wait()
	return started, func() { close(held) }, done
}

func TestCloseWaitsForTheCallsInsideProviders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, release, closed := closing(t)
		select {
		case <-closed:
			assert.Fail(t, "Close returned while a call was inside a provider")
		default:
		}

		release()
		<-closed
	})
}

// A provider that ignores cancellation holds the host's shutdown for the drain's bound and no longer.
func TestCloseGivesUpOnACallThatNeverReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started, release, closed := closing(t)

		<-closed

		assert.Equal(t, hub.DrainTimeout, time.Since(started))
		release()
		synctest.Wait()
	})
}
