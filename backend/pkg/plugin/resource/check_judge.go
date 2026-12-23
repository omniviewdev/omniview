package resource

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

func unprovenFinding(reason checks.JudgeReason) checks.Judgement {
	//nolint:exhaustruct // Nothing was judged.
	return checks.Judgement{State: checks.JudgeUnproven, Reason: reason}
}

// Judge judges one finding of a connection now, from what the host holds of its subject: no plugin is called, and no
// check but the finding's runs. Nothing is said of the finding, in this order, unless its connection is observed with
// checks on, its check runs, and the type of its subject is read in full (typeProven). The subject is then judged, and
// what was found is recorded, while its population cannot change. The error is the one of ctx.
func (h *CheckHost) Judge(ctx context.Context, pluginID, connection, findingID string) (checks.Judgement, error) {
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	if !h.enabled(key) {
		return unprovenFinding(checks.JudgeOff), ctx.Err()
	}
	observed, reason := h.observedConnection(key)
	if reason != "" {
		return unprovenFinding(reason), ctx.Err()
	}
	finding, held := h.engine.Finding(observed.ID, findingID)
	if !held {
		return unprovenFinding(checks.JudgeNoFinding), ctx.Err()
	}
	if reason = h.checkRuns(key, observed, finding); reason != "" {
		return unprovenFinding(reason), ctx.Err()
	}
	follower, unread := h.typeProven(key, finding.Type)
	if unread != "" {
		return unprovenFinding(checks.JudgeReason(unread)), ctx.Err()
	}
	population := h.feed.population(observed, finding.Type)
	if population == nil {
		return unprovenFinding(checks.JudgeReason(CheckCoverageWaiting)), ctx.Err()
	}
	// No writer changes the rows while the pass lock is held: what is fed of the subject after this is judged after it.
	if err := population.pass.LockContext(ctx); err != nil {
		return unprovenFinding(checks.JudgeUndecided), err
	}
	defer population.pass.Unlock()
	// Everything that let the finding be judged, asked again of what holds now.
	proven := func() (*checks.Finding, checks.JudgeReason) {
		if !h.enabled(key) {
			return nil, checks.JudgeOff
		}
		current, lost := h.typeProven(key, finding.Type)
		switch {
		case lost != "":
			return nil, checks.JudgeReason(lost)
		case current != follower || follower.writer.population != population ||
			h.feed.population(observed, finding.Type) != population || population.byKey == nil:
			return nil, checks.JudgeReason(CheckCoverageWaiting)
		case population.part:
			// The rows of a part are out before the follower has said so: what they do not hold is not gone.
			return nil, checks.JudgeReason(CheckCoverageIncomplete)
		}
		found, kept := h.engine.Finding(observed.ID, findingID)
		if !kept {
			return nil, checks.JudgeNoFinding
		}
		return found, h.checkRuns(key, observed, found)
	}
	finding, reason = proven()
	if reason != "" {
		return unprovenFinding(reason), ctx.Err()
	}
	judged, err := h.judgeSubject(ctx, population, finding)
	if err != nil {
		return unprovenFinding(checks.JudgeUndecided), ctx.Err()
	}
	// The source can be lost, the check quarantined or turned off, and the finding withdrawn while it is judged.
	if _, reason = proven(); reason != "" {
		return unprovenFinding(reason), ctx.Err()
	}
	return judged, ctx.Err()
}

// judgeSubject judges the subject of a finding as a proven population has it. population.pass is held.
func (h *CheckHost) judgeSubject(ctx context.Context, population *checkPopulation, finding *checks.Finding) (checks.Judgement, error) {
	at, listed := population.byKey[finding.Key]
	if !listed {
		//nolint:exhaustruct // There is no subject.
		return checks.Judgement{State: checks.JudgeGone, Reference: finding.Reference, Check: finding.Check}, nil
	}
	subject := population.rows[at]
	// A finding that was withdrawn meanwhile is not opened again.
	offer, err := h.engine.JudgeCheck(ctx, subject, finding.Check, finding.Part, func() bool {
		_, held := h.engine.Finding(subject.Connection, finding.ID)
		return held
	})
	if errors.Is(err, checks.ErrNotJudged) {
		return unprovenFinding(checks.JudgeUndecided), nil
	}
	if err != nil {
		return checks.Judgement{}, err
	}
	judged := checks.Judgement{
		State: checks.JudgeUnproven, Reason: checks.JudgeUndecided, Reference: subject.Reference, Version: subject.Version,
		BodyRevision: subject.BodyRevision, Result: offer.Evaluation.Result, Fixes: nil,
		Check: finding.Check, CheckTitle: offer.Title, Declared: offer.Declared, Part: finding.Part, Clocked: offer.Clocked,
		Sensitive: subject.Sensitive, CheckVersion: offer.Version, Params: offer.Params, DataFrom: offer.DataFrom,
	}
	outcome := offer.Evaluation.Result.Outcome
	replaced := finding.Reference.Incarnation != nil && subject.Reference.Incarnation != nil &&
		*finding.Reference.Incarnation != *subject.Reference.Incarnation
	switch {
	case offer.Signals && offer.DataFrom.IsZero():
		// Data of an unknown age may be of before whatever the caller did.
		return judged, nil
	case replaced && outcome != check.OutcomeFire:
		judged.State, judged.Reason = checks.JudgeGone, ""
		return judged, nil
	}
	switch outcome {
	case check.OutcomeFire:
		judged.State, judged.Reason = checks.JudgeFires, ""
		// The params of a fix come from the values as they are, which those of a sensitive type are not to leave.
		if !subject.Sensitive {
			// The body that is looked at is the one that bound the params: the population is held.
			judged.Fixes = clearedCalls(ctx, subject, offer)
		}
	case check.OutcomeClear:
		judged.State, judged.Reason = checks.JudgeClear, ""
	case check.OutcomeUnknown:
	}
	return judged, nil
}

// observedConnection is the connection that the engine watches for a key, or why there is none.
func (h *CheckHost) observedConnection(key ingestConnectionKey) (checks.Connection, checks.JudgeReason) {
	var none checks.Connection
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.liveLocked(key)
	switch {
	case c == nil:
		return none, checks.JudgeStopped
	case c.observed == nil:
		return none, checks.JudgeReason(CheckCoverageWaiting)
	}
	return *c.observed, ""
}

// checkRuns says why the check of a finding does not run on its connection, empty when it does. What a person turned off
// is off before the engine has read the settings.
func (h *CheckHost) checkRuns(key ingestConnectionKey, observed checks.Connection, finding *checks.Finding) checks.JudgeReason {
	running, quarantined := h.engine.CheckState(observed.ID, finding.Check)
	if quarantined {
		return checks.JudgeQuarantined
	}
	document := h.store.For(key.pluginID, key.connection)
	on := slices.ContainsFunc(h.engine.Targets(finding.Plugin), func(target checks.Target) bool {
		return target.Check.ID == finding.Check && document.Check(target.Check, h.development).Enabled
	})
	if !running || !on {
		return checks.JudgeWithdrawn
	}
	return ""
}

// typeProven is the one place that says a type is read in full, so that what its rows do not show is not there: the
// catalog is read and applied, a follower reads the type, coverage has no reason against it, and it has published what it
// read. It returns that follower, or why the type is not proven.
func (h *CheckHost) typeProven(key ingestConnectionKey, typ string) (*checkFollower, CheckCoverageReason) {
	held := h.tableOf(key)
	switch {
	case held.unread != "":
		return nil, held.unread
	case !held.applied || held.observed == nil:
		return nil, CheckCoverageWaiting
	}
	follower := held.followers[typ]
	if follower == nil {
		if reason := held.types[typ]; reason != "" {
			return nil, reason
		}
		return nil, CheckCoverageUnsupported
	}
	types := map[string]CheckCoverageReason{typ: held.types[typ]}
	h.followed(types, map[string]*checkFollower{typ: follower})
	if reason := types[typ]; reason != "" {
		return nil, reason
	}
	follower.mu.Lock()
	defer follower.mu.Unlock()
	if follower.rows == nil {
		return nil, CheckCoverageWaiting
	}
	return follower, ""
}
