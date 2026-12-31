package resource

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// graphLinkSource is what the hub joins the live ends of keys through, from what the host holds: the live key index that the ingest fills, the rules that the host derived from the catalogs it
// admitted, the policy that says which kinds are stored as a hash, and the binding of each route, which names the resources of a connection. It holds nothing of its own and answers for every
// connection that is open, whoever asks: what a caller may read is the hub's to decide, from the reach of the call, and the hub is the one reader of it. It is never a service of a window.
type graphLinkSource struct{ ingest *GraphIngest }

var _ graphquery.LinkSource = graphLinkSource{ingest: nil}

// Follows says whether the host keeps an index of keys: a build without a history installs none.
func (s graphLinkSource) Follows() bool { return s.ingest.keyFeed() != nil }

// DeclaredKind resolves a plugin kind only from readable catalogs. A single find cannot compare two different normalizations of the same kind.
func (s graphLinkSource) DeclaredKind(allowed []access.Key, name string) (link.Kind, bool) {
	var none link.Kind
	catalog := s.ingest.ruleSet
	if catalog == nil {
		return none, false
	}
	spec, owner := catalog.declaredKind(allowed, name)
	if owner == "" {
		return none, false
	}
	kind, err := link.NewKind(owner, spec)
	return kind, err == nil
}

// Hash uses the same bounded key preparation as the writers. A host without custody never searches by a plain value instead.
func (s graphLinkSource) Hash(ctx context.Context, kind, value string) (string, bool) {
	hasher := s.ingest.keyPolicy().prepared(ctx, s.ingest.clock)
	if hasher == nil {
		return "", false
	}
	return hasher.Hash(kind, value)
}

func (s graphLinkSource) index() *links.Index { return s.ingest.linkIndex.index.Load() }

func (s graphLinkSource) Holders(ctx context.Context, plugin, connection string, digest links.Digest, offset int, page []links.Resource) (int, int, error) {
	if index := s.index(); index != nil {
		return index.Holders(ctx, plugin, connection, digest, offset, page)
	}
	return 0, 0, ctx.Err()
}

// Keys is [links.Reader.Keys]: the keys a resource carries, as the index holds them.
func (s graphLinkSource) Keys(resource links.Resource, into []links.Key) ([]links.Key, bool) {
	if index := s.index(); index != nil {
		return index.Keys(resource, into)
	}
	return into, false
}

// Lookup is [links.Reader.Lookup]: the resources of every open connection that carry a key.
func (s graphLinkSource) Lookup(digest links.Digest, into []links.Hit) []links.Hit {
	if index := s.index(); index != nil {
		return index.Lookup(digest, into)
	}
	return into
}

// States is [links.Reader.States]: what the index knows of each type that bears keys.
func (s graphLinkSource) Entry(resource links.Resource, into []links.Key) (links.Entry, bool) {
	index := s.index()
	if index == nil {
		return links.Entry{Incarnation: "", Keys: into}, false
	}
	return index.Entry(resource, into)
}

func (s graphLinkSource) States(into []links.TypeState) []links.TypeState {
	if index := s.index(); index != nil {
		return index.States(into)
	}
	return into
}

// Rules lists the rules that join keys that the host derived from the catalogs it admitted.
func (s graphLinkSource) Rules() []graphhistory.KeyLinkRule {
	if s.ingest.ruleSet == nil {
		return nil
	}
	return s.ingest.ruleSet.rules()
}

// RulesFor derives the rules from what the given connections declare and have configured, and from nothing else.
func (s graphLinkSource) RulesFor(of []access.Key) []graphhistory.KeyLinkRule {
	if s.ingest.ruleSet == nil {
		return nil
	}
	return s.ingest.ruleSet.rulesFor(of)
}

// Sensitive says whether the host stores the values of a kind as a keyed hash: the table of core kinds says so, or the host's own list does. A kind that a plugin adds is sensitive only when the
// host lists it, which is the one way a plugin's kind becomes one.
func (s graphLinkSource) Sensitive(kind string) bool {
	policy := s.ingest.keyPolicy()
	if core, known := link.Core().Lookup(kind); known {
		return policy.sensitive(core)
	}
	return policy != nil && policy.listed != nil && policy.listed(kind)
}

// Kinds describes just the catalogs this caller can read. Sensitivity is host policy, not a plugin declaration.
func (s graphLinkSource) Kinds(allowed []access.Key) []graphquery.KeyKind {
	if s.ingest.ruleSet == nil {
		return nil
	}
	kinds := s.ingest.ruleSet.kinds(allowed)
	for i := range kinds {
		kinds[i].Sensitive = s.Sensitive(kinds[i].Name)
	}
	return kinds
}

// HistoryHolds says whether these rules are in force and the history has accepted them. It waits for nothing: a set that the history is taking is not accepted yet.
func (s graphLinkSource) HistoryHolds(rules []graphhistory.KeyLinkRule) bool {
	if s.ingest.ruleSet == nil {
		return len(rules) == 0
	}
	return s.ingest.ruleSet.holds(rules)
}

// Declared is what the plans of the given connections that are open keep of what their catalogs' types declare that can link them.
func (s graphLinkSource) Declared(allowed []access.Key) []graphquery.ConnectionDeclarations {
	var out []graphquery.ConnectionDeclarations
	for _, held := range s.ingest.held() {
		if !slices.Contains(allowed, access.Key{Plugin: held.key.pluginID, Connection: held.key.connection}) {
			continue
		}
		plan, planned := s.plannedNow(held)
		one := graphquery.ConnectionDeclarations{Plugin: held.key.pluginID, Connection: held.key.connection, Planned: planned, Types: nil}
		if planned {
			one.Types = plan.declares
		}
		out = append(out, one)
	}
	return out
}

// plannedNow is the plan of a connection, and whether it is one of the catalog that the host holds of it: what a catalog added that the ingest has not heard of yet is not known.
func (s graphLinkSource) plannedNow(held *ingestConnection) (ingestPlan, bool) {
	plan, planned := held.currentPlan()
	if revision, read := s.ingest.ctrl.heldRevision(held.key.pluginID, held.key.connection); read && revision != plan.revision {
		planned = false
	}
	return plan, planned
}

// Bearing says which types of each open connection declare keys, from the plan of what is followed of it: those it follows that do, and those that do and that it left out. A type that declares
// none is not among them, and is named apart where it was left out of the recording. A connection that has no plan, or whose catalog changed since it was made, is said to have none yet: also while the catalog
// that the host holds of it is another than the plan's, before the ingest has heard of it, for what that catalog added is not known to bear no key.
func (s graphLinkSource) Bearing() []graphquery.KeyBearing {
	connections := s.ingest.held()
	out := make([]graphquery.KeyBearing, 0, len(connections))
	for _, held := range connections {
		plan, planned := s.plannedNow(held)
		bearing := graphquery.KeyBearing{Plugin: held.key.pluginID, Connection: held.key.connection, Planned: planned, Types: nil, LeftOut: nil}
		if bearing.Planned {
			for i := range plan.types {
				if plan.types[i].keys.declared() {
					bearing.Types = append(bearing.Types, plan.types[i].typ)
				}
			}
			for i := range plan.keyOnly {
				bearing.Types = append(bearing.Types, plan.keyOnly[i].typ)
			}
			for _, skip := range plan.skipped {
				if skip.keysOnly {
					bearing.Types = append(bearing.Types, skip.typ)
				} else {
					bearing.LeftOut = append(bearing.LeftOut, skip.typ)
				}
			}
		}
		out = append(out, bearing)
	}
	return out
}

// LiveOnly says so by the plan of the connection, also while one source of the type takes the place of another.
func (s graphLinkSource) LiveOnly(plugin, connection, typ string) bool {
	held := s.ingest.connection(plugin, connection)
	if held == nil {
		return false
	}
	plan, _ := held.currentPlan()
	return slices.ContainsFunc(plan.keyOnly, func(t ingestType) bool { return t.typ == typ })
}

// ListsEverywhere says so by the source that follows the type now: one that a plugin or a person holds to some scopes lists no other.
func (s graphLinkSource) ListsEverywhere(plugin, connection, typ string) bool {
	held := s.ingest.connection(plugin, connection)
	return held != nil && slices.ContainsFunc(held.running(), func(source *ingestSource) bool {
		return source.typ.typ == typ && source.typ.scopes.mode == ingestScopeWhole
	})
}

// LeavesOut reads the marks of the sources whose types hold the kind. The body of a resource that was not held whole left out a value of any kind.
func (s graphLinkSource) LeavesOut(plugin, connection, kind string) bool {
	held := s.ingest.connection(plugin, connection)
	return held != nil && slices.ContainsFunc(held.running(), func(source *ingestSource) bool {
		holds, _ := source.typ.keys.sides()
		if _, is := holds[kind]; !is {
			return false
		}
		for mark := range source.keyMarksNow() {
			if mark.Reason != graphextract.KeyUnresolved && (mark.Kind == kind || mark.Reason == graphextract.KeyUnread) {
				return true
			}
		}
		return false
	})
}

// HostNodes lists the nodes with keys that the writers of the host listed last.
func (s graphLinkSource) HostNodes() []hostgraph.Node {
	if host := s.ingest.host.Load(); host != nil {
		return host.Keyed()
	}
	return nil
}

// Binding names what the resources of a type of a connection are addressed by: the provider of the route and the authority its binding gives the type. It asks the plugin for the binding
// only when the host does not hold it already, as the host's own reads do.
func (s graphLinkSource) Binding(ctx context.Context, plugin, connection, typ string) (string, string, bool) {
	if plugin == access.HostPlugin && connection == access.HostConnection {
		return access.HostPlugin, access.HostAuthority, true
	}
	if s.ingest == nil || s.ingest.ctrl == nil || s.ingest.connection(plugin, connection) == nil {
		return "", "", false
	}
	binding, err := s.ingest.ctrl.bindingOf(ctx, plugin, resourcev2.AccessRoute{Connection: connection})
	if err != nil {
		return "", "", false
	}
	bound, bindable := binding.types[typ]
	if !bindable {
		return "", "", false
	}
	return binding.provider, bound.authority, true
}

// Indexing says what the index knows of the keys of one connection, and, when a person reads, asks for the polled types of it that are older than the bound to be listed again (see
// [GraphIngest.LinkIndexing]). The ingest checks no reach of its own: the hub asks for the connections the caller may read.
func (s graphLinkSource) Indexing(plugin, connection string, person bool) graphquery.LinkIndexing {
	return graphquery.LinkIndexing{Types: s.ingest.linkTypes(plugin, connection, person), Left: nil}
}
