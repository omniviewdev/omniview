package resource

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The rules that join keys into links are decided here, from two sources and from nothing else: the declarations of the plugins whose catalogs the host has admitted, and the kinds of the keys that the
// connections the person records hold from their plugins' own configuration. The first is in force while a connection is planned, which is while it is connected, for a catalog is sent then. The second is in
// force while the plugin lists the connections, closed or not, for a plugin lists its configuration without connecting: the rules that a closed connection's keys need must not leave with the session, for a rule
// that goes takes its links with it at every instant, those of the past as much as those of now. The set is sent to the history when it changes. A rule says which keys make a link, how sure the link is and which
// way it reads; the history joins the keys it holds when a read asks, with the rules in force, and writes no link (see [graphhistory.KeyLinkRule]). A plugin never writes a rule: it declares keys, and the
// host derives from them what the seam can say.
//
//   - A reference rule for each kind and relationship that a type of a plugin refers to: a resource that refers to a value links to the resources that hold it, as a relationship that it declared. It reads
//     as the relationship of the vocabulary does (its holder is the resource that refers, except for the relations that are held by the other end), and a relation of a plugin's own reads forward.
//   - A holders rule for each exclusive kind that more than one type holds, and for each that a connection holds, for connections are many: two resources that hold one value of it are one thing seen from
//     two places. The kinds that the holders of it also hold, of exclusive kinds, are the ones two holders are compared on, so that two that disagree are marked.
//   - The pair rules that the SDK names ([link.PairRules]), for a pair of kinds that one resource holds both of: a pair joins two resources only where both kinds match, and no plugin can ask for a pair
//     over a kind that none of its own types holds.
//
// A rule joins through a kind that the plugins that cause it declare. A plugin declares the kinds of its own namespace and the core kinds, and no other (the SDK and [graphextract.AdmitKeys] refuse the
// rest when a catalog is admitted), and a kind that a plugin adds is its own: no other plugin can name it, so a rule over it joins that plugin's resources only. A kind that two catalogs declare with another
// cardinality is a kind that none of the rules uses, so that the set stays one the history can hold.

// maxKeyReferenceRulesPerPlugin is the most reference rules one plugin adds: the history holds at most [graphhistory.MaxKeyLinkRules] in force, so that a plugin that names many kinds under many relations
// cannot fill them and leave every other plugin none. The first by name stay.
const maxKeyReferenceRulesPerPlugin = 32

// keyRuleSense is the sense of the link that a reference under a relationship makes: that of the relationship in the vocabulary, as its holder reads it, and forward for a relation of a plugin's own, which
// is held by the end that refers to it.
func keyRuleSense(relationship string) graphhistory.Sense {
	holder, core := resourcev2.RelationshipType(relationship).HolderDirection()
	if !core {
		return graphhistory.SenseForward
	}
	return graphextract.SenseOf(holder)
}

// keyRulesOf derives the rules from the contributions of the catalogs, sorted: the rules over core kinds first, by name, then the ones over kinds that a plugin adds. It returns how many rules it left out for
// want of room.
func keyRulesOf(contributions []keyContribution) ([]graphhistory.KeyLinkRule, int) {
	kinds, refused := mergedKeyKinds(contributions)
	byPlugin := make(map[string][]keyContribution)
	for _, contribution := range contributions {
		byPlugin[contribution.plugin] = append(byPlugin[contribution.plugin], contribution)
	}
	rules := make(map[string]graphhistory.KeyLinkRule)
	for _, plugin := range slices.Sorted(maps.Keys(byPlugin)) {
		var references []keyReference
		for _, contribution := range byPlugin[plugin] {
			references = append(references, contribution.references...)
		}
		slices.SortFunc(references, func(a, b keyReference) int {
			return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.relationship, b.relationship))
		})
		references = slices.Compact(references)
		for _, reference := range references[:min(len(references), maxKeyReferenceRulesPerPlugin)] {
			if _, usable := kinds[reference.kind]; !usable || refused[reference.kind] {
				continue
			}
			rule := graphhistory.KeyLinkRule{
				Name: reference.relationship + " " + reference.kind, Join: graphhistory.JoinReference, Kind: reference.kind, With: "", Agree: nil,
				Relationship: reference.relationship, Sense: keyRuleSense(reference.relationship), Strength: graphhistory.KeyStrength(kinds[reference.kind].strength),
			}
			rules[rule.Name] = rule
		}
	}
	holders := keyHoldersOf(contributions, kinds, refused)
	for _, kind := range slices.Sorted(maps.Keys(holders)) {
		held := holders[kind]
		if !held.connection && len(held.holders) < 2 {
			continue
		}
		rule := graphhistory.KeyLinkRule{
			Name: "same " + kind, Join: graphhistory.JoinHolders, Kind: kind, With: "", Agree: slices.Sorted(maps.Keys(held.agree))[:min(len(held.agree), graphhistory.MaxKeyKinds)],
			Relationship: link.RelationshipSameResource, Sense: graphhistory.SenseSymmetric, Strength: graphhistory.KeyStrength(kinds[kind].strength),
		}
		rules[rule.Name] = rule
	}
	for _, pair := range link.PairRules() {
		if !keyHeldTogether(contributions, pair.Kind, pair.With) || refused[pair.Kind] || refused[pair.With] {
			continue
		}
		rule := graphhistory.KeyLinkRule{
			Name: "same " + pair.Kind + " with " + pair.With, Join: graphhistory.JoinPair, Kind: pair.Kind, With: pair.With, Agree: nil,
			Relationship: pair.Relationship, Sense: graphhistory.SenseSymmetric, Strength: graphhistory.KeyStrength(pair.Strength),
		}
		rules[rule.Name] = rule
	}
	ordered := slices.SortedFunc(maps.Values(rules), func(a, b graphhistory.KeyLinkRule) int {
		return cmp.Or(cmp.Compare(keyRuleRank(a), keyRuleRank(b)), cmp.Compare(a.Name, b.Name))
	})
	cut := max(len(ordered)-graphhistory.MaxKeyLinkRules, 0)
	return ordered[:len(ordered)-cut], cut
}

// keyRuleRank orders the rules over core kinds before the rules over a kind that a plugin adds.
func keyRuleRank(rule graphhistory.KeyLinkRule) int {
	for _, kind := range []string{rule.Kind, rule.With} {
		if _, core := link.Core().Lookup(kind); kind != "" && !core {
			return 1
		}
	}
	return 0
}

// mergedKeyKinds says what each kind is to the rules, from the catalogs that name it: a kind that the catalogs declare with another cardinality is refused, and one with another strength is weak, which is
// the least a link of it claims.
func mergedKeyKinds(contributions []keyContribution) (map[string]keyKind, map[string]bool) {
	kinds, refused := make(map[string]keyKind), make(map[string]bool)
	for _, contribution := range contributions {
		for _, kind := range contribution.kinds {
			held, seen := kinds[kind.name]
			switch {
			case !seen:
				kinds[kind.name] = kind
			case held.cardinality != kind.cardinality:
				refused[kind.name] = true
			case held.strength != kind.strength:
				held.strength = link.Weak
				kinds[kind.name] = held
			}
		}
	}
	return kinds, refused
}

// keyHeld is who holds the values of an exclusive kind, and what else they hold that two of them are compared on.
type keyHeld struct {
	holders    map[string]struct{}
	connection bool
	agree      map[string]struct{}
}

// keyHoldersOf lists, for each exclusive kind that some type or connection holds, who holds it and the other exclusive kinds those holders hold.
func keyHoldersOf(contributions []keyContribution, kinds map[string]keyKind, refused map[string]bool) map[string]*keyHeld {
	held := make(map[string]*keyHeld)
	exclusive := func(kind string) bool {
		known, found := kinds[kind]
		return found && known.cardinality == link.Exclusive && !refused[kind]
	}
	for _, contribution := range contributions {
		for _, holder := range contribution.holders {
			for _, kind := range holder.kinds {
				if exclusive(kind) {
					held[kind] = keyHeldBy(held[kind], holder, kind, exclusive)
				}
			}
		}
	}
	return held
}

// keyHeldBy adds a holder of a kind to what is known of who holds it: the entry of the kind, which is made when there is none, and the other exclusive kinds that the holder holds.
func keyHeldBy(entry *keyHeld, holder keyHolder, kind string, exclusive func(kind string) bool) *keyHeld {
	if entry == nil {
		entry = &keyHeld{holders: make(map[string]struct{}), connection: false, agree: make(map[string]struct{})}
	}
	entry.holders[holder.name] = struct{}{}
	entry.connection = entry.connection || holder.connection
	for _, other := range holder.kinds {
		if other != kind && exclusive(other) {
			entry.agree[other] = struct{}{}
		}
	}
	return entry
}

// keyHeldTogether says whether one type or one connection holds both kinds.
func keyHeldTogether(contributions []keyContribution, kind, with string) bool {
	for _, contribution := range contributions {
		for _, holder := range contribution.holders {
			if slices.Contains(holder.kinds, kind) && slices.Contains(holder.kinds, with) {
				return true
			}
		}
	}
	return false
}

// graphKeyCatalog is the key catalog the host admitted: what the catalogs of the connections it follows declare of keys, what the connections it records hold of keys from their plugins' own configuration, and
// the rules that join them, which it keeps in force in the history. A connection gives the contribution of its catalog when it plans and takes it back when it stops. A plugin gives one contribution for the configured
// keys of its connections, replaced when the connections the host records of the plugin change and taken back when the plugin stops or is removed (see [graphKeyCatalog.replaceConfigured]). The rules are sent when the
// set they make is not the one the history was last given, and never otherwise, so that a connection that plans again with the same catalog, or that opens and closes while the kinds its plugin's connections hold
// are the same, changes nothing and tells no one.
type graphKeyCatalog struct {
	sink graphhistory.Sink
	log  logging.Logger

	// mu guards the contributions and nothing else: it is a leaf lock, never held across the call into the sink.
	mu            sync.Mutex
	contributions map[ingestConnectionKey]keyContribution
	// configured holds the kinds of the keys that each connection the host records holds from its plugin's own configuration, as they are held by no catalog. configuredRules is what they add to the rules, for each plugin:
	// one contribution for all its connections, made again whenever configured changes.
	configured      map[ingestConnectionKey]configuredKinds
	configuredRules map[string]keyContribution
	// derived is the set of rules that the contributions make now, which the hub reads to join the keys of resources that are live only: it is made under mu whenever a contribution is
	// given or taken back, and read without any lock.
	derived atomic.Pointer[[]graphhistory.KeyLinkRule]

	// sendMu orders the calls into the sink, so that the set that is in force is the one of the latest call. The call into the sink waits for a file, so it holds no lock but this one, which no
	// other path takes.
	sendMu sync.Mutex
	// accepted is the set that the history took last, nil before it took one: it is written under sendMu and read without any lock.
	accepted atomic.Pointer[[]graphhistory.KeyLinkRule]
}

// holds says whether these are the rules in force and the history has accepted them. A history that was given none holds none.
func (k *graphKeyCatalog) holds(rules []graphhistory.KeyLinkRule) bool {
	var accepted []graphhistory.KeyLinkRule
	if last := k.accepted.Load(); last != nil {
		accepted = *last
	}
	inForce := k.rules()
	return graphhistory.EqualKeyLinkRules(inForce, rules) && graphhistory.EqualKeyLinkRules(accepted, inForce)
}

func newGraphKeyCatalog(sink graphhistory.Sink, log logging.Logger) *graphKeyCatalog {
	return &graphKeyCatalog{
		sink: sink, log: log, mu: sync.Mutex{}, contributions: make(map[ingestConnectionKey]keyContribution), configured: make(map[ingestConnectionKey]configuredKinds), configuredRules: make(map[string]keyContribution),
		derived: atomic.Pointer[[]graphhistory.KeyLinkRule]{}, sendMu: sync.Mutex{}, accepted: atomic.Pointer[[]graphhistory.KeyLinkRule]{},
	}
}

// rules lists the rules that the contributions make now, which are the rules that join keys that the host is joining with: the hub follows links by them. It is none until a catalog has
// declared a key. The list must not be changed.
func (k *graphKeyCatalog) rules() []graphhistory.KeyLinkRule {
	if derived := k.derived.Load(); derived != nil {
		return *derived
	}
	return nil
}

// derive makes the rules the contributions make now. It is called with mu held.
func (k *graphKeyCatalog) derive() {
	rules, _ := keyRulesOf(k.sortedLocked())
	k.derived.Store(&rules)
}

// set takes what the catalog of a connection declares of keys, in place of what it declared before. A catalog that declares none gives none.
func (k *graphKeyCatalog) set(key ingestConnectionKey, contribution *keyContribution) {
	k.mu.Lock()
	defer k.mu.Unlock()
	defer k.derive()
	if contribution == nil {
		delete(k.contributions, key)
		return
	}
	k.contributions[key] = *contribution
}

// drop takes back what a connection declared.
func (k *graphKeyCatalog) drop(key ingestConnectionKey) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.contributions, key)
	k.derive()
}

// rulesFor lists the rules that the contributions of the given connections alone make, in the order [graphKeyCatalog.rules] would make them: what their catalogs declare, and the kinds of the keys they
// have configured. It says nothing of what any other connection holds.
func (k *graphKeyCatalog) rulesFor(of []access.Key) []graphhistory.KeyLinkRule {
	keys := make([]ingestConnectionKey, 0, len(of))
	for _, key := range of {
		keys = append(keys, ingestConnectionKey{pluginID: key.Plugin, connection: key.Connection})
	}
	slices.SortFunc(keys, func(a, b ingestConnectionKey) int {
		return cmp.Or(cmp.Compare(a.pluginID, b.pluginID), cmp.Compare(a.connection, b.connection))
	})
	var contributions []keyContribution
	configured := make(map[string][]configuredKinds)
	k.mu.Lock()
	for _, key := range slices.Compact(keys) {
		if contribution, ok := k.contributions[key]; ok {
			contributions = append(contributions, contribution)
		}
		if held, ok := k.configured[key]; ok {
			configured[key.pluginID] = append(configured[key.pluginID], held)
		}
	}
	k.mu.Unlock()
	for _, plugin := range slices.Sorted(maps.Keys(configured)) {
		if contribution := configuredKeyContribution(plugin, configured[plugin]); contribution != nil {
			contributions = append(contributions, *contribution)
		}
	}
	rules, _ := keyRulesOf(contributions)
	return rules
}

// declaredKind returns the declaration and owner of a plugin kind, or no owner if it is unknown or ambiguous in this reach.
func (k *graphKeyCatalog) declaredKind(allowed []access.Key, name string) (link.KindSpec, string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	var spec link.KindSpec
	var owner string
	for _, key := range allowed {
		contribution := k.contributions[ingestConnectionKey{pluginID: key.Plugin, connection: key.Connection}]
		candidate, known := contribution.specs[name]
		if !known {
			continue
		}
		if owner != "" && (candidate.Form != spec.Form || candidate.Prefix != spec.Prefix || candidate.Cardinality != spec.Cardinality) {
			return spec, ""
		}
		spec, owner = candidate, contribution.plugin
	}
	return spec, owner
}

// replaceConfigured takes the kinds of the keys that the connections of the plugins the topic names hold from their plugins' own configuration, in place of what they held before: all the plugins when the topic
// is empty, and the one plugin it names otherwise, the others being as they were. A connection that next does not name, or names with no kind, holds none from now on. The rules are made again only when what
// the connections hold changed.
func (k *graphKeyCatalog) replaceConfigured(topic string, next map[ingestConnectionKey]configuredKinds) {
	k.mu.Lock()
	defer k.mu.Unlock()
	held := make(map[ingestConnectionKey]configuredKinds, len(k.configured)+len(next))
	for key, kinds := range k.configured {
		if topic != "" && key.pluginID != topic {
			held[key] = kinds
		}
	}
	for key, kinds := range next {
		if (topic == "" || key.pluginID == topic) && !kinds.none() {
			held[key] = kinds
		}
	}
	if maps.EqualFunc(k.configured, held, configuredKinds.equal) {
		return
	}
	byPlugin := make(map[string][]configuredKinds)
	for key, kinds := range held {
		byPlugin[key.pluginID] = append(byPlugin[key.pluginID], kinds)
	}
	rules := make(map[string]keyContribution, len(byPlugin))
	for plugin, kinds := range byPlugin {
		if contribution := configuredKeyContribution(plugin, kinds); contribution != nil {
			rules[plugin] = *contribution
		}
	}
	k.configured, k.configuredRules = held, rules
	k.derive()
}

// kinds merges declarations after admission. Rules used to join keys are derived separately, from every contribution. The keys that a connection holds from its plugin's own configuration are in its node of
// the host environment, which only the host and the windows it created read, and are no declaration of a catalog: a caller is told the kinds that they hold only for the connections of its reach, and only
// when its reach includes the host's own source. A caller that may not read the host environment is told no kind that only such keys hold.
func (k *graphKeyCatalog) kinds(allowed []access.Key) []graphquery.KeyKind {
	k.mu.Lock()
	var visible []keyContribution
	for _, key := range allowed {
		if contribution, ok := k.contributions[ingestConnectionKey{pluginID: key.Plugin, connection: key.Connection}]; ok {
			visible = append(visible, contribution)
		}
	}
	if slices.Contains(allowed, access.HostKey()) {
		for _, key := range allowed {
			if held, ok := k.configured[ingestConnectionKey{pluginID: key.Plugin, connection: key.Connection}]; ok {
				visible = append(visible, *configuredKeyContribution(key.Plugin, []configuredKinds{held}))
			}
		}
	}
	k.mu.Unlock()
	merged, refused := mergedKeyKinds(visible)
	var kinds []graphquery.KeyKind
	for _, name := range slices.Sorted(maps.Keys(merged)) {
		if !refused[name] {
			kind := merged[name]
			kinds = append(kinds, graphquery.KeyKind{Name: name, Cardinality: string(kind.cardinality), Strength: string(kind.strength), Sensitive: false})
		}
	}
	return kinds
}

// all lists the contributions in the order of the connections that gave them, and then those of the plugins' own configuration in the order of the plugins, so that the same set of catalogs makes the same rules.
func (k *graphKeyCatalog) all() []keyContribution {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.sortedLocked()
}

// sortedLocked is all, with mu held.
func (k *graphKeyCatalog) sortedLocked() []keyContribution {
	keys := slices.SortedFunc(maps.Keys(k.contributions), func(a, b ingestConnectionKey) int {
		return cmp.Or(cmp.Compare(a.pluginID, b.pluginID), cmp.Compare(a.connection, b.connection))
	})
	contributions := make([]keyContribution, 0, len(keys)+len(k.configuredRules))
	for _, key := range keys {
		contributions = append(contributions, k.contributions[key])
	}
	for _, plugin := range slices.Sorted(maps.Keys(k.configuredRules)) {
		contributions = append(contributions, k.configuredRules[plugin])
	}
	return contributions
}

// send keeps in force in the history the rules that the contributions make now, when they are not the rules it was last given. Nothing is sent while no catalog has declared a key, so that a host with no plugin
// that declares one never touches the rules a history keeps. A history that is not there, or that is closed, is not told, and the set is sent the next time something changes.
func (k *graphKeyCatalog) send(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	k.sendMu.Lock()
	defer k.sendMu.Unlock()
	rules, cut := keyRulesOf(k.all())
	if cut > 0 {
		k.log.Warnw(ctx, "graph history left out rules that join keys for want of room", "count", cut, "limit", graphhistory.MaxKeyLinkRules)
	}
	if rules == nil {
		rules = []graphhistory.KeyLinkRule{}
	}
	if last := k.accepted.Load(); (last == nil && len(rules) == 0) || (last != nil && graphhistory.EqualKeyLinkRules(rules, *last)) {
		return
	}
	err := k.sink.SetKeyLinkRules(ctx, rules)
	switch {
	case err == nil:
		k.accepted.Store(&rules)
	case ctx.Err() != nil, errors.Is(err, graphhistory.ErrClosed), errors.Is(err, graphhistory.ErrUnavailable):
	default:
		k.log.Warnw(ctx, "graph history could not take the rules that join keys", "errorClass", telemetryutil.ErrorClass(err))
	}
}
