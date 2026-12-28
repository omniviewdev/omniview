package signalshost

import (
	"context"
	"crypto/sha256"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

const (
	// cooldown is how long what was refused is held. A page can make the host ask, and without this it could make it ask again at each no. It is kept in
	// memory, so that a restart of the host clears it.
	cooldown = time.Minute
	// maxNos is how many noes to a plugin's questions within a cool-down hold all of them, and maxWithdrawals how many questions taken back.
	maxNos, maxWithdrawals = 3, 3
)

// questionAnswer is how a question that was put through a gate ended.
type questionAnswer uint8

const (
	// answeredNo: the person pressed the button that refuses.
	answeredNo questionAnswer = iota
	answeredYes
	// notAnswered: its time was up, on the screen or in the line.
	notAnswered
	// withdrawn: the caller, or what it asked about, went.
	withdrawn
	anotherStands
	heldBack
	nobodyToAsk
)

// questionGate puts the questions of one kind that a page can make the host ask, in the host's consent window, which takes one down when its caller gives up. One
// stands at a time and a second one is not kept. The host cannot tell a question that a person pressed for from one that a page asked on its own, so one no holds
// nothing: a person may try again. A second no to the same question within a cool-down holds it for a cool-down, and a third no to a plugin's questions holds all of
// them, since a page can change a question's text at will. A question that was shown and that nobody answered in time holds at once. One that was withdrawn is no
// answer, but after a few of a plugin that the caller itself took back within a cool-down its questions are held too; what the host took down counts for nothing. One that was never shown counts for nothing.
type questionGate struct {
	window *actions.Broker
	now    func() time.Time

	mu       sync.Mutex
	standing bool
	// refused is when each question that is held may be put again, and lastNo when each question was last refused.
	refused, lastNo map[[sha256.Size]byte]time.Time
	// noes and taken are when a plugin's questions were lately refused and taken back, and held when its questions may be put again.
	noes, taken map[string][]time.Time
	held        map[string]time.Time
}

func newQuestionGate(window *actions.Broker) questionGate {
	return questionGate{
		window: window, now: time.Now, mu: sync.Mutex{}, standing: false,
		refused: map[[sha256.Size]byte]time.Time{}, lastNo: map[[sha256.Size]byte]time.Time{},
		noes: map[string][]time.Time{}, taken: map[string][]time.Time{}, held: map[string]time.Time{},
	}
}

// put asks the question, which is the plugin's, and is told apart from its others by asked. gaveUp says whether the caller itself ended the call, and open hears that
// the question is put, and that it is over.
func (g *questionGate) put(
	ctx context.Context, gaveUp func() bool, plugin string, asked [sha256.Size]byte, question access.Confirmation, open func(bool),
) questionAnswer {
	if ctx.Err() != nil {
		return withdrawn
	}
	if !g.take() {
		return anotherStands
	}
	defer g.give()
	if g.coolingDown(plugin, asked) {
		return heldBack
	}
	if open != nil {
		open(true)
		defer open(false)
	}
	var shown atomic.Bool
	approved, reason := g.window.Ask(actions.OnShown(ctx, func() { shown.Store(true) }), question)
	switch {
	case approved && ctx.Err() == nil:
		return answeredYes
	case ctx.Err() != nil || reason == "cancelled":
		if shown.Load() && gaveUp() {
			g.countWithdrawal(plugin)
		}
		return withdrawn
	case reason == "denied":
		g.countNo(plugin, asked, true)
		return answeredNo
	case reason == "timeout":
		if shown.Load() {
			g.countNo(plugin, asked, false)
		}
		return notAnswered
	case reason == "busy":
		return anotherStands
	}
	return nobodyToAsk
}

func (g *questionGate) take() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	taken := !g.standing
	g.standing = true
	return taken
}

func (g *questionGate) give() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.standing = false
}

func (g *questionGate) coolingDown(plugin string, asked [sha256.Size]byte) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	for question, until := range g.refused {
		if !now.Before(until) {
			delete(g.refused, question)
		}
	}
	for held, until := range g.held {
		if !now.Before(until) {
			delete(g.held, held)
		}
	}
	for refused, at := range g.lastNo {
		if !now.Before(at.Add(cooldown)) {
			delete(g.lastNo, refused)
		}
	}
	for _, times := range []map[string][]time.Time{g.noes, g.taken} {
		for plugin, at := range times {
			if !now.Before(at[len(at)-1].Add(cooldown)) {
				delete(times, plugin)
			}
		}
	}
	_, same := g.refused[asked]
	_, held := g.held[plugin]
	return same || held
}

// countNo holds what a refused question has earned: pressed is whether the person pressed the no.
func (g *questionGate) countNo(plugin string, asked [sha256.Size]byte, pressed bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	until := now.Add(cooldown)
	if at, again := g.lastNo[asked]; !pressed || again && now.Before(at.Add(cooldown)) {
		g.refused[asked] = until
	}
	g.lastNo[asked] = now
	if lately(g.noes, plugin, now) >= maxNos {
		g.held[plugin] = until
	}
}

// countWithdrawal holds the plugin's questions when too many of them were taken back within a cool-down.
func (g *questionGate) countWithdrawal(plugin string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if lately(g.taken, plugin, now) >= maxWithdrawals {
		g.held[plugin] = now.Add(cooldown)
	}
}

// lately adds now to the plugin's times within a cool-down, drops those before it, and answers how many there are.
func lately(times map[string][]time.Time, plugin string, now time.Time) int {
	kept := slices.DeleteFunc(times[plugin], func(then time.Time) bool { return !now.Before(then.Add(cooldown)) })
	times[plugin] = append(kept, now)
	return len(times[plugin])
}
