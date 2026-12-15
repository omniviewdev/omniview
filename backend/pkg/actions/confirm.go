package actions

import (
	"context"
	"maps"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

const (
	confirmationTimeout    = 2 * time.Minute
	confirmationQueueLimit = 16

	confirmationApproved    = "approved"
	confirmationDenied      = "denied"
	confirmationUnavailable = "unavailable"
	confirmationCancelled   = "cancelled"
	confirmationTimedOut    = "timeout"
)

// Broker serializes consent prompts and limits the number of queued requests.
type Broker struct {
	approver   access.Approver
	admitted   chan struct{}
	presenting chan struct{}
	tracer     trace.Tracer
}

// NewBroker creates a broker that puts every question to approver, the consent window on the desktop. A nil approver, which is what a build
// with no native surface has, fails closed.
func NewBroker(approver access.Approver) *Broker {
	return &Broker{
		approver:   approver,
		admitted:   make(chan struct{}, 1+confirmationQueueLimit),
		presenting: make(chan struct{}, 1),
		tracer:     resourceTracer(),
	}
}

// Ask waits for consent. Its deadline includes time waiting for the approver.
// A full queue or an unavailable approver fails closed.
func (b *Broker) Ask(ctx context.Context, req access.Confirmation) (bool, string) {
	if ctx.Err() != nil {
		return false, confirmationCancelled
	}
	if b == nil || b.approver == nil {
		return false, confirmationUnavailable
	}
	req.RequestedAt = time.Now()
	select {
	case b.admitted <- struct{}{}:
	default:
		return false, confirmationUnavailable
	}

	ctx, span := b.tracer.Start(ctx, "resource.action.confirm_wait")
	defer span.End()
	req.Target.Scope = maps.Clone(req.Target.Scope)
	reason := b.wait(ctx, &req)
	span.SetAttributes(attribute.String("outcome", reason))
	return reason == confirmationApproved, reason
}

func (b *Broker) wait(ctx context.Context, req *access.Confirmation) string {
	presentCtx, cancel := context.WithDeadline(ctx, req.RequestedAt.Add(confirmationTimeout))
	defer cancel()

	select {
	case b.presenting <- struct{}{}:
	case <-presentCtx.Done():
		<-b.admitted
		return confirmationStopReason(ctx, presentCtx)
	}

	reply := make(chan string, 1)
	go func() {
		reason := b.present(ctx, presentCtx, req)
		// Hold the presentation slot until Approve returns, even if Ask has
		// already timed out. An uncooperative approver cannot pile up workers.
		<-b.admitted
		<-b.presenting
		reply <- reason
	}()

	select {
	case reason := <-reply:
		if stop := confirmationStopReason(ctx, presentCtx); stop != "" {
			return stop
		}
		return reason
	case <-presentCtx.Done():
		return confirmationStopReason(ctx, presentCtx)
	}
}

func (b *Broker) present(ctx, presentCtx context.Context, req *access.Confirmation) string {
	if stop := confirmationStopReason(ctx, presentCtx); stop != "" {
		return stop
	}
	req.ID = uuid.NewString()
	approved, err := b.approver.Approve(presentCtx, *req)
	if err != nil {
		return confirmationUnavailable
	}
	if approved {
		return confirmationApproved
	}
	return confirmationDenied
}

func confirmationStopReason(ctx, presentCtx context.Context) string {
	deadline, _ := presentCtx.Deadline()
	presentErr := presentCtx.Err()
	callerDeadline, hasCallerDeadline := ctx.Deadline()
	now := time.Now()
	// Check the caller directly: cancellation may not have reached the
	// approver yet. Check the clock before accepting a reply, too.
	if ctx.Err() != nil || (hasCallerDeadline && !now.Before(callerDeadline)) {
		return confirmationCancelled
	}
	if presentErr != nil || !now.Before(deadline) {
		return confirmationTimedOut
	}
	return ""
}
