package fix

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ApplyFix applies one fix of the finding. offerHash is that of the offer the person read: the finding is judged again,
// and anything else than that offer is refused with what it offers now. The action runs through the hub, which previews
// and asks, and the finding is judged once more between the answer and the write. A window names the finding, the fix
// and the offer and nothing else: the target and the params are made here.
//
// The hub previews the object as it is when the run starts, which nothing ties to the object that was judged: what the
// run writes is the change the question shows, on the revision that was previewed.
func (c *Coordinator) ApplyFix(ctx context.Context, f Finding, fixID, offerHash string) (Applied, error) {
	if err := admit(ctx, f, fixID); err != nil {
		return Applied{}, err
	}
	if len(offerHash) != offerHashLength {
		return Applied{}, resourcev2.NewError("INVALID_REQUEST", "An apply names the offer that was read.")
	}
	run, err := c.reserve(f, fixID)
	if err != nil {
		return Applied{}, err
	}
	// A run that has a record is remembered; anything else leaves nothing behind.
	handed := false
	defer func() {
		if !handed {
			c.drop(run)
		}
	}()
	judged, listed, err := c.look(ctx, f)
	if err != nil {
		return Applied{}, err
	}
	at := slices.IndexFunc(judged.Declared, func(declared check.Fix) bool { return declared.ID == fixID })
	var offer Offer
	var made *call
	if at >= 0 {
		offer, made = build(f, judged, &judged.Declared[at], listed)
	}
	if made == nil || offer.Hash != offerHash {
		fresh := answerOf(f, judged, listed)
		//nolint:exhaustruct // Nothing ran.
		return Applied{Fresh: &fresh}, resourcev2.NewError("CONFLICT", "The offer is not what it was. Read it again.")
	}
	c.mu.Lock()
	run.title, run.bound, run.verify, run.undo = offer.Title, boundTo(judged), offer.Verify, made.undo
	c.mu.Unlock()
	told := c.fixRun(run, f, judged, offerHash, made)
	told.Fence = c.fence(run, offerHash, judged, made)
	record, err := c.actions.RunFix(ctx, f.Plugin, made.request, told, func(snapshot actions.ActionSnapshot) { c.ran(run, snapshot) })
	if handed = record != ""; handed {
		c.mu.Lock()
		run.record, c.changed = record, true
		c.wake()
		c.mu.Unlock()
	}
	return Applied{Record: record, Fresh: nil}, err
}

// fixRun is what the hub is told of one run of a fix, but for its fence.
func (c *Coordinator) fixRun(run *entry, f Finding, judged checks.Judgement, offerHash string, made *call) actions.FixRun {
	return actions.FixRun{
		Origin: access.Origin{
			Kind: "fix", CheckID: judged.Check, CheckVersion: judged.CheckVersion, FindingID: f.ID, FixID: run.fixID,
			EvidenceHash: offerHash, OfRun: "",
		},
		Context: c.explained(judged),
		Fence:   nil,
		Final:   c.stillOpen(f, judged.LentTo, made.request.Action),
		Shortened: func() {
			c.mu.Lock()
			if run.undo != nil {
				run.undo.short = true
			}
			c.mu.Unlock()
		},
		Notes: func(ctx context.Context, preview sdkaction.Preview) []access.Note {
			// Asked outside the lock, under which nothing is called.
			notes := append(slices.Clip(made.notes), projectionNotes(c.project(ctx, f, preview))...)
			revision, changes := preview.Revision, preview.Changes
			c.mu.Lock()
			run.revision = revision
			// A preview that changes nothing found nothing to mend: the undo, made from what the host holds, would put there what never was.
			// Not where changes were left out of it: what is not known to be nothing is not nothing.
			if run.undo != nil && !run.undo.short && changesNothing(changes) {
				run.undo = nil
			} else if run.undo != nil {
				run.undo.was, run.undo.wrote = found(changes), written(changes)
			}
			defer c.mu.Unlock()
			if c.ledger.mayArrive(run) {
				notes = append(notes, access.Note{Text: arrivesNote, Source: access.NoteFromHost})
			}
			return notes
		},
	}
}

func (c *Coordinator) reserve(f Finding, fixID string) (*entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, resourcev2.NewError("UNAVAILABLE", "Fixes are not applied while the host closes.")
	}
	run, err := c.ledger.reserve(f, fixID, maxLivePerConnection)
	if err == nil {
		c.asked(run)
	}
	return run, err
}

// asked marks a run that was reserved and tells of it, so that no other window offers to apply it. Coordinator.mu is
// held.
func (c *Coordinator) asked(run *entry) {
	run.started, c.changed = c.clock.Now(), true
	c.wake()
}

// drop forgets a run that left nothing behind, and tells of it.
func (c *Coordinator) drop(run *entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ledger.forget(run)
	c.changed = true
	c.wake()
}

// fence judges the finding again after the person approved, and refuses the run unless it offers what was approved. It
// asks no plugin: the hub itself holds the run to the descriptor.
func (c *Coordinator) fence(run *entry, offerHash string, shown checks.Judgement, approved *call) func(context.Context) error {
	f, fixID := run.finding, run.fixID
	// The question shows the evidence of this judgement beside the changes of a later preview.
	version, body := shown.Version, shown.BodyRevision
	return func(ctx context.Context) error {
		judged, err := c.judge.Judge(ctx, f.Plugin, f.Connection, f.ID)
		if err != nil {
			return err
		}
		if why := settled(judged.State); why != "" {
			return actions.SettledFix(why)
		}
		if judged.State == checks.JudgeUnproven {
			return unread(judged.Reason)
		}
		at := slices.IndexFunc(judged.Declared, func(declared check.Fix) bool { return declared.ID == fixID })
		if at >= 0 && judged.Version == version && judged.BodyRevision == body {
			offer, made := build(f, judged, &judged.Declared[at], approved.listed)
			if made != nil && offer.Hash == offerHash && c.approve(run, judged) {
				return nil
			}
		}
		return resourcev2.NewError("CONFLICT", "It changed since you were asked.")
	}
}

// unread is the refusal of a fence that cannot judge its finding. Nobody changed the object: it says that nothing is
// known of it, and where that holds of the other findings of the check too, it is [actions.ErrFixUnread].
func unread(reason checks.JudgeReason) error {
	if reason == checks.JudgeUndecided || reason == checks.JudgeNoFinding {
		return resourcev2.NewError("CONFLICT", skippedUnproven)
	}
	return actions.ErrFixUnread
}

// stillOpen asks once more, after the second dry run, that another plugin's check may still suggest the action. It is
// nil for a run of the connection's own checks.
func (c *Coordinator) stillOpen(f Finding, lentTo, action string) func(context.Context) error {
	if lentTo == "" {
		return nil
	}
	return func(ctx context.Context) error {
		judged, err := c.judge.Judge(ctx, f.Plugin, f.Connection, f.ID)
		switch {
		case err != nil:
			return err
		case !judged.LentWrites || !slices.Contains(judged.LentActions, action):
			return ErrNotLent
		}
		return nil
	}
}

// approve takes what was judged last before the write as what the run is bound to. It is false for a run that was
// forgotten while the person was asked.
func (c *Coordinator) approve(run *entry, judged checks.Judgement) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.ledger, run) || run.state != StateAsking {
		return false
	}
	run.state, run.bound, c.changed = StateRunning, boundTo(judged), true
	// The run is admitted: it takes a place among those that are remembered.
	c.ledger.trim()
	c.wake()
	return true
}

// explained is [explain] with who suggests the run.
func (c *Coordinator) explained(judged checks.Judgement) access.RunContext {
	told := explain(judged)
	told.SuggestedBy = c.suggester(judged.LentTo)
	return told
}

// suggester is the plugin that a question names as who suggests a run, nil for a run of the connection's own checks.
func (c *Coordinator) suggester(plugin string) *access.Suggester {
	if plugin == "" {
		return nil
	}
	name := ""
	if c.names != nil {
		name = c.names(plugin)
	}
	return &access.Suggester{ID: plugin, Name: cut(agentout.Redact(cmp.Or(name, plugin)), maxSuggesterBytes)}
}

// explain is what the question tells of the finding, cut to what the hub takes. Text is redacted before it is cut: a cut
// through a credential can leave it without the shape that identifies it.
func explain(judged checks.Judgement) access.RunContext {
	//nolint:exhaustruct // The hub states the changes, warnings and notes.
	told := access.RunContext{
		CheckID:    judged.Check,
		CheckTitle: cut(agentout.Redact(judged.CheckTitle), actions.MaxCheckTitleBytes),
		Message:    cut(agentout.Redact(judged.Result.Message), actions.MaxFindingBytes),
	}
	for i, item := range judged.Result.Evidence[:min(len(judged.Result.Evidence), actions.MaxEvidenceRows)] {
		value := string(item.Value)
		if item.Reason != "" {
			value = "not known: " + string(item.Reason)
		}
		label := item.Name
		if label == "" {
			label = strconv.Itoa(i)
		}
		told.Evidence = append(told.Evidence, access.EvidenceRow{
			Label: cut(agentout.Redact(label), actions.MaxEvidenceLabelBytes),
			Value: cut(agentout.Redact(value), actions.MaxEvidenceValueBytes),
		})
	}
	return told
}

// cut is the text in at most limit bytes that are whole runes. What is left out is counted, so that no part of a text,
// of a path least of all, passes for the whole.
func cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	left := func(characters int) string { return "… " + strconv.Itoa(characters) + " more characters" }
	// No count of a part is longer than the count of the whole.
	end := max(limit-len(left(utf8.RuneCountInString(text))), 0)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + left(utf8.RuneCountInString(text[end:]))
}
