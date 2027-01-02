package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/logengine"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// heldLog is a log that one window reads: a live session of the hub, whose lines the store keeps, for as long as a session of the window holds it. Sessions that ask for the
// same hold the same log, so the plugin is asked for one stream.
type heldLog struct {
	lines *logengine.Log
	// end ends the context that the hub's session lives under.
	end context.CancelFunc
	// opened is closed when the hub has answered: with live, or with refused.
	opened  chan struct{}
	live    *hub.Live
	refused error

	// Guarded by Service.mu. request has the selection as it is now, and key is how another session that asks for the same finds the log.
	request openRequest
	key     logKey
	holders int

	mu sync.Mutex
	// summary is the last one of the session, and summaries how many there were.
	summary   *summaryJSON
	summaries int
}

type logKey struct {
	window  *invocation.Scope
	request string
}

// keyOfLog is the same for two requests that ask for the same, whatever session they are for.
func keyOfLog(window *invocation.Scope, request openRequest) logKey {
	request.Session, request.Transport = "", ""
	encoded, _ := json.Marshal(request) // Texts and numbers.
	return logKey{window: window, request: string(encoded)}
}

// logSink keeps what the hub's session sends.
type logSink struct{ *heldLog }

func (l logSink) Frame(frame signals.Frame) { l.lines.Frame(frame) }

func (l logSink) Report(event signals.SessionEvent) {
	if event.Kind == signals.SessionSummary {
		l.mu.Lock()
		l.summary, l.summaries = summaryOf(&event.Summary), l.summaries+1
		l.mu.Unlock()
	}
	l.lines.Report(event) // It tells the readers, of a summary too.
}

func (l logSink) End(cause hub.EndCause) { l.lines.End(cause) }

// lastSummary is the last summary and its number, which is zero for none.
func (l *heldLog) lastSummary() (*summaryJSON, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.summary, l.summaries
}

// OpenLog starts a session that reads the log of a subject, and sends its lines to the window on the topic of the session. The log is the one that another session of the
// window holds when that asks for the same, or the log of the session that the request goes on from, which then ends. A log whose stream ended stays until its last session
// is closed.
func (s *Service) OpenLog(ctx context.Context, request string) (*SessionKey, error) {
	scope, err := s.scope(ctx)
	if err != nil {
		return nil, err
	}
	var in openLogRequest
	if err = decode(request, &in); err != nil {
		return nil, err
	}
	if !sessionID(in.Session) || in.Resume != nil && in.Signal != "" {
		return nil, classError(hub.ClassInvalid)
	}
	return s.start(ctx, scope, in.Session, in.Transport, func(opening context.Context, made *session) error {
		if in.Resume != nil {
			return s.resumeLog(opening, made, *in.Resume)
		}
		log, holdErr := s.holdLog(opening, scope, in.openRequest)
		if holdErr != nil {
			return holdErr
		}
		return s.readLog(opening, made, log, 0)
	})
}

// holdLog is the log that the request asks for, with one more hold on it: one that the window holds and that has not ended, or else a new one, which the hub is asked for.
// Whoever calls it gives the hold up with [Service.leaveLog].
func (s *Service) holdLog(ctx context.Context, window *invocation.Scope, request openRequest) (*heldLog, error) {
	subjects, current, err := s.admit(ctx, []subjectRequest{request.Subject})
	if err != nil {
		return nil, err
	}
	ask := request.live(signals.KindLogs, subjects[0], current)
	key := keyOfLog(window, request)
	s.mu.Lock()
	defer s.mu.Unlock()
	if held := s.logs[key]; held != nil && held.lines.State().Status != logengine.StatusEnded {
		held.holders++
		return held, nil
	}
	// The hub's session is no one caller's: it ends with the last hold.
	living, end := context.WithCancel(context.WithoutCancel(ctx))
	log := &heldLog{
		lines: s.engine.Open(), end: end, opened: make(chan struct{}), live: nil, refused: nil, request: request, key: key, holders: 1,
		mu: sync.Mutex{}, summary: nil, summaries: 0,
	}
	s.logs[key] = log
	s.work.Go(func() {
		defer close(log.opened)
		live, openErr := s.config.Hub.Open(living, window.Principal(), ask, logSink{log})
		log.live = live
		if openErr != nil {
			log.refused = appError(openErr)
			log.lines.End(hub.EndFailed) // No other session is to find it.
		}
	})
	return log, nil
}

// resumeLog has the session read on the log of another one of its window, which ends.
func (s *Service) resumeLog(opening context.Context, made *session, in resumeRequest) error {
	s.mu.Lock()
	from := s.findLocked(in.Session, made.scope)
	if from == nil || from.log == nil {
		s.mu.Unlock()
		return sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	log := from.log
	log.holders++
	taken := s.takeLocked(from)
	s.mu.Unlock()
	s.release(taken)
	return s.readLog(opening, made, log, in.From)
}

// readLog gives the session the hold on a log, and once the hub has answered starts to send the window its lines from the number on.
func (s *Service) readLog(opening context.Context, made *session, log *heldLog, from uint64) error {
	err := log.wait(opening)
	if err == nil && !log.live.Permits(made.scope.Principal()) {
		log.lines.Revoke()
		err = classError(hub.ClassDenied)
	}
	topic := topicPrefix + made.id
	s.mu.Lock()
	if made.gone {
		err = sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	if err != nil {
		s.mu.Unlock()
		s.leaveLog(log)
		return err
	}
	defer s.mu.Unlock()
	made.log = log
	made.reader = s.newLogReader(log, from, made.key != "", func(payload string) { s.config.Emit(topic, payload) })
	made.out = made.reader
	s.showLocked(log)
	return nil
}

// wait returns when the hub has answered for the log, with why it refused.
func (l *heldLog) wait(ctx context.Context) error {
	select {
	case <-l.opened:
		return l.refused
	case <-ctx.Done():
		return appError(ctx.Err())
	}
}

// leaveLog gives up a hold on a log. The last one ends the hub's session and lets go of the lines.
func (s *Service) leaveLog(log *heldLog) {
	s.mu.Lock()
	log.holders--
	last := log.holders == 0
	if last {
		s.unlistLocked(log)
	} else {
		s.showLocked(log)
	}
	s.mu.Unlock()
	if !last {
		return
	}
	log.end()
	<-log.opened // The hub answers at once when its caller gives up.
	if log.live != nil {
		log.live.Close()
	}
	log.lines.Close()
}

func (s *Service) unlistLocked(log *heldLog) {
	if s.logs[log.key] == log {
		delete(s.logs, log.key)
	}
}

// showLocked tells the store whether anybody looks at the log.
func (s *Service) showLocked(log *heldLog) {
	shown := false
	for _, holder := range s.sessions {
		shown = shown || holder.log == log && !holder.gone && holder.reader.isShown()
	}
	log.lines.SetShown(shown)
}

// logOf is the session of the id that the window of ctx holds, when it reads a log, and the log that it reads now.
func (s *Service) logOf(ctx context.Context, id string) (*session, *heldLog, error) {
	scope, err := s.scope(ctx)
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if found := s.findLocked(id, scope); found != nil && found.log != nil {
		return found, found.log, nil
	}
	return nil, nil, sessionError(hub.ClassNotFound, sentenceNoSession)
}

// SetShown says whether a view looks at the log of a session. Lines are sent only to one that does. Any other is told how its log stands, and the log goes on filling in the
// host.
func (s *Service) SetShown(ctx context.Context, id string, shown bool) error {
	found, log, err := s.logOf(ctx, id)
	if err != nil {
		return err
	}
	found.reader.setShown(shown)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.showLocked(log)
	return nil
}

// updateLog changes the selection of the log of a session: in place where no other session holds the log, and else by a log of its own, which the session then reads from its
// start.
func (s *Service) updateLog(ctx context.Context, found *session, selection *selectionRequest) (*SelectionAnswer, error) {
	s.mu.Lock()
	log := found.log
	request := log.request
	request.Selection = selection
	key := keyOfLog(found.scope, request)
	alone := log.holders == 1
	if alone {
		// Nobody finds it until it is what it is going to be.
		s.unlistLocked(log)
	}
	s.mu.Unlock()
	if !alone && key != log.key {
		return s.partLog(ctx, found, log, request)
	}
	applied, err := log.live.Update(ctx, found.scope.Principal(), selection.selection())
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		log.request, log.key = request, key
	}
	if s.logs[log.key] == nil && log.holders > 0 {
		s.logs[log.key] = log
	}
	if err != nil {
		return nil, appError(err)
	}
	return &SelectionAnswer{Revision: applied.Revision, Limit: applied.Limit}, nil
}

// partLog has a session read the log of the request in place of the one that it shares.
func (s *Service) partLog(ctx context.Context, found *session, shared *heldLog, request openRequest) (*SelectionAnswer, error) {
	own, err := s.holdLog(ctx, found.scope, request)
	if err != nil {
		return nil, err
	}
	err = own.wait(ctx)
	s.mu.Lock()
	if err == nil && (found.gone || found.log != shared) {
		err = sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	if err != nil {
		s.mu.Unlock()
		s.leaveLog(own)
		return nil, err
	}
	found.log = own
	found.reader.turnTo(own)
	s.showLocked(own)
	s.mu.Unlock()
	s.leaveLog(shared)
	// The revisions of the new stream begin at 1, and the first is of this selection.
	return &SelectionAnswer{Revision: 1, Limit: request.Selection.Limit}, nil
}

// openedLog is the log that a session of the window of ctx reads, for a call that answers with lines of it. The rules are asked again, as a log that ended is read by no hub that
// would notice.
func (s *Service) openedLog(ctx context.Context, id string) (*logengine.Log, error) {
	found, log, err := s.logOf(ctx, id)
	if err != nil {
		return nil, err
	}
	if !log.live.Permits(found.scope.Principal()) {
		log.lines.Revoke()
		return nil, classError(hub.ClassDenied)
	}
	return log.lines, nil
}

// LinesAnswer is a page of the lines of a log, as the lines of a payload, or null for none.
type LinesAnswer struct {
	Lines json.RawMessage `json:"lines"`
}

// LinesBefore reads the lines of a session's log that stand before a number, as many as one payload holds.
func (s *Service) LinesBefore(ctx context.Context, id string, before uint64) (*LinesAnswer, error) {
	log, err := s.openedLog(ctx, id)
	if err != nil {
		return nil, err
	}
	page, err := log.ReadBack(before, pageLines, pageBytes)
	if err != nil {
		return nil, sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	if len(page.Lines) == 0 {
		return &LinesAnswer{Lines: json.RawMessage("null")}, nil
	}
	return &LinesAnswer{Lines: appendLines(nil, s.engine, page.Lines)}, nil
}

// LineAnswer is what a line says: the format that it was read as (json, logfmt, klog, access or plain), its message, which is the whole line where no part of it is one, and its fields in their order. Cut says that the
// line is too long or has too many fields for all of them to be here.
type LineAnswer struct {
	Format  string      `json:"format"`
	Message string      `json:"message"`
	Fields  []LineField `json:"fields"`
	Cut     bool        `json:"cut"`
}

// LineField is a name in a line with its value, and the color of the value as a payload writes one, zero for none.
type LineField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Color int    `json:"color"`
}

// ReadLine reads what the line of the number says. It answers null for one that the log let go of.
func (s *Service) ReadLine(ctx context.Context, id string, number uint64) (*LineAnswer, error) {
	log, err := s.openedLog(ctx, id)
	if err != nil {
		return nil, err
	}
	detail, err := log.Detail(number)
	if errors.Is(err, logengine.ErrNotHeld) {
		return nil, nil //nolint:nilnil // The answer.
	}
	if err != nil {
		return nil, sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	answer := &LineAnswer{Format: string(detail.Format), Message: detail.Message, Fields: make([]LineField, len(detail.Fields)), Cut: detail.Cut}
	for i, field := range detail.Fields {
		answer.Fields[i] = LineField{Name: field.Name, Value: field.Value, Color: colorOfKind(field.Kind)}
	}
	return answer, nil
}

// maxSteps is how many bars a window has room for.
const maxSteps = 120

// CountsAnswer is how many lines of a log were written in each step of a time. Steps go on from the time From without a gap, and are none when no line has a time. Each has a count
// for each level by its rank, the first for the lines that have none.
type CountsAnswer struct {
	From  int64   `json:"from"`
	Step  int64   `json:"step"`
	Steps [][]int `json:"steps"`
}

// CountLines counts the lines of a session's log by their time and level.
func (s *Service) CountLines(ctx context.Context, id, request string) (*CountsAnswer, error) {
	var in countRequest
	if err := decode(request, &in); err != nil {
		return nil, err
	}
	log, err := s.openedLog(ctx, id)
	if err != nil {
		return nil, err
	}
	counted, err := log.Histogram(in.From, in.Exclude, maxSteps)
	if err != nil {
		return nil, sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	answer := &CountsAnswer{From: counted.From, Step: counted.Step, Steps: make([][]int, len(counted.Steps))}
	for i := range counted.Steps {
		answer.Steps[i] = counted.Steps[i][:]
	}
	return answer, nil
}
