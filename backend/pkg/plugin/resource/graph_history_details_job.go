package resource

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
)

// The removal of older details is work of the loop that maintains the history, and runs in it, so that it never overlaps a step of
// the deletion of old history: the history has one writer, and each step of either holds it. A person chooses it, and it takes
// as long as the history needs, so it is paced as the deletion is, and it hands the loop back after a time of its own, so that the
// retention and the size limit are kept while a removal of a very large history goes on.
//
// The numbers come from a pass over the largest population of a history of ten million rows (176,000 Pods with 768,000
// versions), measured on a machine that was in use:
//
//   - A step of 1,000 versions held the writer for 0.13 s at the median, 0.23 s at the 95th percentile and 1.0 s at most when the pass
//     ran alone, and for 0.07 s, 0.15 s and 5.7 s beside four readers. A step of 10,000 beside readers held it 1.7 s at the median
//     and 13.8 s at most. So a step is graphhistory.DefaultRedactVersions, 1,000 versions, and recording waits for at most about a
//     second.
//   - After a step the loop waits three times as long as the step took, and at least a second, as it does after a step of the
//     deletion (graphHistoryPauseFactor and graphHistoryPauseLeast). Recording is held back for about an eighth of the time at the
//     median step, and for a quarter at a step of the worst length, and a step is never followed by another before the writers have
//     had a second.
//   - A removal then goes at 1,000 versions in 1.13 s, which is 885 a second: the 597,000 versions of that population in about
//     eleven minutes, and a type of ten thousand versions in ten steps, about twelve seconds.
//   - A step that takes longer than graphHistoryRedactTimeout, which is five times the worst step beside readers, is cut: the
//     versions it had redacted stay redacted, the loop goes on with other work, and the next look goes on with the removal. The
//     write of the sink that comes before the first step is bound by the same time.
//   - The removal gives the loop back after graphHistoryRemovalBudget, a minute: the loop then does what it does at every look, and
//     comes back to the removal after the shortest pause.

const (
	// graphHistoryRedactTimeout bounds one step of a removal, and the write of the sink before its first.
	graphHistoryRedactTimeout = 30 * time.Second
	// graphHistoryRemovalBudget is how long the loop works at removals before it does what else it does at a look.
	graphHistoryRemovalBudget = time.Minute
	// graphHistoryRemovalTitle is the title of a removal in the activity list.
	graphHistoryRemovalTitle = "Removing details from resource history"
)

// removalOutcome says how one step of a removal ended.
type removalOutcome uint8

const (
	// removalMore: the step was made and the removal goes on, after a pause.
	removalMore removalOutcome = iota + 1
	// removalDone: the removal ended.
	removalDone
	// removalWaiting: nothing was done, because a source still records the details of the type. The next look tries again.
	removalWaiting
	// removalFailed: the step failed. The next look tries again.
	removalFailed
	// removalCut: the loop ended before the step did.
	removalCut
)

// maintainDetails answers the questions the history is to be asked about the details of its types, and does the removals the
// person chose, for a time. It reports whether a removal has more to do now, so that the loop looks again soon.
func (s *GraphHistoryAdminService) maintainDetails(ctx context.Context) bool {
	details := s.details()
	if details == nil {
		return false
	}
	if info, err := s.backend.Info(ctx); err != nil || !info.Available {
		if ctx.Err() == nil {
			details.failedAll(GraphHistoryRemovalUnavailable)
		}
		return false
	}
	details.prune(s.settings.Enabled)
	s.askAboutTypes(ctx, details)
	return s.removeDetails(ctx, details)
}

// askAboutTypes asks the history whether it holds a type that the host met sensitive with no record of how it had recorded
// it. The history is asked as of the instant the host first met the type, before the source that follows it wrote anything, so
// that what that source writes is not taken for what was there. A question that fails is asked again at the next look.
func (s *GraphHistoryAdminService) askAboutTypes(ctx context.Context, details *GraphHistoryDetailsRecord) {
	for _, probe := range details.probes() {
		if ctx.Err() != nil {
			return
		}
		held, err := s.holds(ctx, probe)
		if err != nil {
			s.log.Warnw(ctx, "graph history could not ask what it holds of a type", "errorClass", telemetryutil.ErrorClass(err))
			continue
		}
		details.probed(probe, held)
	}
}

// holds asks whether the history holds a resource of the type of the probe, one that exists or one that was removed, as of its
// instant. A page with no match and a cursor is a read that the bound on its work ended: it cannot rule the type out, so it
// counts as holding it, and the person is told that the host cannot say.
func (s *GraphHistoryAdminService) holds(ctx context.Context, probe detailsProbe) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, s.readTimeout)
	defer cancel()
	population := graphhistory.Population{Environment: probe.environment, Type: probe.typ, Scope: ""}
	result, err := s.backend.Find(ctx, graphhistory.FindQuery{
		Environment: probe.environment, Type: probe.typ, Scope: "", Prefix: "", Name: "", Labels: nil, Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""},
		At: probe.at, Limit: 1, Cursor: "", Allow: []graphhistory.Population{population}, IncludeRemoved: true,
	})
	if errors.Is(err, graphhistory.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return len(result.Matches) > 0 || result.Next != "", nil
}

// removeDetails does the removals the person chose, one step after another, each followed by a pause, until none is left that can go
// on now or the budget of the loop is spent. A removal that fails or has to wait is not tried again before the next look. It reports
// whether a removal is left that can go on, which only the budget leaves.
func (s *GraphHistoryAdminService) removeDetails(ctx context.Context, details *GraphHistoryDetailsRecord) bool {
	skip := make(map[populationKey]bool)
	var finish func(bool)
	succeeded := true
	defer func() {
		if finish != nil {
			finish(succeeded && ctx.Err() == nil)
		}
	}()
	started := s.clock.Now()
	for ctx.Err() == nil {
		pass, found := details.nextRemoval(skip)
		if !found {
			return false
		}
		if finish == nil && s.activity != nil && (pass.before != "" || !s.ingest.sendsDetailsIn(pass.key.environment, pass.key.typ)) {
			finish = s.activity.Begin(graphHistoryRemovalTitle)
		}
		outcome, cost := s.removalStep(ctx, details, pass)
		switch outcome {
		case removalWaiting:
			skip[pass.key] = true
			continue
		case removalCut:
			return false
		case removalFailed:
			succeeded = false
			skip[pass.key] = true
		case removalMore, removalDone:
		}
		if _, pending := details.nextRemoval(skip); !pending {
			return false
		}
		if s.clock.Now().Sub(started) >= graphHistoryRemovalBudget {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-s.clock.After(max(graphHistoryPauseLeast, graphHistoryPauseFactor*cost)):
		}
	}
	return false
}

// removalStep makes one step of a removal, and says how long it took. A removal whose instant is not fixed waits until no connection
// records the details of the type in the history, flushes what the sink holds so that every frame the host sent has begun a version
// that the removal reaches, and has the history name the instant itself on its first call: everything written so far, whatever the
// clock of the host says. A removal whose instant is fixed, because details were recorded again since the question was asked, runs
// at once: what is recorded from that instant on is not its to remove.
func (s *GraphHistoryAdminService) removalStep(ctx context.Context, details *GraphHistoryDetailsRecord, pass detailsPass) (removalOutcome, time.Duration) {
	if pass.before == "" {
		if s.ingest.sendsDetailsIn(pass.key.environment, pass.key.typ) {
			return removalWaiting, 0
		}
		flushCtx, cancelFlush := context.WithTimeout(ctx, s.redactTimeout)
		err := s.backend.Flush(flushCtx)
		cancelFlush()
		if err != nil {
			return s.removalFailure(ctx, details, pass, err), 0
		}
		if details.beforeOf(pass.key) != "" {
			// A connection recorded details again meanwhile, which fixed the instant: the loop reads the record again.
			return removalMore, 0
		}
	}
	began := s.clock.Now()
	stepCtx, cancel := context.WithTimeout(ctx, s.redactTimeout)
	result, err := s.backend.Redact(stepCtx, graphhistory.RedactRequest{
		Population:  graphhistory.Population{Environment: pass.key.environment, Type: pass.key.typ, Scope: ""},
		Before:      pass.before,
		MaxVersions: graphhistory.DefaultRedactVersions,
	})
	cancel()
	cost := s.clock.Now().Sub(began)
	if err == nil && result.Removed > 0 {
		// What a read of the type returns changed: the connections that observe it read again, step by step as the removal goes.
		s.ingest.maintained(graphhistory.Population{Environment: pass.key.environment, Type: pass.key.typ, Scope: ""})
	}
	switch {
	case err == nil && result.Before == "":
		return s.removalFailure(ctx, details, pass, errRedactNoInstant), cost
	case err == nil:
	case errors.Is(err, graphhistory.ErrNotFound):
		// The history holds no such environment, so nothing of it is left to remove.
		details.stepped(pass, graphhistory.RedactResult{Removed: 0, More: false, Before: pass.before}, s.clock.Now())
		return removalDone, cost
	default:
		return s.removalFailure(ctx, details, pass, err), cost
	}
	if !details.stepped(pass, result, s.clock.Now()) || result.More {
		return removalMore, cost
	}
	return removalDone, cost
}

// errRedactNoInstant means the history did not name the instant a pass uses, which it must.
var errRedactNoInstant = errors.New("graph history: a step of a removal named no instant")

// removalFailure records why a step failed, in the words of the record, and says that the removal failed. A step that the end of
// the loop cut is no failure of the removal.
func (s *GraphHistoryAdminService) removalFailure(ctx context.Context, details *GraphHistoryDetailsRecord, pass detailsPass, err error) removalOutcome {
	if ctx.Err() != nil {
		return removalCut
	}
	s.log.Warnw(ctx, "graph history could not remove details", "errorClass", telemetryutil.ErrorClass(err))
	details.failed(pass, removalFailureOf(err))
	return removalFailed
}

// removalFailureOf says why a call of the history failed, in the closed words a window chooses its sentence from.
func removalFailureOf(err error) GraphHistoryRemovalFailure {
	switch {
	case errors.Is(err, graphhistory.ErrUnavailable), errors.Is(err, graphhistory.ErrClosed):
		return GraphHistoryRemovalUnavailable
	case errors.Is(err, graphhistory.ErrLimit), errors.Is(err, graphhistory.ErrStopped):
		return GraphHistoryRemovalLimit
	case errors.Is(err, context.DeadlineExceeded):
		return GraphHistoryRemovalTimedOut
	}
	return GraphHistoryRemovalFailed
}
