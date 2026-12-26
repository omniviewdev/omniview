package toolcatalog

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The bounds of the resource entries. A type id and an action id past what agentout shows as it is (512 and 256 bytes) are
// left out and counted.
const (
	// maxTypes is how many types of one connection have entries, and maxIndexedTypes of those the first by id whose
	// actions are read.
	maxTypes        = 4096
	maxIndexedTypes = 512
	maxKindRunes    = 64
)

// The operations of a type that a capability does not give.
const (
	opEvents  = "events"
	opHealth  = "health"
	opMetrics = "metrics"
	opLogs    = "logs"
	opQuery   = "query."
)

// ShowableType says whether every identifier that the operations of a type list can be shown as it is: its id, the
// provider's and the names of its dimensions and representations.
func ShowableType(t *resourcev2.ResourceType, provider string) bool {
	unshown := func(id string) bool { return !agentout.ShownAsIs(id, agentout.IdentifierBytes) }
	unshownDimension := func(d resourcev2.Dimension) bool { return unshown(d.Name) }
	return !unshown(t.Type) && !unshown(provider) &&
		!slices.ContainsFunc(t.IdentityDimensions, unshownDimension) &&
		!slices.ContainsFunc(t.QueryDimensions, unshownDimension) &&
		!slices.ContainsFunc(t.Representations, func(r resourcev2.Representation) bool {
			return !agentout.ShownAsIs(r.ID, agentout.LabelBytes)
		})
}

// routeState is what the fill read of one connection.
type routeState struct {
	provider, revision string
	// types are the admitted types, in the order of their ids.
	types []*typeState
	// omitted are the types and query languages that have no entry.
	omitted     omissions
	scopeValues bool
	// partial says that the catalog was not a whole one.
	partial bool
	// lost says that the connection was disconnected since this was read: it says nothing of the connection once that is
	// connected again.
	lost bool
	// seen is the last mark that was taken into account.
	seen uint64
}

// typeState is what the fill read of one type. It is replaced, never changed, once a generation may show it.
type typeState struct {
	id     string
	digest [sha256.Size]byte
	// opsKey tells the operations apart: they also follow what the host has of the type.
	opsKey string
	// ops and actions are what the connection declares of the type, within its room, and facet and keywords what their
	// entries say of it.
	ops      []opFact
	actions  []actionFact
	facet    *ResourceFacet
	keywords []string
	// face is the digest of what the entries say of the type, apart from whether its actions are indexed.
	face string
	// within says that the type is one of the first maxIndexedTypes, and actionable that it declares actions. pending says
	// that they are to be read, and indexed that nothing of them is missing.
	within, actionable, pending, indexed bool
	// left are the actions that have no entry, and cut says that some of them are past the connection's room.
	left omissions
	cut  bool
	// failed orders the types whose last read may succeed later: 0 for one that did not fail so.
	failed uint64
}

// maxOmitted bounds the things left out that are told apart, for one connection or one type. Past it each is counted
// alone, so a count over several connections may then count one thing twice.
const maxOmitted = 4096

// omissions are the things that have no entry, told apart by digest so that several connections count one once.
type omissions struct {
	keys map[[sha256.Size]byte]struct{}
	more int
}

func (o *omissions) add(parts ...string) {
	o.addKey(sha256.Sum256([]byte(strings.Join(parts, "\x00"))))
}

func (o *omissions) addKey(key [sha256.Size]byte) {
	if _, known := o.keys[key]; known {
		return
	}
	if len(o.keys) >= maxOmitted {
		o.more++
		return
	}
	if o.keys == nil {
		o.keys = map[[sha256.Size]byte]struct{}{}
	}
	o.keys[key] = struct{}{}
}

func (o omissions) clone() omissions { return omissions{keys: maps.Clone(o.keys), more: o.more} }

func compareTypeID(t *typeState, id string) int { return cmp.Compare(t.id, id) }

// cmpStrings orders pairs of strings.
func cmpStrings(a, a2, b, b2 string) int { return cmp.Or(cmp.Compare(a, b), cmp.Compare(a2, b2)) }

// compareFailed orders what did not fail first, and then what failed longest ago.
func compareFailed(a, b uint64) int { return cmp.Compare(a, b) }

// opFact is one operation of a type.
type opFact struct{ name, id, digest string }

// actionFact is what an entry of one action of a type is made of. The entry is made only for what the plugin's room keeps.
type actionFact struct {
	id string
	// digest is the descriptor's, and variant tells apart what the entries of one id say: the descriptor and the type.
	digest, variant      string
	name, title, summary string
	keywords             []string
	effect               sdkaction.Effect
	hints                Hints
	scope                sdkaction.Scope
}

// admitTypes is what of a connection's types the index has: each admitted type with its operations.
func admitTypes(plugin string, answer ResourceTypes, l limits) *routeState {
	out := &routeState{
		provider: answer.Catalog.Provider, revision: answer.Catalog.Revision, types: nil, omitted: omissions{keys: nil, more: 0},
		scopeValues: false, partial: answer.Catalog.Coverage.Kind != coverageComplete, lost: false, seen: 0,
	}
	declared := answer.Catalog.Types
	admitted := make(map[string]bool, min(len(declared), l.types))
	first := firstIDs{limit: l.types, kept: nil}
	shown := make([]bool, len(declared))
	for i := range declared {
		if shown[i] = ShowableType(&declared[i], answer.Catalog.Provider); !shown[i] {
			out.omitted.add("type", declared[i].Type)
			continue
		}
		first.add(declared[i].Type)
	}
	ids := first.sorted()
	out.types = make([]*typeState, 0, len(ids))
	for i := range declared {
		t := &declared[i]
		if !shown[i] || admitted[t.Type] {
			continue
		}
		if _, kept := slices.BinarySearch(ids, t.Type); !kept {
			out.omitted.add("type", t.Type)
			continue
		}
		admitted[t.Type] = true
		state, ok := admitType(plugin, t, answer, &out.omitted)
		if !ok {
			out.omitted.add("type", t.Type)
			continue
		}
		out.types = append(out.types, state)
		out.scopeValues = out.scopeValues || answer.Features.Has(resourcev2.FeatureScopeValues) && len(t.QueryDimensions) > 0
	}
	slices.SortFunc(out.types, func(a, b *typeState) int { return cmp.Compare(a.id, b.id) })
	for i, state := range out.types {
		state.within = i < l.indexed
		state.pending = state.within && state.pending
		// A type that has no action to run lacks none, and neither does one within the bound that declares none.
		state.indexed = !state.actionable || state.within && state.indexed
	}
	return out
}

// declaredType encodes a type as it is declared: its own encoding refuses a declaration that breaks an author's rule, and
// the digest only tells whether the declaration moved.
type declaredType resourcev2.ResourceType

// admitType is one type with its operations; the query languages that cannot be shown are added to left.
func admitType(plugin string, t *resourcev2.ResourceType, answer ResourceTypes, left *omissions) (*typeState, bool) {
	encoded, err := json.Marshal((*declaredType)(t))
	if err != nil {
		return nil, false
	}
	var group string
	if t.Presentation != nil {
		group = titleText(t.Presentation.Group)
	}
	facet := &ResourceFacet{
		Type: t.Type, Kind: cutRunes(titleText(t.DisplayName), maxKindRunes), Group: group,
		ShortNames: keywordList(t.ShortNames), Categories: keywordList(t.Categories),
		ActionsIndexed: true,
	}
	state := &typeState{
		id: t.Type, digest: sha256.Sum256(encoded), opsKey: "", ops: nil, facet: facet, keywords: keywordList(t.Keywords), face: "",
		within: false, actionable: false, pending: false, indexed: true, actions: nil, left: omissions{keys: nil, more: 0},
		cut: false, failed: 0,
	}
	var names []string
	var get, actionable bool
	var queried bool
	for _, capability := range t.Capabilities {
		switch capability.Operation {
		case resourcev2.OperationGet:
			get = true
			names = append(names, "get")
		case resourcev2.OperationEnumerate:
			names = append(names, "enumerate")
		case resourcev2.OperationNativeQuery:
			// The languages are the type's, not the capability's: one that is declared again adds nothing.
			if !queried {
				queried = true
				names = append(names, queryNames(t, left)...)
			}
		case resourcev2.OperationCreate:
			names = append(names, "create")
		case resourcev2.OperationMutationUpdate:
			names = append(names, "update")
		case resourcev2.OperationDelete:
			names = append(names, "delete")
		case resourcev2.OperationAction:
			// The hub runs a resource action only as a prepared one: what a plugin cannot run is not offered.
			actionable = answer.Features.Has(resourcev2.FeaturePreparedActions)
		case resourcev2.OperationSourceUpdates:
			// An agent reads; it follows nothing.
		}
	}
	if get && answer.Features.Has(resourcev2.FeatureHealth) {
		names = append(names, opEvents, opHealth)
	}
	if answer.Metrics != nil && answer.Metrics(t.Type) {
		names = append(names, opMetrics)
	}
	if answer.Logs != nil && answer.Logs(t.Type) {
		names = append(names, opLogs)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	said := strings.Join(slices.Concat(
		[]string{facet.Type, facet.Kind, facet.Group}, facet.ShortNames, []string{""}, facet.Categories, []string{""}, state.keywords,
	), "\x00")
	state.face = contentDigest(said)
	state.ops = make([]opFact, 0, len(names))
	for _, name := range names {
		state.ops = append(state.ops, opFact{name: name, id: resourceID(plugin, LaneOp, t.Type, name), digest: contentDigest(name, said)})
	}
	state.opsKey = contentDigest(names...)
	// pending and indexed are what they are within the bound: admitTypes drops them past it.
	state.actionable, state.pending, state.indexed = actionable, actionable, !actionable
	return state, true
}

// queryNames are the operations of the query languages of t that can be shown; the others are added to left.
func queryNames(t *resourcev2.ResourceType, left *omissions) []string {
	var names []string
	for i := range t.NativeQueries {
		language := &t.NativeQueries[i]
		if !agentout.ShownAsIs(language.Language, agentout.LabelBytes) || !ShowableSchema(&language.InputSchema) {
			left.add("language", t.Type, language.Language)
			continue
		}
		names = append(names, opQuery+language.Language)
	}
	return names
}

func contentDigest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// admitActions are what the entries of the actions of a type that an agent is offered are made of, the first limit of them
// by id, what of them has no entry, and whether any is past the limit.
func admitActions(plugin string, t *typeState, list []sdkaction.Descriptor, limit int) ([]actionFact, omissions, bool) {
	var left omissions
	var cut bool
	eligible := make([]*sdkaction.Descriptor, 0, len(list))
	for i := range list {
		d := &list[i]
		if !EligibleResourceAction(d) {
			continue
		}
		if !agentout.ShownAsIs(d.ID, agentout.LabelBytes) || !ShowableSchema(d.ParamsSchema) {
			left.add("action", t.id, d.ID)
			continue
		}
		eligible = append(eligible, d)
	}
	slices.SortStableFunc(eligible, func(x, y *sdkaction.Descriptor) int { return cmp.Compare(x.ID, y.ID) })
	out := make([]actionFact, 0, min(len(eligible), limit))
	for i, d := range eligible {
		if i > 0 && d.ID == eligible[i-1].ID {
			continue
		}
		digest, err := sdkaction.DescriptorDigest(*d)
		if err != nil {
			continue
		}
		id, variant := resourceID(plugin, LaneAction, t.id, d.ID), contentDigest(digest, t.face)
		if len(out) >= limit {
			cut = true
			left.addKey(declarationKey{id, variant}.digest())
			continue
		}
		title := titleText(d.Label)
		if title == "" {
			title = titleText(d.ID)
		}
		out = append(out, actionFact{
			id: id, digest: digest, variant: variant,
			name: d.ID, title: title, summary: summaryText(d.Description), keywords: keywordList(d.Keywords), effect: d.Effect,
			hints: Hints{
				ReadOnly: d.Effect == sdkaction.EffectRead, Destructive: d.Effect == sdkaction.EffectDestructive,
				Idempotent: d.Idempotent, OpenWorld: d.OpenWorld,
			},
			scope: d.Scope,
		})
	}
	return out, left, cut
}

// newActionEntry is the entry of the action that fact was read from.
func newActionEntry(plugin string, fact *actionFact, facet *ResourceFacet) *Entry {
	return &Entry{
		ID: "", Plugin: plugin, Lane: LaneAction, Name: fact.name, Title: fact.title, Summary: fact.summary,
		Keywords: fact.keywords, Resource: facet, Effect: fact.effect, Hints: fact.hints,
		TrustedRead: trustedRead(LaneAction, fact.name, fact.effect), Scope: fact.scope, Owner: "", Connections: nil,
		MoreConnections: 0, PolicyKey: policyKey(LaneAction, plugin, fact.name), Digest: fact.digest, Generation: 0,
		descriptor: nil, mcpName: "", variant: fact.variant,
	}
}

// newOpEntry is the entry of an operation of a type. Its words are the host's, but for the type's own cleaned ones.
func newOpEntry(plugin, name, digest string, facet *ResourceFacet, keywords []string) *Entry {
	kind, title := "", "Scope values"
	if facet != nil {
		kind, title = facet.Kind, titleText(facet.Kind+" "+name)
	}
	var summary string
	effect, scope := sdkaction.EffectRead, sdkaction.ScopeInstance
	switch name {
	case "get":
		summary = "Get one " + kind + "."
	case "enumerate":
		summary, scope = "List "+kind+" resources.", sdkaction.ScopeType
	case "create":
		summary, effect, scope = "Create a "+kind+".", sdkaction.EffectWrite, sdkaction.ScopeType
	case "update":
		summary, effect = "Update one "+kind+".", sdkaction.EffectWrite
	case "delete":
		summary, effect = "Delete one "+kind+".", sdkaction.EffectDestructive
	case opEvents:
		summary = "Read the recent events of one " + kind + "."
	case opHealth:
		summary = "Read the health of one " + kind + "."
	case opMetrics:
		summary = "Read the metrics of one " + kind + "."
	case opLogs:
		summary = "Read the logs of one " + kind + "."
	case opScopeValues:
		summary, scope = "List the values of a query dimension.", sdkaction.ScopeConnection
	default:
		// The entry's name holds the language exactly; its words are redacted as any text of a plugin.
		summary, scope = "Query "+kind+" resources with "+titleText(strings.TrimPrefix(name, opQuery))+".", sdkaction.ScopeType
	}
	// An operation is a read, or it may change anything: as the relay's own hints say it.
	read := trustedRead(LaneOp, name, effect)
	return &Entry{
		ID: "", Plugin: plugin, Lane: LaneOp, Name: name, Title: title,
		Summary: cutRunes(summary, sdkaction.MaxFirstSentenceRunes), Keywords: keywords, Resource: facet, Effect: effect,
		Hints:       Hints{ReadOnly: read, Destructive: !read, Idempotent: read, OpenWorld: true},
		TrustedRead: read, Scope: scope, Owner: "", Connections: nil, MoreConnections: 0,
		PolicyKey: policyKey(LaneOp, plugin, name), Digest: digest, Generation: 0, descriptor: nil, mcpName: "", variant: "",
	}
}

// sameFacet says that two entries say the same of their type.
func sameFacet(a, b *ResourceFacet) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a == b || a.Type == b.Type && a.Kind == b.Kind && a.Group == b.Group && a.ActionsIndexed == b.ActionsIndexed &&
		slices.Equal(a.ShortNames, b.ShortNames) && slices.Equal(a.Categories, b.Categories)
}
