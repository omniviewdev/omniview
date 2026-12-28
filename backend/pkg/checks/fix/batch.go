package fix

import (
	"context"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Chosen is one of the findings of a fix of several, and the object that it is of.
type Chosen struct {
	Finding   Finding
	Reference resourcev2.ResourceReference
}

// Several is what came of a fix of several findings: the record of the run, or what the host says where nothing was asked.
type Several struct {
	Record  string
	Message string
	// Done says that nothing is left to fix of what was chosen.
	Done bool
}

// Why a finding of several is left out, in the host's words. The question names it beside them.
const (
	skippedRunning   = "A run of this finding is under way."
	skippedSingle    = "The action does not run on several objects."
	skippedNoFix     = "It offers no such fix now."
	skippedUnproven  = "Nothing can be said of it now."
	skippedNotLent   = "The type is not lent for changes."
	skippedNotOpened = "The action is not open to the other plugin."
	skippedPreview   = "What it would change cannot be previewed."
	skippedSameTwice = "Another finding of the same object was chosen."
	skippedFull      = "Too many fixes are under way."
)

// skippedWhy is the sentence about a fix that cannot be offered for a reason.
func skippedWhy(reason Reason) string {
	switch reason { //nolint:exhaustive // The others say no more than that the fix is not offered.
	case ReasonNotFiring:
		return actions.ClearedFix
	case ReasonUnproven:
		return skippedUnproven
	case ReasonNotLent:
		return skippedNotLent
	case ReasonNotOpened:
		return skippedNotOpened
	case ReasonNoPreview:
		return skippedPreview
	default:
		return skippedNoFix
	}
}

// held is one finding of a fix of several that the ledger holds a run for.
type held struct {
	run    *entry
	chosen Chosen
	// began says that the run has a record, and is remembered.
	began bool
}

// Aside is what of a check fires and is not among the chosen findings of a fix of several.
type Aside struct {
	// Snoozed are the findings that a person put away.
	Snoozed []Chosen
	// Beyond is how many more fire than one question takes.
	Beyond int
}

// beside are the host's lines about them.
func (a Aside) beside() actions.FixesBeside {
	var snoozed []string
	if n := len(a.Snoozed); n == 1 {
		snoozed = append(snoozed, "1 finding is snoozed and is not fixed.")
	} else if n > 1 {
		snoozed = append(snoozed, strconv.Itoa(n)+" findings are snoozed and are not fixed.")
	}
	if a.Beyond == 0 {
		return actions.FixesBeside{Question: snoozed, Record: snoozed}
	}
	more := strconv.Itoa(a.Beyond) + " more "
	return actions.FixesBeside{
		Question: append(slices.Clip(snoozed), more+"that fire are not in this question. Choose it again for them."),
		Record:   append(slices.Clip(snoozed), more+"were not in the question."),
	}
}

// ApplyFixes applies one fix of several findings of one check on one connection with one question. Each finding is
// judged and its offer made as an apply makes it, before the question and again after the yes; one whose fix cannot run
// is left out and named. Each runs, is remembered, verified and rolled back as a fix of its own.
func (c *Coordinator) ApplyFixes(ctx context.Context, chosen []Chosen, fixID string, aside Aside) (Several, error) {
	if len(chosen) == 0 || len(chosen) > actions.MaxFixes {
		return Several{}, resourcev2.NewError("INVALID_REQUEST", "A fix of several names from 1 to 64 findings.")
	}
	seen := map[Finding]bool{}
	for _, one := range chosen {
		if err := admit(ctx, one.Finding, fixID); err != nil {
			return Several{}, err
		}
		of := chosen[0].Finding
		if seen[one.Finding] || one.Finding.Plugin != of.Plugin || one.Finding.Connection != of.Connection {
			return Several{}, resourcev2.NewError("INVALID_REQUEST", "A fix of several names findings of one connection, each once.")
		}
		seen[one.Finding] = true
	}
	runs, busy, err := c.reserveSeveral(chosen, fixID)
	if err != nil {
		return Several{}, err
	}
	// A run that has a record is remembered; anything else leaves nothing behind.
	defer func() {
		for _, one := range runs {
			c.mu.Lock()
			began := one.began
			c.mu.Unlock()
			if !began {
				c.drop(one.run)
			}
		}
	}()
	for _, one := range aside.Snoozed[:min(len(aside.Snoozed), actions.MaxFixes)] {
		busy = append(busy, actions.FixSkipped{Reference: one.Reference, Reason: actions.SnoozedFix})
	}
	outcome, err := c.actions.RunFixes(ctx, chosen[0].Finding.Plugin, func(ctx context.Context, approved bool) ([]actions.FixMember, []actions.FixSkipped, error) {
		c.answered(runs, approved)
		return c.members(ctx, runs, busy)
	}, aside.beside())
	return Several{Record: outcome.Record, Message: outcome.Message, Done: outcome.Done}, err
}

// answered marks whether the question about the runs has its yes. They read as approved from the yes on, while each is
// made again and waits for its turn, and as asking again where another question follows.
func (c *Coordinator) answered(runs []*held, approved bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, one := range runs {
		c.changed = c.changed || one.run.approved != approved
		one.run.approved = approved
	}
	c.wake()
}

// reserveSeveral holds each finding for a run. A finding that has one under way, or that does not fit among the runs
// under way, is left out.
func (c *Coordinator) reserveSeveral(chosen []Chosen, fixID string) ([]*held, []actions.FixSkipped, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, nil, resourcev2.NewError("UNAVAILABLE", "Fixes are not applied while the host closes.")
	}
	var runs []*held
	var busy []actions.FixSkipped
	for _, one := range chosen {
		if c.ledger.live(one.Finding) != nil {
			busy = append(busy, actions.FixSkipped{Reference: one.Reference, Reason: skippedRunning})
			continue
		}
		// One question may hold as many of a connection as it can ask about.
		run, err := c.ledger.reserve(one.Finding, fixID, actions.MaxFixes)
		if err != nil {
			// No run of the finding is under way: the ledger is full.
			busy = append(busy, actions.FixSkipped{Reference: one.Reference, Reason: skippedFull})
			continue
		}
		c.asked(run)
		runs = append(runs, &held{run: run, chosen: one, began: false})
	}
	return runs, busy, nil
}

// members makes the run of each finding as it is now.
func (c *Coordinator) members(ctx context.Context, runs []*held, busy []actions.FixSkipped) ([]actions.FixMember, []actions.FixSkipped, error) {
	var members []actions.FixMember
	skipped := append([]actions.FixSkipped(nil), busy...)
	// Two runs of one object could not both hold the revision of their dry runs: the first is made.
	written := map[string]bool{}
	for _, one := range runs {
		member, why := c.member(ctx, one)
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if why == "" {
			object, err := resourcev2.AddressKey(member.Request.Reference.Address)
			if err != nil {
				return nil, nil, err
			}
			if written[object] {
				why = skippedSameTwice
			}
			written[object] = true
		}
		if why != "" {
			skipped = append(skipped, actions.FixSkipped{Reference: one.chosen.Reference, Reason: why})
			continue
		}
		members = append(members, member)
	}
	return members, skipped, nil
}

// settled is why a finding needs no write any more, empty where it may.
func settled(state checks.JudgeState) string {
	switch state { //nolint:exhaustive // The others are judged by what the check offers.
	case checks.JudgeClear:
		return actions.ClearedFix
	case checks.JudgeGone:
		return actions.GoneFix
	default:
		return ""
	}
}

// member is the run of one finding, or why it has none.
func (c *Coordinator) member(ctx context.Context, one *held) (actions.FixMember, string) {
	var none actions.FixMember
	run, f := one.run, one.chosen.Finding
	judged, listed, err := c.look(ctx, f)
	if err != nil {
		return none, apperror.ForResource(err, "").Detail
	}
	if why := settled(judged.State); why != "" {
		return none, why
	}
	at := slices.IndexFunc(judged.Declared, func(declared check.Fix) bool { return declared.ID == run.fixID })
	if at < 0 {
		return none, skippedNoFix
	}
	offer, made := build(f, judged, &judged.Declared[at], listed)
	switch {
	case made == nil:
		if offer.Detail != "" {
			return none, offer.Detail
		}
		return none, skippedWhy(offer.Reason)
	case !offer.Bulk:
		return none, skippedSingle
	}
	c.mu.Lock()
	run.title, run.bound, run.verify, run.undo = offer.Title, boundTo(judged), offer.Verify, made.undo
	c.mu.Unlock()
	told := c.fixRun(run, f, judged, offer.Hash, made)
	// Judged again just before its own write: the writes before it may have cleared the finding, or its check be off.
	told.Fence = c.fence(run, offer.Hash, judged, made)
	return actions.FixMember{
		Request: made.request, Run: told,
		Began: func(record string) {
			c.mu.Lock()
			defer c.mu.Unlock()
			one.began, run.record, c.changed = true, record, true
			c.wake()
		},
		Observer: func(snapshot actions.ActionSnapshot) { c.ran(run, snapshot) },
	}, ""
}
