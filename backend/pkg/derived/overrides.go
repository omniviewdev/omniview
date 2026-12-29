package derived

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// Bounds of the overrides document.
const (
	maxUserTypes        = 1024
	maxPackChanges      = 4 * MaxUserRules
	maxPackRuleIDBytes  = 512
	overridesDocVersion = 1
)

// Overrides is what the person changes of the packs that no rule of theirs can
// say: the style of a type, and a rule of a pack that is off or that does not
// hand its visual down. It is a document of its own, so a release that knows
// only the rules reads those and leaves this one as it is.
type Overrides struct {
	types []TypeRule
	packs []PackChange
	// issues are the problems of the document, which are of no rule.
	issues []Issue
	// unread says why entries did not decode, for the log.
	unread []error
	// unreadable: the document says nothing of what the person has, and is kept.
	unreadable bool
	// left are the images that type styles name which are left out: those stay in
	// the document too.
	left []string
}

// TypeRule is the person's own default style of the resource types a target
// covers: it stands among the packs' type styles, before one of the same
// specificity, and so below every rule.
type TypeRule struct {
	Target TypeTarget    `json:"target"`
	Style  visuals.Style `json:"style"`
}

// TypeTarget names types as a rule's target does: exactly, "<prefix>/*" or "*".
type TypeTarget struct {
	Provider string `json:"provider"`
	Type     string `json:"type"`
}

// validate holds the style to the language of a rule with its target.
func (t TypeRule) validate() error {
	return visuals.ValidateRule(visuals.Rule{ID: "user/type", Label: "", Enabled: nil, When: nil, Part: "", Style: t.Style, Propagate: nil, Order: 0,
		Target: visuals.Target{Provider: t.Target.Provider, Type: t.Target.Type, Connection: nil, Folder: nil}}, visuals.RuleContext{User: true, Assets: nil})
}

// PackChange is what the person changes of one rule of a pack.
type PackChange struct {
	// Rule is the pack rule's id.
	Rule string `json:"rule"`
	// Off: the rule styles nothing.
	Off bool `json:"off,omitempty"`
	// Own: what the resource owns does not get its visual.
	Own bool `json:"own,omitempty"`
	// Enabled false: the change is kept and does nothing.
	Enabled *bool `json:"enabled,omitempty"`
	// By is the person's rule that the change was made for. Without that rule, or
	// with it off, the change does nothing: a release that knows only the rules can
	// take one away, and the pack's rule is then the one that draws.
	By string `json:"by,omitempty"`
}

// packChange is a change that is in force.
type packChange struct {
	off bool
	own bool
}

// unreadError is an entry that did not decode. The person is told that it
// cannot be read; the cause speaks of the program's own types.
type unreadError struct{ cause error }

func (e *unreadError) Error() string { return "this entry cannot be read" }
func (e *unreadError) Unwrap() error { return e.cause }

func (c PackChange) validate() error {
	if c.Rule == "" || len(c.Rule) > maxPackRuleIDBytes {
		return errors.New("the change names no rule of a pack")
	}
	if !c.Off && !c.Own {
		return errors.New("the change changes nothing")
	}
	if len(c.By) > visuals.MaxRuleIDBytes {
		return errors.New("the change is for no rule")
	}
	return nil
}

// packChanges are the changes of pack rules that are in force beside the rules
// of the person's that draw, by the pack's rule.
func (o Overrides) packChanges(drawn *ruleset) map[string]packChange {
	out := make(map[string]packChange, len(o.packs))
	for _, change := range o.packs {
		if (change.Enabled == nil || *change.Enabled) && (change.By == "" || drawn.rule(change.By) != nil) {
			out[change.Rule] = packChange{off: change.Off, own: change.Own}
		}
	}
	return out
}

// AssetIDs lists the store assets the styles reference.
func (o Overrides) AssetIDs() []string {
	var none Rules
	return none.With(o).AssetIDs()
}

// With is the rules with the person's overrides beside them.
func (r Rules) With(overrides Overrides) Rules {
	r.overrides = overrides
	return r
}

// apply is a pack's rule as the person left it, nil when it is off.
func (c packChange) apply(rule *visuals.Rule) *visuals.Rule {
	switch {
	case c.off:
		return nil
	case c.own:
		changed, no := *rule, false
		changed.Propagate = &no
		return &changed
	}
	return rule
}

// ParseOverrides reads the overrides document:
//
//	{"version": 1, "types": [TypeRule...], "packs": [PackChange...]}
//
// It never fails the document: an invalid entry is skipped and reported by its
// index, the pack changes after the types, a document problem at index -1. An
// empty document is empty.
func ParseOverrides(doc []byte) (Overrides, []Issue) {
	var out Overrides
	if len(bytes.TrimSpace(doc)) == 0 {
		return out, nil
	}
	var members struct {
		Version int               `json:"version"`
		Types   []json.RawMessage `json:"types"`
		Packs   []json.RawMessage `json:"packs"`
	}
	if err := strictDecode(doc, &members); err != nil {
		out.unreadable = true
		out.issues = []Issue{{Rule: -1, ID: "", Message: "Your changes of types and packs cannot be read."}}
		return out, out.issues
	}
	if members.Version != overridesDocVersion {
		out.unreadable = true
		out.issues = []Issue{{Rule: -1, ID: "", Message: "Your changes of types and packs are of another version of Omniview."}}
		return out, out.issues
	}
	var issues []Issue
	report := func(at int, id string, err error) {
		if unread := new(unreadError); errors.As(err, &unread) {
			out.unread = append(out.unread, unread.cause)
		}
		issues = append(issues, Issue{Rule: at, ID: id, Message: sentence(err)})
	}
	for i, entry := range members.Types {
		rule, err := out.typeRule(entry)
		if err != nil {
			report(i, "", err)
			if id := namedAsset(entry); id != "" {
				out.left = append(out.left, id)
			}
			continue
		}
		out.types = append(out.types, rule)
	}
	for i, entry := range members.Packs {
		change, err := packChangeOf(entry, out.packs)
		if err != nil {
			report(len(members.Types)+i, change.Rule, err)
			continue
		}
		out.packs = append(out.packs, change)
	}
	out.issues = issues
	return out, issues
}

// namedAsset is the image that a type style names, also one that is no style.
func namedAsset(entry json.RawMessage) string {
	var probe struct {
		Style struct {
			Asset string `json:"asset"`
		} `json:"style"`
	}
	_ = json.Unmarshal(entry, &probe) // a member of another form leaves the others read
	return probe.Style.Asset
}

func (o Overrides) typeRule(entry json.RawMessage) (TypeRule, error) {
	var rule TypeRule
	if err := strictDecode(entry, &rule); err != nil {
		return rule, &unreadError{cause: err}
	}
	switch {
	case len(o.types) == maxUserTypes:
		return rule, fmt.Errorf("only %d type styles are kept", maxUserTypes)
	case slices.ContainsFunc(o.types, func(other TypeRule) bool { return other.Target == rule.Target }):
		return rule, errors.New("another style has the same target")
	}
	return rule, rule.validate()
}

func packChangeOf(entry json.RawMessage, held []PackChange) (PackChange, error) {
	var change PackChange
	if err := strictDecode(entry, &change); err != nil {
		return change, &unreadError{cause: err}
	}
	switch {
	case len(held) == maxPackChanges:
		return change, fmt.Errorf("only %d changes of packs are kept", maxPackChanges)
	case slices.ContainsFunc(held, func(other PackChange) bool { return other.Rule == change.Rule }):
		return change, errors.New("another change is of the same rule")
	}
	return change, change.validate()
}
