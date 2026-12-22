package toolcatalog

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	// omitted counts the types and query languages that have no entry.
	omitted     int
	scopeValues bool
	// seen is the last mark that was taken into account.
	seen uint64
}

// typeState is what the fill read of one type. It is replaced, never changed, once a generation may show it.
type typeState struct {
	id     string
	digest [sha256.Size]byte
	ops    []opFact
	// facet is what the type's entries say of it, with ActionsIndexed set.
	facet    *ResourceFacet
	keywords []string
	// within says that the type is one of the first maxIndexedTypes. pending says that its actions are to be read, and
	// indexed that nothing of them is missing.
	within, pending, indexed bool
	actions                  []actionFact
	// left counts the actions that cannot be shown.
	left int
}

func compareTypeID(t *typeState, id string) int { return cmp.Compare(t.id, id) }

// opFact is one operation of a type.
type opFact struct{ name, id, digest string }

// actionFact is the entry of one action of a type.
type actionFact struct {
	id, digest string
	entry      *Entry
}

// admitTypes is what of a connection's types the index has: each admitted type with its operations.
func admitTypes(plugin string, answer ResourceTypes, l limits) *routeState {
	out := &routeState{
		provider: answer.Catalog.Provider, revision: answer.Catalog.Revision, types: nil, omitted: 0, scopeValues: false, seen: 0,
	}
	declared := answer.Catalog.Types
	admitted := make(map[string]bool, min(len(declared), l.types))
	first := firstIDs{limit: l.types, kept: nil}
	shown := make([]bool, len(declared))
	total := 0
	for i := range declared {
		if shown[i] = ShowableType(&declared[i], answer.Catalog.Provider); !shown[i] {
			out.omitted++
			continue
		}
		total++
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
			continue
		}
		admitted[t.Type] = true
		state, unshown, ok := admitType(plugin, t, answer)
		out.omitted += unshown
		if !ok {
			out.omitted++
			continue
		}
		out.types = append(out.types, state)
		out.scopeValues = out.scopeValues || answer.Features.Has(resourcev2.FeatureScopeValues) && len(t.QueryDimensions) > 0
	}
	out.omitted += max(total-l.types, 0)
	slices.SortFunc(out.types, func(a, b *typeState) int { return cmp.Compare(a.id, b.id) })
	for i, state := range out.types {
		state.within = i < l.indexed
		state.pending = state.within && state.pending
		// A type within the bound that declares no action has all of them.
		state.setIndexed(state.within && state.indexed)
	}
	return out
}

// setIndexed says whether nothing of the type's actions is missing, in the type and in what its entries say of it.
func (t *typeState) setIndexed(indexed bool) {
	t.indexed = indexed
	if t.facet.ActionsIndexed != indexed {
		facet := *t.facet
		facet.ActionsIndexed = indexed
		t.facet = &facet
	}
}

// declaredType encodes a type as it is declared: its own encoding refuses a declaration that breaks an author's rule, and
// the digest only tells whether the declaration moved.
type declaredType resourcev2.ResourceType

// admitType is one type with its operations, and how many of its query languages cannot be shown.
func admitType(plugin string, t *resourcev2.ResourceType, answer ResourceTypes) (*typeState, int, bool) {
	encoded, err := json.Marshal((*declaredType)(t))
	if err != nil {
		return nil, 0, false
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
		id: t.Type, digest: sha256.Sum256(encoded), ops: nil, facet: facet, keywords: keywordList(t.Keywords),
		within: false, pending: false, indexed: true, actions: nil, left: 0,
	}
	var names []string
	var get, actionable bool
	var unshown int
	for _, capability := range t.Capabilities {
		switch capability.Operation {
		case resourcev2.OperationGet:
			get = true
			names = append(names, "get")
		case resourcev2.OperationEnumerate:
			names = append(names, "enumerate")
		case resourcev2.OperationNativeQuery:
			for i := range t.NativeQueries {
				language := &t.NativeQueries[i]
				if !agentout.ShownAsIs(language.Language, agentout.LabelBytes) || !ShowableSchema(&language.InputSchema) {
					unshown++
					continue
				}
				names = append(names, opQuery+language.Language)
			}
		case resourcev2.OperationCreate:
			names = append(names, "create")
		case resourcev2.OperationMutationUpdate:
			names = append(names, "update")
		case resourcev2.OperationDelete:
			names = append(names, "delete")
		case resourcev2.OperationAction:
			actionable = true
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
	state.ops = make([]opFact, 0, len(names))
	for _, name := range names {
		state.ops = append(state.ops, opFact{name: name, id: resourceID(plugin, LaneOp, t.Type, name), digest: contentDigest(name, said)})
	}
	// pending and indexed are what they are within the bound: admitTypes drops them past it.
	state.pending, state.indexed = actionable, !actionable
	return state, unshown, true
}

func contentDigest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// admitActions are the entries of the actions of a type that an agent is offered, at most limit of them, and how many cannot
// be shown or are past the limit.
func admitActions(plugin string, facet *ResourceFacet, list []sdkaction.Descriptor, limit int) ([]actionFact, int) {
	out := make([]actionFact, 0, min(len(list), limit))
	seen := make(map[string]bool, min(len(list), limit))
	var left int
	for i := range list {
		d := &list[i]
		if !EligibleResourceAction(d) {
			continue
		}
		if !agentout.ShownAsIs(d.ID, agentout.LabelBytes) || !ShowableSchema(d.ParamsSchema) || len(out) == limit {
			left++
			continue
		}
		digest, err := sdkaction.DescriptorDigest(*d)
		if err != nil || seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		title := titleText(d.Label)
		if title == "" {
			title = titleText(d.ID)
		}
		out = append(out, actionFact{id: resourceID(plugin, LaneAction, facet.Type, d.ID), digest: digest, entry: &Entry{
			ID: "", Plugin: plugin, Lane: LaneAction, Name: d.ID, Title: title, Summary: summaryText(d.Description),
			Keywords: keywordList(d.Keywords), Resource: facet, Effect: d.Effect,
			Hints: Hints{
				ReadOnly: d.Effect == sdkaction.EffectRead, Destructive: d.Effect == sdkaction.EffectDestructive,
				Idempotent: d.Idempotent, OpenWorld: d.OpenWorld,
			},
			TrustedRead: trustedRead(LaneAction, d.ID, d.Effect), Scope: d.Scope, Owner: "", Connections: nil, MoreConnections: 0,
			PolicyKey: policyKey(LaneAction, plugin, d.ID), Digest: digest, Generation: 0, descriptor: nil, mcpName: "",
		}})
	}
	return out, left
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
		summary, scope = "Query "+kind+" resources with "+strings.TrimPrefix(name, opQuery)+".", sdkaction.ScopeType
	}
	// An operation is a read, or it may change anything: as the relay's own hints say it.
	read := trustedRead(LaneOp, name, effect)
	return &Entry{
		ID: "", Plugin: plugin, Lane: LaneOp, Name: name, Title: title,
		Summary: cutRunes(summary, sdkaction.MaxFirstSentenceRunes), Keywords: keywords, Resource: facet, Effect: effect,
		Hints:       Hints{ReadOnly: read, Destructive: !read, Idempotent: read, OpenWorld: true},
		TrustedRead: read, Scope: scope, Owner: "", Connections: nil, MoreConnections: 0,
		PolicyKey: policyKey(LaneOp, plugin, name), Digest: digest, Generation: 0, descriptor: nil, mcpName: "",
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
