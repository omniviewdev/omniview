package fix

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/internal/devdiag"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// withheldDetail is what a person is told of a fix that is withheld, which never says what of the object it was.
const withheldDetail = "It reads a value that may be a secret."

const (
	maxParamsBytes             = 16 << 10
	maxTitleBytes              = 256
	defaultVerify, maxVerify   = 5 * time.Minute, time.Hour
	offerHashLength, hashLabel = 2 * sha256.Size, "omniview.fix-offer.v1"
)

// Offers says what the finding offers now.
func (c *Coordinator) Offers(ctx context.Context, f Finding) (Answer, error) {
	if err := admit(ctx, f, ""); err != nil {
		return Answer{}, err
	}
	judged, listed, err := c.look(ctx, f)
	if err != nil {
		return Answer{}, err
	}
	answer := answerOf(f, judged, listed)
	if c.underWay(f) {
		for i := range answer.Offers {
			if offer := &answer.Offers[i]; offer.Kind == KindAction {
				offer.Hash, offer.Reason = "", ReasonRunning
			}
		}
	}
	return answer, nil
}

// PreviewFix previews one fix of the finding with params made now.
func (c *Coordinator) PreviewFix(ctx context.Context, f Finding, fixID string) (Previewed, error) {
	if err := admit(ctx, f, fixID); err != nil {
		return Previewed{}, err
	}
	judged, listed, err := c.look(ctx, f)
	if err != nil {
		return Previewed{}, err
	}
	at := slices.IndexFunc(judged.Declared, func(declared check.Fix) bool { return declared.ID == fixID })
	if at < 0 {
		return Previewed{}, noSuchFix()
	}
	offer, call := build(f, judged, &judged.Declared[at], listed)
	if offer.Kind == KindAction && c.underWay(f) {
		offer.Hash, offer.Reason, call = "", ReasonRunning, nil
	}
	if call == nil {
		return Previewed{Offer: offer}, nil //nolint:exhaustruct // Nothing was previewed.
	}
	preview, _, err := c.actions.Preview(actions.ForFix(ctx), f.Plugin, call.request)
	if err != nil {
		return Previewed{}, err
	}
	// Without a revision the write could land on another object than the one that was previewed. A preview that is blocked
	// is shown all the same: nothing is applied from it, and its blockers say why, as of a right that is missing.
	if preview.Revision == "" && len(preview.Blockers) == 0 {
		offer.Hash, offer.Reason = "", ReasonUnpinned
		return Previewed{Offer: offer}, nil //nolint:exhaustruct // What was previewed is not shown.
	}
	preview.Revision = ""
	return Previewed{Offer: offer, Preview: preview, Projection: c.project(ctx, f, preview)}, nil
}

func (c *Coordinator) underWay(f Finding) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ledger.live(f) != nil
}

func noSuchFix() error {
	return resourcev2.NewError("NOT_FOUND", "The finding offers no such fix.")
}

// listing is what the actions of the finding's type are, or that they could not be read.
type listing struct {
	actions []sdkaction.Descriptor
	failed  bool
}

// look judges the finding and, where a fix can follow, lists the actions of its type. A listing that fails fails no
// answer: the fixes that run an action say so, and those a person carries out stay offered.
func (c *Coordinator) look(ctx context.Context, f Finding) (checks.Judgement, listing, error) {
	var none listing
	judged, err := c.judge.Judge(ctx, f.Plugin, f.Connection, f.ID)
	if err != nil {
		return checks.Judgement{}, none, err
	}
	if judged.State != checks.JudgeFires || !slices.ContainsFunc(judged.Declared, func(declared check.Fix) bool { return declared.Action != nil }) {
		return judged, none, nil
	}
	listed, err := c.actions.ListTypeActions(ctx, f.Plugin, resourcev2.AccessRoute{Connection: f.Connection}, judged.Reference.Address.Type)
	switch {
	case err == nil:
		return judged, listing{actions: listed, failed: false}, nil
	case ctx.Err() != nil:
		return checks.Judgement{}, none, err
	case resourcev2.ErrorCode(err) == "NOT_FOUND":
		return judged, none, nil
	}
	return judged, listing{actions: nil, failed: true}, nil
}

func answerOf(f Finding, judged checks.Judgement, listed listing) Answer {
	answer := Answer{State: judged.State, Unproven: judged.Reason, Offers: nil}
	for i := range judged.Declared {
		offer, _ := build(f, judged, &judged.Declared[i], listed)
		answer.Offers = append(answer.Offers, offer)
	}
	return answer
}

// call is what an offer runs.
type call struct {
	request resourcev2.ActionRequest
	// listed holds the actions that the offer was made of: the one that runs and the one that undoes it.
	listed listing
	undo   *undo
	// notes is what the question of the fix says of undoing it.
	notes []access.Note
}

// build is the offer of one declared fix, and what it would run when it can be applied. It reads only what it is given,
// so an offer is made again the same way of the same judgement and the same actions.
func build(f Finding, judged checks.Judgement, declared *check.Fix, listed listing) (Offer, *call) {
	//nolint:exhaustruct // The rest is set as it is found.
	offer := Offer{ID: declared.ID, Title: clean(declared.Title, maxTitleBytes), Kind: KindManual, Verify: verifyWithin(declared.Verify)}
	if declared.Action == nil {
		return offer, nil
	}
	offer.Kind = KindAction
	if rollback := declared.Rollback; rollback != nil && rollback.None {
		offer.Rollback, offer.RollbackReason = RollbackNone, clean(rollback.Reason, check.MaxMessageBytes)
	}
	refuse := func(reason Reason) (Offer, *call) {
		offer.Reason = reason
		if reason == ReasonWithheld {
			offer.Detail = withheldDetail
		}
		return offer, nil
	}
	descriptor, reason := runnable(f, judged, declared, listed)
	if descriptor != nil {
		offer.Effect = descriptor.Effect
	}
	if reason != "" {
		return refuse(reason)
	}
	made, reason := boundCall(judged, declared.ID)
	if reason != "" {
		return refuse(reason)
	}
	params, value, reason := readParams(made.Params)
	if reason != "" {
		return refuse(reason)
	}
	if !fits(params, descriptor.ParamsSchema) {
		return refuse(ReasonParams)
	}
	input, err := resourcev2.ValueFromNative(value)
	if err != nil {
		return refuse(ReasonParams)
	}
	var undoParams json.RawMessage
	undoer, cannot := rollbackAction(f, declared, listed, judged)
	if undoer != nil && made.Rollback != nil {
		var undoValue map[string]any
		if undoParams, undoValue, reason = readParams(made.Rollback); reason != "" {
			return refuse(reason)
		}
		// A rollback is promised only of params that the action would be sent.
		if _, unsent := resourcev2.ValueFromNative(undoValue); unsent != nil || !fits(undoParams, undoer.ParamsSchema) {
			undoParams, cannot = nil, "does not take what the check gives it"
		}
	}
	if cannot != "" {
		offer.Rollback, offer.RollbackReason = RollbackUnavailable, noRunNote+cannot+"."
	}
	used := []sdkaction.Descriptor{*descriptor}
	undoes := ""
	if undoParams != nil {
		offer.Rollback, undoes = RollbackBound, undoer.ID
		used = append(used, *undoer)
	}
	offer.Bulk = descriptor.Bulk && !destroys(descriptor)
	// The hash is set last: an offer with one is an offer of what is sent.
	offer.Hash, err = hashOffer(f, judged, declared.ID, params, undoes, undoParams, descriptor)
	if err != nil {
		return refuse(ReasonParams)
	}
	var undone *undo
	if undoParams != nil {
		undone = &undo{action: undoes, params: undoParams, hash: offer.Hash, was: nil, wrote: nil, short: false, unanswered: false}
	}
	return offer, &call{
		listed: listing{actions: used, failed: false},
		undo:   undone,
		notes:  noUndo(declared, cannot),
		//nolint:exhaustruct // An instance action that nothing pins yet: the hub adds the revision it previews.
		request: resourcev2.ActionRequest{
			Route: resourcev2.AccessRoute{Connection: f.Connection}, Reference: judged.Reference, Action: declared.Action.ID,
			Input: input, ExpectedDescriptor: descriptor,
		},
	}
}

// runnable is the listed action that a fix of a firing finding can run, or why none can. The action is also returned
// beside a reason once it is known.
func runnable(f Finding, judged checks.Judgement, declared *check.Fix, listed listing) (*sdkaction.Descriptor, Reason) {
	switch {
	case judged.State == checks.JudgeClear || judged.State == checks.JudgeGone:
		return nil, ReasonNotFiring
	case judged.State != checks.JudgeFires:
		return nil, ReasonUnproven
	case !onSelf(f, declared.Action, declared.Target):
		return nil, ReasonUnsupported
	case judged.LentTo != "" && !judged.LentWrites:
		return nil, ReasonNotLent
	case !opened(judged, declared.Action.ID):
		return nil, ReasonNotOpened
	case listed.failed:
		return nil, ReasonUnavailable
	}
	descriptor := listedAction(listed, declared.Action.ID)
	if descriptor == nil {
		return nil, ReasonActionMissing
	}
	incarnation := judged.Reference.Incarnation
	switch {
	case !changesOneObject(descriptor) || judged.LentTo != "" && destroys(descriptor):
		return descriptor, ReasonUnsupported
	case descriptor.Preview != sdkaction.PreviewDryRun || incarnation == nil || *incarnation == "":
		return descriptor, ReasonNoPreview
	case judged.Sensitive || slices.ContainsFunc(judged.Result.Evidence, keptBack):
		// A part of a secret, or one that an expression changed, has no shape that a pattern finds.
		return descriptor, ReasonWithheld
	}
	return descriptor, ""
}

// opened says that a check may suggest the action: always its own plugin's, and another's only where that one's
// manifest names it.
func opened(judged checks.Judgement, action string) bool {
	return judged.LentTo == "" || slices.Contains(judged.LentActions, action)
}

// rollbackAction is the listed action that undoes a fix. It is nil when the check names none, and then cannot is empty,
// or when the one it names could not run, and then cannot says why.
func rollbackAction(f Finding, declared *check.Fix, listed listing, judged checks.Judgement) (*sdkaction.Descriptor, string) {
	rollback := declared.Rollback
	switch {
	case rollback == nil || rollback.Action == nil:
		return nil, ""
	case !onSelf(f, rollback.Action, rollback.Target):
		return nil, "cannot run on this object"
	case !opened(judged, rollback.Action.ID):
		return nil, "is not open to other plugins"
	}
	descriptor := listedAction(listed, rollback.Action.ID)
	switch {
	case descriptor == nil:
		return nil, "is not listed"
	case !changesOneObject(descriptor):
		return nil, "cannot run on this object"
	case judged.LentTo != "" && destroys(descriptor):
		return nil, "is destructive"
	case descriptor.Preview != sdkaction.PreviewDryRun:
		return nil, "has no dry run"
	}
	return descriptor, ""
}

// noUndo is what the question of a fix that cannot be undone says of that: the check's own words when it says so, and
// the host's when the action that the check names cannot run.
func noUndo(declared *check.Fix, cannot string) []access.Note {
	switch {
	case declared.Rollback != nil && declared.Rollback.None:
		text := cut(agentout.Redact(noUndoNote+declared.Rollback.Reason), actions.MaxRunNoteBytes)
		return []access.Note{{Text: text, Source: access.NoteFromCheck}}
	case cannot != "":
		return []access.Note{{Text: noRunNote + cannot + ".", Source: access.NoteFromHost}}
	}
	return nil
}

func onSelf(f Finding, action *check.ActionRef, target string) bool {
	return action.Plugin == f.Plugin && (target == "" || target == "self")
}

func listedAction(listed listing, id string) *sdkaction.Descriptor {
	at := slices.IndexFunc(listed.actions, func(d sdkaction.Descriptor) bool { return d.ID == id })
	if at < 0 {
		return nil
	}
	descriptor := listed.actions[at]
	return &descriptor
}

func changesOneObject(d *sdkaction.Descriptor) bool {
	return (d.Effect == sdkaction.EffectWrite || d.Effect == sdkaction.EffectDestructive) &&
		!d.Streaming && d.Scope == sdkaction.ScopeInstance && d.ConnectionOwner == "" && d.Accepts == nil
}

// destroys says an action is one that another plugin's check may not suggest: it deletes, or its plugin marks it so.
func destroys(d *sdkaction.Descriptor) bool { return d.Effect == sdkaction.EffectDestructive }

// boundCall is what the judgement bound for a fix, or why it bound nothing.
func boundCall(judged checks.Judgement, fixID string) (eval.FixCall, Reason) {
	var none eval.FixCall
	at := slices.IndexFunc(judged.Fixes, func(fc eval.FixCall) bool { return fc.ID == fixID })
	if at < 0 {
		// The check does not have it run.
		return none, ReasonUnsupported
	}
	switch judged.Fixes[at].Reason {
	case "":
		return judged.Fixes[at], ""
	case check.ReasonForbidden:
		return none, ReasonWithheld
	case check.ReasonMissing, check.ReasonOverBudget, check.ReasonUnavailable, check.ReasonInvalid:
	}
	return none, ReasonParams
}

// keptBack says the host did not keep an evidence value as it is: it refused it, could not answer for it or hold it,
// redacted it, or holds it under a name that says it is a credential. A param may read the same value as it is.
func keptBack(item check.EvidenceItem) bool {
	switch item.Reason {
	case check.ReasonForbidden, check.ReasonOverBudget, check.ReasonUnavailable:
		return true
	case check.ReasonMissing, check.ReasonInvalid:
	}
	if agentout.SecretKey(item.Name) {
		return true
	}
	var value any
	if len(item.Value) != 0 && json.Unmarshal(item.Value, &value) != nil {
		return true
	}
	return marked(value)
}

// marked says a decoded value holds the mark of what was taken out of it.
func marked(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.Contains(v, devdiag.Placeholder) || strings.Contains(v, resourcecatalog.Withheld)
	case []any:
		return slices.ContainsFunc(v, marked)
	case map[string]any:
		for name, item := range v {
			// A number under a secret name is redacted by nothing and carries no mark.
			if agentout.SecretKey(name) || marked(name) || marked(item) {
				return true
			}
		}
	}
	return false
}

// readParams reads the params a fix bound and returns them as the one encoding that is hashed and sent, and as a value.
// What holds anything the host withholds or would not show as it is, is refused whole: a redacted value is never run.
func readParams(raw json.RawMessage) (json.RawMessage, map[string]any, Reason) {
	if len(raw) > maxParamsBytes {
		return nil, nil, ReasonParams
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil || value == nil {
		return nil, nil, ReasonParams
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, ReasonParams
	}
	if reason := shown(value); reason != "" {
		return nil, nil, reason
	}
	encoded, err := json.Marshal(value)
	// This text is what is kept and sent, and it can be longer than the one that was bound.
	if err != nil || len(encoded) > maxParamsBytes {
		return nil, nil, ReasonParams
	}
	if agentout.Redact(string(encoded)) != string(encoded) {
		return nil, nil, ReasonWithheld
	}
	return encoded, value, ""
}

// shown says why a decoded value is not sent as it is, empty when it is.
func shown(value any) Reason {
	switch v := value.(type) {
	case string:
		switch {
		case strings.Contains(v, resourcecatalog.Withheld) || agentout.Redact(v) != v:
			return ReasonWithheld
		case agentout.Canonical(v) != v:
			return ReasonParams
		}
	case []any:
		for _, item := range v {
			if reason := shown(item); reason != "" {
				return reason
			}
		}
	case map[string]any:
		return shownMembers(v)
	}
	return ""
}

func shownMembers(members map[string]any) Reason {
	for name, item := range members {
		if agentout.SecretKey(name) {
			return ReasonWithheld
		}
		if reason := cmp.Or(shown(name), shown(item)); reason != "" {
			return reason
		}
	}
	return ""
}

// fits says whether the params are what the action takes. An action that declares no params takes none.
func fits(params json.RawMessage, schema *sdkaction.Schema) bool {
	if schema == nil {
		return string(params) == "{}"
	}
	validator, err := sdkaction.CompileSchema(*schema)
	return err == nil && validator.ValidateJSON(params) == nil
}

// hashOffer names what an offer would do, and to what: the check and its version with the values of its params, the
// object, the action, its params and what undoes it. The evidence is not of it: a check that states a time or a metric
// states another at every judgement, and the offer would be stale while it is read.
func hashOffer(f Finding, judged checks.Judgement, fixID string, params json.RawMessage, undoes string, undo json.RawMessage, descriptor *sdkaction.Descriptor) (string, error) {
	advertised, err := json.Marshal(descriptor)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(advertised)
	encoded, err := json.Marshal([]any{
		hashLabel, f.Plugin, f.Connection, judged.Check, judged.CheckVersion, f.ID, fixID, judged.Reference, judged.Part,
		params, undoes, undo, judged.Params, hex.EncodeToString(digest[:]),
	})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func verifyWithin(verify *check.Verify) time.Duration {
	if verify == nil {
		return defaultVerify
	}
	within, err := time.ParseDuration(verify.Within)
	if err != nil || within <= 0 {
		return defaultVerify
	}
	return min(within, maxVerify)
}

// clean is text of a pack as it is shown.
func clean(text string, limit int) string {
	if text == "" {
		return ""
	}
	if cleaned, ok := apperror.PublicText(cut(agentout.Redact(text), limit), limit); ok {
		return cleaned
	}
	return "[REDACTED]"
}
