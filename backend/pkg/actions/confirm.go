package actions

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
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
	// confirmationAgentLimit and confirmationPerAgent are the same for agents: all of them together, and one.
	confirmationAgentLimit = 6
	confirmationPerAgent   = 2
	// confirmationOwnPlaces is how many places of the line only the person's own presses take.
	confirmationOwnPlaces = 4
	// lineTick is how often a question that waits or is shown looks at the time of day and whether somebody can be at the screen.
	lineTick = time.Second
	// sleepGap is how much further the time of day went than the machine's own clock when it slept.
	sleepGap = 2 * time.Second

	confirmationApproved    = "approved"
	confirmationDenied      = "denied"
	confirmationUnavailable = "unavailable"
	confirmationCancelled   = "cancelled"
	confirmationBusy        = "busy"
	confirmationTimedOut    = "timeout"
	// confirmationUnseen is the reason of a question whose time was over before its turn came: nobody was asked.
	confirmationUnseen = "unseen"
	// confirmationAgain is the reason of a question that was taken down with no answer, and is put to the person anew.
	confirmationAgain = "again"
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
	// agents counts the places that each agent holds, by its session.
	agents agentPlaces
	// pluginName is what a plugin's manifest calls it, or empty: see [WithPluginNames].
	pluginName func(pluginID string) string
	// now is the time of day, which goes on while the machine sleeps.
	now func() time.Time
}

// agentPlaces counts the places in the person's line that agents hold. The zero value is ready.
type agentPlaces struct {
	mu   sync.Mutex
	all  int
	held map[string]int
}

func (a *agentPlaces) take(session string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.all >= confirmationAgentLimit || a.held[session] >= confirmationPerAgent {
		return false
	}
	if a.held == nil {
		a.held = make(map[string]int)
	}
	a.all++
	a.held[session]++
	return true
}

func (a *agentPlaces) give(session string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.all--
	if a.held[session]--; a.held[session] == 0 {
		delete(a.held, session)
	}
}

// pageWindows counts, for each window, the places of the pages' share that its pages' questions hold. The zero value is ready.
type pageWindows struct {
	mu   sync.Mutex
	held map[invocation.Principal]int
}

// lane is the line of questions that one approver answers: one is presented at a time, up to confirmationQueueLimit wait behind it, and each
// ends no later than confirmationTimeout after it was asked, queue included. The person's own press goes first, and an open question of an agent or a page
// steps back for it.
type lane struct {
	approver access.Approver
	admitted chan struct{}
	// others holds a place for each question that is not the person's own press.
	others chan struct{}
	// atScreen says whether somebody can be at the screen; nil is always.
	atScreen func() bool

	mu      sync.Mutex
	asked   uint64
	waiting []*question // in the order they were asked
	open    *question
}

// question is one question in a line. The lane's lock guards all but turn and own.
type question struct {
	own   bool
	place uint64
	turn  chan struct{}
	// ctx is how long it may be put to the person; shown ends when it is taken down.
	ctx   context.Context
	shown context.Context
	down  context.CancelFunc
	seen  bool
	// since is when it was shown, by the time of day and by the machine's own clock.
	since, sinceOwn time.Time
}

func newLane(approver access.Approver) *lane {
	return &lane{
		approver: approver,
		admitted: make(chan struct{}, 1+confirmationQueueLimit), others: make(chan struct{}, 1+confirmationQueueLimit-confirmationOwnPlaces),
		atScreen: nil, mu: sync.Mutex{}, asked: 0, waiting: nil, open: nil,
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

// WithPresence tells the line whether somebody can be at the screen: it is not locked, and it is this person's. While nobody can, no question is shown, and the
// one that was is taken down and asked anew.
func WithPresence(atScreen func() bool) BrokerOption {
	return func(b *Broker) { b.person.atScreen = atScreen }
}

// WithPluginNames has a page's question name its plugin as a person knows it, beside its id. Without a name that can be shown the id stands alone.
func WithPluginNames(name func(pluginID string) string) BrokerOption {
	return func(b *Broker) { b.pluginName = name }
}

// NewBroker creates a broker that puts every question but an automation's to person, the consent window on the desktop. A nil approver, which is
// what a build with no native surface has, fails closed.
func NewBroker(person access.Approver, options ...BrokerOption) *Broker {
	broker := &Broker{person: newLane(person), automation: nil, tracer: resourceTracer(), pageShare: make(chan struct{}, confirmationPageLimit), pageWindows: pageWindows{mu: sync.Mutex{}, held: nil},
		agents: agentPlaces{mu: sync.Mutex{}, all: 0, held: nil}, pluginName: nil, now: time.Now}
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
	line *lane
	// own says that the question is of the person's own press.
	own   bool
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
	place, reason := b.reserve(ctx, req.Kind, req.SessionID)
	if reason != "" {
		return false, reason
	}
	return b.askIn(ctx, place, req)
}

// reserve takes the place a question of the kind would wait in, or says why none can be asked. session is the caller's where the host admitted none.
func (b *Broker) reserve(ctx context.Context, kind, session string) (*seat, string) {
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
	if request, admitted := invocation.FromContext(ctx); admitted {
		session = request.Principal().Holder()
	}
	own := pageLaneOf(ctx) == "" && kind != string(invocation.KindAgent)
	if !own {
		var held bool
		if hold, held = b.holdOthersPlace(ctx, line, kind, session); !held {
			return nil, confirmationBusy
		}
	}
	select {
	case line.admitted <- struct{}{}:
	default:
		if hold != nil {
			// A page or an agent is told the limit, whatever the line is full of; a press in a menu keeps the answer it had.
			hold()
			return nil, confirmationBusy
		}
		return nil, confirmationUnavailable
	}
	return &seat{line: line, own: own, hold: hold, taken: atomic.Bool{}}, ""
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
	req.RequestedAt = b.now()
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
	reason := line.wait(ctx, b.now, &req, place.own, hold, open)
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

// holdOthersPlace takes a place among those that are not kept for the person's own presses, within the share of its page or its agent, and returns what gives it
// back, or false when one of them is full.
func (b *Broker) holdOthersPlace(ctx context.Context, line *lane, kind, session string) (func(), bool) {
	give := func() { b.agents.give(session) }
	var held bool
	if kind == string(invocation.KindAgent) {
		held = b.agents.take(session)
	} else {
		give, held = b.holdPagePlace(ctx)
	}
	if !held {
		return nil, false
	}
	select {
	case line.others <- struct{}{}:
	default:
		give()
		return nil, false
	}
	return sync.OnceFunc(func() {
		<-line.others
		give()
	}), true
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

// here says whether somebody can be at the screen. It is asked without the lock.
func (l *lane) here() bool { return l.atScreen == nil || l.atScreen() }

// join puts a question in the line. An open question of another steps back for the person's own.
func (l *lane) join(q *question) {
	l.mu.Lock()
	l.asked++
	q.place = l.asked
	l.waiting = append(l.waiting, q)
	if q.own && l.open != nil && !l.open.own {
		l.open.down()
	}
	l.mu.Unlock()
	l.advance()
}

// advance gives the turn to the next question when none is open: the first of the person's own, else the first.
func (l *lane) advance() {
	here := l.here()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !here || l.open != nil || len(l.waiting) == 0 {
		return
	}
	next := max(slices.IndexFunc(l.waiting, func(q *question) bool { return q.own }), 0)
	q := l.waiting[next]
	l.waiting = slices.Delete(l.waiting, next, next+1)
	l.open = q
	q.shown, q.down = context.WithCancel(q.ctx)
	q.turn <- struct{}{}
}

// quit takes a question that is not before the approver out of the line, and gives back its place.
func (l *lane) quit(q *question, hold func()) {
	l.mu.Lock()
	if l.open == q {
		l.open = nil
		q.down()
	} else {
		l.waiting = slices.DeleteFunc(l.waiting, func(one *question) bool { return one == q })
	}
	l.mu.Unlock()
	l.leave(hold)
	l.advance()
}

func (l *lane) wait(ctx context.Context, now func() time.Time, req *access.Confirmation, own bool, hold func(), open *openQuestion) string {
	presentCtx, cancel := context.WithDeadline(ctx, time.Now().Add(confirmationTimeout))
	defer cancel()
	over := func() bool { return !now().Round(0).Before(req.RequestedAt.Round(0).Add(confirmationTimeout)) }
	q := &question{
		own: own, place: 0, turn: make(chan struct{}, 1), ctx: presentCtx, shown: nil, down: nil, seen: false, since: time.Time{}, sinceOwn: time.Time{},
	}
	// stopped is why the question ends without an answer, if it does. One that was never shown was not left unanswered.
	stopped := func() string {
		if over() {
			cancel()
		}
		stop := confirmationStopReason(ctx, presentCtx)
		l.mu.Lock()
		defer l.mu.Unlock()
		if stop == confirmationTimedOut && !q.seen {
			return confirmationUnseen
		}
		return stop
	}
	tick := time.NewTicker(lineTick)
	defer tick.Stop()
	l.join(q)
	// The run asks from its place in the line on. No person answers for an automation, and one that is held back is not asked.
	mark := func() {
		l.mu.Lock()
		isOpen := l.open == q
		l.mu.Unlock()
		if !isOpen && req.Kind != string(invocation.KindAutomation) && !pageAskIn(ctx).paused() {
			open.begin(ctx, hostactivity.QuestionInLine)
		}
	}
	mark()
	for {
		select {
		case <-q.turn:
			if stop := stopped(); stop != "" {
				l.quit(q, hold)
				return stop
			}
			if reason := l.show(ctx, now, req, q, hold, open, tick.C, stopped); reason != confirmationAgain {
				return reason
			}
			mark()
			continue
		case <-tick.C:
			l.advance()
		case <-presentCtx.Done():
		}
		if stop := stopped(); stop != "" {
			l.quit(q, hold)
			return stop
		}
	}
}

// show puts the question to the approver and waits for what becomes of it.
func (l *lane) show(ctx context.Context, now func() time.Time, req *access.Confirmation, q *question, hold func(), open *openQuestion, tick <-chan time.Time, stopped func() string) string {
	reply := make(chan string, 1)
	go func() {
		reason := l.present(ctx, now, req, q, open)
		here := l.watched(q, now)
		stop := stopped()
		l.mu.Lock()
		// An answer to a question that was taken down is none, whatever it says.
		again := stop == "" && (!here || q.shown.Err() != nil)
		// Hold the turn until Approve returns, even if Ask has already timed out. An uncooperative approver cannot pile up workers.
		l.open = nil
		q.down()
		if again {
			l.waiting = append(l.waiting, q)
			slices.SortFunc(l.waiting, func(a, b *question) int { return cmp.Compare(a.place, b.place) })
		}
		l.mu.Unlock()
		if again {
			reason = confirmationAgain
		} else {
			// The next question's turn comes after this, and a page's own no counts for it.
			pageAskIn(ctx).answered(cmp.Or(stop, reason))
			l.leave(hold)
		}
		reply <- reason
		l.advance()
	}()
	for {
		select {
		case reason := <-reply:
			if reason == confirmationAgain {
				return reason
			}
			return cmp.Or(stopped(), reason)
		case <-tick:
			if !l.watched(q, now) {
				q.down()
			}
			if stop := stopped(); stop != "" {
				return stop
			}
		case <-q.ctx.Done():
			return stopped()
		}
	}
}

// watched says whether somebody could be at the screen all the time since the question was shown: the machine did not sleep, and the screen is not locked.
func (l *lane) watched(q *question, now func() time.Time) bool {
	l.mu.Lock()
	since, sinceOwn := q.since, q.sinceOwn
	l.mu.Unlock()
	if !since.IsZero() && now().Round(0).Sub(since.Round(0))-time.Since(sinceOwn) > sleepGap {
		return false
	}
	return l.here()
}

type freshQuestionKey struct{}

// withFreshQuestion has a question that was taken down read again before it is put to the person anew.
func withFreshQuestion(ctx context.Context, read func(context.Context) (access.Confirmation, error)) context.Context {
	return context.WithValue(ctx, freshQuestionKey{}, read)
}

// refreshQuestion reads the question again, and keeps what the broker said of it.
func refreshQuestion(ctx context.Context, req *access.Confirmation) error {
	read, ok := ctx.Value(freshQuestionKey{}).(func(context.Context) (access.Confirmation, error))
	if !ok {
		return nil
	}
	fresh, err := read(ctx)
	if err != nil {
		return err
	}
	fresh.RequestedAt, fresh.PageName = req.RequestedAt, req.PageName
	fresh.Target.Scope = maps.Clone(fresh.Target.Scope)
	*req = fresh
	return nil
}

func (l *lane) present(ctx context.Context, now func() time.Time, req *access.Confirmation, q *question, open *openQuestion) string {
	// The person refused the like of it while it waited: they are not asked again so soon.
	if !pageAskIn(ctx).asking() {
		return confirmationPaused
	}
	l.mu.Lock()
	seen, shownCtx := q.seen, q.shown
	l.mu.Unlock()
	if seen {
		if err := refreshQuestion(shownCtx, req); err != nil {
			return confirmationUnavailable
		}
	}
	// An answer to the window that was taken down answers nothing of the new one.
	req.ID = uuid.NewString()
	l.mu.Lock()
	q.seen, q.since, q.sinceOwn = true, now(), time.Now()
	l.mu.Unlock()
	if shown, ok := shownCtx.Value(shownKey{}).(func()); ok && !seen {
		shown()
	}
	if req.Kind != string(invocation.KindAutomation) {
		open.begin(ctx, req.ID)
	}
	approved, err := l.approver.Approve(shownCtx, *req)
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
