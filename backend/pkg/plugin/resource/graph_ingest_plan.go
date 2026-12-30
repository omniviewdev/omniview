package resource

import (
	"cmp"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the ingest records of a connection is decided here, from the catalog and the relationships its plugin declares,
// and from nothing else: the functions of this file take values and return values, so that the decision can be read and
// tested without a controller.

const (
	// maxGraphIngestTypes is the most types of one connection the ingest records. Each one is a standing source
	// session held for as long as the connection is connected, and a session keeps the bodies of its members: the
	// source ledgers of the host bound the memory of each, so the number of sessions is the memory the history costs.
	// A type over the number is reported to the person, and never dropped without a word.
	maxGraphIngestTypes = 48
	// maxGraphIngestUnits is the most scopes of a type that is written as a finite list of them. A type with more is
	// recorded scope by scope, as its members name them.
	maxGraphIngestUnits = 64
)

// ingestScopeMode says how the members of a type fall into the populations the history keeps.
type ingestScopeMode uint8

const (
	// ingestScopeWhole: the session lists every scope of the type, and one population of every scope holds it.
	ingestScopeWhole ingestScopeMode = iota + 1
	// ingestScopeFinite: the session lists a finite list of scopes, and a population holds each of them.
	ingestScopeFinite
	// ingestScopeMember: the session lists some of the values of a dimension and all of another, so the scopes are
	// those its members name, and no list of them can say that a scope is empty.
	ingestScopeMember
)

// ingestScopes is the scope of a type's session in the terms of populations.
type ingestScopes struct {
	mode ingestScopeMode
	// keys holds the scope key of every population of a finite scope, sorted.
	keys []string
	// selected holds, for the scopes that the members name, the values that the session lists of each dimension that it does not list all of, sorted.
	selected map[string][]string
}

// ingestType is one type of a catalog the ingest records, with everything its session needs.
type ingestType struct {
	typ string
	// target is the read target of the session without its authority, which is resolved when the session opens.
	target      resourcev2.ReadTarget
	environment []resourcev2.EnvironmentIdentity
	scopes      ingestScopes
	// identity is the sorted identity dimensions of the type.
	identity []string
	// history is what the plugin declares of the labels of the type: a copy of its policy, nil when it declares none. It
	// decides, label by label, what is recorded of them (see [resourcev2.HistoryPolicy.LabelDisposition]), and for a
	// sensitive type it leaves every label out.
	history *resourcev2.HistoryPolicy
	// facts are the derived facts the type records as attributes, sorted by name: the ones its plugin declares and does not
	// leave untracked, and none for a sensitive type. A fact the type does not declare is never recorded, whatever the
	// plugin derived.
	facts []ingestFact
	// details is what Info says of the labels and the facts the host records of the type.
	details GraphHistoryDetails
	// reader reads the edges of the members of the type: the recorded declarations of the type, and the derived links its
	// members carry.
	reader graphextract.Reader
	// selector says that the type holds a selector that the ingest records: its members select the members of another type,
	// or of this one, by their labels. candidate says that a recorded selector of the plan selects members of this type, so
	// that the source of the type keeps their labels in the index of the connection.
	selector  bool
	candidate bool
	// keys is what the type declares of its keys, as data: its source makes the reader of them once, when it starts. A type that declares none holds none.
	keys ingestKeys
	// polled says that the type has no source of updates: the host lists it when it connects and when a person asks for it, and never follows it, and a list that is recorded ends
	// with the units reset, so that the time between two lists is a gap in which the history claims nothing (see [ingestSource.poll]).
	polled bool
	// keysOnly says that the source of the type writes nothing to the history: the type is not recorded, and is followed for its keys alone, which go to the feed of keys. A type that is recorded
	// is not keysOnly, and its source writes to the history, and to the feed of keys too when the type declares keys and something takes them.
	keysOnly bool
}

// asks says whether the session of the type lists the members of a scope: one of the dimensions that identify them now, in the values that the session lists of each.
func (t *ingestType) asks(scope string) bool {
	entries, err := graphhistory.ParseScopeKey(scope)
	if err != nil || len(entries) != len(t.identity) {
		return false
	}
	for _, entry := range entries {
		if !slices.Contains(t.identity, entry.Dimension) {
			return false
		}
		if selected, some := t.scopes.selected[entry.Dimension]; some && !slices.Contains(selected, entry.Value) {
			return false
		}
	}
	if t.scopes.mode == ingestScopeFinite {
		return slices.Contains(t.scopes.keys, scope)
	}
	return true
}

// recorded says that the source of the type writes what it sees to the history.
func (t *ingestType) recorded() bool { return !t.keysOnly }

// origins returns the origins of the edges the type may hold, sorted: those of its declarations and of its links.
func (t *ingestType) origins() []string {
	return t.reader.Origins()
}

// indexed says that the source of the type has a part in the selector index of the connection: it keeps what it selects with,
// or what is selected.
func (t *ingestType) indexed() bool {
	return t.selector || t.candidate
}

// ingestSkip is a type of the catalog that is not recorded, and why.
type ingestSkip struct {
	typ   string
	state GraphHistoryTypeState
	// keysOnly says that the type was left out of what is followed for its keys, and was never to be recorded: it declares keys, and the host cannot follow it, or follows too many types.
	keysOnly bool
}

// ingestPlan is what the ingest records of one catalog.
type ingestPlan struct {
	revision string
	types    []ingestType
	skipped  []ingestSkip
	// unrecorded lists, sorted, the relationship types the catalog declares of which the plan records no edge: no recorded type reads
	// one from a declaration that points at a recorded type, and none carries links of it.
	unrecorded []string
	// names holds what the plugin calls each type the plan records. A source never reads it, so a plugin that renames a type
	// does not make the type start again.
	names map[string]string
	// connectionKeys are the keys that identify what the connection reaches, as its plugin declares them in the catalog the plan was made from, each written as its kind
	// writes it. They are no part of what is recorded of the connection's types: the host environment records them with the connection (see [hostgraph.Connection]).
	connectionKeys []graphhistory.Key
	// keysWithheld counts the keys the catalog declares that are left out of connectionKeys because their kind is sensitive.
	keysWithheld int
	// keyOnly are the types that declare keys and are not recorded: the second of the two sets a connection follows, the types that bear keys. A type that is recorded and bears keys is in types, and its
	// source feeds both the history and the feed of keys.
	keyOnly []ingestType
	// contribution is what the catalog the plan was made from adds to the rules that join keys: the references its types make and the kinds its types and its connection hold. It is none for a catalog that
	// declares no keys.
	contribution *keyContribution
	// declares is what every type of the catalog declares that can link it, for the reads that ask which types can link to a type (see [graphquery.LinkSource]).
	declares []graphquery.TypeDeclaration
}

func ingestDimensionNames(dimensions []resourcev2.Dimension) []string {
	names := make([]string, 0, len(dimensions))
	for _, dimension := range dimensions {
		names = append(names, dimension.Name)
	}
	slices.Sort(names)
	return names
}

// ingestScopesOf says how the members of a type fall into populations, given the scope of its session. It reports false
// for a scope the ingest does not record: one that constrains a dimension the type does not query, leaves one out, selects
// nothing, or selects some values of a dimension that is not part of the identity.
//
// A query dimension that is not part of the identity (a name a read can select by) selects what a read lists and says
// nothing of where a member lives. A session that lists every value of it lists whole populations, as one that has no such
// dimension does; one that lists only some lists part of each population, which no list of members can say.
func ingestScopesOf(descriptor resourcev2.ResourceType, scope resourcev2.QueryScope) (ingestScopes, bool) {
	var none ingestScopes
	identity := ingestDimensionNames(descriptor.IdentityDimensions)
	selection := ingestDimensionNames(descriptor.QueryDimensions)
	if len(scope) != len(selection) || slices.ContainsFunc(identity, func(name string) bool { return !slices.Contains(selection, name) }) {
		return none, false
	}
	finite := true
	values := make(map[string][]string, len(scope))
	for _, constraint := range scope {
		if !slices.Contains(selection, constraint.Dimension) {
			return none, false
		}
		member := slices.Contains(identity, constraint.Dimension)
		switch constraint.Match {
		case resourcev2.ScopeAny:
			finite = finite && !member
		case resourcev2.ScopeOneOf:
			if !member || constraint.Values == nil || len(*constraint.Values) == 0 {
				return none, false
			}
			selected := slices.Clone(*constraint.Values)
			slices.Sort(selected)
			values[constraint.Dimension] = slices.Compact(selected)
		default:
			return none, false
		}
	}
	if len(values) == 0 {
		return ingestScopes{mode: ingestScopeWhole, keys: nil, selected: nil}, true
	}
	if !finite {
		return ingestScopes{mode: ingestScopeMember, keys: nil, selected: values}, true
	}
	keys, within := ingestScopeProduct(identity, values)
	if !within {
		return ingestScopes{mode: ingestScopeMember, keys: nil, selected: values}, true
	}
	if slices.ContainsFunc(keys, func(key string) bool { return !graphhistory.ValidText(key) }) {
		return none, false
	}
	return ingestScopes{mode: ingestScopeFinite, keys: keys, selected: nil}, true
}

// ingestScopeProduct returns the scope key of every combination of the selected values, sorted, and false when there
// are more combinations than the ingest records as populations.
func ingestScopeProduct(dimensions []string, values map[string][]string) ([]string, bool) {
	combinations := [][]graphhistory.ScopeEntry{nil}
	for _, dimension := range dimensions {
		next := make([][]graphhistory.ScopeEntry, 0, len(combinations)*len(values[dimension]))
		for _, combination := range combinations {
			for _, value := range values[dimension] {
				next = append(next, append(slices.Clone(combination), graphhistory.ScopeEntry{Dimension: dimension, Value: value}))
			}
		}
		if len(next) > maxGraphIngestUnits {
			return nil, false
		}
		combinations = next
	}
	keys := make([]string, 0, len(combinations))
	for _, combination := range combinations {
		keys = append(keys, graphhistory.ScopeKey(combination))
	}
	slices.Sort(keys)
	return keys, true
}

// ingestCapabilityOf returns a capability of a type of the operation, and how many it advertises: the capability is the one when it advertises one.
func ingestCapabilityOf(descriptor resourcev2.ResourceType, operation resourcev2.Operation) (resourcev2.Capability, int) {
	var found resourcev2.Capability
	count := 0
	for _, capability := range descriptor.Capabilities {
		if capability.Operation == operation {
			found = capability
			count++
		}
	}
	return found, count
}

// planIngest decides which types of the catalog are recorded and which relationships of them. A type is recorded when it
// holds the reference of a recorded relationship, or is the type such a reference points at: facts alone select nothing,
// and neither do the links a type may carry, because a plugin may declare facts and links on every type it has, and every
// type that is recorded is a session held open for as long as the connection is. A link is recorded for a type the plan
// records, to a type it records, and adds no type to it. declared holds the declarations of each type of the catalog.
func planIngest(catalog resourcev2.Catalog, declared map[string][]resourcev2.RelationshipDescriptor, limit int) ingestPlan {
	byType := make(map[string]resourcev2.ResourceType, len(catalog.Types))
	for _, descriptor := range catalog.Types {
		byType[descriptor.Type] = descriptor
	}
	seen := make(map[string]bool)
	var declarers []string
	for _, descriptor := range catalog.Types {
		holds := false
		for _, declaration := range declared[descriptor.Type] {
			seen[string(declaration.Type)] = true
			holds = holds || ingestRecordable(descriptor, declaration, byType)
		}
		if holds {
			declarers = append(declarers, descriptor.Type)
		}
	}
	var plan ingestPlan
	plan.revision = catalog.Revision
	plan.declares = ingestDeclares(catalog, declared, byType)
	kept := make(map[string]bool)
	slices.Sort(declarers)
	plan.admit(byType, declarers, limit, kept)
	// What a recorded declarer points at is recorded after the declarers, so that the types that hold an edge come first.
	var targets []string
	for _, token := range declarers {
		for _, declaration := range declared[token] {
			if kept[token] && !kept[declaration.TargetType] && ingestRecordable(byType[token], declaration, byType) && !slices.Contains(targets, declaration.TargetType) {
				targets = append(targets, declaration.TargetType)
			}
		}
	}
	slices.Sort(targets)
	plan.admit(byType, targets, limit, kept)
	plan.admitPolled(catalog, byType, limit, kept)
	slices.SortFunc(plan.types, func(a, b ingestType) int { return cmp.Compare(a.typ, b.typ) })
	plan.read(declared, byType, kept)
	// A relationship is recorded when a recorded type reads an edge of it: a declaration that points at a type the plan does not
	// record makes none, whatever else is said of that type, and its relationship is said to be unrecorded.
	recorded := make(map[string]bool)
	for i := range plan.types {
		for j := range plan.types[i].reader.Rules {
			recorded[string(plan.types[i].reader.Rules[j].Descriptor.Type)] = true
		}
	}
	for _, descriptor := range catalog.Types {
		for _, link := range descriptor.Links {
			seen[link] = true
			recorded[link] = recorded[link] || kept[descriptor.Type]
		}
	}
	for relationship := range seen {
		if !recorded[relationship] {
			plan.unrecorded = append(plan.unrecorded, relationship)
		}
	}
	slices.Sort(plan.unrecorded)
	plan.names = make(map[string]string, len(plan.types))
	for _, t := range plan.types {
		plan.names[t.typ] = byType[t.typ].DisplayName
	}
	slices.SortFunc(plan.skipped, func(a, b ingestSkip) int { return cmp.Compare(a.typ, b.typ) })
	return plan
}

// admit records each of the types, or says why it does not.
func (p *ingestPlan) admit(byType map[string]resourcev2.ResourceType, tokens []string, limit int, kept map[string]bool) {
	for _, token := range tokens {
		typ, state := ingestTypeOf(byType[token])
		switch {
		case state != "":
			p.skipped = append(p.skipped, ingestSkip{typ: token, state: state, keysOnly: false})
		case len(p.types) >= limit:
			p.skipped = append(p.skipped, ingestSkip{typ: token, state: GraphHistoryTypeOverLimit, keysOnly: false})
		default:
			kept[token] = true
			p.types = append(p.types, typ)
		}
	}
}

// admitPolled records the types that opt in to being recorded from their lists and have no source of updates (see [resourcev2.HistoryPolicy.RecordListings]), in the order of their names, after the
// types of a recorded relationship: a type that has a source of updates is recorded from it, or not at all, and ignores the opt-in. Each is a list the host makes when it asks, and holds no session open.
func (p *ingestPlan) admitPolled(catalog resourcev2.Catalog, byType map[string]resourcev2.ResourceType, limit int, kept map[string]bool) {
	var tokens []string
	for _, descriptor := range catalog.Types {
		if descriptor.History == nil || !descriptor.History.RecordListings || kept[descriptor.Type] {
			continue
		}
		if _, updates := ingestCapabilityOf(descriptor, resourcev2.OperationSourceUpdates); updates == 0 {
			tokens = append(tokens, descriptor.Type)
		}
	}
	slices.Sort(tokens)
	for _, token := range tokens {
		typ, state := ingestPolledOf(byType[token])
		switch {
		case state != "":
			p.skipped = append(p.skipped, ingestSkip{typ: token, state: state, keysOnly: false})
		case len(p.types) >= limit:
			p.skipped = append(p.skipped, ingestSkip{typ: token, state: GraphHistoryTypeOverLimit, keysOnly: false})
		default:
			kept[token] = true
			p.types = append(p.types, typ)
		}
	}
}

// refuse lists the relationships that the host refused of the plugin's declarations (see [graphextract.Admit]) among those the
// plan records no edge of.
func (p *ingestPlan) refuse(refused []resourcev2.RelationshipType) {
	if len(refused) == 0 {
		return
	}
	for _, relationship := range refused {
		p.unrecorded = append(p.unrecorded, string(relationship))
	}
	slices.Sort(p.unrecorded)
	p.unrecorded = slices.Compact(p.unrecorded)
}

// read gives each recorded type what reads the edges of its members: its recorded declarations, which point at recorded types,
// and the links it may carry, which are recorded to the types it shares an environment with. It marks the types that selectors of
// the plan select the members of, which keep their labels for them.
func (p *ingestPlan) read(declared map[string][]resourcev2.RelationshipDescriptor, byType map[string]resourcev2.ResourceType, kept map[string]bool) {
	selected := make(map[string]bool)
	for i := range p.types {
		t := &p.types[i]
		t.reader.Rules = ingestRulesOf(t.typ, declared, byType, kept)
		for j := range t.reader.Rules {
			if t.reader.Rules[j].Selecting() && !t.polled {
				t.selector = true
				selected[t.reader.Rules[j].Target] = true
			}
		}
	}
	for i := range p.types {
		t := &p.types[i]
		t.candidate = selected[t.typ] && !t.polled
		t.reader.Links = ingestLinksOf(byType[t.typ], t.facts, p.types, byType)
		t.reader.Compile(byType[t.typ].Keys)
	}
}

// ingestDeclares is what each type of a catalog declares that can link it: the kinds of key it holds and refers to, and the types that the relationships whose edges are recorded point at (see [ingestRecordable]).
func ingestDeclares(catalog resourcev2.Catalog, declared map[string][]resourcev2.RelationshipDescriptor, byType map[string]resourcev2.ResourceType) []graphquery.TypeDeclaration {
	out := make([]graphquery.TypeDeclaration, len(catalog.Types))
	for i := range catalog.Types {
		one := &out[i]
		one.Type = catalog.Types[i].Type
		for _, field := range catalog.Types[i].Keys {
			if field.Relationship == "" {
				one.Holds = append(one.Holds, field.Kind)
			} else {
				one.Refers = append(one.Refers, graphquery.TypeReference{Kind: field.Kind, Relationship: field.Relationship})
			}
		}
		for _, declaration := range declared[one.Type] {
			if !ingestRecordable(catalog.Types[i], declaration, byType) {
				continue
			}
			if !slices.Contains(one.Targets, declaration.TargetType) {
				one.Targets = append(one.Targets, declaration.TargetType)
			}
			rule := graphextract.NewRule(declaration, nil)
			one.Relations = append(one.Relations, graphquery.TypeRelation{Target: rule.Target, Relationship: string(declaration.Type), Label: rule.Label, Selects: rule.Selecting()})
		}
		for _, relation := range catalog.Types[i].Links {
			one.Relations = append(one.Relations, graphquery.TypeRelation{Target: "", Relationship: relation, Label: "", Selects: false})
		}
	}
	return out
}

// ingestSameEnvironment reports whether an edge may run between two types: two types that both name an environment must name
// the same one, because an edge never leaves the environment of its resource.
func ingestSameEnvironment(a, b resourcev2.ResourceType) bool {
	named := resourcev2.HasStrongEnvironment(a.Environment) && resourcev2.HasStrongEnvironment(b.Environment)
	return !named || resourcev2.SameEnvironment(a.Environment, b.Environment)
}

// ingestRecordable reports whether the edges of a declaration are recorded: the extractor reads it, the type it declares on
// holds the edge (see [graphextract.Records]), and it points at a type of the catalog in the same environment.
func ingestRecordable(descriptor resourcev2.ResourceType, declaration resourcev2.RelationshipDescriptor, byType map[string]resourcev2.ResourceType) bool {
	if !graphextract.Records(declaration) {
		return false
	}
	target, found := byType[declaration.TargetType]
	return found && ingestSameEnvironment(descriptor, target)
}

// ingestTypeOf describes a type the ingest records from a source of its updates, or says why it does not. A type that advertises several sources of updates is not recorded: which of them the
// history is about is not a question the ingest can answer.
func ingestTypeOf(descriptor resourcev2.ResourceType) (ingestType, GraphHistoryTypeState) {
	return ingestTypeFor(descriptor, resourcev2.OperationSourceUpdates)
}

// ingestPolledOf describes a type the ingest records from its lists, or says why it does not: a type with no source of updates that advertises one list of its members that the host can name by scope.
func ingestPolledOf(descriptor resourcev2.ResourceType) (ingestType, GraphHistoryTypeState) {
	typ, state := ingestTypeFor(descriptor, resourcev2.OperationEnumerate)
	typ.polled = true
	return typ, state
}

// ingestFollowedOf describes a type the ingest follows for its keys alone, from a source of its updates when it has one and from its lists when it has none, or says why it does not.
func ingestFollowedOf(descriptor resourcev2.ResourceType) (ingestType, GraphHistoryTypeState) {
	if _, updates := ingestCapabilityOf(descriptor, resourcev2.OperationSourceUpdates); updates == 0 {
		return ingestPolledOf(descriptor)
	}
	return ingestTypeOf(descriptor)
}

// ingestTypeFor describes a type the ingest records from the one capability of the operation that it advertises, or says why it does not.
func ingestTypeFor(descriptor resourcev2.ResourceType, operation resourcev2.Operation) (ingestType, GraphHistoryTypeState) {
	var none ingestType
	if descriptor.DefaultRepresentation == "" || descriptor.Type == "" || !graphhistory.ValidText(descriptor.Type) {
		return none, GraphHistoryTypeUnsupportedScope
	}
	if !ingestStrong(descriptor.Environment) {
		return none, GraphHistoryTypeNoEnvironment
	}
	capability, advertised := ingestCapabilityOf(descriptor, operation)
	if advertised != 1 {
		return none, GraphHistoryTypeUnsupportedScope
	}
	scopes, ok := ingestScopesOf(descriptor, capability.Scope)
	if !ok {
		return none, GraphHistoryTypeUnsupportedScope
	}
	return ingestType{
		typ:         descriptor.Type,
		target:      resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: ""}, Provider: "", Authority: "", Type: descriptor.Type, Scope: capability.Scope, Representation: descriptor.DefaultRepresentation},
		environment: slices.Clone(descriptor.Environment),
		scopes:      scopes,
		identity:    ingestDimensionNames(descriptor.IdentityDimensions),
		history:     ingestPolicyOf(descriptor.History),
		facts:       ingestFactsOf(descriptor),
		details:     ingestDetailsOf(descriptor),
		reader:      graphextract.Reader{Rules: nil, Links: graphextract.Links{Relations: nil, Targets: nil, Facts: nil}},
		selector:    false,
		candidate:   false,
		keys:        ingestKeys{owner: "", kinds: nil, fields: nil, sensitive: nil},
		polled:      false,
		keysOnly:    false,
	}, ""
}

func ingestDeclaredOf(descriptor resourcev2.ResourceType) *eval.Facts {
	// The only errors are a descriptor with no type, which is refused above, and one past the bounds of the protocol.
	declared, err := eval.NewFacts(descriptor)
	if err != nil {
		return nil
	}
	return declared
}

// ingestFact is a derived fact the history records of a type, as the plugin of the type declares it.
type ingestFact struct {
	name string
	// changes says that a change of the value makes a version of the resource. A fact that does not is kept as last known:
	// it is recorded with the version that another change makes, and while the source that follows the type lasts no change
	// of it makes one.
	changes bool
}

// ingestFactsOf lists the facts the history records of a type, sorted by name: the facts it declares that its plugin does
// not leave untracked. The tracking of each is the SDK's own answer, [resourcev2.ResourceType.FactTracking], which holds
// that no fact of a sensitive type is recorded and that a fact with no declared tracking is kept as last known.
func ingestFactsOf(descriptor resourcev2.ResourceType) []ingestFact {
	names := make([]string, 0, len(descriptor.Facts))
	for _, fact := range descriptor.Facts {
		names = append(names, fact.Name)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	facts := make([]ingestFact, 0, len(names))
	for _, name := range names {
		switch descriptor.FactTracking(name) {
		case resourcev2.FactTrackChanges:
			facts = append(facts, ingestFact{name: name, changes: true})
		case resourcev2.FactTrackLatest:
			facts = append(facts, ingestFact{name: name, changes: false})
		case resourcev2.FactTrackNone:
		}
	}
	return facts
}

// ingestPolicyOf copies the history declaration of a type, so that the plan holds none of the memory of the catalog. A
// declaration that declares nothing is none: an empty policy and no policy are the same to the history, and must not be two
// plans.
func ingestPolicyOf(policy *resourcev2.HistoryPolicy) *resourcev2.HistoryPolicy {
	if policy == nil || (!policy.Sensitive && len(policy.WithholdLabelValues) == 0) {
		return nil
	}
	return &resourcev2.HistoryPolicy{Sensitive: policy.Sensitive, WithholdLabelValues: slices.Clone(policy.WithholdLabelValues)}
}

// ingestDetailsOf says what the host records of the labels and the facts of a type, for Info: nothing of either when the
// plugin declares the type sensitive, and facts that all fall to the default when the type has some and its plugin declares
// the tracking of none of them, which is what a plugin built on an SDK older than the declarations does.
func ingestDetailsOf(descriptor resourcev2.ResourceType) GraphHistoryDetails {
	switch {
	case descriptor.History != nil && descriptor.History.Sensitive:
		return GraphHistoryDetailsSensitive
	case len(descriptor.Facts) > 0 && !slices.ContainsFunc(descriptor.Facts, func(fact resourcev2.FactField) bool { return fact.Track != "" }):
		return GraphHistoryDetailsUndeclared
	}
	return GraphHistoryDetailsRecorded
}

// ingestStrong reports whether an environment names a strong fingerprint the history can hold.
func ingestStrong(identities []resourcev2.EnvironmentIdentity) bool {
	return slices.ContainsFunc(identities, func(identity resourcev2.EnvironmentIdentity) bool {
		return identity.Strength == resourcev2.EnvironmentStrong && identity.Scheme != "" && identity.ID != "" &&
			graphhistory.ValidText(identity.Scheme) && graphhistory.ValidText(identity.ID)
	})
}

// ingestFingerprints returns the fingerprints the history is given for an environment, from the identities that the types
// of it declare. They are namespaced by plugin, so that the facts of two plugins never meet; each scheme and value is
// held once, as strong when any declaration says so; none is one the history cannot hold; an exclusive one is strong; a
// value of a scheme that an exclusive value of it rules out is left out; and at most MaxFingerprints are kept, the strong
// ones first. A spec of the result is one the history resolves, as long as some identity was strong: see [ingestStrong].
func ingestFingerprints(pluginID string, identities []resourcev2.EnvironmentIdentity) []graphhistory.Fingerprint {
	merged := make(map[[2]string]graphhistory.Fingerprint, len(identities))
	for _, identity := range identities {
		fingerprint := graphhistory.Fingerprint{
			Scheme: pluginID + ":" + identity.Scheme, Value: identity.ID,
			Strong: identity.Strength == resourcev2.EnvironmentStrong, Exclusive: identity.Strength == resourcev2.EnvironmentStrong && identity.Exclusive,
		}
		if identity.Scheme == "" || identity.ID == "" || !graphhistory.ValidText(fingerprint.Scheme) || !graphhistory.ValidText(fingerprint.Value) {
			continue
		}
		key := [2]string{fingerprint.Scheme, fingerprint.Value}
		if held, seen := merged[key]; seen {
			fingerprint.Strong = fingerprint.Strong || held.Strong
			fingerprint.Exclusive = fingerprint.Exclusive || held.Exclusive
		}
		merged[key] = fingerprint
	}
	rank := func(fingerprint graphhistory.Fingerprint) int {
		if fingerprint.Strong {
			return 0
		}
		return 1
	}
	list := slices.SortedFunc(maps.Values(merged), func(a, b graphhistory.Fingerprint) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Scheme, b.Scheme), cmp.Compare(a.Value, b.Value))
	})
	kept := list[:0]
	for _, candidate := range list {
		ruledOut := slices.ContainsFunc(kept, func(held graphhistory.Fingerprint) bool {
			return held.Scheme == candidate.Scheme && held.Value != candidate.Value && (held.Exclusive || candidate.Exclusive)
		})
		if !ruledOut {
			kept = append(kept, candidate)
		}
	}
	return kept[:min(len(kept), graphhistory.MaxFingerprints)]
}

// ingestRulesOf lists the declarations of a type that are recorded, to the types that are recorded, as the rules its edges are
// read by, sorted by origin.
func ingestRulesOf(typ string, declared map[string][]resourcev2.RelationshipDescriptor, byType map[string]resourcev2.ResourceType, kept map[string]bool) []graphextract.Rule {
	var rules []graphextract.Rule
	for _, declaration := range declared[typ] {
		if !ingestRecordable(byType[typ], declaration, byType) || !kept[declaration.TargetType] {
			continue
		}
		rules = append(rules, graphextract.NewRule(declaration, ingestDimensionNames(byType[declaration.TargetType].IdentityDimensions)))
	}
	slices.SortFunc(rules, func(a, b graphextract.Rule) int { return cmp.Compare(a.Origin, b.Origin) })
	return rules
}

// ingestEdgeFactsOf lists, sorted, the facts of a type that the edges of its links hold as attributes: the facts its plugin declares and tracks as changes, because an edge that holds a fact
// that moves would end and begin again with every move, and a fact kept as last known has no state of an edge to overwrite. A sensitive type declares none that is recorded, and a name the history
// does not take of a fact is left out.
func ingestEdgeFactsOf(facts []ingestFact) []string {
	var names []string
	for _, fact := range facts {
		if fact.changes && graphhistory.ValidateAttributeNames([]string{fact.name}) == nil {
			names = append(names, fact.name)
		}
	}
	return names
}

// ingestLinksOf says which derived links the members of a type are recorded for: the relations the type declares for its links,
// and the types they may point at, which are the types of the plan in the environment of the type, and the facts of a link that its edge holds. A type that declares no
// relation records none.
func ingestLinksOf(descriptor resourcev2.ResourceType, facts []ingestFact, kept []ingestType, byType map[string]resourcev2.ResourceType) graphextract.Links {
	none := graphextract.Links{Relations: nil, Targets: nil, Facts: nil}
	if len(descriptor.Links) == 0 {
		return none
	}
	relations := slices.Clone(descriptor.Links)
	slices.Sort(relations)
	targets := make(map[string]graphextract.LinkTarget, len(kept))
	for i := range kept {
		target := &kept[i]
		if ingestSameEnvironment(descriptor, byType[target.typ]) {
			targets[target.typ] = graphextract.LinkTarget{Identity: target.identity, Sensitive: target.details == GraphHistoryDetailsSensitive}
		}
	}
	return graphextract.Links{Relations: slices.Compact(relations), Targets: targets, Facts: ingestEdgeFactsOf(facts)}
}
