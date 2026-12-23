package graphquery

import (
	"cmp"
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// ConnectionDeclarations is what the host says one open connection's types declare that can link them (see [LinkSource.Declared]).
type ConnectionDeclarations struct {
	Plugin     string
	Connection string
	// Planned is false while the host has no plan from the connection's catalog, or an outdated one: what its types declare is then not known.
	Planned bool
	// Types are every type of the catalog.
	Types []TypeDeclaration
}

// TypeDeclaration is what one type declares that can link its members to others.
type TypeDeclaration struct {
	Type string
	// Holds are the kinds of key that identify its members, and Refers the ones they refer to, under a relationship.
	Holds  []string
	Refers []TypeReference
	// Targets are the types of the same connection that a relationship it declares points at.
	Targets []string
}

// TypeReference is a kind of key that a type refers to.
type TypeReference struct {
	Kind         string
	Relationship string
}

// LinkedTypesState says how much a list of linked types says.
type LinkedTypesState string

const (
	// LinkedTypesListed means the list is every type that what the types declare can join to the one asked about. A type may also report links that it does not declare, which no list has.
	LinkedTypesListed LinkedTypesState = "listed"
	// LinkedTypesNotKnownYet means some connection has not said yet what its types declare: the list may lack some, and may be empty.
	LinkedTypesNotKnownYet LinkedTypesState = "notKnownYet"
	// LinkedTypesUnknownType means the connection has no type of that name.
	LinkedTypesUnknownType LinkedTypesState = "unknownType"
)

// LinkedType is a type whose members can link to those of the type asked about.
type LinkedType struct {
	PluginID string `json:"pluginID"`
	Type     string `json:"type"`
	// Weak means only a weak rule joins them: a person who has the probable links off is shown none.
	Weak bool `json:"weak"`
}

// LinkedTypes is what can link to a type, from what types declare and the rules that join keys: not from what is linked now.
type LinkedTypes struct {
	State LinkedTypesState `json:"state"`
	// Types are sorted by plugin and type, at most [MaxCountTypes]; Truncated says that there are more.
	Types     []LinkedType `json:"types"`
	Truncated bool         `json:"truncated"`
}

// linkableTypes is [LinkedTypes] of a type of the connection (`plugin`, `connection`), over what each of `declared` says and the rules in force.
func linkableTypes(declared []ConnectionDeclarations, rules []graphhistory.KeyLinkRule, plugin, connection, typ string) LinkedTypes {
	out := LinkedTypes{State: LinkedTypesListed, Types: []LinkedType{}, Truncated: false}
	var own *ConnectionDeclarations
	for i := range declared {
		if declared[i].Plugin == plugin && declared[i].Connection == connection {
			own = &declared[i]
		}
		if !declared[i].Planned {
			out.State = LinkedTypesNotKnownYet
		}
	}
	if own == nil || !own.Planned {
		out.State = LinkedTypesNotKnownYet
		return out
	}
	n := slices.IndexFunc(own.Types, func(one TypeDeclaration) bool { return one.Type == typ })
	if n < 0 {
		out.State = LinkedTypesUnknownType
		return out
	}
	for one, probable := range joinedTypes(declared, rules, own, &own.Types[n]) {
		one.Weak = probable
		out.Types = append(out.Types, one)
	}
	slices.SortFunc(out.Types, func(a, b LinkedType) int {
		return cmp.Or(cmp.Compare(a.PluginID, b.PluginID), cmp.Compare(a.Type, b.Type))
	})
	if len(out.Types) > MaxCountTypes {
		out.Types, out.Truncated = out.Types[:MaxCountTypes], true
	}
	return out
}

// joinedTypes are the types that something joins to `self`, a type of the connection `own`, each with whether only weak rules do.
func joinedTypes(declared []ConnectionDeclarations, rules []graphhistory.KeyLinkRule, own *ConnectionDeclarations, self *TypeDeclaration) map[LinkedType]bool {
	weak := make(map[LinkedType]bool)
	for i := range declared {
		of := &declared[i]
		if !of.Planned {
			continue
		}
		for j := range of.Types {
			joined, probable := typesJoin(rules, own, of, self, &of.Types[j])
			if !joined {
				continue
			}
			key := LinkedType{PluginID: of.Plugin, Type: of.Types[j].Type, Weak: false}
			before, seen := weak[key]
			weak[key] = probable && (before || !seen)
		}
	}
	return weak
}

// typesJoin says whether something joins `self`, a type of the connection `own`, with `other`, a type of the connection `of`, and whether only weak rules do.
func typesJoin(rules []graphhistory.KeyLinkRule, own, of *ConnectionDeclarations, self, other *TypeDeclaration) (joined, weak bool) {
	// A relationship joins the types of one connection alone.
	if of == own && (slices.Contains(self.Targets, other.Type) || slices.Contains(other.Targets, self.Type)) {
		return true, false
	}
	// A value that two resources are both known by is one thing seen twice: two types of one plugin do not share it, so it offers neither for the other.
	siblings := of.Plugin == own.Plugin && other.Type != self.Type
	for k := range rules {
		if siblings && rules[k].Join == graphhistory.JoinHolders || !ruleJoins(&rules[k], self, other) {
			continue
		}
		if rules[k].Strength != graphhistory.KeyWeak {
			return true, false
		}
		joined, weak = true, true
	}
	return joined, weak
}

// ruleJoins says whether a rule can join a member of one type with a member of the other, from what the two declare.
func ruleJoins(rule *graphhistory.KeyLinkRule, a, b *TypeDeclaration) bool {
	holds := func(t *TypeDeclaration, kind string) bool { return slices.Contains(t.Holds, kind) }
	refers := func(t *TypeDeclaration) bool {
		return slices.Contains(t.Refers, TypeReference{Kind: rule.Kind, Relationship: rule.Relationship})
	}
	switch rule.Join {
	case graphhistory.JoinReference:
		return refers(a) && holds(b, rule.Kind) || refers(b) && holds(a, rule.Kind)
	case graphhistory.JoinHolders:
		return holds(a, rule.Kind) && holds(b, rule.Kind)
	case graphhistory.JoinPair:
		return holds(a, rule.Kind) && holds(a, rule.With) && holds(b, rule.Kind) && holds(b, rule.With)
	}
	return false
}

// LinkedTypesOf keeps [CatalogResult.LinkedTypes] to one plugin's: its own connections are read and no other, so that nothing of another plugin's is in the answer. It is what a page of the plugin is told.
func LinkedTypesOf(plugin string) Option {
	return func(o *options) { o.typesOf = plugin }
}

// linkedTypes is the answer to [CatalogRequest.Type], from every connection the caller may read, not the one the catalog is of alone: a key joins across connections. Where `of` names a plugin, its connections alone are read, by the rules
// that they alone make (see [LinkSource.RulesFor]). Nil for a caller that follows no link, and where no type is asked about.
func (c *call) linkedTypes(ctx context.Context, target Target, typ, of string) (*LinkedTypes, error) {
	src := c.hub.links
	var listed *LinkedTypes
	if typ == "" || src == nil || !c.hub.linkCaller(ctx, c.principal) || !c.hub.gate.Active() {
		return listed, nil
	}
	reach, err := c.declaringReach(ctx, of)
	if err != nil {
		return nil, c.words(ctx, err)
	}
	asked := access.Key{Plugin: target.PluginID, Connection: target.Route.Connection}
	var allowed []access.Key
	capped := false
	for _, connection := range reach.Connections() {
		if of != "" && connection.Plugin != of {
			continue
		}
		if readsReason(connection.Reason) {
			allowed = append(allowed, connection.Key)
		} else if connection.Reason == access.Capped && connection.Key != asked {
			capped = true
		}
	}
	// The connection asked about is one the call reads, whatever else the bounds of a read left out.
	if !slices.Contains(allowed, asked) && slices.Contains(c.readableCatalogs(), asked) {
		allowed = append(allowed, asked)
	}
	rules := src.Rules()
	if of != "" {
		rules = src.RulesFor(allowed)
	}
	found := linkableTypes(src.Declared(allowed), rules, target.PluginID, target.Route.Connection, typ)
	if capped && found.State == LinkedTypesListed {
		found.State = LinkedTypesNotKnownYet
	}
	return &found, nil
}

// declaringReach is what [call.linkedTypes] walks: every connection the caller may read, or those of the plugin `of` alone.
func (c *call) declaringReach(ctx context.Context, of string) (access.Reach, error) {
	request, admitted := invocation.FromContext(ctx)
	switch {
	case admitted && of != "":
		return c.hub.policy.ExpandedWatchOf(ctx, &request, of)
	case admitted && c.principal.Kind() == invocation.KindWindow:
		return c.hub.policy.ExpandedWatch(ctx, &request)
	}
	return c.hub.policy.Reach(ctx, c.principal, nil)
}
