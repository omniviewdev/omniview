package derived

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// Compiled-rule bounds (ported from the runtime compiler, widened for "*" and
// glob targets): rules per target bucket and unanchored rules per bucket.
const (
	maxBucketRules = 1024
	maxBroadRules  = 16
)

type tier uint8

const (
	tierUser tier = iota + 1
	tierPack
)

// specificity orders type targets: exact, then "<prefix>/*", then "*".
type specificity uint8

const (
	specExact specificity = iota
	specGlob
	specAny
)

// assetRef is a stored image a style draws.
type assetRef struct {
	id   string
	url  string
	mode visuals.Mode
}

// crule is a compiled rule. Rules that did not change keep their object across
// recompiles, so picks compare by pointer.
type crule struct {
	id        string
	order     int64
	spec      specificity
	tier      tier
	propagate bool
	icon      string
	asset     *assetRef
	tone      visuals.Tone
	identity  string
	preds     []pred
	source    *visuals.Rule
	pack      string
	sig       string
	// stamp marks a rule visited in one match pass (engine lock held).
	stamp uint64
	// byChartName: the rule goes by nothing but the name of a chart, which proves nothing (logoOf).
	byChartName bool
}

func (r *crule) hasIcon() bool { return r.icon != "" || r.asset != nil }

// precedes orders rules within one precedence tier: specificity, order, id.
func precedes(a, b *crule) bool {
	if a.spec != b.spec {
		return a.spec < b.spec
	}
	if a.order != b.order {
		return a.order < b.order
	}
	return a.id < b.id
}

// facts is anything rules read: an entity, a part, a link, a connection.
type facts interface {
	Lookup(name string) (Value, bool)
}

// fieldRef names what a selector reads: a fact, or one key of a stringMap fact.
type fieldRef struct {
	field string
	key   string
	keyed bool
}

func (r fieldRef) read(source facts) (Value, bool) {
	value, ok := source.Lookup(r.field)
	if !ok || !r.keyed {
		return value, ok
	}
	if value.kind != valueStringMap {
		return absent()
	}
	item, ok := value.dict[r.key]
	return stringValue(item), ok
}

type pred struct {
	ref    fieldRef
	op     visuals.Op
	values []visuals.Scalar
}

func (p *pred) test(source facts) bool {
	value, ok := p.ref.read(source)
	if !ok {
		return false
	}
	if p.op == visuals.OpPresent {
		return true
	}
	switch value.kind {
	case valueStrings:
		for _, item := range value.list {
			if slices.Contains(p.values, visuals.StringScalar(item)) {
				return true
			}
		}
	case valueString, valueBool, valueNumber:
		return slices.Contains(p.values, scalarOf(value))
	case valueStringMap:
	}
	return false
}

func scalarOf(value Value) visuals.Scalar {
	switch value.kind {
	case valueString:
		return visuals.StringScalar(value.text)
	case valueBool:
		return visuals.BoolScalar(value.num != 0)
	case valueNumber:
		return visuals.NumberScalar(value.num)
	case valueStrings, valueStringMap:
	}
	var unset visuals.Scalar
	return unset
}

func (r *crule) test(source facts) bool {
	for i := range r.preds {
		if !r.preds[i].test(source) {
			return false
		}
	}
	return true
}

type anchor struct {
	ref    fieldRef
	values map[visuals.Scalar][]*crule
}

// bucket holds the rules of one target pattern and part category. Rules with an
// eq/in selector are indexed by its values (the selector with fewest values);
// the rest are tested for every entity.
type bucket struct {
	broad   []*crule
	anchors []*anchor
	rules   []*crule
}

// match visits every rule of b whose selectors all hold for source, once.
func (b *bucket) match(source facts, pass uint64, visit *classifier) {
	for _, rule := range b.broad {
		if rule.stamp != pass {
			rule.stamp = pass
			if rule.test(source) {
				visit.consider(rule)
			}
		}
	}
	for _, index := range b.anchors {
		value, ok := index.ref.read(source)
		if !ok {
			continue
		}
		switch value.kind {
		case valueStrings:
			for _, item := range value.list {
				b.visit(index.values[visuals.StringScalar(item)], source, pass, visit)
			}
		case valueString, valueBool, valueNumber:
			b.visit(index.values[scalarOf(value)], source, pass, visit)
		case valueStringMap:
		}
	}
}

func (b *bucket) visit(rules []*crule, source facts, pass uint64, visit *classifier) {
	for _, rule := range rules {
		if rule.stamp != pass {
			rule.stamp = pass
			if rule.test(source) {
				visit.consider(rule)
			}
		}
	}
}

type bucketKey struct {
	provider string
	pattern  string // exact type, glob prefix ending in "/", or "" for any type
	part     string
}

// ruleset is one tier's compiled rules.
type ruleset struct {
	exact   map[bucketKey]*bucket
	globs   map[bucketKey]*bucket
	any     map[bucketKey]*bucket
	conns   map[string]*bucket
	folders map[string]*bucket
	rules   map[string]*crule
}

func newRuleset() *ruleset {
	return &ruleset{exact: map[bucketKey]*bucket{}, globs: map[bucketKey]*bucket{}, any: map[bucketKey]*bucket{},
		conns: map[string]*bucket{}, folders: map[string]*bucket{}, rules: map[string]*crule{}}
}

// compiledRule is the input of compileRules: a validated rule, its pack and its
// resolved asset.
type compiledRule struct {
	rule  *visuals.Rule
	pack  string
	asset *assetRef
}

// compileRules compiles enabled rules into one tier, reusing unchanged rules of
// previous. A rule its bucket has no room for is skipped and reported.
func compileRules(inputs []compiledRule, level tier, previous *ruleset) (*ruleset, []compileIssue) {
	out := newRuleset()
	var issues []compileIssue
	for _, input := range inputs {
		rule := input.rule
		if !rule.IsEnabled() {
			continue
		}
		compiled := buildRule(input, level)
		if old := previous.rule(compiled.id); old != nil && old.sig == compiled.sig {
			compiled = old
		}
		if full := bucketOf(out, rule).add(compiled); full != "" {
			issues = append(issues, compileIssue{pack: input.pack, id: rule.ID, message: full})
			continue
		}
		out.rules[compiled.id] = compiled
	}
	return out, issues
}

// add indexes rule by its eq or in selector with fewest values; a rule with
// none is tested for every entity. A bucket with no room for it says why.
func (b *bucket) add(rule *crule) string {
	if len(b.rules) >= maxBucketRules {
		return fmt.Sprintf("Its target already has %d rules.", maxBucketRules)
	}
	var best *pred
	for i := range rule.preds {
		p := &rule.preds[i]
		if p.op != visuals.OpPresent && (best == nil || len(p.values) < len(best.values)) {
			best = p
		}
	}
	if best == nil {
		if len(b.broad) >= maxBroadRules {
			return fmt.Sprintf("Its target already has %d rules without an eq or in condition.", maxBroadRules)
		}
		b.broad = append(b.broad, rule)
	} else {
		index := b.anchorFor(best)
		for _, value := range best.values {
			index.values[value] = append(index.values[value], rule)
		}
	}
	b.rules = append(b.rules, rule)
	return ""
}

type compileIssue struct {
	pack    string
	id      string
	message string
}

func (s *ruleset) rule(id string) *crule {
	if s == nil {
		return nil
	}
	return s.rules[id]
}

func (b *bucket) anchorFor(p *pred) *anchor {
	for _, index := range b.anchors {
		if index.ref == p.ref {
			return index
		}
	}
	index := &anchor{ref: p.ref, values: map[visuals.Scalar][]*crule{}}
	b.anchors = append(b.anchors, index)
	return index
}

func bucketOf(set *ruleset, rule *visuals.Rule) *bucket {
	var table map[bucketKey]*bucket
	var key bucketKey
	switch {
	case rule.Target.Connection != nil:
		return bucketIn(set.conns, rule.Target.Connection.Plugin)
	case rule.Target.Folder != nil:
		return bucketIn(set.folders, rule.Target.Folder.Plugin)
	case rule.Target.Type == "*":
		table, key = set.any, bucketKey{provider: rule.Target.Provider, pattern: "", part: rule.Part}
	case strings.HasSuffix(rule.Target.Type, "/*"):
		table, key = set.globs, bucketKey{provider: rule.Target.Provider, pattern: strings.TrimSuffix(rule.Target.Type, "*"), part: rule.Part}
	default:
		table, key = set.exact, bucketKey{provider: rule.Target.Provider, pattern: rule.Target.Type, part: rule.Part}
	}
	target := table[key]
	if target == nil {
		target = new(bucket)
		table[key] = target
	}
	return target
}

func bucketIn(table map[string]*bucket, plugin string) *bucket {
	target := table[plugin]
	if target == nil {
		target = new(bucket)
		table[plugin] = target
	}
	return target
}

func specOf(pattern string) specificity {
	switch {
	case pattern == "*":
		return specAny
	case strings.HasSuffix(pattern, "/*"):
		return specGlob
	}
	return specExact
}

// buildRule compiles one rule. A pack rule propagates only with an identity
// (unless propagate is false); a user rule only when propagate is true.
func buildRule(input compiledRule, level tier) *crule {
	rule := input.rule
	spec := specExact
	if rule.Target.Connection == nil && rule.Target.Folder == nil {
		spec = specOf(rule.Target.Type)
	}
	propagate := rule.Style.Identity != "" && (rule.Propagate == nil || *rule.Propagate)
	if level == tierUser {
		propagate = rule.Propagate != nil && *rule.Propagate
	}
	preds := make([]pred, len(rule.When))
	for i := range rule.When {
		preds[i] = predOf(&rule.When[i])
	}
	out := &crule{id: rule.ID, order: rule.Order, spec: spec, tier: level, propagate: propagate, icon: rule.Style.Icon, asset: input.asset,
		tone: rule.Style.Tone, identity: rule.Style.Identity, preds: preds, source: rule, pack: input.pack, sig: "", stamp: 0,
		byChartName: level == tierPack && len(preds) != 0 && !slices.ContainsFunc(preds, func(p pred) bool { return p.ref.field != chartFact })}
	out.sig = signature(out)
	return out
}

// predOf compiles one selector; the values of in are kept once each.
func predOf(selector *visuals.Selector) pred {
	var values []visuals.Scalar
	switch selector.Op {
	case visuals.OpEq:
		values = []visuals.Scalar{*selector.Value}
	case visuals.OpIn:
		for _, value := range selector.Values {
			if !slices.Contains(values, value) {
				values = append(values, value)
			}
		}
	case visuals.OpPresent:
		// Presence compares no value.
	}
	return pred{ref: fieldRef{field: selector.Field, key: selector.Key, keyed: selector.Key != ""}, op: selector.Op, values: values}
}

// signature is every compiled property that decides a match or a style.
func signature(rule *crule) string {
	var b strings.Builder
	b.WriteString(strconv.FormatInt(rule.order, 10))
	b.WriteByte(0)
	b.WriteString(strconv.FormatBool(rule.propagate))
	for _, part := range []string{rule.icon, string(rule.tone), rule.identity, rule.source.Part, rule.source.Target.Provider, rule.source.Target.Type} {
		b.WriteByte(0)
		b.WriteString(part)
	}
	b.WriteByte(0)
	if rule.asset != nil {
		b.WriteString(rule.asset.id)
		b.WriteString(string(rule.asset.mode))
	} else if rule.source.Style.Asset != "" {
		b.WriteString("missing:" + rule.source.Style.Asset)
	}
	if t := rule.source.Target.Connection; t != nil {
		b.WriteString("\x00conn:" + t.Plugin)
	}
	if t := rule.source.Target.Folder; t != nil {
		b.WriteString("\x00folder:" + t.Plugin)
	}
	for _, p := range rule.preds {
		b.WriteByte(1)
		b.WriteString(p.ref.field)
		b.WriteByte(0)
		b.WriteString(p.ref.key)
		b.WriteByte(0)
		b.WriteString(string(p.op))
		for _, value := range p.values {
			b.WriteByte(0)
			b.WriteByte(byte(value.Kind()))
			b.WriteString(value.Text())
			b.WriteString(strconv.FormatFloat(value.Number(), 'g', -1, 64))
		}
	}
	return b.String()
}

type typeKey struct {
	provider string
	typ      string
	part     string
}

// typeRules are the buckets of both tiers whose targets match one type and part
// category, and the facts their rules read.
type typeRules struct {
	user   []*bucket
	pack   []*bucket
	fields []fieldRef
}

func bucketsFor(set *ruleset, key typeKey) []*bucket {
	var out []*bucket
	if b := set.exact[bucketKey{provider: key.provider, pattern: key.typ, part: key.part}]; b != nil {
		out = append(out, b)
	}
	for i := range len(key.typ) {
		if key.typ[i] == '/' {
			if b := set.globs[bucketKey{provider: key.provider, pattern: key.typ[:i+1], part: key.part}]; b != nil {
				out = append(out, b)
			}
		}
	}
	if b := set.any[bucketKey{provider: key.provider, pattern: "", part: key.part}]; b != nil {
		out = append(out, b)
	}
	return out
}

func newTypeRules(user, pack *ruleset, key typeKey) *typeRules {
	users, packs := bucketsFor(user, key), bucketsFor(pack, key)
	return &typeRules{user: users, pack: packs, fields: fieldsOf(packs, fieldsOf(users, nil))}
}

func fieldsOf(buckets []*bucket, fields []fieldRef) []fieldRef {
	for _, b := range buckets {
		for _, rule := range b.rules {
			for _, p := range rule.preds {
				if !slices.Contains(fields, p.ref) {
					fields = append(fields, p.ref)
				}
			}
		}
	}
	return fields
}

// matchesPattern reports whether a rule target pattern covers a type.
func matchesPattern(pattern, typ string) bool {
	switch {
	case pattern == "*":
		return true
	case strings.HasSuffix(pattern, "/*"):
		return strings.HasPrefix(typ, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == typ
}
