package access

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The anchor of a call.
//
// The UI of a plugin reads the connections of its own plugin, and one thing more: the resource that the page it is on is about, which belongs to another plugin. A contribution on another plugin's
// page is asked what of its own resources that resource is linked to, and nothing it is told of the other plugin's resources is its to read. That one resource is the anchor of the call: the root that
// the call starts from, and never a source of other resources. The host supplies an [AnchorTarget] for the page or a handle it opened. The rules admit at most one per call.
//
// An anchor is not a connection the caller reads. It is returned apart from [Reach.Allow], so that whoever asks the history can tell the root from what the caller reads, and the one population that
// holds the root, narrowed to the scope of the root, is what the history is asked about besides it. The rest of that population is not the caller's: whoever asks it for the resources around the
// root must drop every resource of the population but the root before it says anything of what it got.

// Anchors says whether a kind of caller may name an anchor in a call: the UI of a plugin may. A plugin's backend, a window, an agent, an automation and the host read what their rules say and name
// no root of another plugin's. The switch names every kind, as extentOf does, so that a kind added to the invocation package without a case here names none.
func Anchors(kind invocation.Kind) bool {
	switch kind {
	case invocation.KindPluginUI:
		return true
	case invocation.KindHost, invocation.KindWindow, invocation.KindPlugin, invocation.KindAgent, invocation.KindAutomation:
		return false
	}
	return false
}

// AnchorTarget names the host-approved root for a reach. The route's plugin and the address's provider need not be the same.
func AnchorTarget(plugin, connection string, address resourcev2.ResourceAddress) invocation.Target {
	target := invocation.ResourceTarget(plugin, connection, address)
	target.Scope["resource-provider"] = address.Provider
	return target
}

// Anchor is the one resource of another plugin that a call reads as its root.
type Anchor struct {
	// Key is the connection that holds the resource.
	Key Key
	// Root names the resource in the history's terms.
	Root graphhistory.Ref
	// Populations are what the history is asked about besides [Reach.Allow] to find the root: the one population of the root, in its scope.
	Populations []graphhistory.Population
}

// anchored is an anchor as the reach keeps it, and what the host said of its connection.
type anchored struct {
	key Key
	// target is the target the call named it with, which is what [Reach.Ref] holds a resource to: the exact object, and no other of its connection.
	target invocation.Target
	// reads says that the connection observes the type of the resource in its scope, so that the history can be asked for it. The rest of the fields are set only then.
	reads       bool
	root        graphhistory.Ref
	reader      reader
	populations []graphhistory.Population
}

// Anchor returns the anchor of the call: the resource of another plugin that the caller named and the rules admitted as its root. It reports false for a call that named none, for one whose
// caller may not name one, and for one whose connection does not read the type of the resource in its scope just now, which [Reach.Ref] then says why. The call lists the connection of the
// anchor first among its [Reach.Connections], with why it reads nothing when it reads nothing, and counts it in no population of [Reach.Allow].
func (r Reach) Anchor() (Anchor, bool) {
	if r.anchor == nil || !r.anchor.reads {
		return Anchor{Key: Key{Plugin: "", Connection: ""}, Root: graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, Populations: nil}, false
	}
	return Anchor{Key: r.anchor.key, Root: r.anchor.root, Populations: r.anchor.populations}, true
}

// refOfAnchor is [Reach.Ref] for a connection that holds the anchor. It names the anchor and no other resource of its connection: any other is [NotPermitted], as a resource of a
// connection that the rules refuse is, so that it is told alike whether it exists or not.
func (r Reach) refOfAnchor(plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) (graphhistory.Ref, Reason) {
	var none graphhistory.Ref
	a := r.anchor
	if !sameObject(a.target, AnchorTarget(plugin, route.Connection, reference.Address)) {
		return none, NotPermitted
	}
	if asked := r.asked(a.key); asked != nil && asked.Reason != Reads {
		if asked.Reason == NeverRecorded && asked.plans(reference.Address.Type) {
			return none, NotObserved
		}
		return none, asked.Reason
	}
	if !a.reads {
		return none, Unlisted
	}
	return a.root, Reads
}

// Apart from the exact root, the anchor names only the population holding it.
func (a *anchored) holdsPopulation(ref *graphhistory.Ref) bool {
	return a.reads && ref.Name == "" && ref.Environment == a.root.Environment && ref.Type == a.root.Type && ref.Scope == a.root.Scope
}

// sameObject says whether two targets name one object of one connection: the same plugin, connection, type, identifier, authority and scope.
func sameObject(a, b invocation.Target) bool {
	return a.Provider == b.Provider && a.Connection == b.Connection && a.ResourceType == b.ResourceType && a.Object == b.Object && a.Action == b.Action && maps.Equal(a.Scope, b.Scope)
}

// targetScope is the identity dimensions of the object a target names, as [invocation.ResourceTarget] wrote them, and false for a target that does not carry them.
func targetScope(target invocation.Target) ([]resourcev2.ScopeEntry, bool) {
	encoded, present := target.Scope["resource-scope"]
	if !present {
		return nil, false
	}
	var scope []resourcev2.ScopeEntry
	if err := json.Unmarshal([]byte(encoded), &scope); err != nil {
		return nil, false
	}
	return scope, true
}

// windowRule is the rule of a window, which a caller that names an anchor is held to: the anchor is admitted when the window the caller is in may read its connection.
func windowRule() rule {
	return rule{extent: extentOf(invocation.KindWindow), plugin: "", grant: Key{Plugin: "", Connection: ""}, session: "", agents: nil, host: false, anchors: false}
}

// admitsAnchor says whether the rule admits a target as the anchor of a call: its caller may name one, the target names an object of a type in a connection of another plugin than its own,
// that connection is not the host's own source, and the window of the caller may read it.
func (r rule) admitsAnchor(target *invocation.Target) bool {
	key := Key{Plugin: target.Provider, Connection: target.Connection}
	if !r.anchors || r.plugin == "" || key.Plugin == "" || key.Connection == "" || key.Plugin == r.plugin || key == HostKey() || target.Object == "" || target.ResourceType == "" {
		return false
	}
	if _, present := target.Scope["resource-provider"]; !present {
		return false
	}
	if _, valid := targetScope(*target); !valid {
		return false
	}
	return windowRule().permits(key)
}

// anchorIn takes the anchor out of the targets of a call: the first target that the rule admits as one, and the targets that are left. A second target that names an object of another plugin's
// connection stays among them, and the rules refuse it as they refuse every connection of another plugin.
func (r rule) anchorIn(targets []invocation.Target) (*invocation.Target, []invocation.Target) {
	if !r.anchors {
		return nil, targets
	}
	for i := range targets {
		if r.admitsAnchor(&targets[i]) {
			anchor := targets[i]
			return &anchor, slices.Concat(targets[:i], targets[i+1:])
		}
	}
	return nil, targets
}

// AnchorReach is the reach of a call that reads one anchor and, so far, nothing of its caller's own connections: following links from the anchor adds those, each as it is read for a link (see
// [LinkWalk.Extend]). It fails with [ErrDenied] for a caller that may not name the target as its anchor.
func (p *Policy) AnchorReach(ctx context.Context, caller invocation.Principal, target invocation.Target) (Reach, error) {
	permit, err := p.ruleOf(caller)
	if err != nil {
		return Reach{}, err
	}
	anchor, _ := permit.anchorIn([]invocation.Target{target})
	if anchor == nil {
		return Reach{}, ErrDenied
	}
	var reach Reach
	reach.bound = permit.extent == readsOwnPlugin
	return p.withAnchor(ctx, reach, *anchor)
}

// withAnchor adds the anchor to the reach of the other targets of a call, and lists its connection first. The host is asked what the connection observes of the type of the anchor, as it is for
// every connection, and what the connection reads is narrowed to the scope of the anchor: the rest of the scope, and the rest of the type, are not the caller's.
func (p *Policy) withAnchor(ctx context.Context, reach Reach, target invocation.Target) (Reach, error) {
	scope, _ := targetScope(target) // The rule admitted the target, which has one.
	key := Key{Plugin: target.Provider, Connection: target.Connection}
	w := newWalk(p, 1)
	w.list(key, true)
	if err := w.read(ctx, &w.connections[0], target.ResourceType); err != nil {
		return Reach{}, err
	}
	found := &anchored{
		key: key, target: target, reads: false, root: graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, reader: newReader(Key{Plugin: "", Connection: ""}, "", nil), populations: nil,
	}
	if w.connections[0].Reason == Reads && len(w.readers) == 1 && len(w.readers[0].types) == 1 {
		held := w.readers[0]
		observed := held.types[0]
		scopeKey := ScopeKey(scope)
		if held.provider == target.Scope["resource-provider"] && observed.Authority == target.Scope["authority"] && observed.covers(scopeKey) {
			observed.Scopes = []string{scopeKey}
			found.reads = true
			found.reader = newReader(held.key, held.provider, []Observed{observed})
			found.root = graphhistory.Ref{Environment: observed.Environment, Type: observed.Type, Scope: scopeKey, Name: target.Object}
			found.populations = []graphhistory.Population{{Environment: observed.Environment, Type: observed.Type, Scope: scopeKey}}
		}
	}
	reach.anchor = found
	reach.connections = slices.Insert(reach.connections, 0, w.connections[0])
	if !w.retryAt.IsZero() && (reach.retryAt.IsZero() || w.retryAt.Before(reach.retryAt)) {
		reach.retryAt = w.retryAt
	}
	return reach, nil
}
