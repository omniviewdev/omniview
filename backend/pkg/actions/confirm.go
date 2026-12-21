package actions

import (
	"context"
	"maps"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

const (
	confirmationTimeout    = 2 * time.Minute
	confirmationQueueLimit = 16
	// confirmationPageLimit is the most questions of pages' runs that wait for the person at once, on screen or in the line.
	confirmationPageLimit = 8

	confirmationApproved    = "approved"
	confirmationDenied      = "denied"
	confirmationUnavailable = "unavailable"
	confirmationCancelled   = "cancelled"
	confirmationBusy        = "busy"
	confirmationTimedOut    = "timeout"
	// confirmationInternal is the reason of a question that does not match its caller: the host built it wrongly, and nobody is asked.
	confirmationInternal = "internal"
)

// Broker serializes consent prompts and limits the number of queued requests. It keeps two lines of them: the person's, and an automation's. A
// question of an automation run waits in a line of its own for the approver of grants and never in the person's, so that a burst of one cannot
// make a question of the other wait or fail.
type Broker struct {
	person     *lane
	automation *lane
	tracer     trace.Tracer
	// pageShare holds a place for each question of a page's run that is waiting for the person. The line holds 1+confirmationQueueLimit questions of every kind,
	// and the share is smaller than it, so that pages cannot take the whole line: the rest is for the person's own presses.
	pageShare chan struct{}
}

// lane is the line of questions that one approver answers: one is presented at a time, up to confirmationQueueLimit wait behind it, and each
// ends no later than confirmationTimeout after it was asked, queue included.
type lane struct {
	approver   access.Approver
	admitted   chan struct{}
	presenting chan struct{}
}

func newLane(approver access.Approver) *lane {
	return &lane{
		approver:   approver,
		admitted:   make(chan struct{}, 1+confirmationQueueLimit),
		presenting: make(chan struct{}, 1),
	}
}

// BrokerOption sets what a [Broker] can do without.
type BrokerOption func(*Broker)

// WithAutomation sets the approver of the questions of automation runs: the approver of a grant, which answers where a person cannot. Without one, a
// question of an automation run is unavailable, and it is never put to the person's approver.
func WithAutomation(approver access.Approver) BrokerOption {
	return func(b *Broker) {
		if approver != nil {
			b.automation = newLane(approver)
		}
	}
}

// NewBroker creates a broker that puts every question but an automation's to person, the consent window on the desktop. A nil approver, which is
// what a build with no native surface has, fails closed.
func NewBroker(person access.Approver, options ...BrokerOption) *Broker {
	broker := &Broker{person: newLane(person), automation: nil, tracer: resourceTracer(), pageShare: make(chan struct{}, confirmationPageLimit)}
	for _, option := range options {
		option(broker)
	}
	return broker
}

// laneOf returns the line the question of a call waits in, and false for a question that does not match its caller. The line is the admitted principal's, not the
// question's own: a question names its kind, and the host fills it in from the principal, so a question whose kind is not its principal's, or that is an
// automation's and has no admitted principal, was built wrongly and is refused rather than sent anywhere. The line is nil for an automation's question when the
// broker has no approver for it. A question that no principal was admitted for, which only the relay's own questions are, is the person's.
func (b *Broker) laneOf(ctx context.Context, kind string) (*lane, bool) {
	automation := kind == string(invocation.KindAutomation)
	if request, admitted := invocation.FromContext(ctx); admitted {
		if string(request.Principal().Kind()) != kind {
			return nil, false
		}
	} else if automation {
		return nil, false
	}
	if automation {
		return b.automation, true
	}
	return b.person, true
}

// Ask waits for consent. Its deadline includes time waiting for the approver.
// A full queue or an unavailable approver fails closed, and a question that does
// not match the caller it was admitted for is refused as an internal error.
func (b *Broker) Ask(ctx context.Context, req access.Confirmation) (bool, string) {
	if ctx.Err() != nil {
		return false, confirmationCancelled
	}
	if b == nil {
		return false, confirmationUnavailable
	}
	line, matches := b.laneOf(ctx, req.Kind)
	if !matches {
		return false, confirmationInternal
	}
	if line == nil || line.approver == nil {
		return false, confirmationUnavailable
	}
	// A page's question holds a place in the share for as long as it holds its place in the line, and both are given back at one point (lane.leave): a question
	// whose asker has gone still holds its place until the approver lets go of it.
	var share chan struct{}
	if pageLaneOf(ctx) == laneRun {
		select {
		case b.pageShare <- struct{}{}:
			share = b.pageShare
		default:
			return false, confirmationBusy
		}
	}
	req.RequestedAt = time.Now()
	select {
	case line.admitted <- struct{}{}:
	default:
		if share != nil {
			// A page is told the limit, whatever the line is full of; a press in a menu keeps the answer it had.
			<-share
			return false, confirmationBusy
		}
		return false, confirmationUnavailable
	}

	ctx, span := b.tracer.Start(ctx, "resource.action.confirm_wait")
	defer span.End()
	originalScope := req.Target.Scope
	req.Target.Scope = maps.Clone(originalScope)
	reason := line.wait(ctx, &req, share)
	if reason == confirmationApproved && req.Kind == string(invocation.KindAgent) && req.Stage == "exact" {
		if run := agentRunFromContext(ctx); run != nil && run.origin != nil {
			// The approver owns its copy, not the authority's admitted target.
			req.Target.Scope = originalScope
			run.approveFix(originOf(ctx), &req)
		}
	}
	span.SetAttributes(attribute.String("outcome", reason))
	return reason == confirmationApproved, reason
}

// leave gives back the place of a question in the line and, for a page's question, its place in the share.
func (l *lane) leave(share chan struct{}) {
	<-l.admitted
	if share != nil {
		<-share
	}
}

func (l *lane) wait(ctx context.Context, req *access.Confirmation, share chan struct{}) string {
	presentCtx, cancel := context.WithDeadline(ctx, req.RequestedAt.Add(confirmationTimeout))
	defer cancel()

	select {
	case l.presenting <- struct{}{}:
	case <-presentCtx.Done():
		l.leave(share)
		return confirmationStopReason(ctx, presentCtx)
	}

	reply := make(chan string, 1)
	go func() {
		reason := l.present(ctx, presentCtx, req)
		// Hold the presentation slot until Approve returns, even if Ask has
		// already timed out. An uncooperative approver cannot pile up workers.
		l.leave(share)
		<-l.presenting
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

func (l *lane) present(ctx, presentCtx context.Context, req *access.Confirmation) string {
	if stop := confirmationStopReason(ctx, presentCtx); stop != "" {
		return stop
	}
	req.ID = uuid.NewString()
	approved, err := l.approver.Approve(presentCtx, *req)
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
