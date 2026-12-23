package resource

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// CheckJudgeState is what a finding is when it is judged now.
type CheckJudgeState string

const (
	// CheckJudgeFires says the check fires on the subject as it is.
	CheckJudgeFires CheckJudgeState = "fires"
	// CheckJudgeClear says the check judged the subject as it is, and does not fire on it.
	CheckJudgeClear CheckJudgeState = "clear"
	// CheckJudgeGone says a type that is read in full does not have the subject.
	CheckJudgeGone CheckJudgeState = "gone"
	// CheckJudgeUnproven says nothing can be said of the finding: Reason says why.
	CheckJudgeUnproven CheckJudgeState = "unproven"
)

// CheckJudgeReason says why nothing is proven of a finding. The reasons of coverage are among them, each as it is
// written there, and say the type of the subject is not read in full.
type CheckJudgeReason string

const (
	// CheckJudgeNoFinding says no finding with the id is held.
	CheckJudgeNoFinding CheckJudgeReason = "no-finding"
	// CheckJudgeOff says checks are off for the connection.
	CheckJudgeOff CheckJudgeReason = "off"
	// CheckJudgeStopped says the connection is not connected.
	CheckJudgeStopped CheckJudgeReason = "stopped"
	// CheckJudgeWithdrawn says the check does not run on the connection any more.
	CheckJudgeWithdrawn CheckJudgeReason = "withdrawn"
	// CheckJudgeQuarantined says the check is quarantined on the connection.
	CheckJudgeQuarantined CheckJudgeReason = "quarantined"
	// CheckJudgeUndecided says the check could not decide on the subject, or may not read it.
	CheckJudgeUndecided CheckJudgeReason = "undecided"
)

// CheckJudgement is a finding judged now.
type CheckJudgement struct {
	State CheckJudgeState
	// Reason is set for CheckJudgeUnproven alone.
	Reason CheckJudgeReason
	// Reference, Version and BodyRevision are of the subject that was judged. A subject that is gone has the reference
	// of the finding.
	Reference    resourcev2.ResourceReference
	Version      uint64
	BodyRevision string
	// Result is what the check gave, for a subject that was judged.
	Result check.Result
	// Fixes are what the action fixes of a check that fires would call. Their params hold what the subject holds,
	// unredacted: a caller refuses what is withheld in them before it keeps or shows one.
	Fixes []eval.FixCall
}

func unprovenFinding(reason CheckJudgeReason) CheckJudgement {
	//nolint:exhaustruct // Nothing was judged.
	return CheckJudgement{State: CheckJudgeUnproven, Reason: reason}
}

// Judge judges one finding of a connection now, from what the host holds of its subject: no plugin is called, and no
// check but the finding's runs. Nothing is said of the finding, in this order, unless its connection is observed with
// checks on, its check runs, and the type of its subject is read in full (typeProven). The subject is then judged, and
// what was found is recorded, while its population cannot change. The error is the one of ctx.
func (h *CheckHost) Judge(ctx context.Context, pluginID, connection, findingID string) (CheckJudgement, error) {
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	if !h.enabled(key) {
		return unprovenFinding(CheckJudgeOff), ctx.Err()
	}
	observed, reason := h.observedConnection(key)
	if reason != "" {
		return unprovenFinding(reason), ctx.Err()
	}
	finding, held := h.engine.Finding(observed.ID, findingID)
	if !held {
		return unprovenFinding(CheckJudgeNoFinding), ctx.Err()
	}
	if reason = h.checkRuns(key, observed, finding); reason != "" {
		return unprovenFinding(reason), ctx.Err()
	}
	follower, unread := h.typeProven(key, finding.Type)
	if unread != "" {
		return unprovenFinding(CheckJudgeReason(unread)), ctx.Err()
	}
	population := h.feed.population(observed, finding.Type)
	if population == nil {
		return unprovenFinding(CheckJudgeReason(CheckCoverageWaiting)), ctx.Err()
	}
	// No writer changes the rows while the pass lock is held: what is fed of the subject after this is judged after it.
	population.pass.Lock()
	defer population.pass.Unlock()
	proven := func() CheckJudgeReason {
		current, lost := h.typeProven(key, finding.Type)
		switch {
		case lost != "":
			return CheckJudgeReason(lost)
		case current != follower || follower.writer.population != population ||
			h.feed.population(observed, finding.Type) != population || population.byKey == nil:
			return CheckJudgeReason(CheckCoverageWaiting)
		}
		return h.checkRuns(key, observed, finding)
	}
	if reason = proven(); reason != "" {
		return unprovenFinding(reason), ctx.Err()
	}
	judged, err := h.judgeSubject(ctx, population, finding)
	if err != nil {
		return unprovenFinding(CheckJudgeUndecided), ctx.Err()
	}
	// The source can be lost, and the check quarantined, while the subject is judged.
	if reason = proven(); reason != "" {
		return unprovenFinding(reason), ctx.Err()
	}
	return judged, ctx.Err()
}

// judgeSubject judges the subject of a finding as a proven population has it. population.pass is held.
func (h *CheckHost) judgeSubject(ctx context.Context, population *checkPopulation, finding *checks.Finding) (CheckJudgement, error) {
	at, listed := population.byKey[finding.Key]
	if !listed {
		//nolint:exhaustruct // There is no subject.
		return CheckJudgement{State: CheckJudgeGone, Reference: finding.Reference}, nil
	}
	subject := population.rows[at]
	offer, err := h.engine.JudgeCheck(ctx, subject, finding.Check, finding.Part)
	if errors.Is(err, checks.ErrNotJudged) {
		return unprovenFinding(CheckJudgeUndecided), nil
	}
	if err != nil {
		return CheckJudgement{}, err
	}
	judged := CheckJudgement{
		State: CheckJudgeUnproven, Reason: CheckJudgeUndecided, Reference: subject.Reference, Version: subject.Version,
		BodyRevision: subject.BodyRevision, Result: offer.Evaluation.Result, Fixes: nil,
	}
	switch offer.Evaluation.Result.Outcome {
	case check.OutcomeFire:
		judged.State, judged.Reason, judged.Fixes = CheckJudgeFires, "", offer.Calls
	case check.OutcomeClear:
		judged.State, judged.Reason = CheckJudgeClear, ""
	case check.OutcomeUnknown:
	}
	return judged, nil
}

// observedConnection is the connection that the engine watches for a key, or why there is none.
func (h *CheckHost) observedConnection(key ingestConnectionKey) (checks.Connection, CheckJudgeReason) {
	var none checks.Connection
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.liveLocked(key)
	switch {
	case c == nil:
		return none, CheckJudgeStopped
	case c.observed == nil:
		return none, CheckJudgeReason(CheckCoverageWaiting)
	}
	return *c.observed, ""
}

// checkRuns says why the check of a finding does not run on its connection, empty when it does. What a person turned off
// is off before the engine has read the settings.
func (h *CheckHost) checkRuns(key ingestConnectionKey, observed checks.Connection, finding *checks.Finding) CheckJudgeReason {
	running, quarantined := h.engine.CheckState(observed.ID, finding.Check)
	if quarantined {
		return CheckJudgeQuarantined
	}
	document := h.store.For(key.pluginID, key.connection)
	on := slices.ContainsFunc(h.engine.Targets(finding.Plugin), func(target checks.Target) bool {
		return target.Check.ID == finding.Check && document.Check(target.Check, h.development).Enabled
	})
	if !running || !on {
		return CheckJudgeWithdrawn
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
