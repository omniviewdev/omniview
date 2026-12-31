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
	confirmationTimeout = 2 * time.Minute
	// confirmationStayTimeout is the same for an agent whose client stays (WithLongQuestion): it works while nobody is at the screen.
	confirmationStayTimeout = 15 * time.Minute
	confirmationQueueLimit  = 16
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
	// confirmationOwnPerWindow is how many of those one window takes, so that a press in another one still fits. What more it asks takes a place that agents and pages
	// can take too, up to confirmationWindowLimit in all.
	confirmationOwnPerWindow = 2
	confirmationWindowLimit  = 8
	// lineTick is how often a question that waits or is shown looks at the time of day and whether somebody can be at the screen.
	lineTick = time.Second
	// sleepGap is how much further the time of day went than the machine's own clock when it slept.
	sleepGap = 2 * time.Second
	// seenAfter is how long a question stands before a person can have seen it.
	seenAfter = time.Second

	confirmationApproved    = "approved"
	confirmationDenied      = "denied"
	confirmationUnavailable = "unavailable"
	confirmationCancelled   = "cancelled"
	confirmationBusy        = "busy"
	confirmationTimedOut    = "timeout"
	// confirmationUnseen is the reason of a question whose time was over before its turn came: nobody was asked.
	confirmationUnseen = "unseen"
	// confirmationChanged is the reason of a question that could not be read again before it was put to the person anew.
	confirmationChanged = "changed"
	// confirmationAgain is the reason of a question that was taken down with no answer, and is put to the person anew.
	confirmationAgain = "again"
	// confirmationPaused is the reason of a page's question that was not put to the person, because they refused the like of it a moment ago (pageAsk).
	confirmationPaused = "paused"
	// confirmationInternal is the reason of a question that does not match its caller: the host built it wrongly, and nobody is asked.
	confirmationInternal = "internal"
)

//nolint:gochecknoglobals // Never written: a point to count the machine's own clock from.
var processStart = time.Now()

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
	// agents counts the places that each agent holds, by its session, and own those of each window's own presses.
	agents agentPlaces
	own    ownPlaces
	// pluginName is what a plugin's manifest calls it, or empty: see [WithPluginNames].
	pluginName func(pluginID string) string
	// now is the time of day, which goes on while the machine sleeps.
	now func() time.Time
}

// ownPlaces counts, for each window, the places of its own presses: those kept for them, and all. The zero value is ready.
type ownPlaces struct {
	mu   sync.Mutex
	held map[string]ownHeld
}

type ownHeld struct{ kept, all int }

// take says whether the window may ask one more, and whether it does so in a place that is kept for own presses.
func (o *ownPlaces) take(window string) (bool, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	held := o.held[window]
	if held.all >= confirmationWindowLimit {
		return false, false
	}
	isKept := held.kept < confirmationOwnPerWindow
	if isKept {
		held.kept++
	}
	held.all++
	if o.held == nil {
		o.held = make(map[string]ownHeld)
	}
	o.held[window] = held
	return true, isKept
}

func (o *ownPlaces) give(window string, isKept bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	held := o.held[window]
	if isKept {
		held.kept--
	}
	if held.all--; held.all == 0 {
		delete(o.held, window)
		return
	}
	o.held[window] = held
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
// ends no later than its time (questionTime) after it was asked, queue included. The person's own press goes first, then a press on a page, then an agent, and an
// open question steps back for one that goes before it.
type lane struct {
	approver access.Approver
	admitted chan struct{}
	// others holds a place for each question that has none kept for the person's own presses.
	others chan struct{}
	// atScreen says whether somebody can be at the screen; nil is always.
	atScreen func() bool
	// awake is the machine's own clock, which stands still while it sleeps.
	awake func() time.Duration

	mu      sync.Mutex
	asked   uint64
	waiting []*question
	open    *question
}

// rank is who goes first in a line: the person's own press, then a press on a plugin's page, then an agent. The host cannot tell a press on a page from its script,
// which gains by that no more than a place before the agents.
type rank uint8

const (
	rankOwn rank = iota
	rankPage
	rankAgent
)

// question is one question in a line. One goroutine owns it from its place in the line to the end (lane.run): it alone takes the turn, puts the question to the
// approver and gives the place back. The lane's lock guards place, shown, down and seen.
type question struct {
	// over is when its time ends, by the time of day.
	over  time.Time
	rank  rank
	place uint64
	turn  chan struct{}
	// ctx is how long it may be put to the person; shown ends when it is taken down.
	ctx   context.Context
	shown context.Context
	down  context.CancelFunc
	seen  bool
	// put is closed when it is put to the approver for the first time, which may keep it longer than its asker waits.
	put   chan struct{}
	isPut bool
	// end ends ctx.
	end context.CancelFunc
}

// order is rank and place as one number, the lowest first: who goes next in the line, and the order in which its questions are listed.
func (q *question) order() uint64 { return uint64(q.rank)<<placeBits | q.place }

// placeBits is the part of an order that is the place: with it an order is a whole number in a window too.
const placeBits = 48

func newLane(approver access.Approver) *lane {
	return &lane{
		approver: approver,
		admitted: make(chan struct{}, 1+confirmationQueueLimit), others: make(chan struct{}, 1+confirmationQueueLimit-confirmationOwnPlaces),
		atScreen: nil, awake: nil, mu: sync.Mutex{}, asked: 0, waiting: nil, open: nil,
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
// awake is the machine's own clock, which stands still while it sleeps.
func WithPresence(atScreen func() bool, awake func() time.Duration) BrokerOption {
	return func(b *Broker) { b.person.atScreen, b.person.awake = atScreen, awake }
}

// WithPluginNames has a page's question name its plugin as a person knows it, beside its id. Without a name that can be shown the id stands alone.
func WithPluginNames(name func(pluginID string) string) BrokerOption {
	return func(b *Broker) { b.pluginName = name }
}

// NewBroker creates a broker that puts every question but an automation's to person, the consent window on the desktop. A nil approver, which is
// what a build with no native surface has, fails closed.
func NewBroker(person access.Approver, options ...BrokerOption) *Broker {
	broker := &Broker{person: newLane(person), automation: nil, tracer: resourceTracer(), pageShare: make(chan struct{}, confirmationPageLimit), pageWindows: pageWindows{mu: sync.Mutex{}, held: nil},
		agents: agentPlaces{mu: sync.Mutex{}, all: 0, held: nil}, own: ownPlaces{mu: sync.Mutex{}, held: nil}, pluginName: nil, now: time.Now}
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
	rank  rank
	hold  func()
	taken atomic.Bool
}

// release gives back a place that no question was asked in.
func (s *seat) release() {
	if s != nil && s.taken.CompareAndSwap(false, true) {
		s.line.leave(s.hold)
	}
}

// earlierYes is what may answer a question in the line without putting it: a yes the person gave, while it waited, to another question for the same thing.
type earlierYes struct {
	// stands is asked when the question's turn comes.
	stands func() bool
	// keep holds the person's yes to this question, before the next one's turn.
	keep func()
	// stood says that the question was answered by an earlier yes, and no person saw it.
	stood bool
}

type earlierYesKey struct{}

func earlierYesOf(ctx context.Context) *earlierYes {
	yes, _ := ctx.Value(earlierYesKey{}).(*earlierYes)
	return yes
}

type longQuestionKey struct{}

// WithLongQuestion has the question of an agent wait for confirmationStayTimeout: its client stays connected and hears that the call goes on. A press, of a page too,
// keeps confirmationTimeout, since the person is there.
func WithLongQuestion(ctx context.Context) context.Context {
	return context.WithValue(ctx, longQuestionKey{}, true)
}

// questionTime is how long a question may wait, line included.
func questionTime(ctx context.Context, turn rank) time.Duration {
	if stays, _ := ctx.Value(longQuestionKey{}).(bool); stays && turn == rankAgent {
		return confirmationStayTimeout
	}
	return confirmationTimeout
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

// canAskPerson says whether this build has a window to ask the person in: a server build has none.
func (b *Broker) canAskPerson() bool { return b != nil && b.person != nil && b.person.approver != nil }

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
	request, admitted := invocation.FromContext(ctx)
	if admitted {
		session = request.Principal().Holder()
	}
	turn := rankOwn
	switch {
	case kind == string(invocation.KindAgent):
		turn = rankAgent
	case pageLaneOf(ctx) != "":
		turn = rankPage
	}
	// An automation's line is no window's to fill.
	if turn != rankOwn || admitted && line == b.person {
		var held bool
		if hold, held = b.holdPlace(ctx, line, kind, session); !held {
			return nil, confirmationBusy
		}
	}
	select {
	case line.admitted <- struct{}{}:
	default:
		if hold != nil {
			hold()
		}
		if turn != rankOwn {
			// A page or an agent is told the limit, whatever the line is full of; a press in a menu keeps the answer it had.
			return nil, confirmationBusy
		}
		return nil, confirmationUnavailable
	}
	return &seat{line: line, rank: turn, hold: hold, taken: atomic.Bool{}}, ""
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
	reason := line.wait(ctx, b.now, &req, place.rank, hold, open)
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

// holdPlace takes a place within the share of its page, its agent or its window, and returns what gives it back, or false when one of them is full. Of the person's own
// presses the first of a window have places kept for them; every other question takes one of the rest.
func (b *Broker) holdPlace(ctx context.Context, line *lane, kind, session string) (func(), bool) {
	var give func()
	var held, isKept bool
	switch {
	case pageLaneOf(ctx) != "":
		give, held = b.holdPagePlace(ctx)
	case kind == string(invocation.KindAgent):
		give, held = func() { b.agents.give(session) }, b.agents.take(session)
	default:
		held, isKept = b.own.take(session)
		give = func() { b.own.give(session, isKept) }
	}
	if !held {
		return nil, false
	}
	if isKept {
		return sync.OnceFunc(give), true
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

// join puts a question in the line. An open question steps back for one that goes before it.
func (l *lane) join(q *question) {
	l.mu.Lock()
	l.asked++
	q.place = l.asked
	l.waiting = append(l.waiting, q)
	if l.open != nil && q.rank < l.open.rank {
		l.open.down()
	}
	l.mu.Unlock()
	l.advance()
}

// advance gives the turn to the next question when none is open: of those that go first the one asked first.
func (l *lane) advance() {
	here := l.here()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !here || l.open != nil || len(l.waiting) == 0 {
		return
	}
	q := slices.MinFunc(l.waiting, func(a, b *question) int { return cmp.Compare(a.order(), b.order()) })
	l.waiting = slices.DeleteFunc(l.waiting, func(one *question) bool { return one == q })
	l.open = q
	q.shown, q.down = context.WithCancel(q.ctx)
	q.turn <- struct{}{}
}

// stepBack ends the turn of a question that was taken down, and puts it in the line again where it was.
func (l *lane) stepBack(q *question) {
	l.mu.Lock()
	l.open = nil
	q.down()
	l.waiting = append(l.waiting, q)
	l.mu.Unlock()
	l.advance()
}

// part takes a question out of the line, whatever became of it: its turn, if it has it, and its place. Only its owner calls it, once.
func (l *lane) part(q *question, hold func()) {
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

// wait hands the question to a goroutine that owns it, and waits for its answer or the end of its time. The approver may keep the question longer than that.
func (l *lane) wait(ctx context.Context, now func() time.Time, req *access.Confirmation, turn rank, hold func(), open *openQuestion) string {
	life := questionTime(ctx, turn)
	presentCtx, cancel := context.WithDeadline(ctx, time.Now().Add(life))
	q := &question{
		over: req.RequestedAt.Round(0).Add(life), rank: turn, place: 0, turn: make(chan struct{}, 1), ctx: presentCtx, shown: nil, down: nil, seen: false, put: make(chan struct{}), isPut: false, end: cancel,
	}
	stopped := func() string {
		if !now().Round(0).Before(q.over) {
			cancel()
		}
		return l.stopReason(ctx, q)
	}
	ended := make(chan string, 1)
	go func() {
		reason := confirmationUnavailable
		defer func() {
			open.end() // Before the next one's turn: only one run says that its question is on the screen.
			l.part(q, hold)
			ended <- reason // Before its time is ended, so that who hears of that finds the reason.
			cancel()
		}()
		reason = l.run(ctx, now, *req, q, open, stopped)
		if yes := earlierYesOf(ctx); yes != nil && !yes.stood && reason == confirmationApproved && ctx.Err() == nil {
			yes.keep()
		}
		// The next question's turn comes after this, and a page's own no counts for it.
		pageAskIn(ctx).answered(reason)
	}()
	select {
	case reason := <-ended:
		return cmp.Or(stopIfCalledOff(ctx), reason)
	case <-presentCtx.Done():
	}
	// One that never was before the approver ends at once, and has given back its place then. Any other gives it back when the approver lets go of it.
	select {
	case reason := <-ended:
		return cmp.Or(stopIfCalledOff(ctx), reason)
	case <-q.put:
	}
	select {
	case reason := <-ended:
		return cmp.Or(stopIfCalledOff(ctx), reason)
	default:
		return l.stopReason(ctx, q)
	}
}

// stopIfCalledOff is the reason of a question whose caller has gone, whatever the answer.
func stopIfCalledOff(ctx context.Context) string {
	if ctx.Err() != nil {
		return confirmationCancelled
	}
	return ""
}

// stopReason is why the question ends without an answer, if it does. One that was never shown was not left unanswered.
func (l *lane) stopReason(ctx context.Context, q *question) string {
	stop := confirmationStopReason(ctx, q.ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	if stop == confirmationTimedOut && !q.seen {
		return confirmationUnseen
	}
	return stop
}

// run is the life of a question in the line, and returns what became of it.
func (l *lane) run(ctx context.Context, now func() time.Time, req access.Confirmation, q *question, open *openQuestion, stopped func() string) string {
	l.join(q)
	open.turn = q.order()
	for {
		if stop := l.awaitTurn(ctx, &req, q, open, stopped); stop != "" {
			return stop
		}
		if yes := earlierYesOf(ctx); yes != nil && yes.stands() {
			yes.stood = true
			return confirmationApproved
		}
		reason := l.present(ctx, now, &req, q, open)
		if stop := stopped(); stop != "" {
			return stop
		}
		if reason != confirmationAgain {
			return reason
		}
		if req.Kind != string(invocation.KindAutomation) {
			open.begin(ctx, hostactivity.QuestionInLine)
		}
		l.stepBack(q)
	}
}

// awaitTurn waits until the question may be put to the person, or says why it will not be.
func (l *lane) awaitTurn(ctx context.Context, req *access.Confirmation, q *question, open *openQuestion, stopped func() string) string {
	select {
	case <-q.turn:
		return stopped()
	default:
	}
	// The run asks from its place in the line on. No person answers for an automation, and one that is held back is not asked.
	if req.Kind != string(invocation.KindAutomation) && !pageAskIn(ctx).paused() {
		open.begin(ctx, hostactivity.QuestionInLine)
	}
	tick := time.NewTicker(lineTick)
	defer tick.Stop()
	for {
		select {
		case <-q.turn:
			return stopped()
		case <-tick.C:
			l.advance()
		case <-q.ctx.Done():
		}
		if stop := stopped(); stop != "" {
			return stop
		}
	}
}

// watch takes the question down when nobody can be at the screen, or could not all the time since it was shown, and ends it when its time is over. What it
// returns says whether somebody could be there until now.
func (l *lane) watch(shown context.Context, over time.Time, down func(), now func() time.Time, cancel func()) func() bool {
	since, awake := now().Round(0), l.sinceBoot()
	isWatched := func() bool {
		return now().Round(0).Sub(since)-(l.sinceBoot()-awake) <= sleepGap && l.here()
	}
	go func() {
		tick := time.NewTicker(lineTick)
		defer tick.Stop()
		for {
			select {
			case <-shown.Done():
				return
			case <-tick.C:
			}
			if !now().Round(0).Before(over) {
				cancel()
			}
			if !isWatched() {
				down()
			}
		}
	}()
	return isWatched
}

func (l *lane) sinceBoot() time.Duration {
	if l.awake == nil {
		return time.Since(processStart)
	}
	return l.awake()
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

// present puts the question to the approver, in its turn. An answer to a question that was taken down is none, whatever it says.
func (l *lane) present(ctx context.Context, now func() time.Time, req *access.Confirmation, q *question, open *openQuestion) string {
	// The person refused the like of it while it waited: they are not asked again so soon.
	if !pageAskIn(ctx).asking() {
		return confirmationPaused
	}
	l.mu.Lock()
	shown, down, hadSeen := q.shown, q.down, q.seen
	l.mu.Unlock()
	if q.isPut {
		if err := refreshQuestion(shown, req); err != nil {
			if shown.Err() != nil {
				return confirmationAgain
			}
			return confirmationChanged
		}
	}
	// An answer to the window that was taken down answers nothing of the new one.
	req.ID = uuid.NewString()
	if first, ok := shown.Value(shownKey{}).(func()); ok && !q.isPut {
		first()
	}
	if req.Kind != string(invocation.KindAutomation) {
		open.begin(ctx, req.ID)
	}
	l.mu.Lock()
	q.seen = true
	l.mu.Unlock()
	if !q.isPut {
		q.isPut = true
		close(q.put)
	}
	at := time.Now()
	isWatched := l.watch(shown, q.over, down, now, q.end)
	approved, err := l.approver.Approve(shown, *req)
	if !isWatched() || shown.Err() != nil {
		// One that stood for a moment only was not left unanswered.
		if time.Since(at) < seenAfter {
			l.mu.Lock()
			q.seen = hadSeen
			l.mu.Unlock()
		}
		return confirmationAgain
	}
	switch {
	case err != nil:
		return confirmationUnavailable
	case approved:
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
