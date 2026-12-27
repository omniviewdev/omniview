package actions

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type brokerTestApprover func(context.Context, access.Confirmation) (bool, error)

func (p brokerTestApprover) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	return p(ctx, req)
}

type brokerTestDecision struct {
	approved bool
	reason   string
}

func askInBackground(ctx context.Context, b *Broker, req access.Confirmation) <-chan brokerTestDecision {
	result := make(chan brokerTestDecision, 1)
	go func() {
		approved, reason := b.Ask(ctx, req)
		result <- brokerTestDecision{approved: approved, reason: reason}
	}()
	return result
}

func TestBrokerSnapshotsQueuedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan access.Confirmation, 2)
		firstDecision := make(chan struct{})
		releaseFirst := sync.OnceFunc(func() { close(firstDecision) })
		defer releaseFirst()
		b := NewBroker(brokerTestApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
			started <- req
			if req.Title == "first" {
				<-firstDecision
				return false, nil
			}
			return true, nil
		}))

		first := askInBackground(t.Context(), b, access.Confirmation{Title: "first", ID: "caller-chosen"})
		firstReq := <-started
		_, err := uuid.Parse(firstReq.ID)
		require.NoError(t, err)

		scope := map[string]string{"namespace": "original"}
		const arguments = `{"large":9007199254740993,"negativeZero":-0,"exponent":1e-400}`
		submitted := time.Now()
		second := askInBackground(t.Context(), b, access.Confirmation{
			Title: "second", ID: "caller-chosen", ArgumentsJSON: arguments,
			Stage: "exact", ProviderDeclared: true, Incarnation: "object-incarnation",
			Target: invocation.Target{Scope: scope},
		})
		synctest.Wait()
		require.Empty(t, started)
		scope["namespace"] = "caller mutation"
		time.Sleep(time.Second)
		releaseFirst()

		secondReq := <-started
		_, err = uuid.Parse(secondReq.ID)
		require.NoError(t, err)
		require.NotEqual(t, firstReq.ID, secondReq.ID)
		require.Equal(t, submitted, secondReq.RequestedAt)
		require.Equal(t, "original", secondReq.Target.Scope["namespace"])
		secondReq.Target.Scope["namespace"] = "approver mutation"
		require.Equal(t, "caller mutation", scope["namespace"])

		encoded, err := json.Marshal(secondReq)
		require.NoError(t, err)
		var roundTrip access.Confirmation
		require.NoError(t, json.Unmarshal(encoded, &roundTrip))
		require.Equal(t, arguments, roundTrip.ArgumentsJSON)
		require.Equal(t, "exact", roundTrip.Stage)
		require.True(t, roundTrip.ProviderDeclared)
		require.Equal(t, "object-incarnation", roundTrip.Incarnation)
		require.Equal(t, brokerTestDecision{reason: "denied"}, <-first)
		require.Equal(t, brokerTestDecision{approved: true, reason: "approved"}, <-second)
	})
}

func TestBrokerTimeoutIncludesTimeQueued(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan string, 2)
		firstDecision := make(chan struct{})
		releaseFirst := sync.OnceFunc(func() { close(firstDecision) })
		defer releaseFirst()
		secondDecision := make(chan struct{})
		defer close(secondDecision)
		b := NewBroker(brokerTestApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
			started <- req.Title
			if req.Title == "first" {
				<-firstDecision
			} else {
				<-secondDecision
			}
			return true, nil
		}))

		first := askInBackground(t.Context(), b, access.Confirmation{Title: "first"})
		require.Equal(t, "first", <-started)
		time.Sleep(time.Minute)
		submitted := time.Now()
		second := askInBackground(t.Context(), b, access.Confirmation{Title: "second"})
		synctest.Wait()
		time.Sleep(30 * time.Second)
		releaseFirst()

		require.Equal(t, brokerTestDecision{approved: true, reason: "approved"}, <-first)
		require.Equal(t, "second", <-started)
		require.Equal(t, brokerTestDecision{reason: "timeout"}, <-second)
		require.Equal(t, submitted.Add(2*time.Minute), time.Now())
	})
}

func TestBrokerBoundsQueueWhileCancelledApproverStillRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan string, 1+confirmationQueueLimit)
		lateApproval := make(chan struct{})
		releaseApprover := sync.OnceFunc(func() { close(lateApproval) })
		defer releaseApprover()
		b := NewBroker(brokerTestApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
			started <- req.Title
			if req.Title == "late" {
				<-lateApproval
				return true, nil
			}
			return false, nil
		}))

		firstCtx, cancelFirst := context.WithCancel(t.Context())
		defer cancelFirst()
		first := askInBackground(firstCtx, b, access.Confirmation{Title: "late"})
		require.Equal(t, "late", <-started)
		cancelFirst()
		require.Equal(t, brokerTestDecision{reason: "cancelled"}, <-first)

		queueCtx, cancelQueue := context.WithCancel(t.Context())
		defer cancelQueue()
		queued := make([]<-chan brokerTestDecision, confirmationQueueLimit)
		for i := range queued {
			queued[i] = askInBackground(queueCtx, b, access.Confirmation{Title: "queued"})
		}
		synctest.Wait()
		require.Empty(t, started)
		approved, reason := b.Ask(t.Context(), access.Confirmation{})
		require.False(t, approved)
		require.Equal(t, "unavailable", reason)

		cancelQueue()
		for _, reply := range queued {
			require.Equal(t, brokerTestDecision{reason: "cancelled"}, <-reply)
		}
		next := askInBackground(t.Context(), b, access.Confirmation{Title: "next"})
		synctest.Wait()
		require.Empty(t, started)
		releaseApprover()
		require.Equal(t, "next", <-started)
		require.Equal(t, brokerTestDecision{reason: "denied"}, <-next)
	})
}

func TestBrokerNeverPresentsExpiredQueuedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan string, 2)
		release := make(chan struct{})
		releaseApprover := sync.OnceFunc(func() { close(release) })
		defer releaseApprover()
		b := NewBroker(brokerTestApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
			started <- req.Title
			<-release
			return true, nil
		}))

		first := askInBackground(t.Context(), b, access.Confirmation{Title: "first"})
		require.Equal(t, "first", <-started)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		approved, reason := b.Ask(ctx, access.Confirmation{Title: "expired"})
		require.False(t, approved)
		require.Equal(t, "cancelled", reason)
		require.Equal(t, brokerTestDecision{reason: "timeout"}, <-first)
		releaseApprover()
		synctest.Wait()
		require.Empty(t, started)
	})
}

func TestBrokerRejectsReplyBeforeCancellationReachesApprover(t *testing.T) {
	caller, cancelCaller := context.WithCancel(t.Context())
	// Keep the child live to model cancellation delayed in propagation.
	presentCtx, cancelApprover := context.WithTimeout(context.WithoutCancel(caller), time.Minute)
	defer cancelApprover()

	cancelCaller()
	require.Equal(t, "cancelled", confirmationStopReason(caller, presentCtx))
}

func TestBrokerWithoutApproverFailsClosed(t *testing.T) {
	for _, b := range []*Broker{nil, NewBroker(nil)} {
		approved, reason := b.Ask(t.Context(), access.Confirmation{})
		require.False(t, approved)
		require.Equal(t, "unavailable", reason)
	}
}

func TestBrokerConsentSpanReportsOnlyOutcome(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	b := NewBroker(brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) {
		return true, errors.New("private approver error")
	}))
	b.tracer = provider.Tracer("omniview.resource")
	approved, reason := b.Ask(t.Context(), access.Confirmation{
		ArgumentsJSON: `{"private":"token"}`, SessionID: "private session",
		Target: invocation.Target{Object: "private target"},
	})
	require.False(t, approved)
	require.Equal(t, "unavailable", reason)
	spans := recorder.Ended()
	require.Len(t, spans, 1)
	require.Equal(t, "resource.action.confirm_wait", spans[0].Name())
	require.Equal(t, []attribute.KeyValue{attribute.String("outcome", "unavailable")}, spans[0].Attributes())
	require.Empty(t, spans[0].Events())
	require.Empty(t, spans[0].Status().Description)
}

// Who asks is said by the plugin's display name, which the person knows it by, beside its id, which the host knows it by: a name is the plugin's own word.
func TestAPagesQuestionNamesThePluginByNameAndID(t *testing.T) {
	var asked [][2]string
	broker := NewBroker(brokerTestApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
		asked = append(asked, [2]string{req.PageOf, req.PageName})
		return true, nil
	}), WithPluginNames(func(id string) string { return map[string]string{"k8s": "Kubernetes", "same": "same"}[id] }))

	for _, page := range []string{"k8s", "unnamed", "same", ""} {
		approved, _ := broker.Ask(t.Context(), access.Confirmation{Kind: "window", PageOf: page})
		require.True(t, approved)
	}

	require.Equal(t, [][2]string{{"k8s", "Kubernetes"}, {"unnamed", ""}, {"same", ""}, {"", ""}}, asked)
}
