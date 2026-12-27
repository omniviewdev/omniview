package activity

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

const (
	// focusWait is how long the notice of a run waits for a window that has the focus, and starterWait for the window that started the run.
	focusWait   = 2 * time.Second
	starterWait = 10 * time.Second
	// maxNoticeRuns is the most runs that one call asks for.
	maxNoticeRuns = 256
)

// runNotice is what the host knows of the notices of a run. It is held in memory only, in no record, and goes with the record.
type runNotice struct {
	// starter is the window that a person started the run in.
	starter              invocation.Principal
	end, question, stall noticeTurn
	// taken says that the system tells of the end just now. passed is what it did not tell and left to the windows: the id of a question,
	// or [passedEnd].
	taken  bool
	passed string
}

const passedEnd = "end"

// noticeTurn is whose turn it is to tell of one thing.
type noticeTurn struct {
	// asked is when the first window asked to tell of it.
	asked time.Time
	// passed says that the window which started the run asked while nobody could see it.
	passed, told bool
}

// NoticeTurns says what a window does about runs that it asked to tell of. A run that is in neither has been told of, or has nothing to tell.
type NoticeTurns struct {
	// Mine are the ones that this window tells of. No window is given them again.
	Mine []string `json:"mine"`
	// Later are the ones that another window may tell of first: this one asks again.
	Later []string `json:"later"`
}

// windowView says how the person has the window that asks.
type windowView struct{ visible, focused bool }

// StartedIn keeps which window a person started a run in, for its notice alone.
func (s *Service) StartedIn(id string, window invocation.Principal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Records[id]; ok && window.Kind() == invocation.KindWindow {
		s.setRunNoticeLocked(id, runNotice{starter: window, end: noticeTurn{asked: time.Time{}, passed: false, told: false}, question: noticeTurn{asked: time.Time{}, passed: false, told: false}, stall: noticeTurn{asked: time.Time{}, passed: false, told: false}, taken: false, passed: ""})
	}
}

func (s *Service) setRunNoticeLocked(id string, notice runNotice) {
	if s.runNotices == nil {
		s.runNotices = make(map[string]runNotice)
	}
	s.runNotices[id] = notice
}

// takeNotices gives each run, and each telling of a message of the host's own, to one window in sight, once for its end, once for its question and once for the first time it stalled: the window that started it, else the one
// that has the focus, else any. While no window is in sight nobody is given it.
func (s *Service) takeNotices(ids []string, question bool, view windowView, window invocation.Principal) NoticeTurns {
	turns := NoticeTurns{Mine: []string{}, Later: []string{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, id := range ids {
		stored, ok := s.state.Records[id]
		// A run, or a message of the host's own.
		if !ok || stored.Record.Task == nil && (stored.Record.Kind != kindMessage || stored.Owner != hostOwner) {
			continue
		}
		running := active(stored.Record)
		if question && (!running || s.asking[id] == "") || !question && running && !s.runs[id].summary.Stalled {
			continue
		}
		notice := s.runNotices[id]
		turn := &notice.end
		if question {
			turn = &notice.question
		} else if running {
			turn = &notice.stall
		}
		if turn.told {
			continue
		}
		if notice.taken || s.heldLocked(&stored) {
			turns.Later = append(turns.Later, id)
			continue
		}
		if turn.asked.IsZero() {
			turn.asked = now
		}
		starter := notice.starter
		isStarter := starter.Owner() != "" && starter.Owner() == window.Owner()
		waited := now.Sub(turn.asked)
		switch {
		case !view.visible:
			turn.passed = turn.passed || isStarter
		case isStarter:
			turn.told = true
		case !turn.passed && starter.Owner() != "" && starter.WindowLifetime().Err() == nil && waited < starterWait:
		default:
			turn.told = view.focused || waited >= focusWait
		}
		if turn.told {
			turns.Mine = append(turns.Mine, id)
		} else {
			turns.Later = append(turns.Later, id)
		}
		s.setRunNoticeLocked(id, notice)
	}
	return turns
}

// TakeNotices asks which of these runs the calling window tells the person of: that they ended or stalled, or that they wait for an answer.
func (f *FrontendService) TakeNotices(ctx context.Context, ids []string, question, visible, focused bool) (NoticeTurns, error) {
	if _, err := f.caller(ctx); err != nil {
		return NoticeTurns{Mine: nil, Later: nil}, err
	}
	if len(ids) > maxNoticeRuns {
		return NoticeTurns{Mine: nil, Later: nil}, ErrLimit
	}
	return f.Service.takeNotices(ids, question, windowView{visible: visible, focused: focused}, f.viewPrincipal(ctx)), nil
}
