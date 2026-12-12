package actions

import (
	"context"
	"maps"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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

// Confirmation describes one host-admitted request awaiting user consent.
type Confirmation struct {
	ID             string `json:"id"`
	MCPName        string `json:"mcpName"`
	PluginID       string `json:"pluginID"`
	PluginName     string `json:"pluginName"`
	ConnectionID   string `json:"connectionID"`
	ConnectionName string `json:"connectionName"`
	// ArgumentsJSON stays text so JavaScript cannot round numbers before display.
	ArgumentsJSON    string            `json:"argumentsJSON"`
	RequestedAt      time.Time         `json:"requestedAt"`
	Origin           string            `json:"origin"`
	CredentialID     string            `json:"credentialID"`
	SessionID        string            `json:"sessionID"`
	InvocationID     string            `json:"invocationID"`
	Target           invocation.Target `json:"target"`
	PolicyRevision   uint64            `json:"policyRevision"`
	CatalogRevision  uint64            `json:"catalogRevision"`
	Stage            string            `json:"stage"` // group, exact, or settings
	Title            string            `json:"title"`
	Message          string            `json:"message"`
	Label            string            `json:"label"`
	Effect           string            `json:"effect"`
	ProviderDeclared bool              `json:"providerDeclared"`
	DescriptorDigest string            `json:"descriptorDigest"`
	Generation       string            `json:"generation"`
	Incarnation      string            `json:"incarnation"`
}

// Presenter synchronously requests a decision in a private consent surface.
// It must stop presenting when ctx ends and must not return approval on error.
type Presenter interface {
	Present(context.Context, Confirmation) (bool, error)
}

// Broker serializes consent prompts and limits the number of queued requests.
type Broker struct {
	presenter  Presenter
	admitted   chan struct{}
	presenting chan struct{}
	tracer     trace.Tracer
}

// NewBroker creates a broker with the supplied private presenter.
func NewBroker(p Presenter) *Broker {
	return &Broker{
		presenter:  p,
		admitted:   make(chan struct{}, 1+confirmationQueueLimit),
		presenting: make(chan struct{}, 1),
		tracer:     resourceTracer(),
	}
}

// Ask waits for consent. Its deadline includes time waiting for the presenter.
// A full queue or an unavailable presenter fails closed.
func (b *Broker) Ask(ctx context.Context, req Confirmation) (bool, string) {
	if ctx.Err() != nil {
		return false, confirmationCancelled
	}
	if b == nil || b.presenter == nil {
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

func (b *Broker) wait(ctx context.Context, req *Confirmation) string {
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
		// Hold the presentation slot until Present returns, even if Ask has
		// already timed out. An uncooperative presenter cannot pile up workers.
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

func (b *Broker) present(ctx, presentCtx context.Context, req *Confirmation) string {
	if stop := confirmationStopReason(ctx, presentCtx); stop != "" {
		return stop
	}
	req.ID = uuid.NewString()
	approved, err := b.presenter.Present(presentCtx, *req)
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
	// presenter yet. Check the clock before accepting a reply, too.
	if ctx.Err() != nil || (hasCallerDeadline && !now.Before(callerDeadline)) {
		return confirmationCancelled
	}
	if presentErr != nil || !now.Before(deadline) {
		return confirmationTimedOut
	}
	return ""
}
