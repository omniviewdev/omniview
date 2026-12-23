package derived

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"strings"
	"unicode/utf8"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

const (
	maxGraphRelations = 256
	maxGraphTypes     = maxPackTypes
	maxGraphLenses    = 8
	maxGraphChips     = 4
	maxGraphFacts     = 14
	maxGraphTier      = 15
	minGraphFold      = 2
	maxGraphFold      = 50
	maxGraphWarnings  = 32
	maxGraphDepth     = 6 // graph.types[].when[].values[]
	graphTypesKey     = "types"
	graphLensesKey    = "lenses"
)

// A type's style carries every relation and lens of its plugin and each hint whose target matches it. The style of every type a
// wildcard hint matches repeats it, in each snapshot and delta of the window's visuals, so what one style carries is capped.
const (
	maxGraphViewDeclarations = maxGraphRelations + maxGraphLenses + 32
	maxGraphViewBytes        = 32 << 10
)

// GraphHints is the data a visual pack contributes to the graph. Declaration
// order determines which facts are requested first. Treat loaded hints as immutable.
type GraphHints struct {
	Relations []GraphRelationHint `json:"relations,omitempty"`
	Types     []GraphTypeHint     `json:"types,omitempty"`
	Lenses    []GraphLensHint     `json:"lenses,omitempty"`
}

// GraphRelationHint sets the drawing role and order of a plugin's own relation.
type GraphRelationHint struct {
	Type  string `json:"type"`
	Role  string `json:"role"`
	First string `json:"first"`
}

// GraphTypeHint applies when all its selectors match a recorded observation.
// A missing tier leaves the rank alone; an explicit zero requests the first tier.
type GraphTypeHint struct {
	Target  visuals.Target     `json:"target"`
	When    []visuals.Selector `json:"when,omitempty"`
	Tier    *int               `json:"tier,omitempty"`
	Fold    *GraphFoldHint     `json:"fold,omitempty"`
	Form    string             `json:"form,omitempty"`
	GroupBy *GraphFactHint     `json:"groupBy,omitempty"`
	Chips   []GraphChipHint    `json:"chips,omitempty"`
}

// GraphFoldHint sets the minimum sibling count for a stack.
type GraphFoldHint struct {
	AtLeast int `json:"atLeast"`
}

// GraphFactHint names a recorded grouping fact.
type GraphFactHint struct {
	Fact string `json:"fact"`
}

// GraphChipHint displays a fact in a registered unit, or a duration in
// milliseconds. AttentionAbove compares the unformatted number, including zero.
type GraphChipHint struct {
	Fact           string   `json:"fact"`
	Format         string   `json:"format,omitempty"`
	AttentionAbove *float64 `json:"attentionAbove,omitempty"`
}

// GraphHintError can be shown by plugin verification without disclosing the
// file name, unknown JSON keys, selector values or other pack contents.
type GraphHintError struct {
	message string
}

func (e *GraphHintError) Error() string { return e.message }

func graphErrorf(format string, args ...any) error {
	return &GraphHintError{message: fmt.Sprintf(format, args...)}
}

// A value receiver field on packDocument distinguishes absence from an
// explicit null or a second graph section. Only the new section is stricter.
type graphSection struct {
	hints *GraphHints
}

func (s *graphSection) UnmarshalJSON(data []byte) error {
	if s.hints != nil {
		return graphErrorf("graph is declared twice")
	}
	if !utf8.Valid(data) {
		return graphErrorf("graph must be UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := checkGraphValue(decoder, "graph", 0); err != nil {
		return err
	}
	var hints GraphHints
	if err := strictDecode(data, &hints); err != nil {
		var kind *json.UnmarshalTypeError
		if errors.As(err, &kind) && kind.Field != "" {
			return graphErrorf("graph: %s has the wrong type or a number out of range", kind.Field)
		}
		return graphErrorf("graph: unknown field or invalid value; check the graph schema")
	}
	s.hints = &hints
	return nil
}

// Bound lists before allocating the typed slices. encoding/json otherwise
// accepts nulls, duplicate keys and case-insensitive matches for struct fields.
func checkGraphValue(decoder *json.Decoder, field string, depth int) error {
	if depth > maxGraphDepth {
		return graphErrorf("graph: unexpected nesting")
	}
	token, err := decoder.Token()
	if err != nil || token == nil {
		return graphErrorf("graph: %s requires a non-null value", field)
	}
	switch token {
	case json.Delim('{'):
		if err = checkGraphObject(decoder, field, depth); err != nil {
			return err
		}
	case json.Delim('['):
		limit := graphListLimit(field)
		for i := 0; decoder.More(); i++ {
			if i >= limit {
				return graphErrorf("graph: %s allows at most %d entries", field, limit)
			}
			if err = checkGraphValue(decoder, field, depth+1); err != nil {
				return err
			}
		}
	case "":
		switch field {
		case "form", "format", "key", "name", "type":
			return graphErrorf("graph: %s must not be empty", field)
		}
		return nil
	default:
		return nil
	}
	if _, err = decoder.Token(); err != nil {
		return graphErrorf("graph: incomplete %s", field)
	}
	return nil
}

func graphListLimit(field string) int {
	switch field {
	case graphTypesKey:
		return maxGraphTypes
	case graphLensesKey:
		return maxGraphLenses
	case "relations":
		return maxGraphRelations
	case "when":
		return maxSelectors
	case "values":
		return maxSelectorValues
	case "chips":
		return maxGraphChips
	case "spine":
		return maxGraphSpine
	case "groupBy":
		return maxGraphGroups
	case "boundaries":
		return maxGraphBoundaries
	}
	return 0
}

func graphMember(field string) bool {
	switch field {
	case "type", "role", "first", "target", "provider", "field", "key", "op", "value",
		"tier", "fold", "atLeast", "form", "fact", "format", "attentionAbove",
		"id", "label", "keepTogether", "lanes", "direction", "dock", "stackAt",
		"by", "dimension", "name":
		return true
	}
	return graphListLimit(field) != 0
}

func checkGraphObject(decoder *json.Decoder, field string, depth int) error {
	seen := make(map[string]bool)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || !graphMember(key) {
			return graphErrorf("graph: unknown field in %s", field)
		}
		if seen[key] {
			return graphErrorf("graph: duplicate %s field in %s", key, field)
		}
		seen[key] = true
		if err = checkGraphValue(decoder, key, depth+1); err != nil {
			return err
		}
	}
	// These required members otherwise have valid zero values. In particular,
	// an omitted relationship filter must not silently become "all".
	switch field {
	case graphLensesKey:
		if !seen["lanes"] || !seen["fold"] || !seen["relations"] {
			return graphErrorf("graph.lenses: lanes, fold and relations are required")
		}
	case "fold":
		if !seen["atLeast"] && (!seen["dock"] || !seen["stackAt"]) {
			return graphErrorf("graph: fold requires atLeast on a type or dock and stackAt on a lens")
		}
	}
	return nil
}

func (h *GraphHints) validate(plugin string) ([]string, error) {
	if h == nil {
		return nil, nil
	}
	var warnings graphWarnings
	var budget GraphBudget
	if err := budget.Add(h); err != nil {
		return nil, err
	}
	for i := range h.Relations {
		if err := h.Relations[i].validate(plugin); err != nil {
			return nil, graphErrorf("graph.relations[%d]: %s", i, err.Error())
		}
	}
	facts := make(map[string]bool)
	for i := range h.Types {
		hint := &h.Types[i]
		if err := hint.validate(plugin, facts); err != nil {
			return nil, graphErrorf("graph.types[%d]: %s", i, err.Error())
		}
		warnings.clamp(graphTypesKey, i, "tier", hint.Tier, 0, maxGraphTier)
		if hint.Fold != nil {
			warnings.clamp(graphTypesKey, i, "fold.atLeast", &hint.Fold.AtLeast, minGraphFold, maxGraphFold)
		}
	}
	for i := range h.Lenses {
		lens := &h.Lenses[i]
		if err := lens.validate(); err != nil {
			return nil, graphErrorf("graph.lenses[%d]: %s", i, err.Error())
		}
		warnings.clamp(graphLensesKey, i, "fold.stackAt", &lens.Fold.StackAt, minGraphFold, maxGraphFold)
	}
	return warnings, nil
}

func (r *GraphRelationHint) validate(plugin string) error {
	typ := resourcev2.RelationshipType(r.Type)
	owner, _, _ := strings.Cut(r.Type, ".")
	switch {
	case typ.Core():
		return errors.New("a core relation cannot be overridden")
	case !typ.Valid() || owner != plugin:
		return errors.New("type must be this plugin's own <plugin>.<name> relation")
	case !graphRole(r.Role):
		return errors.New("role must be hierarchy, flow, placement or reference")
	case r.First != "source" && r.First != "target":
		return errors.New("first must be source or target")
	}
	return nil
}

func graphRole(role string) bool {
	switch role {
	case "hierarchy", "flow", "placement", "reference":
		return true
	}
	return false
}

func (t *GraphTypeHint) validate(plugin string, facts map[string]bool) error {
	if !resourceTarget(t.Target) {
		return errors.New("target must be a valid resource {provider, type}")
	}
	if err := t.validateWhen(plugin); err != nil {
		return err
	}
	if t.Form != "" && t.Form != "card" && t.Form != "dot" {
		return errors.New("form must be card or dot")
	}
	if t.GroupBy != nil && !factName(t.GroupBy.Fact) {
		return errors.New("groupBy.fact must be a recorded fact name")
	}
	if t.Tier == nil && t.Fold == nil && t.Form == "" && t.GroupBy == nil && len(t.Chips) == 0 {
		return errors.New("declare at least one of tier, fold, form, groupBy or chips")
	}
	for i := range t.Chips {
		if err := t.Chips[i].validate(); err != nil {
			return fmt.Errorf("chips[%d]: %w", i, err)
		}
		facts[t.Chips[i].Fact] = true
		if len(facts) > maxGraphFacts {
			return fmt.Errorf("at most %d distinct chip facts per pack", maxGraphFacts)
		}
	}
	return nil
}

func (t *GraphTypeHint) validateWhen(plugin string) error {
	if len(t.When) > maxSelectors {
		return fmt.Errorf("when allows at most %d selectors", maxSelectors)
	}
	permitted := t.Target.Provider == plugin
	for i := range t.When {
		sel := &t.When[i]
		if err := validateSelector(sel); err != nil {
			return fmt.Errorf("when[%d]: %w", i, err)
		}
		// Each pack operation requires the field to exist. Only the field
		// itself, never a key or value on another fact, can grant access.
		if suffix, ok := strings.CutPrefix(sel.Field, plugin+"."); ok && factName(sel.Field) && factName(suffix) {
			permitted = true
		}
	}
	if !permitted {
		return errors.New("a foreign target requires a when selector on a fact named <plugin>.<fact>")
	}
	return nil
}

func (c *GraphChipHint) validate() error {
	switch {
	case !factName(c.Fact):
		return errors.New("fact must be a recorded fact name")
	case c.Format != "" && c.Format != "duration" && !unit.Valid(unit.ID(c.Format)):
		return errors.New("format must be a registered unit or duration")
	case c.AttentionAbove != nil && (math.IsNaN(*c.AttentionAbove) || math.IsInf(*c.AttentionAbove, 0)):
		return errors.New("attentionAbove must be a finite number")
	}
	return nil
}

type graphWarnings []string

func (w *graphWarnings) clamp(section string, index int, field string, value *int, low, high int) {
	if value == nil || (*value >= low && *value <= high) {
		return
	}
	*value = min(high, max(low, *value))
	switch {
	case len(*w) < maxGraphWarnings:
		*w = append(*w, fmt.Sprintf("graph.%s[%d].%s clamped to %d; use an integer from %d to %d", section, index, field, *value, low, high))
	case len(*w) == maxGraphWarnings:
		*w = append(*w, "Additional graph hints were clamped; check the remaining tier and fold values.")
	}
}

// GraphBudget enforces the limits shared by one plugin's packs. Its zero value
// starts a new plugin. Chip fact names, unlike presets, are budgeted per pack.
type GraphBudget struct {
	relations map[string]bool
	lenses    map[string]bool
	types     int
	targets   map[visuals.Target]graphTargetBudget
	view      graphCost
	exact     map[visuals.Target]graphCost
}

type graphTargetBudget struct {
	chips   int
	grouped bool
}

// Add includes one parsed pack. An absent section or a rejected pack leaves
// the budget unchanged, so a failed pack cannot displace a later valid one.
func (b *GraphBudget) Add(h *GraphHints) error {
	if h == nil {
		return nil
	}
	switch {
	case len(b.relations)+len(h.Relations) > maxGraphRelations:
		return graphErrorf("graph.relations: at most %d relations per plugin", maxGraphRelations)
	case len(b.lenses)+len(h.Lenses) > maxGraphLenses:
		return graphErrorf("graph.lenses: at most %d lenses per plugin", maxGraphLenses)
	case b.types+len(h.Types) > maxGraphTypes:
		return graphErrorf("graph.types: at most %d declarations per plugin", maxGraphTypes)
	}
	pending := GraphBudget{
		relations: make(map[string]bool, len(h.Relations)), lenses: make(map[string]bool, len(h.Lenses)),
		types: len(h.Types), targets: make(map[visuals.Target]graphTargetBudget),
		view: b.view, exact: make(map[visuals.Target]graphCost),
	}
	for i := range h.Relations {
		typ := h.Relations[i].Type
		if b.relations[typ] || pending.relations[typ] {
			return graphErrorf("graph.relations[%d]: duplicate relation type", i)
		}
		pending.relations[typ] = true
	}
	for i := range h.Lenses {
		id := h.Lenses[i].ID
		if b.lenses[id] || pending.lenses[id] {
			return graphErrorf("graph.lenses[%d]: duplicate lens id", i)
		}
		pending.lenses[id] = true
	}
	if err := b.checkTargets(h.Types, pending.targets); err != nil {
		return err
	}
	if err := b.checkView(h, &pending); err != nil {
		return err
	}
	if b.relations == nil {
		*b = pending
		return nil
	}
	maps.Copy(b.relations, pending.relations)
	maps.Copy(b.lenses, pending.lenses)
	maps.Copy(b.targets, pending.targets)
	maps.Copy(b.exact, pending.exact)
	b.types += pending.types
	b.view = pending.view
	return nil
}

func (b *GraphBudget) checkTargets(types []GraphTypeHint, pending map[visuals.Target]graphTargetBudget) error {
	for i := range types {
		hint := &types[i]
		if len(hint.Chips) == 0 && hint.GroupBy == nil {
			continue
		}
		used, ok := pending[hint.Target]
		if !ok {
			used = b.targets[hint.Target]
		}
		used.chips += len(hint.Chips)
		if used.chips > maxGraphChips {
			return graphErrorf("graph.types[%d]: at most %d chips per type", i, maxGraphChips)
		}
		if used.grouped && hint.GroupBy != nil {
			return graphErrorf("graph.types[%d]: only one groupBy per type", i)
		}
		used.grouped = used.grouped || hint.GroupBy != nil
		pending[hint.Target] = used
	}
	return nil
}

// graphCost is what hints add to one type's style.
type graphCost struct{ declarations, bytes int }

func (c *graphCost) add(declarations int, hints any) {
	if declarations == 0 {
		return
	}
	c.declarations += declarations
	raw, err := json.Marshal(hints)
	if err != nil {
		c.bytes += maxGraphViewBytes + 1 // hints that cannot be sent are over any cap
		return
	}
	c.bytes += len(raw)
}

func (c graphCost) plus(other graphCost) graphCost {
	return graphCost{declarations: c.declarations + other.declarations, bytes: c.bytes + other.bytes}
}

func (c graphCost) over() bool {
	return c.declarations > maxGraphViewDeclarations || c.bytes > maxGraphViewBytes
}

// wildcardTarget reports a pattern that matches more than one type (see matchesPattern).
func wildcardTarget(pattern string) bool {
	return pattern == "*" || strings.HasSuffix(pattern, "/*")
}

// checkView bounds what one type's style carries. Relations, lenses and wildcard hints are in the style of every type
// they match, so they share one budget; any other hint is in the style of the one type it names, on top of that.
// Sums that include earlier packs of the plugin are left in pending.
func (b *GraphBudget) checkView(h *GraphHints, pending *GraphBudget) error {
	view := b.view
	view.add(len(h.Relations), h.Relations)
	view.add(len(h.Lenses), h.Lenses)
	for i := range h.Types {
		hint := &h.Types[i]
		if wildcardTarget(hint.Target.Type) {
			view.add(1, hint)
			continue
		}
		cost, ok := pending.exact[hint.Target]
		if !ok {
			cost = b.exact[hint.Target]
		}
		cost.add(1, hint)
		pending.exact[hint.Target] = cost
	}
	pending.view = view
	if view.over() {
		return graphErrorf("graph: at most %d declarations and %d bytes of relations, lenses and wildcard type hints per plugin, because the style of every type carries them", maxGraphViewDeclarations, maxGraphViewBytes)
	}
	for target, cost := range pending.exact {
		if view.plus(cost).over() {
			return graphErrorf("graph.types: at most %d declarations and %d bytes of hints in the style of the type %q", maxGraphViewDeclarations, maxGraphViewBytes, target.Type)
		}
	}
	return nil
}
