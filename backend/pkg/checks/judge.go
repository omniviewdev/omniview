package checks

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ErrNotJudged says that a check did not judge a subject it was asked to judge: it does not run on the connection for the
// type of the subject, is quarantined, may not read the subject, or is not of the kind the part says.
var ErrNotJudged = errors.New("the check does not judge the subject")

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
// The caller keeps the subject current for the call: a newer one that is fed meanwhile is judged after it. The params of
// the fixes hold what the subject holds, unredacted, and the engine keeps none of them.
func (e *Engine) JudgeCheck(ctx context.Context, subject Subject, check string, part *resourcev2.Part) (eval.Offer, error) {
	var none eval.Offer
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
	p := e.newPass(c, c.typeState(subject.Type, true), classEvent, modeJudge)
	p.scan, p.part = runs[at:at+1:at+1], part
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
	return eval.Offer{Evaluation: p.out[0], Calls: p.calls}, nil
}
