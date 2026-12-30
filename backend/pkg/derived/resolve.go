package derived

// Precedence, per property (icon, tone and identity resolve independently):
//
//	user rule → user rule inherited from a controller ancestor (propagate) →
//	pack rule → pack rule inherited from a controller ancestor →
//	release membership → type default → the caller's fallback
//
// A connection has two tiers more: what a person chose for it stands over the
// user rules, and the letters and hue that the host gave it are its default (wear).
//
// The logo that an entity's own chart brings stands between the packs' rules
// and release membership for its icon, and before a pack's rule that goes by
// the chart's name alone (logoOf).
//
// This is the runtime resolver's semantics (resourceVisuals/resolve.ts) moved
// to the host, with type defaults added below release membership.

import "github.com/omniviewdev/plugin-sdk/pkg/visuals"

// pick is the rule that supplies one property and the entity it matched.
type pick struct {
	rule   *crule
	origin *entity
}

func (p pick) set() bool { return p.rule != nil }

type picks struct {
	icon     pick
	tone     pick
	identity pick
}

func (p *picks) empty() bool { return !p.icon.set() && !p.tone.set() && !p.identity.set() }

// classified is one tier's matches for one entity: what it shows (direct) and
// what it hands to the entities it controls (propagated).
type classified struct {
	direct     picks
	propagated picks
}

func directOf(c *classified) picks {
	if c == nil {
		var none picks
		return none
	}
	return c.direct
}

func propagatedOf(c *classified) picks {
	if c == nil {
		var none picks
		return none
	}
	return c.propagated
}

// classifier accumulates one classification. Ties go to precedes.
type classifier struct {
	origin     *entity
	direct     picks
	propagated picks
	// matched collects every matching rule when a preview asks for them.
	matched *[]*crule
}

// newClassifier classifies for origin; matched, when not nil, collects every
// matching rule.
func newClassifier(origin *entity, matched *[]*crule) classifier {
	var none picks
	return classifier{origin: origin, direct: none, propagated: none, matched: matched}
}

func (c *classifier) consider(rule *crule) {
	if c.matched != nil {
		*c.matched = append(*c.matched, rule)
	}
	c.add(&c.direct, rule)
	if rule.propagate {
		c.add(&c.propagated, rule)
	}
}

func (c *classifier) add(draft *picks, rule *crule) {
	value := pick{rule: rule, origin: c.origin}
	if rule.hasIcon() && (!draft.icon.set() || precedes(rule, draft.icon.rule)) {
		draft.icon = value
	}
	if rule.tone != "" && (!draft.tone.set() || precedes(rule, draft.tone.rule)) {
		draft.tone = value
	}
	if rule.identity != "" && (!draft.identity.set() || precedes(rule, draft.identity.rule)) {
		draft.identity = value
	}
}

// result keeps held when the classification did not change.
func (c *classifier) result(held *classified) *classified {
	if c.direct.empty() {
		return nil
	}
	if held != nil && held.direct == c.direct && held.propagated == c.propagated {
		return held
	}
	return &classified{direct: c.direct, propagated: c.propagated}
}

// inherited is what an entity hands to the entities it controls. An entity that
// adds nothing hands on its parent's value itself.
type inherited struct {
	user    picks
	pack    picks
	release *releaseLayer
}

func (i *inherited) parts() (picks, picks, *releaseLayer) {
	if i == nil {
		var none picks
		return none, none, nil
	}
	return i.user, i.pack, i.release
}

func best(primary, secondary picks) picks {
	if primary.empty() || primary == secondary {
		return secondary
	}
	if secondary.empty() {
		return primary
	}
	return picks{icon: choose(primary.icon, secondary.icon), tone: choose(primary.tone, secondary.tone),
		identity: choose(primary.identity, secondary.identity)}
}

func choose(a, b pick) pick {
	if b.set() && (!a.set() || precedes(b.rule, a.rule)) {
		return b
	}
	return a
}

// inheritedFrom combines an entity's propagated picks and release membership
// with its parent's. It returns parent when the entity adds nothing and held
// when nothing changed, so an unchanged lineage allocates nothing.
func inheritedFrom(user, pack *classified, release *releaseLayer, parent, held *inherited) *inherited {
	parentUser, parentPack, parentRelease := parent.parts()
	nextUser := best(propagatedOf(user), parentUser)
	nextPack := best(propagatedOf(pack), parentPack)
	nextRelease := release
	if nextRelease == nil {
		nextRelease = parentRelease
	}
	if nextUser == parentUser && nextPack == parentPack && nextRelease == parentRelease {
		return parent
	}
	if held != nil && held.user == nextUser && held.pack == nextPack && held.release == nextRelease {
		return held
	}
	return &inherited{user: nextUser, pack: nextPack, release: nextRelease}
}

func sameInherited(a, b *inherited) bool {
	if a == b {
		return true
	}
	au, ap, ar := a.parts()
	bu, bp, br := b.parts()
	return au == bu && ap == bp && ar == br
}

// releaseLayer is the release-membership tier of one member: the supplying
// chart's style over the release's own (identity only from the supplying chart
// unless it is the release's chart). blockedLayer is unknown provenance: it
// supplies nothing yet still hides an ancestor's release.
type releaseLayer struct {
	glyph    string
	asset    *assetRef
	tone     visuals.Tone
	identity string
	release  *entity
	// The rules that supplied each property (nil: the chart's name or artwork).
	iconRule, toneRule, identityRule *crule
}

//nolint:gochecknoglobals // One shared layer that is never written: inherited tiers compare layers by address.
var blockedLayer = new(releaseLayer)

func (l *releaseLayer) hasIcon() bool { return l != nil && (l.glyph != "" || l.asset != nil) }

// layerStyle is one side (supplying chart or release) of a release layer.
type layerStyle struct {
	glyph    string
	asset    *assetRef
	tone     visuals.Tone
	identity string

	iconRule, toneRule, identityRule *crule
}

// fromPicks takes user picks over pack picks, per property.
func fromPicks(user, pack picks) layerStyle {
	var out layerStyle
	if icon := firstPick(user.icon, pack.icon); icon.set() {
		out.glyph, out.asset, out.iconRule = icon.rule.icon, icon.rule.asset, icon.rule
	}
	if tone := firstPick(user.tone, pack.tone); tone.set() {
		out.tone, out.toneRule = tone.rule.tone, tone.rule
	}
	if identity := firstPick(user.identity, pack.identity); identity.set() {
		out.identity, out.identityRule = identity.rule.identity, identity.rule
	}
	return out
}

func firstPick(values ...pick) pick {
	for _, value := range values {
		if value.set() {
			return value
		}
	}
	var none pick
	return none
}

// resolved is one entity's style after precedence, with the rule (or layer)
// behind each property for previews.
type resolved struct {
	glyph    string
	asset    *assetRef
	tone     visuals.Tone
	identity string
	// Only a connection has letters (NamedLook).
	letters string
	// Nobody chose anything of the connection, and no rule says anything of it.
	auto bool
	// Only a type binding carries graph advice, never an entity or its parts.
	graph *visuals.GraphHints
	// above reports a property set by a tier above the type default.
	above bool

	icon, toneFrom, identityFrom pick
}

func resolveEntity(user, pack *classified, logo *assetRef, release *releaseLayer, parent *inherited, defaults *typeDefault) resolved {
	parentUser, parentPack, parentRelease := parent.parts()
	chart := release
	if chart == nil {
		chart = parentRelease
	}
	ownUser, ownPack := directOf(user), directOf(pack)
	var out resolved
	if logo != nil {
		out.asset, out.above = logo, true
	} else if icon := iconOf(user, pack, parent); icon.set() {
		out.glyph, out.asset, out.icon, out.above = icon.rule.icon, icon.rule.asset, icon, true
	} else if chart.hasIcon() {
		out.glyph, out.asset, out.above = chart.glyph, chart.asset, true
		out.icon = pick{rule: chart.iconRule, origin: chart.release}
	} else if defaults != nil {
		out.glyph, out.asset = defaults.glyph, defaults.asset
	}
	if tone := firstPick(ownUser.tone, parentUser.tone, ownPack.tone, parentPack.tone); tone.set() {
		out.tone, out.toneFrom, out.above = tone.rule.tone, tone, true
	} else if chart != nil && chart.tone != "" {
		out.tone, out.above = chart.tone, true
		out.toneFrom = pick{rule: chart.toneRule, origin: chart.release}
	} else if defaults != nil {
		out.tone = defaults.tone
	}
	if identity := firstPick(ownUser.identity, parentUser.identity, ownPack.identity, parentPack.identity); identity.set() {
		out.identity, out.identityFrom, out.above = identity.rule.identity, identity, true
	} else if chart != nil && chart.identity != "" {
		out.identity, out.above = chart.identity, true
		out.identityFrom = pick{rule: chart.identityRule, origin: chart.release}
	} else if defaults != nil {
		out.identity = defaults.identity
	}
	return out
}

// iconOf is the rule that gives an entity its icon, its own or a controller's.
func iconOf(user, pack *classified, parent *inherited) pick {
	parentUser, parentPack, _ := parent.parts()
	return firstPick(directOf(user).icon, parentUser.icon, directOf(pack).icon, parentPack.icon)
}

// yields reports whether a rule's icon gives way to the logo that the chart itself brings; so does no rule at all.
func yields(rule *crule) bool { return rule == nil || rule.byChartName }

// resolveDirect is the style of something without lineage or type defaults:
// a part, a connection, a folder.
func resolveDirect(user, pack *classified) resolved {
	style := fromPicks(directOf(user), directOf(pack))
	var out resolved
	out.glyph, out.asset, out.tone, out.identity = style.glyph, style.asset, style.tone, style.identity
	out.above = style.glyph != "" || style.asset != nil || style.tone != "" || style.identity != ""
	return out
}

// typeDefault is the merged pack type style of one type, per property by
// specificity, then pack id, then declaration order.
type typeDefault struct {
	glyph    string
	asset    *assetRef
	tone     visuals.Tone
	identity string
}

func (d *typeDefault) empty() bool {
	return d == nil || (d.glyph == "" && d.asset == nil && d.tone == "" && d.identity == "")
}
