package actions

import (
	"context"
	"maps"
	"sync"
	"sync/atomic"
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
	// confirmationPagePerWindow is the most of those places that one window holds, through runs and confirming reads together. Without it one window could take the
	// whole share and another window's page would be refused for room.
	confirmationPagePerWindow = 4

	confirmationApproved    = "approved"
	confirmationDenied      = "denied"
	confirmationUnavailable = "unavailable"
	confirmationCancelled   = "cancelled"
	confirmationBusy        = "busy"
	confirmationTimedOut    = "timeout"
	// confirmationPaused is the reason of a page's question that was not put to the person, because they refused the like of it a moment ago (pageAsk).
	confirmationPaused = "paused"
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
	// pageWindows counts the places of the share that each window holds.
	pageWindows pageWindows
	// pluginName is what a plugin's manifest calls it, or empty: see [WithPluginNames].
	pluginName func(pluginID string) string
}

// pageWindows counts, for each window, the places of the pages' share that its pages' questions hold. The zero value is ready.
type pageWindows struct {
	mu   sync.Mutex
	held map[invocation.Principal]int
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

// WithPluginNames has a page's question name its plugin as a person knows it, beside its id. Without a name that can be shown the id stands alone.
func WithPluginNames(name func(pluginID string) string) BrokerOption {
	return func(b *Broker) { b.pluginName = name }
}

// NewBroker creates a broker that puts every question but an automation's to person, the consent window on the desktop. A nil approver, which is
// what a build with no native surface has, fails closed.
func NewBroker(person access.Approver, options ...BrokerOption) *Broker {
	broker := &Broker{person: newLane(person), automation: nil, tracer: resourceTracer(), pageShare: make(chan struct{}, confirmationPageLimit), pageWindows: pageWindows{mu: sync.Mutex{}, held: nil}, pluginName: nil}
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

// seat is a question's place in its line, and for a page's question in the pages' share: taken by reserve, and given back when the question it is used
// for is answered, or by release when none is asked.
type seat struct {
	line  *lane
	hold  func()
	taken atomic.Bool
}

// release gives back a place that no question was asked in.
func (s *seat) release() {
	if s != nil && s.taken.CompareAndSwap(false, true) {
		s.line.leave(s.hold)
	}
}

type shownKey struct{}

// OnShown returns ctx with shown to be called when the question asked with it is put to the approver: one that is refused, or that still waits for its turn when it
// ends, was never seen.
func OnShown(ctx context.Context, shown func()) context.Context {
	return context.WithValue(ctx, shownKey{}, shown)
}

// Ask waits for consent. Its deadline includes time waiting for the approver.
// A full queue or an unavailable approver fails closed, and a question that does
// not match the caller it was admitted for is refused as an internal error.
func (b *Broker) Ask(ctx context.Context, req access.Confirmation) (bool, string) {
	place, reason := b.reserve(ctx, req.Kind)
	if reason != "" {
		return false, reason
	}
	return b.askIn(ctx, place, req)
}

// reserve takes the place a question of the kind would wait in, or says why none can be asked.
func (b *Broker) reserve(ctx context.Context, kind string) (*seat, string) {
	if ctx.Err() != nil {
		return nil, confirmationCancelled
	}
	if b == nil {
		return nil, confirmationUnavailable
	}
	line, matches := b.laneOf(ctx, kind)
	if !matches {
		return nil, confirmationInternal
	}
	if line == nil || line.approver == nil {
		return nil, confirmationUnavailable
	}
	// A page's question holds a place in the share for as long as it holds its place in the line, and both are given back at one point (lane.leave): a question
	// whose asker has gone still holds its place until the approver lets go of it.
	var hold func()
	if pageLaneOf(ctx) != "" {
		var held bool
		if hold, held = b.holdPagePlace(ctx); !held {
			return nil, confirmationBusy
		}
	}
	select {
	case line.admitted <- struct{}{}:
	default:
		if hold != nil {
			// A page is told the limit, whatever the line is full of; a press in a menu keeps the answer it had.
			hold()
			return nil, confirmationBusy
		}
		return nil, confirmationUnavailable
	}
	return &seat{line: line, hold: hold, taken: atomic.Bool{}}, ""
}

// askIn asks a question in a place reserve took for it.
func (b *Broker) askIn(ctx context.Context, place *seat, req access.Confirmation) (bool, string) {
	if ctx.Err() != nil {
		place.release()
		return false, confirmationCancelled
	}
	if !place.taken.CompareAndSwap(false, true) {
		return false, confirmationInternal
	}
	line, hold := place.line, place.hold
	req.RequestedAt = time.Now()
	if req.PageOf != "" && b.pluginName != nil {
		// A name that only repeats the id says nothing more.
		if name := consentText(unquoted(b.pluginName(req.PageOf)), pluginNameRunes); name != req.PageOf {
			req.PageName = name
		}
	}
	ctx, span := b.tracer.Start(ctx, "resource.action.confirm_wait")
	defer span.End()
	originalScope := req.Target.Scope
	req.Target.Scope = maps.Clone(originalScope)
	open := new(openQuestion)
	reason := line.wait(ctx, &req, hold, open)
	open.end()
	pageAskIn(ctx).answered(reason)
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

// holdPagePlace takes a place in the pages' share for a page's question, within the part of it that the question's window may hold, and returns what gives the place
// back, or false when either is full. The window is the one the Wails service admitted for the page.
func (b *Broker) holdPagePlace(ctx context.Context) (func(), bool) {
	mark, _ := ctx.Value(pageLaneKey{}).(pageLaneMark)
	window := mark.window
	if !b.pageWindows.take(window) {
		return nil, false
	}
	select {
	case b.pageShare <- struct{}{}:
	default:
		b.pageWindows.give(window)
		return nil, false
	}
	return sync.OnceFunc(func() {
		<-b.pageShare
		b.pageWindows.give(window)
	}), true
}

func (w *pageWindows) take(window invocation.Principal) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.held[window] >= confirmationPagePerWindow {
		return false
	}
	if w.held == nil {
		w.held = make(map[invocation.Principal]int)
	}
	w.held[window]++
	return true
}

func (w *pageWindows) give(window invocation.Principal) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.held[window] > 1 {
		w.held[window]--
		return
	}
	delete(w.held, window)
}

// leave gives back the place of a question in the line and, for a page's question, its places in the share.
func (l *lane) leave(hold func()) {
	<-l.admitted
	if hold != nil {
		hold()
	}
}

func (l *lane) wait(ctx context.Context, req *access.Confirmation, hold func(), open *openQuestion) string {
	presentCtx, cancel := context.WithDeadline(ctx, req.RequestedAt.Add(confirmationTimeout))
	defer cancel()

	select {
	case l.presenting <- struct{}{}:
	case <-presentCtx.Done():
		l.leave(hold)
		return confirmationStopReason(ctx, presentCtx)
	}

	reply := make(chan string, 1)
	go func() {
		reason := l.present(ctx, presentCtx, req, open)
		// The next question's turn comes with the presentation slot, and a page's own no counts for it.
		if stop := confirmationStopReason(ctx, presentCtx); stop != "" {
			pageAskIn(ctx).answered(stop)
		} else {
			pageAskIn(ctx).answered(reason)
		}
		// Hold the presentation slot until Approve returns, even if Ask has
		// already timed out. An uncooperative approver cannot pile up workers.
		l.leave(hold)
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

func (l *lane) present(ctx, presentCtx context.Context, req *access.Confirmation, open *openQuestion) string {
	if stop := confirmationStopReason(ctx, presentCtx); stop != "" {
		return stop
	}
	// The person refused the like of it while it waited: they are not asked again so soon.
	if !pageAskIn(ctx).asking() {
		return confirmationPaused
	}
	req.ID = uuid.NewString()
	if shown, ok := presentCtx.Value(shownKey{}).(func()); ok {
		shown()
	}
	// The run asks from here on, and not while it waits in the line or when it was held back. No person answers for an automation.
	if req.Kind != string(invocation.KindAutomation) {
		open.begin(ctx, req.ID)
	}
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
