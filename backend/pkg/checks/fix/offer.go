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

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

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
	if c.ledger.held(f) {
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
	if c.ledger.held(f) && offer.Kind == KindAction {
		offer.Hash, offer.Reason, call = "", ReasonRunning, nil
	}
	if call == nil {
		return Previewed{Offer: offer}, nil //nolint:exhaustruct // Nothing was previewed.
	}
	preview, _, err := c.actions.Preview(ctx, f.Plugin, call.request)
	if err != nil {
		return Previewed{}, err
	}
	// Without a revision the write could land on another object than the one that was previewed.
	if preview.Revision == "" {
		offer.Hash, offer.Reason = "", ReasonUnpinned
		return Previewed{Offer: offer}, nil //nolint:exhaustruct // What was previewed is not shown.
	}
	return Previewed{Offer: offer, Preview: preview}, nil
}

func noSuchFix() error {
	return resourcev2.NewError("NOT_FOUND", "The finding offers no such fix.")
}

// look judges the finding and, where a fix can follow, lists the actions of its type.
func (c *Coordinator) look(ctx context.Context, f Finding) (checks.Judgement, []sdkaction.Descriptor, error) {
	judged, err := c.judge.Judge(ctx, f.Plugin, f.Connection, f.ID)
	if err != nil {
		return checks.Judgement{}, nil, err
	}
	if judged.State != checks.JudgeFires || !slices.ContainsFunc(judged.Declared, func(declared check.Fix) bool { return declared.Action != nil }) {
		return judged, nil, nil
	}
	listed, err := c.actions.ListTypeActions(ctx, f.Plugin, resourcev2.AccessRoute{Connection: f.Connection}, judged.Reference.Address.Type)
	if failed := new(resourcev2.ResourceOperationError); errors.As(err, &failed) && failed.Code == "NOT_FOUND" {
		return judged, nil, nil
	}
	return judged, listed, err
}

func answerOf(f Finding, judged checks.Judgement, listed []sdkaction.Descriptor) Answer {
	answer := Answer{State: judged.State, Unproven: judged.Reason, Offers: nil}
	for i := range judged.Declared {
		offer, _ := build(f, judged, &judged.Declared[i], listed)
		answer.Offers = append(answer.Offers, offer)
	}
	return answer
}

// call is what an offer runs.
type call struct {
	request    resourcev2.ActionRequest
	descriptor sdkaction.Descriptor
}

// build is the offer of one declared fix, and what it would run when it can be applied. It reads only what it is given,
// so an offer is made again the same way of the same judgement and the same actions.
func build(f Finding, judged checks.Judgement, declared *check.Fix, listed []sdkaction.Descriptor) (Offer, *call) {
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
	var undo json.RawMessage
	if made.Rollback != nil {
		if undo, _, reason = readParams(made.Rollback); reason != "" {
			return refuse(reason)
		}
		offer.Rollback = RollbackBound
	}
	hash, err := hashOffer(f, judged, declared.ID, params, undo, descriptor)
	if err != nil {
		return refuse(ReasonParams)
	}
	offer.Hash = hash
	input, err := resourcev2.ValueFromNative(value)
	if err != nil {
		return refuse(ReasonParams)
	}
	return offer, &call{
		descriptor: *descriptor,
		//nolint:exhaustruct // An instance action that nothing pins yet: the hub adds the revision it previews.
		request: resourcev2.ActionRequest{
			Route: resourcev2.AccessRoute{Connection: f.Connection}, Reference: judged.Reference, Action: declared.Action.ID,
			Input: input, ExpectedDescriptor: descriptor,
		},
	}
}

// runnable is the listed action that a fix of a firing finding can run, or why none can. The action is also returned
// beside a reason once it is known.
func runnable(f Finding, judged checks.Judgement, declared *check.Fix, listed []sdkaction.Descriptor) (*sdkaction.Descriptor, Reason) {
	switch {
	case judged.State == checks.JudgeClear || judged.State == checks.JudgeGone:
		return nil, ReasonNotFiring
	case judged.State != checks.JudgeFires:
		return nil, ReasonUnproven
	case declared.Action.Plugin != f.Plugin || declared.Target != "" && declared.Target != "self":
		return nil, ReasonUnsupported
	}
	at := slices.IndexFunc(listed, func(d sdkaction.Descriptor) bool { return d.ID == declared.Action.ID })
	if at < 0 {
		return nil, ReasonActionMissing
	}
	descriptor := listed[at]
	incarnation := judged.Reference.Incarnation
	switch {
	case descriptor.Effect != sdkaction.EffectWrite && descriptor.Effect != sdkaction.EffectDestructive,
		descriptor.Streaming, descriptor.Scope != sdkaction.ScopeInstance, descriptor.ConnectionOwner != "":
		return &descriptor, ReasonUnsupported
	case descriptor.Preview != sdkaction.PreviewDryRun || incarnation == nil || *incarnation == "":
		return &descriptor, ReasonNoPreview
	case judged.Sensitive || slices.ContainsFunc(judged.Result.Evidence, forbidden):
		// A part of a secret, or one that an expression changed, has no shape that a pattern finds.
		return &descriptor, ReasonWithheld
	}
	return &descriptor, ""
}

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

func forbidden(item check.EvidenceItem) bool { return item.Reason == check.ReasonForbidden }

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
	if err != nil {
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

// hashOffer names everything an offer was made of.
func hashOffer(f Finding, judged checks.Judgement, fixID string, params, undo json.RawMessage, descriptor *sdkaction.Descriptor) (string, error) {
	advertised, err := json.Marshal(descriptor)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(advertised)
	encoded, err := json.Marshal([]any{
		hashLabel, f.Plugin, f.Connection, judged.Check, judged.CheckVersion, f.ID, fixID, judged.Reference, judged.Part,
		judged.Result.Evidence, params, undo, judged.Params, hex.EncodeToString(digest[:]),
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
	if cleaned, ok := apperror.PublicText(agentout.Redact(cut(text, limit)), limit); ok {
		return cleaned
	}
	return "[REDACTED]"
}
