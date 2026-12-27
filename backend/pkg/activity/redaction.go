package activity

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The most that each text of a presentation may be, as the SDK's validation has it: a credential's marker can be longer than the
// credential, and one text above its limit would cost the whole history at the next start.
const (
	maxTitleBytes   = 512
	maxMessageBytes = 4096
	maxDetailsBytes = 65536
)

// storedPresentation is a presentation as a record keeps it: a copy of its own, without the run, which is held apart, and with the
// credentials taken out that the host can tell by their shape.
func storedPresentation(presentation resourcev2.ActivityPresentation) resourcev2.ActivityPresentation {
	out := cloneProjectedPresentation(presentation, false)
	changed := redactText(&out.Title, maxTitleBytes)
	changed = redactText(&out.Message, maxMessageBytes) || changed
	changed = redactText(&out.Details, maxDetailsBytes) || changed
	if out.Progress != nil {
		changed = redactText(&out.Progress.Message, maxMessageBytes) || changed
		changed = redactText(&out.Progress.Label, maxMessageBytes) || changed
		changed = redactText(&out.Progress.Unit, maxMessageBytes) || changed
	}
	for i := range out.Metrics {
		changed = redactText(&out.Metrics[i].Label, maxMessageBytes) || changed
		changed = redactText(&out.Metrics[i].Value, maxMessageBytes) || changed
	}
	for i := range out.Actions {
		changed = redactText(&out.Actions[i].Label, maxMessageBytes) || changed
	}
	if changed && resourcev2.ValidateActivityPresentation(out) != nil {
		out.Details = "" // The markers made the whole too large, and the details are the bulk of it.
	}
	return out
}

// redactText takes the credentials out of text and keeps it within limit bytes. It says whether it changed the text.
func redactText(text *string, limit int) bool {
	if *text == "" {
		return false
	}
	redacted := agentout.Redact(*text)
	if redacted == *text {
		return false
	}
	if len(redacted) > limit {
		for limit > 0 && !utf8.RuneStart(redacted[limit]) {
			limit--
		}
		redacted = redacted[:limit]
	}
	*text = redacted
	return true
}

// redactRun is a run without the credentials the host can tell, in every text. Each line of the log is read by itself, so a credential that is
// told by two lines together, as a private key is, stays.
func redactRun(run *resourcev2.ActivityRun) *resourcev2.ActivityRun {
	out := *run
	out.Phases, out.Groups, out.Items = slices.Clone(run.Phases), slices.Clone(run.Groups), slices.Clone(run.Items)
	out.Log = slices.Clone(run.Log)
	changed := false
	text := func(texts ...*string) {
		for _, v := range texts {
			changed = redactText(v, maxMessageBytes) || changed
		}
	}
	// An ID is never shown and ties the parts together, so one with a credential becomes the same other ID wherever it is.
	ids := func(ids ...*string) {
		for _, id := range ids {
			if *id != "" && agentout.Redact(*id) != *id {
				sum := sha256.Sum256([]byte(*id))
				*id = "sha256:" + hex.EncodeToString(sum[:])
				changed = true
			}
		}
	}
	for i := range out.Phases {
		v := &out.Phases[i]
		text(&v.Title, &v.Reason)
		ids(&v.ID)
	}
	for i := range out.Groups {
		v := &out.Groups[i]
		text(&v.Title, &v.Kind, &v.Reason, &v.Message)
		ids(&v.ID, &v.Phase)
	}
	for i := range out.Items {
		v := &out.Items[i]
		text(&v.Title, &v.Reason, &v.Message)
		ids(&v.ID, &v.Group)
	}
	for i := range out.Log {
		text(&out.Log[i])
	}
	if !changed {
		return run
	}
	return new(resourcev2.BoundActivityRun(out)) // The markers can be longer than the credentials.
}
