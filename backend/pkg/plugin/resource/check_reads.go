package resource

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/internal/devdiag"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// maxReadNodes is the most values of a body that are looked at to clear the reads of one fix.
const maxReadNodes = 10_000

// clearedCalls is what the fixes of a subject would call, less the params of those that may read a secret, which are
// forbidden. subject is the one that was judged, held as it was judged.
//
// A fix has its params only when everything they read is told and none of it may be a secret. That is a limit on what a
// check can fix: a param that reads a binding other than a metric is forbidden, since a neighbour, a history, an event
// or a finding is text of its own that nothing here looks at.
func clearedCalls(ctx context.Context, subject checks.Subject, offer checks.Judged) []eval.FixCall {
	var value resourcev2.Value
	var failed error
	read := false
	// The body is read once, and only for a fix that reads it.
	body := func() (resourcev2.Value, error) {
		if !read {
			read = true
			if subject.Body == nil {
				failed = resourcev2.NewError("UNAVAILABLE", "The subject has no body.")
			} else {
				value, failed = subject.Body(ctx)
			}
		}
		return value, failed
	}
	for i := range offer.Calls {
		call := &offer.Calls[i]
		if call.Reason != "" {
			continue
		}
		if secret, _ := mayReadSecret(call.Reads, body, offer.Bind); secret {
			call.Params, call.Rollback, call.Reason = nil, nil, check.ReasonForbidden
		}
	}
	return offer.Calls
}

// mayReadSecret says a param of a fix may hold a secret, from what the params read, and how many values of the body it
// looked at. What cannot be told or looked at whole counts as a secret.
func mayReadSecret(reads eval.ParamReads, body func() (resourcev2.Value, error), bindings map[string]check.Binding) (bool, int) {
	switch {
	case !reads.Known || slices.ContainsFunc(reads.Facts, agentout.SecretKey):
		return true, 0
	case slices.ContainsFunc(reads.Bindings, func(name string) bool { return bindings[name].Metric == nil }):
		return true, 0
	case len(reads.Body) == 0:
		return false, 0
	}
	root, err := body()
	if err != nil {
		return true, 0
	}
	walk := readWalk{looked: 0}
	for _, path := range reads.Body {
		named := func(segment string) bool { return segment != eval.EveryElement && agentout.SecretKey(segment) }
		if slices.ContainsFunc(path, named) || walk.secretOn(root, path) {
			return true, walk.looked
		}
	}
	return false, walk.looked
}

// readWalk looks at the values of a body that a fix reads.
type readWalk struct{ looked int }

// secretOn says a secret may be among what the path reads of the value: a member name that stands for a segment, a name
// that lies beside what is read, or anything under the end of the path.
func (w *readWalk) secretOn(value resourcev2.Value, path []string) bool {
	if len(path) == 0 {
		return w.secretUnder(value) || changedByRedaction(value)
	}
	if w.looked++; w.looked > maxReadNodes || namedBeside(value) {
		return true
	}
	segment, rest := path[0], path[1:]
	if segment != eval.EveryElement {
		member, held := value.Map[segment]
		return held && w.secretOn(member, rest)
	}
	for name, member := range value.Map {
		if agentout.SecretKey(name) || w.secretOn(member, rest) {
			return true
		}
	}
	return slices.ContainsFunc(value.List, func(item resourcev2.Value) bool { return w.secretOn(item, rest) })
}

// secretUnder looks at everything that is read whole.
func (w *readWalk) secretUnder(value resourcev2.Value) bool {
	if w.looked++; w.looked > maxReadNodes || namedBeside(value) {
		return true
	}
	switch value.Kind {
	case valueKindString:
		return strings.Contains(value.String, devdiag.Placeholder) || strings.Contains(value.String, resourcecatalog.Withheld)
	case "bytes":
		// What bytes hold has no shape that is known.
		return true
	}
	for name, member := range value.Map {
		if agentout.SecretKey(name) || w.secretUnder(member) {
			return true
		}
	}
	return slices.ContainsFunc(value.List, w.secretUnder)
}

// namedBeside says an object holds a member that tells its other members are a secret, as {name, value} and {Key,
// Value} pairs do.
func namedBeside(value resourcev2.Value) bool {
	for name, member := range value.Map {
		if member.Kind != valueKindString {
			continue
		}
		if (strings.EqualFold(name, "name") || strings.EqualFold(name, "key") || strings.EqualFold(name, "type")) &&
			agentout.SecretKey(member.String) {
			return true
		}
	}
	return false
}

// changedByRedaction says the host's redaction would take something out of a value that is read whole: a credential in
// a string, or in a document that a string holds. The value was walked, so its size is bounded.
func changedByRedaction(value resourcev2.Value) bool {
	native, err := resourcev2.NativeFromValue(value)
	if err != nil {
		return true
	}
	encoded, err := json.Marshal(native)
	if err != nil {
		return true
	}
	return string(agentout.RedactDocument(encoded, false)) != string(encoded)
}
