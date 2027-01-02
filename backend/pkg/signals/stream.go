package signals

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// LiveRequest asks for one logs or events signal of one origin, live. There is deliberately no connection, provider or deadline here: only the authorized route and the
// chosen descriptor supply them. The members are those of [signals.OpenRequest].
type LiveRequest struct {
	Origin signals.QuerySubject
	Signal string
	// Kind is what the signal is to be, logs or events, when the sink can take no other. Empty takes either.
	Kind      signals.Kind
	Selection signals.Selection
	Since     int64
	Tail      int64
	Follow    bool
	Previous  bool
	// Current has the meaning of [QueryRequest.Current]. It is asked before the provider is told of the origin.
	Current func() error
}

// LiveSink takes what one live session sends. Its calls are made one at a time and under no lock, and End is the last of them. None of them may block: the provider's credit
// for a frame is released when the call returns, so a sink that waits for a slow reader would pause the provider. There is no backpressure: a sink that cannot keep up drops.
type LiveSink interface {
	// Frame takes a stream frame that passed admission: the next of the session, whose new table entries are numbered after every entry before them. The frame and what it
	// holds are not changed afterwards, by the hub or the sink.
	Frame(signals.Frame)
	// Report takes a report of the session: the state of a source, the counts, a retirement of table entries in its place among the frames, or that the session is ready.
	// The end is never a report: it is End.
	Report(signals.SessionEvent)
	// End says that the session ended and why, in the host's words. Nothing of the provider's end is passed on. A session that its holder closed, or whose context the
	// holder ended, is told nothing, though an End that was already on its way may arrive just after. A session that Open did not return may be told nothing, or the end
	// that its provider reported: Open's error is its answer.
	End(EndCause)
}

// EndCause is why the host says that a live session ended.
type EndCause string

const (
	// EndCompleted is a session that does not follow and ran out of work.
	EndCompleted EndCause = "completed"
	// EndFailed is a session that could not go on, which a frame or a report that breaks its contract is.
	EndFailed EndCause = "failed"
	// EndClosed is a session that the hub closed, or whose provider said that it was closed although its holder did not ask.
	EndClosed EndCause = "closed"
	// EndDenied is a session whose holder may no longer read the origin's connection or the provider's.
	EndDenied EndCause = "denied"
	// EndRestarted is a session whose plugin stopped, restarted or lost its stream. It is not opened again by the host.
	EndRestarted EndCause = "restarted"
	// EndReconfigured is a session whose connection changed.
	EndReconfigured EndCause = "reconfigured"
)

func endCauseOf(cause signals.EndCause) EndCause {
	switch cause {
	case signals.EndCompleted:
		return EndCompleted
	case signals.EndClosed:
		return EndClosed
	case signals.EndPluginStopped, signals.EndConnectionLost:
		return EndRestarted
	case signals.EndFailed, signals.EndCauseUnknown:
		return EndFailed
	}
	return EndFailed
}

// endedBy says who ends a session, which decides whether its sink is told.
type endedBy uint8

const (
	// byProvider is an end that the provider reported or that what it sent brought about. The session ran, so its sink is told, also before Open returns.
	byProvider endedBy = iota
	// byHost is a retirement, the hub's close or a lost rule. It overtakes an open, whose sink is then told nothing.
	byHost
	// byHolder is the holder's own close, which is told nothing.
	byHolder
)

// Live is one open session, held by the caller that opened it. Its calls name their caller as every call of the hub does, and only the holder may make them: to any other
// caller the session does not exist. A Live is safe for use by many goroutines.
type Live struct {
	hub    *Hub
	caller invocation.Principal
	// origin is the connection of the subject and source the connection of the provider, which are the same for a native source. Both are asked about.
	origin, source access.Key
	// log names what a session of logs is of, for [Hub.OpenLogs]. It is empty for one of events.
	log  string
	sink LiveSink
	// cancel ends the context that the provider's Open was given, which is the context of the session.
	cancel context.CancelCauseFunc
	// admission belongs to whoever has the turn to deliver.
	admission streamAdmission
	// wake is closed when the provider has answered, or before that when the host has ended the session: what the waiting Open waits for.
	wake chan struct{}

	// The rest is guarded by hub.mu.
	session signals.Session
	openErr error
	// answered is true once the provider's Open has returned.
	answered bool
	cause    EndCause // Empty while the session is live.
	// overtaken is the first end that the host brought to a session that was still opening, whatever had ended it before. It is what Open answers with.
	overtaken EndCause
	opened    bool
	// busy is the turn to deliver. An end that comes while it is taken is owed to the sink by whoever has it.
	busy, owesEnd bool
	// unbind stops watching the context of the holder.
	unbind func() bool
	// untold is the place of the session's end among those that are told off a lock, and nil when it has none.
	untold *untoldEnd
}

// Open opens a session of live logs or events for a caller of the host or of a window. The source is chosen as a read chooses it, and must serve the signal live. The caller
// needs the origin's connection and the provider's, which are asked before the provider is opened, after it answers, before each delivery and on each call of the session.
// The session belongs to the hub from before the provider is asked, so a retirement or a close that comes while it opens refuses it, and what the provider made is closed.
// ctx is the session's and not the open's alone: its end ends the session and the provider's, as Close does, so a holder passes a context that lives as long as it wants
// the session. A session that its provider ended while it opened is returned, ended, unless the host ended it too.
//
// A holder that gives up while the provider is asked, by ctx or [OpenDeadline] or because the host ends the session, is answered at once, and the context that the provider
// was given ends. The session keeps its place until the provider's Open has returned.
func (h *Hub) Open(ctx context.Context, caller invocation.Principal, request LiveRequest, sink LiveSink) (*Live, error) {
	// No attribute of the request, which is not bounded yet: the span of the reach names the plugin and the connection.
	ctx, end := startOp(ctx, "signals.live.open")
	live, err := h.open(ctx, caller, request, sink)
	end(&err)
	return live, err
}

func (h *Hub) open(ctx context.Context, caller invocation.Principal, request LiveRequest, sink LiveSink) (*Live, error) {
	if kind := caller.Kind(); kind != invocation.KindHost && kind != invocation.KindWindow {
		return nil, denied()
	}
	r, err := h.authorize(ctx, caller, []signals.QuerySubject{request.Origin}, 1, nil)
	if err != nil {
		return nil, err
	}
	defer h.release(r)
	origin := ownerOf(request.Origin)
	ask := signals.OpenRequest{
		Connection: origin.Connection, Origin: request.Origin, Signals: []string{request.Signal}, Selection: request.Selection,
		Since: request.Since, Tail: request.Tail, Follow: request.Follow, Previous: request.Previous,
	}
	if sink == nil || ask.Validate() != nil {
		return nil, NewError(ClassInvalid)
	}
	if err = h.discover(r); err != nil {
		return nil, err
	}
	chosen, err := h.liveSource(r, request)
	if err != nil {
		return nil, err
	}
	source := chosen.provider.key
	streamer, ok := r.serving[source].(signals.Streamer)
	if !ok {
		return nil, NewError(ClassUnsupported)
	}
	// The reader holds the provider by now: one that is replaced from here on is retired from under it, which refuses the registration or ends the session.
	if err = h.admitted(r, request.Current); err != nil {
		return nil, err
	}
	// The provider receives its own connection, as a read does, and admission restores the origin's route.
	ask.Connection, ask.Origin.Subject.Route.Connection = source.Connection, source.Connection
	sessionCtx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	l := &Live{
		hub: h, caller: caller, origin: origin, source: source, log: "", sink: sink, cancel: cancel, wake: make(chan struct{}),
		admission: newStreamAdmission(chosen.desc, request.Origin.PluginID, origin, source),
		session:   nil, openErr: nil, answered: false, cause: "", overtaken: "", opened: false, busy: false, owesEnd: false, unbind: nil, untold: nil,
	}
	if chosen.desc.Kind == signals.KindLogs {
		l.log = origin.Connection
		if reference := request.Origin.Subject.Reference; reference != nil {
			l.log = reference.Address.ID
		}
	}
	// Registered while the reader still is: a retirement since the source was chosen has aborted the reader, and one from here on finds the session.
	if err = h.register(ctx, r, l); err != nil {
		cancel(err)
		return nil, err
	}
	return h.start(ctx, sessionCtx, l, streamer, ask)
}

// streams says that a claim serves its signal live.
func streams(desc *signals.Descriptor) bool {
	return desc.Stream && (desc.Kind == signals.KindLogs || desc.Kind == signals.KindEvents)
}

// liveSource is the claim that serves the signal of the request live, as the kind that it asks for.
func (h *Hub) liveSource(r *reader, request LiveRequest) (candidate, error) {
	serves := func(desc *signals.Descriptor) bool {
		return streams(desc) && (request.Kind == "" || desc.Kind == request.Kind)
	}
	chosen, found, failure := h.claimFor(r, request.Origin, request.Signal, serves)
	switch {
	case !found && failure != "":
	case !found, !serves(chosen.desc):
		failure = ClassUnsupported
	default:
		failure = chosen.failed
	}
	if failure != "" {
		return candidate{}, NewError(failure)
	}
	return chosen, nil
}

// register counts a session against the caps and makes it the hub's to end, and the holder's context's.
func (h *Hub) register(ctx context.Context, r *reader, l *Live) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	holder := principalOf(l.caller)
	if len(h.live) >= MaxLiveSessions || h.liveShares[holder] >= MaxPrincipalLiveSessions {
		return NewError(ClassTooLarge)
	}
	h.live[l] = struct{}{}
	h.liveShares[holder]++
	h.liveWork.Add(1)
	l.unbind = context.AfterFunc(ctx, l.abandon) // It runs in its own goroutine, which waits for the lock.
	return nil
}

// OpenLogs names, for each log that a window has open and that has not ended, what it is the log of.
func (h *Hub) OpenLogs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var open []string
	for l := range h.live {
		if l.log != "" && l.opened && l.cause == "" && l.caller.Kind() == invocation.KindWindow {
			open = append(open, l.log)
		}
	}
	slices.Sort(open)
	return open
}

// abandon ends a session whose holder's context ended. The holder is told nothing, as after Close, but an end that a delivery already owes the sink stays owed.
func (l *Live) abandon() {
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	l.hub.endLocked(l, EndClosed, byHolder)
}

// releaseLiveLocked gives back the place of a session whose provider holds nothing of it any more.
func (h *Hub) releaseLiveLocked(l *Live) {
	delete(h.live, l)
	holder := principalOf(l.caller)
	if h.liveShares[holder]--; h.liveShares[holder] == 0 {
		delete(h.liveShares, holder)
	}
}

// start has the provider asked for the session, and waits for the answer for as long as the holder, the host and [OpenDeadline] let it. The provider is asked on a goroutine
// of its own, so that a holder that gives up is answered also when the provider does not return.
func (h *Hub) start(
	ctx, sessionCtx context.Context, l *Live, streamer signals.Streamer, ask signals.OpenRequest,
) (*Live, error) {
	waiting, done := context.WithTimeout(ctx, OpenDeadline)
	defer done()
	go h.askProvider(sessionCtx, l, streamer, ask)
	select {
	case <-l.wake:
	case <-waiting.Done():
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var err error
	switch {
	case l.overtaken == EndDenied:
		err = denied()
	case l.overtaken != "":
		err = NewError(ClassUnavailable)
	case ctx.Err() != nil:
		err = ctx.Err()
	case !l.answered:
		err = NewError(ClassDeadline)
	case l.openErr != nil:
		err = NewError(ProviderClassOf(l.openErr))
	case l.session == nil:
		err = NewError(ClassFailed)
	default:
		l.opened = true
		return l, nil
	}
	h.endLocked(l, EndFailed, byHolder)
	return nil, err
}

// askProvider opens the provider's session and settles what came of it, whether or not anyone still waits: the place is given back when Open has returned, and what it
// returned for a session that has ended is closed. ctx is what the session lives under, which ends with the session. The SDK's client returns as soon as it does, and keeps
// a place of its own, within its own cap, until the plugin has answered.
func (h *Hub) askProvider(ctx context.Context, l *Live, streamer signals.Streamer, ask signals.OpenRequest) {
	var session signals.Session
	var err error
	switch {
	case !l.permitted():
		l.end(EndDenied, byHost)
	case !l.ended():
		session, err = streamer.Open(ctx, ask, providerSink{l})
	}
	if session != nil && !l.permitted() {
		l.end(EndDenied, byHost)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	l.session, l.openErr, l.answered = session, err, true
	switch {
	case session == nil:
		l.cancel(nil)
		h.releaseLiveLocked(l)
		h.liveWork.Done()
	case l.cause != "":
		go h.closeLive(l, session) //nolint:gosec // The close has a time of its own, which no end of a caller cancels.
	}
	l.wakeLocked()
}

// wakeLocked wakes the Open that waits for the session, once.
func (l *Live) wakeLocked() {
	select {
	case <-l.wake:
	default:
		close(l.wake)
	}
}

// endLocked ends a session once: nothing more of it is delivered, its context ends and its provider's session is closed. It returns true when the caller is to tell the
// sink, which it does outside the lock. A delivery that is being made tells it itself, after it.
func (h *Hub) endLocked(l *Live, cause EndCause, by endedBy) bool {
	if by == byHost && !l.opened && l.overtaken == "" {
		l.overtaken = cause
		l.wakeLocked()
	}
	if l.cause != "" {
		return false
	}
	l.cause = cause
	l.unbind()
	l.cancel(nil)
	// A session that is still being opened has nothing to close yet: askProvider closes what the provider answers with.
	if l.session != nil {
		go h.closeLive(l, l.session)
	}
	if by == byHolder || l.overtaken != "" {
		return false
	}
	if l.busy {
		l.owesEnd = true
		return false
	}
	return true
}

// endMatchingLocked ends the sessions that a retired connection serves or is the origin of, and returns those whose sinks are to be told.
func (h *Hub) endMatchingLocked(matches func(access.Key) bool, cause EndCause) []*Live {
	var told []*Live
	for l := range h.live {
		if (matches(l.origin) || matches(l.source)) && h.endLocked(l, cause, byHost) {
			told = append(told, l)
		}
	}
	return told
}

// closeLive closes a provider's session on its own time, which neither the holder's context nor a retirement waits for. A session that has not let go within
// [CloseDeadline] keeps its place, as the provider holds it, and is waited for until it does or the hub closes, which forgets it. The stream that it runs on is every
// session's of its plugin, so it is not ended for one: the plugin's stop ends it, and with it what the provider still holds.
func (h *Hub) closeLive(l *Live, session signals.Session) {
	defer h.liveWork.Done()
	ctx, end := startOp(context.Background(), "signals.live.close", attribute.String("signals.plugin", l.source.Plugin))
	ctx, cancel := context.WithTimeout(ctx, CloseDeadline)
	err := session.Close(ctx)
	held := err != nil && ctx.Err() != nil
	cancel()
	end(&err)
	if held {
		_ = session.Close(h.shutdown) // It returns when the provider has let go, or when the hub closes.
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.releaseLiveLocked(l)
}

func (l *Live) end(cause EndCause, by endedBy) {
	l.hub.mu.Lock()
	tell := l.hub.endLocked(l, cause, by)
	l.hub.mu.Unlock()
	if tell {
		l.sink.End(cause)
	}
}

func (l *Live) ended() bool {
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	return l.cause != ""
}

// permitted asks the rules about both connections of the session. It is never called under the lock.
func (l *Live) permitted() bool {
	policy := l.hub.policy
	return policy.Permits(l.caller, l.origin) && (l.source == l.origin || policy.Permits(l.caller, l.source))
}

// begin takes the turn to deliver. The SDK sends on one goroutine, so a second delivery at once is a provider that broke its contract.
func (l *Live) begin(ctx context.Context) error {
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	switch {
	case l.cause != "":
	case l.busy:
		// The delivery that has the turn tells the sink.
		l.hub.endLocked(l, EndFailed, byProvider)
	case ctx.Err() != nil:
		return ctx.Err()
	default:
		l.busy = true
		return nil
	}
	return signals.ErrSessionEnded
}

// finish gives the turn back, and tells the sink of an end that came while it was taken.
func (l *Live) finish() {
	l.hub.mu.Lock()
	owed, cause := l.owesEnd, l.cause
	l.busy, l.owesEnd = false, false
	if l.untold != nil {
		l.untold.ready = true
		l.hub.tellLocked()
	}
	l.hub.mu.Unlock()
	if owed {
		l.sink.End(cause)
	}
}

// providerSink is the side of a session that its provider holds. It is not the holder's: a Live has none of these methods.
type providerSink struct{ l *Live }

var _ signals.Sink = (*providerSink)(nil)

// Next returns the numbers of the next frame, to a provider that runs in the host. The SDK's client keeps its own and never asks.
func (p providerSink) Next() signals.Stream {
	a := &p.l.admission
	return signals.Stream{Seq: a.seq + 1, FirstSubject: a.subjects, FirstSource: a.sources}
}

// Send admits a frame and hands it to the sink.
func (p providerSink) Send(ctx context.Context, frame signals.Frame) error {
	l := p.l
	if err := l.begin(ctx); err != nil {
		return err
	}
	defer l.finish()
	if !l.permitted() {
		l.end(EndDenied, byHost)
		return signals.ErrSessionEnded
	}
	admitted, ok := l.admission.admit(&frame, time.Now())
	if !ok {
		l.end(EndFailed, byProvider)
		return signals.ErrSessionEnded
	}
	// Admitting a frame takes time, in which a rule may change: they are asked again when it is about to be handed over.
	if !l.permitted() {
		l.end(EndDenied, byHost)
		return signals.ErrSessionEnded
	}
	if l.ended() {
		return signals.ErrSessionEnded
	}
	l.sink.Frame(admitted)
	return nil
}

// Report admits a report. Its end is the host's to say: the cause is mapped and the provider's words are dropped. An end carries no data, so the rules are not asked for
// it: a plugin that stops may have lost its connections before it says so.
func (p providerSink) Report(ctx context.Context, event signals.SessionEvent) error {
	l := p.l
	if err := l.begin(ctx); err != nil {
		return err
	}
	defer l.finish()
	admitted := l.admission.report(&event)
	if admitted && event.Kind == signals.SessionEnded {
		l.end(endCauseOf(event.Cause), byProvider)
		return nil
	}
	if !l.permitted() {
		l.end(EndDenied, byHost)
		return signals.ErrSessionEnded
	}
	if !admitted {
		l.end(EndFailed, byProvider)
		return signals.ErrSessionEnded
	}
	if l.ended() {
		return signals.ErrSessionEnded
	}
	l.sink.Report(event)
	return nil
}

// sessionEnded is the answer to a call of a session that has ended.
func sessionEnded() *Error { return &Error{Class: ClassNotFound, cause: signals.ErrSessionEnded} }

// Permits says whether the caller may read the session now: it holds it, and the rules let it read both connections. It is asked also of a session that has ended, for what
// was kept of it.
func (l *Live) Permits(caller invocation.Principal) bool { return caller == l.caller && l.permitted() }

// enter admits a call of the holder before it reaches the provider.
func (l *Live) enter(caller invocation.Principal) (signals.Session, error) {
	if caller != l.caller {
		return nil, sessionEnded()
	}
	if !l.permitted() {
		l.end(EndDenied, byHost)
		return nil, denied()
	}
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	if l.cause != "" {
		return nil, sessionEnded()
	}
	return l.session, nil
}

// leave admits the answer of a call, which is a delivery as a frame is: the rules are asked again, and a session that ended meanwhile answers nothing.
func (l *Live) leave(ctx context.Context, err error) error {
	if !l.permitted() {
		l.end(EndDenied, byHost)
		return denied()
	}
	switch {
	case l.ended(), errors.Is(err, signals.ErrSessionEnded):
		return sessionEnded()
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return NewError(ProviderClassOf(err))
}

// Update replaces the selection of the session.
func (l *Live) Update(ctx context.Context, caller invocation.Principal, selection signals.Selection) (signals.SelectionResult, error) {
	var none signals.SelectionResult
	session, err := l.enter(caller)
	if err != nil {
		return none, err
	}
	if selection.Validate() != nil {
		return none, NewError(ClassInvalid)
	}
	callCtx, cancel := context.WithTimeout(ctx, RowsDeadline)
	defer cancel()
	result, err := session.Update(callCtx, selection)
	if err == nil && result.Validate() != nil {
		err = NewError(ClassFailed)
	}
	if err = l.leave(ctx, err); err != nil {
		return none, err
	}
	return result, nil
}

// ListSources returns a page of the session's catalog.
func (l *Live) ListSources(ctx context.Context, caller invocation.Principal, request signals.SourcesRequest) (signals.SourcePage, error) {
	var none signals.SourcePage
	session, err := l.enter(caller)
	if err != nil {
		return none, err
	}
	if request.Validate() != nil {
		return none, NewError(ClassInvalid)
	}
	callCtx, cancel := context.WithTimeout(ctx, RowsDeadline)
	defer cancel()
	page, err := session.ListSources(callCtx, request)
	if err == nil && page.Validate() != nil {
		err = NewError(ClassFailed)
	}
	if err = l.leave(ctx, err); err != nil {
		return none, err
	}
	return page, nil
}

// ListFacetValues returns a page of the values of one dimension of the session's catalog.
func (l *Live) ListFacetValues(
	ctx context.Context, caller invocation.Principal, request signals.FacetValuesRequest,
) (signals.FacetValuePage, error) {
	var none signals.FacetValuePage
	session, err := l.enter(caller)
	if err != nil {
		return none, err
	}
	if request.Validate() != nil {
		return none, NewError(ClassInvalid)
	}
	callCtx, cancel := context.WithTimeout(ctx, RowsDeadline)
	defer cancel()
	page, err := session.ListFacetValues(callCtx, request)
	if err == nil && page.Validate() != nil {
		err = NewError(ClassFailed)
	}
	if err = l.leave(ctx, err); err != nil {
		return none, err
	}
	return page, nil
}

// Close ends the session without a word to its sink: nothing is delivered that had not begun to be, though an End that was already on its way may arrive just after. It
// returns at once, may be called from the sink and more than once, and the provider's session is closed behind it.
func (l *Live) Close() {
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	l.hub.endLocked(l, EndClosed, byHolder)
	l.owesEnd = false
	// Its place among the ends told off a lock is kept and tells nothing.
	if l.untold != nil {
		l.untold.sink, l.untold.ready = nil, true
		l.hub.tellLocked()
	}
}
