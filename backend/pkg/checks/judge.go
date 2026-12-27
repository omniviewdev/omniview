package checks

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ErrNotJudged says that a check did not judge a subject it was asked to judge: it does not run on the connection for the
// type of the subject, is quarantined, may not read the subject, or is not of the kind the part says.
var ErrNotJudged = errors.New("the check does not judge the subject")

// Judged is what a check judged of a part of a subject, and with what.
type Judged struct {
	eval.Offer
	// Title and Declared are the title and the fixes of the check that judged. Nothing writes Declared.
	Title    string
	Declared []check.Fix
	// Clocked says the check reads the clock.
	Clocked bool
	// Bind are the bindings the check declares. Nothing writes them.
	Bind map[string]check.Binding
	// Version is the version of the check, and Params the values of its params, that judged.
	Version string
	Params  map[string]json.RawMessage
	// Signals says the check reads a signal. DataFrom is then the time that the oldest data read for it goes to, taken
	// before the judgement, and zero when that is not known.
	Signals  bool
	DataFrom time.Time
	// LentTo is the plugin of the check where the type of the subject is lent to it, and empty for a check of the
	// connection's own plugin or a person's.
	LentTo string
}

// Rounds is a Bindings that says how old what it holds of the signals of a check is.
type Rounds interface {
	// LastRound is the time that the oldest data held for a check of a connection goes to, zero while some of it has not
	// been read.
	LastRound(connection, check string) time.Time
}

// CheckState says whether a check runs on a connection, and then whether it is quarantined there.
func (e *Engine) CheckState(connection, check string) (bool, bool) {
	e.mu.Lock()
	c := e.conns[connection]
	e.mu.Unlock()
	if c == nil {
		return false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	run := c.runs[check]
	if run == nil || run.retired.Load() {
		return false, false
	}
	return true, run.quarantined.Load()
}

// Finding returns the finding of a connection with an id, live or resolved. It is immutable, as one of a Snapshot is.
func (e *Engine) Finding(connection, id string) (*Finding, bool) {
	return e.store.finding(connection, id)
}

func (s *Store) finding(connection, id string) (*Finding, bool) {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep(now)
	var found *Finding
	if p := s.parts[connection]; p != nil {
		p.each(func(f *Finding) {
			if f.ID == id {
				found = f
			}
		})
	}
	return found, found != nil
}

// JudgeCheck judges one part of one subject now with one check, records what it finds of it as any evaluation is recorded,
// and binds what the fixes of the check would call. The part is nil for a check without parts. No other check runs.
//
// The caller keeps the subject current for the call: a newer one that is fed meanwhile is judged after it. stands, when
// set, is asked while nothing can be withdrawn: a caller whose reason to judge has passed has nothing judged or
// recorded. A judgement counts no breach of the check's budget. The params of the fixes hold what the subject holds,
// unredacted, and the engine keeps none of them.
func (e *Engine) JudgeCheck(ctx context.Context, subject Subject, check string, part *resourcev2.Part, stands func() bool) (Judged, error) {
	var none Judged
	e.mu.Lock()
	c := e.conns[subject.Connection]
	e.mu.Unlock()
	if c == nil {
		return none, ErrNotObserved
	}
	if !e.enter(c, false) {
		return none, ErrClosed
	}
	defer e.leave(c)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(e.ctx, cancel)()
	runs := c.runsFor(subject.Type)
	at := slices.IndexFunc(runs, func(run *checkRun) bool { return run.fc.ID == check })
	if at < 0 || runs[at].each != (part != nil) {
		return none, ErrNotJudged
	}
	run := runs[at]
	var judged Judged
	judged.Version, judged.Params = run.fc.Version, paramsOf(run)
	judged.Title, judged.Declared, judged.Clocked = run.c.Data().Title, run.c.Data().Fixes, run.c.Data().Clock != ""
	judged.Bind = run.c.Data().Bind
	for _, binding := range run.c.Data().Bind {
		judged.Signals = judged.Signals || binding.Metric != nil || binding.Events != nil
	}
	if rounds, ok := e.ports.Bindings.(Rounds); ok && judged.Signals {
		// Read before the judgement, which then reads data that is no older.
		judged.DataFrom = rounds.LastRound(subject.Connection, check)
	}
	p := e.newPass(c, c.typeState(subject.Type, true), classEvent, modeJudge)
	p.scan, p.part, p.stands = runs[at:at+1:at+1], part, stands
	if err := p.run(ctx, []Subject{subject}); err != nil {
		if errors.Is(err, errWithdrawn) || errors.Is(err, errForgotten) {
			return none, ErrNotJudged
		}
		return none, err
	}
	p.finish()
	if len(p.out) == 0 {
		return none, ErrNotJudged
	}
	judged.Offer, judged.LentTo = eval.Offer{Evaluation: p.out[0], Calls: p.calls}, p.lentTo
	return judged, nil
}

// paramsOf is the values of the params that a run judges with: the defaults of the check, and what a person set over them.
func paramsOf(run *checkRun) map[string]json.RawMessage {
	declared := run.c.Data().Params
	values := make(map[string]json.RawMessage, len(declared))
	for name, param := range declared {
		if value := cmp.Or(string(run.overrides[name]), string(param.Default)); value != "" {
			values[name] = json.RawMessage(value)
		}
	}
	return values
}
