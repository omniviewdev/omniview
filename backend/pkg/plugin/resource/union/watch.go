package union

import (
	"context"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// watch is what one attempt says. Once the member has another attempt it is not heard.
type watch struct {
	member  *member
	attempt uint64
	// answered and settled are closed once: at the first sign, and when the first list is there or is not to come. The set's lock guards the rest.
	answered, settled     chan struct{}
	isAnswered, isSettled bool
}

var _ Watch = (*watch)(nil)

// say makes a change under the set's lock, if the attempt is the member's own still.
func (w *watch) say(change func()) bool {
	s := w.member.set
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.member.attempt != w.attempt {
		return false
	}
	change()
	return true
}

func (w *watch) settle() {
	w.member.set.mu.Lock()
	defer w.member.set.mu.Unlock()
	w.settleLocked()
}

func (w *watch) settleLocked() {
	w.answerLocked()
	if !w.isSettled {
		w.isSettled = true
		close(w.settled)
	}
}

func (w *watch) answerLocked() {
	if !w.isAnswered {
		w.isAnswered = true
		close(w.answered)
	}
}

// wait waits for the open and the first list, and says false when they did not come in time.
func (w *watch) wait(ctx context.Context, opened <-chan struct{}) bool {
	last := time.Now().Add(ListLimit)
	timer := time.NewTimer(AnswerLimit)
	defer timer.Stop()
	answered, settled := w.answered, w.settled
	for opened != nil || settled != nil {
		select {
		case <-ctx.Done():
			return true // It was let go of, and nobody waits.
		case <-timer.C:
			return false
		case <-opened:
			opened = nil
		case <-settled:
			settled = nil
		case <-answered:
			answered = nil
			timer.Reset(time.Until(last))
		}
	}
	return true
}

// Admit finds room for the rows. The connections that were chosen last give way.
func (w *watch) Admit(rows int) bool {
	admitted := false
	w.say(func() {
		w.member.told.Rows, w.member.whole = rows, true
		w.member.set.fit()
		admitted = w.member.attempt == w.attempt
	})
	if !admitted {
		w.settle()
		w.member.set.look()
	}
	return admitted
}

// holds is how many rows the member has for certain: those that it gave, or those that it has read of its first list so far.
func (m *member) holds() int { return max(m.told.Rows, m.loading) }

// fit takes the rows away of those that have no room, also before they have read all of them: one that has none alone, and then the last ones. The caller holds mu.
func (s *Set) fit() {
	total := 0
	for _, m := range s.members {
		if m.holds() > s.maxRows {
			m.giveWay()
		}
		total += m.holds()
	}
	for _, m := range slices.Backward(s.members) {
		if total <= s.maxRows {
			return
		}
		if rows := m.holds(); rows != 0 {
			m.giveWay()
			total -= rows
		}
	}
}

// giveWay notes how much room the member takes. Of one that was not read to its end that is a guess, twice what was read, so that it is not begun again and again.
func (m *member) giveWay() {
	needs := m.holds()
	if !m.whole {
		needs *= 2
	}
	m.failed(tooLarge())
	m.needs = needs
}

// returns are the members that gave way and have room now, with some to spare: one that is on the edge does not come and go. While others are read for the first time nobody knows how much there is. The caller holds mu.
func (s *Set) returns() []*member {
	total := s.maxRows / spare
	for _, m := range s.members {
		if m.reads() && !m.whole {
			return nil
		}
		total += m.holds()
	}
	var out []*member
	for _, m := range s.members {
		if m.told.State == viewdata.UnionTooLarge && m.needs != 0 && total+m.needs <= s.maxRows {
			total += m.needs
			out = append(out, m)
		}
	}
	return out
}

func tooLarge() Progress {
	return Progress{State: viewdata.UnionTooLarge, Code: "", Answered: true, Rows: 0, Complete: false, Since: time.Time{}}
}

func (w *watch) Tell(progress Progress) {
	before, room := viewdata.UnionReading, false
	heard := w.say(func() {
		m := w.member
		before = m.told.State
		m.heard()
		if progress.Answered {
			w.answerLocked()
		}
		switch progress.State { //nolint:exhaustive // A reader says no other state.
		case viewdata.UnionReading:
			if m.told.State != viewdata.UnionReady {
				m.told.State, m.loading = viewdata.UnionReading, progress.Rows
				m.set.fit()
			}
		case viewdata.UnionReady:
			m.told, m.gave, m.whole, m.loading, m.failures = progress, true, true, 0, 0
			w.settleLocked()
			m.set.fit()
		default:
			m.failed(progress)
			w.settleLocked()
		}
		room = len(m.set.returns()) != 0
	})
	if heard && progress.State == before && !room && !w.member.set.owes() {
		switch before { //nolint:exhaustive // Of every other state somebody has to be asked something.
		case viewdata.UnionReading:
			return // It has read more, which nobody is told.
		case viewdata.UnionReady:
			w.member.set.changed() // Only its rows are others.
			return
		}
	}
	w.member.set.look()
}

// Moved takes the rows away at once: they are of what the connection led to before.
func (w *watch) Moved() { w.Ended() }

func (w *watch) Ended() {
	w.say(func() {
		gave := w.member.gave
		w.member.letGo()
		if !gave {
			w.member.retryLater() // One that ends before it gave anything is not opened in a circle.
		}
		w.settleLocked()
	})
	w.member.set.look()
}
