package resource

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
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
	var judged checks.Judgement
	reason, err := h.ofFinding(ctx, pluginID, connection, findingID, func(population *checkPopulation, finding *checks.Finding) error {
		var err error
		judged, err = h.judgeSubject(ctx, access.Key{Plugin: pluginID, Connection: connection}, population, finding)
		return err
	})
	switch {
	case err != nil:
		return unprovenFinding(checks.JudgeUndecided), ctx.Err()
	case reason != "":
		return unprovenFinding(reason), ctx.Err()
	}
	return judged, ctx.Err()
}

// Project says what a change of the subject of a finding would do to what the checks say of it, from what the host
// holds of the subject: see [checks.Engine.Project]. It records nothing. Nothing is told of a finding that could not be
// judged now. The error is the one of ctx.
func (h *CheckHost) Project(ctx context.Context, pluginID, connection, findingID string, changes []sdkaction.Change) (checks.Projection, error) {
	none := checks.Projection{Finding: checks.ProjectedNothing, Opens: nil}
	told := none
	reason, err := h.ofFinding(ctx, pluginID, connection, findingID, func(population *checkPopulation, finding *checks.Finding) error {
		at, listed := population.byKey[finding.Key]
		if !listed {
			return nil
		}
		var err error
		told, err = h.engine.Project(ctx, population.rows[at], finding.Check, finding.Part, changes)
		return err
	})
	if err != nil || reason != "" {
		return none, ctx.Err()
	}
	return told, ctx.Err()
}

// ofFinding runs do on a finding and the rows of its type, which cannot change meanwhile, when the finding can be judged
// (see [CheckHost.Judge]), and says why it cannot, before do or after it. The error is of the lock or of do.
func (h *CheckHost) ofFinding(
	ctx context.Context, pluginID, connection, findingID string, do func(*checkPopulation, *checks.Finding) error,
) (checks.JudgeReason, error) {
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	if !h.enabled(key) {
		return checks.JudgeOff, nil
	}
	observed, reason := h.observedConnection(key)
	if reason != "" {
		return reason, nil
	}
	finding, held := h.engine.Finding(observed.ID, findingID)
	if !held {
		return checks.JudgeNoFinding, nil
	}
	if reason = h.checkRuns(key, observed, finding); reason != "" {
		return reason, nil
	}
	follower, unread := h.typeProven(key, finding.Type)
	if unread != "" {
		return checks.JudgeReason(unread), nil
	}
	population := h.feed.population(observed, finding.Type)
	if population == nil {
		return checks.JudgeReason(CheckCoverageWaiting), nil
	}
	// No writer changes the rows while the pass lock is held: what is fed of the subject after this is judged after it.
	if err := population.pass.LockContext(ctx); err != nil {
		return "", err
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
		return reason, nil
	}
	if err := do(population, finding); err != nil {
		return "", err
	}
	// The source can be lost, the check quarantined or turned off, and the finding withdrawn while it is judged.
	_, reason = proven()
	return reason, nil
}

// judgeSubject judges the subject of a finding as a proven population has it. population.pass is held.
func (h *CheckHost) judgeSubject(ctx context.Context, owner access.Key, population *checkPopulation, finding *checks.Finding) (checks.Judgement, error) {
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
		LentTo: offer.LentTo,
	}
	if offer.LentTo != "" {
		judged.LentActions, judged.LentWrites = h.lentWrite(offer.LentTo, owner, finding.Type)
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
		if !subject.Sensitive && (judged.LentTo == "" || judged.LentWrites) {
			// The body that is looked at is the one that bound the params: the population is held.
			judged.Fixes = clearedCalls(ctx, subject, offer)
		}
	case check.OutcomeClear:
		judged.State, judged.Reason = checks.JudgeClear, ""
	case check.OutcomeUnknown:
	}
	return judged, nil
}

// lentWrite says that the manifests give a plugin both the read and the write of a type of a connection, as they are
// now, and which of the owner's actions they open to its fixes: the loan that the engine holds follows a change of them,
// and a write does not wait for that.
func (h *CheckHost) lentWrite(plugin string, owner access.Key, typ string) ([]string, bool) {
	lending := h.lendingOf(plugin, owner.Plugin)
	declared, listed, _ := h.ctrl.heldDeclaration(owner.Plugin, owner.Connection, typ, false)
	// What a type is kept back for is read from the catalog: one that does not list it now says nothing, and nothing is
	// lent for changes on that.
	if !listed {
		return nil, false
	}
	for _, operation := range [...]string{lentOperationEnumerate, lentOperationUpdate} {
		terms := lending.terms(operation, typ)
		terms.Listed, terms.NeverLent = true, NeverLent(declared)
		if access.Judge(plugin, owner, terms).State != access.Lent {
			return nil, false
		}
	}
	return lending.Actions, true
}

// Suggestible are the actions of a connection's plugin that a fix of a check of borrower may run on a type of it, none
// where the write of the type is not lent.
func (h *CheckHost) Suggestible(owner, connection, borrower, typ string) []string {
	actions, _ := h.lentWrite(borrower, access.Key{Plugin: owner, Connection: connection}, typ)
	return actions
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
