package categories

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	"github.com/omniviewdev/plugin-sdk/settings"
)

const (
	// ResourceVisualsConfiguration is the commit id of the rules document.
	ResourceVisualsConfiguration = "resourceVisuals.configuration"
	// ResourceVisualsOverrides is the commit id of the document of what the
	// person changes of the packs beside their rules. It is a setting of its own
	// because a release before it drops what it does not know of the rules
	// document, and leaves a setting it does not know as it is.
	ResourceVisualsOverrides = "resourceVisuals.overrides"
	// ResourceVisualsRemoteArtwork is the commit id of the chart-icon download switch.
	ResourceVisualsRemoteArtwork = "resourceVisuals.remoteArtwork"

	visualDocumentLimit    = 256 << 10
	visualRuleLimit        = 256
	visualLabelLimit       = 128
	visualRevisionLimit    = 1<<53 - 1
	visualDefaultDocument  = `{"version":2,"revision":0,"rules":[]}`
	visualDefaultOverrides = `{"version":1}`
	visualV1AssetPrefix    = "data:image/png;base64,"
	visualDocumentVersion2 = 2
)

// ResourceVisuals holds the person's visual rules (images are referenced by
// visual asset id, never inlined) and whether chart icons may be downloaded.
//
//nolint:gochecknoglobals // host setting declaration
var ResourceVisuals = settings.Category{
	ID:          "resourceVisuals",
	Label:       "Resource Visuals",
	Description: "Your rules for the icons, tones and identities resources show, and whether chart icons may be downloaded.",
	Icon:        "paintbrush",
	Keywords:    []string{"visual rules", "rule packs", "glyphs", "colors"},
	Parent:      pageAppearance,
	Order:       orderVisuals,
	Groups:      resourceVisualsGroups(),
	Settings: arrange(map[string]settings.Setting{
		"configuration": {
			ID:        "configuration",
			Label:     "Visual rules",
			Type:      settings.Text,
			Default:   visualDefaultDocument,
			Validator: validateVisualDocument,
		},
		settingOverrides: {
			ID:        settingOverrides,
			Label:     "Changed packs",
			Type:      settings.Text,
			Default:   visualDefaultOverrides,
			Validator: validateVisualOverrides,
		},
		"remoteArtwork": {
			ID:    "remoteArtwork",
			Label: "Download chart icons",
			Description: "Show the icon that a Helm chart declares. Omniview then asks the web server that the chart names, " +
				"which sees your network address and the icons requested.",
			Type:    settings.Toggle,
			Default: true,
		},
	}, resourceVisualsRows()...),
}

// validateVisualDocument accepts every document whose envelope is sound. A rule
// that does not validate stays in the document, is skipped by the engine and
// reported there; it never makes the whole document, and every other rule, unusable.
func validateVisualDocument(value any) settings.ValidationResult {
	text, ok := value.(string)
	if !ok || len(text) > visualDocumentLimit {
		return invalidVisualDocument("The resource visual rules are too large.")
	}
	_, issues := derived.ParseUserRules([]byte(text))
	if issue, broken := envelopeIssue(issues); broken {
		return invalidVisualDocument(issue.Message)
	}
	return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
}

// validateVisualOverrides accepts any text. One that cannot be read stays as it
// is stored and the engine reports it: a value refused here would be the default
// without a word. The guard refuses to write such a one.
func validateVisualOverrides(value any) settings.ValidationResult {
	text, ok := value.(string)
	if !ok || len(text) > visualDocumentLimit {
		return invalidVisualDocument("The changes of the packs are too large.")
	}
	return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
}

func invalidVisualDocument(message string) settings.ValidationResult {
	return settings.ValidationResult{Valid: false, Code: "resource_visuals", Message: message}
}

func envelopeIssue(issues []derived.Issue) (derived.Issue, bool) {
	for _, issue := range issues {
		if issue.Rule < 0 {
			return issue, true
		}
	}
	var none derived.Issue
	return none, false
}

// GuardResourceVisuals returns the commit guard of ResourceVisualsConfiguration.
// The editor replaces one versioned document, so the guard
//   - refuses a stale window (revision must be the current one plus one),
//   - refuses a rule the commit makes invalid, while letting rules that were already
//     invalid in the stored document pass through untouched so they never block an edit,
//   - refuses a newly referenced image the asset store does not hold.
//
// Resetting to an empty rule list always passes.
func GuardResourceVisuals(assets visualassets.Store) func(current, proposed any) error {
	return func(current, proposed any) error {
		next, ok := proposed.(string)
		if !ok || len(next) > visualDocumentLimit {
			return status.Error(codes.InvalidArgument, "The resource visual rules are too large.")
		}
		after, afterIssues := derived.ParseUserRules([]byte(next))
		if issue, broken := envelopeIssue(afterIssues); broken {
			return status.Error(codes.InvalidArgument, issue.Message)
		}
		previous, _ := current.(string)
		before, _ := derived.ParseUserRules([]byte(previous))
		if after.Revision() != before.Revision()+1 {
			return status.Error(codes.Aborted, "Visual rules changed in another window. Review them and try again.")
		}
		if err := guardRuleIssues(previous, next, afterIssues); err != nil {
			return err
		}
		return guardRuleAssets(assets, before.AssetIDs(), after.AssetIDs())
	}
}

// GuardVisualOverrides returns the commit guard of ResourceVisualsOverrides: it
// refuses an entry the commit makes invalid and an image the store does not
// hold, as GuardResourceVisuals does. The document has no revision: the page
// writes it with the rules, whose revision orders the two.
func GuardVisualOverrides(assets visualassets.Store) func(current, proposed any) error {
	return func(current, proposed any) error {
		next, ok := proposed.(string)
		if result := validateVisualOverrides(proposed); !ok || !result.Valid {
			return status.Error(codes.InvalidArgument, result.Message)
		}
		previous, _ := current.(string)
		before, _ := derived.ParseOverrides([]byte(previous))
		after, issues := derived.ParseOverrides([]byte(next))
		if issue, broken := envelopeIssue(issues); broken {
			return status.Error(codes.InvalidArgument, issue.Message)
		}
		if err := guardRuleIssues(previous, next, issues); err != nil {
			return err
		}
		return guardRuleAssets(assets, before.AssetIDs(), after.AssetIDs())
	}
}

// guardRuleIssues refuses a rule the proposed document makes invalid; a rule
// the stored document already has, unchanged, passes.
func guardRuleIssues(previous, next string, issues []derived.Issue) error {
	if len(issues) == 0 {
		return nil
	}
	kept := rawRules(previous)
	proposedRules := rawRules(next)
	for _, issue := range issues {
		if issue.Rule >= len(proposedRules) || !slices.ContainsFunc(kept, func(raw []byte) bool { return bytes.Equal(raw, proposedRules[issue.Rule]) }) {
			return status.Error(codes.InvalidArgument, ruleIssueMessage(issue))
		}
	}
	return nil
}

// guardRuleAssets refuses a newly referenced image the asset store does not hold.
func guardRuleAssets(assets visualassets.Store, held, wanted []string) error {
	for _, id := range wanted {
		if _, found := slices.BinarySearch(held, id); found {
			continue
		}
		if _, stored := assets.Lookup(id); !stored {
			return status.Error(codes.InvalidArgument, "An image a rule uses is no longer available. Choose the image again.")
		}
	}
	return nil
}

func ruleIssueMessage(issue derived.Issue) string {
	if issue.ID == "" {
		return issue.Message
	}
	return fmt.Sprintf("Rule %s: %s", issue.ID, issue.Message)
}

// rawRules returns each entry of a document compacted, as its issues are
// numbered: the rules, or the type styles and then the changes of packs. So
// formatting does not distinguish an unchanged one.
func rawRules(document string) [][]byte {
	var envelope struct {
		Rules []json.RawMessage `json:"rules"`
		Types []json.RawMessage `json:"types"`
		Packs json.RawMessage   `json:"packs"`
	}
	if json.Unmarshal([]byte(document), &envelope) != nil {
		return nil
	}
	var changes []json.RawMessage
	_ = json.Unmarshal(envelope.Packs, &changes) // the rules document has an object there
	entries := slices.Concat(envelope.Rules, envelope.Types, changes)
	rules := make([][]byte, len(entries))
	for i, rule := range entries {
		var compact bytes.Buffer
		if json.Compact(&compact, rule) == nil {
			rules[i] = compact.Bytes()
		}
	}
	return rules
}

// MigrateResourceVisuals returns the persisted-values migration of the
// ResourceVisuals category. It moves a version 1 document to version 2 (inline
// PNG data into the asset store, imported packs into ordinary rules) and
// rebuilds a version 2 document whose envelope is damaged from whatever rules,
// revision and disabled packs can still be read. A document that cannot be read
// at all is left for the validator, which falls back to the empty default.
func MigrateResourceVisuals(assets visualassets.Store) func(map[string]any) (map[string]any, bool) {
	return func(values map[string]any) (map[string]any, bool) {
		raw, ok := values["configuration"].(string)
		if !ok {
			return values, false
		}
		var envelope map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &envelope) != nil {
			return values, false
		}
		var version int
		_ = json.Unmarshal(envelope["version"], &version)
		var document []byte
		switch version {
		case 1:
			document = migrateVisualV1(assets, envelope)
		case visualDocumentVersion2:
			if _, broken := envelopeIssue(issuesOf(raw)); !broken {
				return values, false
			}
			document = salvageVisualV2(envelope)
		default:
			return values, false
		}
		migrated := make(map[string]any, len(values))
		for key, value := range values {
			migrated[key] = value
		}
		migrated["configuration"] = string(document)
		return migrated, true
	}
}

func issuesOf(document string) []derived.Issue {
	_, issues := derived.ParseUserRules([]byte(document))
	return issues
}

type visualDocument struct {
	Version  int               `json:"version"`
	Revision uint64            `json:"revision"`
	Rules    []json.RawMessage `json:"rules"`
	Packs    *visualPacks      `json:"packs,omitempty"`
}

type visualPacks struct {
	Disabled []string `json:"disabled"`
}

func (d visualDocument) encode() []byte {
	if d.Rules == nil {
		d.Rules = []json.RawMessage{}
	}
	d.Rules = d.Rules[:min(len(d.Rules), visualRuleLimit)]
	for {
		data, err := json.Marshal(d)
		if err == nil && (len(data) <= visualDocumentLimit || len(d.Rules) == 0) {
			return data
		}
		d.Rules = d.Rules[:len(d.Rules)-1]
	}
}

func revisionOf(raw json.RawMessage) uint64 {
	var revision uint64
	if json.Unmarshal(raw, &revision) != nil || revision > visualRevisionLimit {
		return 0
	}
	return revision
}

func salvageVisualV2(envelope map[string]json.RawMessage) []byte {
	document := visualDocument{Version: visualDocumentVersion2, Revision: revisionOf(envelope["revision"]), Rules: nil, Packs: nil}
	var rules []json.RawMessage
	if json.Unmarshal(envelope["rules"], &rules) == nil {
		document.Rules = rules
	}
	var packs visualPacks
	if json.Unmarshal(envelope["packs"], &packs) == nil && len(packs.Disabled) > 0 {
		document.Packs = &packs
	}
	return document.encode()
}

type visualV1Pack struct {
	ID    string            `json:"id"`
	Rules []json.RawMessage `json:"rules"`
}

func migrateVisualV1(assets visualassets.Store, envelope map[string]json.RawMessage) []byte {
	var inline map[string]string
	_ = json.Unmarshal(envelope["assets"], &inline)
	moved := make(map[string]string, len(inline))
	for id, data := range inline {
		encoded, ok := strings.CutPrefix(data, visualV1AssetPrefix)
		if !ok {
			continue
		}
		raster, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil {
			continue
		}
		if asset, putErr := assets.Put(context.Background(), "asset.png", raster, visualassets.Side); putErr == nil {
			moved[id] = asset.ID
		}
	}

	var userRules []json.RawMessage
	_ = json.Unmarshal(envelope["rules"], &userRules)
	var packs []visualV1Pack
	_ = json.Unmarshal(envelope["packs"], &packs)
	var disabledPacks []string
	_ = json.Unmarshal(envelope["disabledPacks"], &disabledPacks)

	document := visualDocument{Version: visualDocumentVersion2, Revision: revisionOf(envelope["revision"]), Rules: nil, Packs: nil}
	for _, rule := range userRules {
		document.Rules = append(document.Rules, migrateVisualV1Rule(rule, moved, nil))
	}
	imported := make(map[string]bool, len(packs))
	for _, pack := range packs {
		imported[pack.ID] = true
		for _, rule := range pack.Rules {
			document.Rules = append(document.Rules, migrateVisualV1Rule(rule, moved, &importedPack{
				id: pack.ID, disabled: slices.Contains(disabledPacks, pack.ID),
			}))
		}
	}
	for _, id := range disabledPacks {
		if !imported[id] {
			if document.Packs == nil {
				document.Packs = &visualPacks{Disabled: nil}
			}
			document.Packs.Disabled = append(document.Packs.Disabled, id)
		}
	}
	return document.encode()
}

type importedPack struct {
	id       string
	disabled bool
}

// migrateVisualV1Rule renames the version 1 fields (all, visual.glyph,
// visual.assetId, identity) to their version 2 places. Anything else is kept
// as it was, so a rule that does not validate is reported rather than lost.
func migrateVisualV1Rule(raw json.RawMessage, moved map[string]string, pack *importedPack) json.RawMessage {
	var rule map[string]json.RawMessage
	if json.Unmarshal(raw, &rule) != nil {
		return raw
	}
	if when, ok := rule["all"]; ok {
		delete(rule, "all")
		if string(when) != "[]" {
			rule["when"] = when
		}
	}
	style := migrateVisualV1Style(rule, moved)
	if identity, ok := rule["identity"]; ok {
		delete(rule, "identity")
		style["identity"] = identity
	}
	rule["style"], _ = json.Marshal(style)
	if pack != nil {
		pack.adopt(rule)
	}
	migrated, err := json.Marshal(rule)
	if err != nil {
		return raw
	}
	return migrated
}

// migrateVisualV1Style takes a rule's version 1 visual as its version 2 style:
// glyph becomes icon, and an assetId whose image moved to the store becomes
// asset. A visual that is not an object stays on the rule.
func migrateVisualV1Style(rule map[string]json.RawMessage, moved map[string]string) map[string]json.RawMessage {
	style := map[string]json.RawMessage{}
	visual, found := rule["visual"]
	if !found {
		return style
	}
	delete(rule, "visual")
	if json.Unmarshal(visual, &style) != nil {
		rule["visual"] = visual
	}
	if glyph, hasGlyph := style["glyph"]; hasGlyph {
		delete(style, "glyph")
		style["icon"] = glyph
	}
	if assetID, hasAsset := style["assetId"]; hasAsset {
		delete(style, "assetId")
		var old string
		_ = json.Unmarshal(assetID, &old)
		if id, stored := moved[old]; stored {
			style["asset"], _ = json.Marshal(id)
		}
	}
	return style
}

// adopt makes a rule of an imported pack a user rule: its id is derived from
// the pack's and its own, it is labelled with both unless it has a label, and
// it is off while the pack was.
func (p *importedPack) adopt(rule map[string]json.RawMessage) {
	var id string
	_ = json.Unmarshal(rule["id"], &id)
	digest := sha256.Sum256([]byte(p.id + "\x00" + id))
	rule["id"], _ = json.Marshal("user/" + hex.EncodeToString(digest[:8]))
	if _, labelled := rule["label"]; !labelled {
		rule["label"], _ = json.Marshal(truncateRunes(p.id+" / "+id, visualLabelLimit))
	}
	if p.disabled {
		rule["enabled"] = json.RawMessage("false")
	}
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}
