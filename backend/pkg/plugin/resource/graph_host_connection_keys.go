package resource

import (
	"cmp"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The keys that a plugin lists with a connection from its own configuration (types.Connection.Keys): the origin and the certificate authority of the API server of a cluster, the account of a cloud
// profile. The plugin reads them without a call to the target, so they exist whether or not the connection is connected, and the host environment records them with the connection always: a node of a
// connection holds them while the connection is closed, and the history keeps them open across a connect and a disconnect. The keys that the plugin declares in its catalog come in addition while the
// connection is connected, and the history closes those at a disconnect (see [GraphIngest.identityOf]).
//
// The host records a configured key as it records a key of a catalog: written as its kind writes it, and as a keyed hash when its kind is sensitive. Only core kinds are configured keys. A plugin lists
// them to a host that announced the trait that carries them, and the SDK refuses a connection whose keys are not core kinds with values their kinds accept, on the way out and on the way in. The host
// holds them to the core table again, so that what it records never depends on what another SDK accepted: a key that the table refuses is left out and counted by [hostgraph.Marks], and its value
// is in no log and no error.

// configuredKeysOf returns the keys that a plugin lists with a connection from its own configuration, each written as its kind of the core table writes it, how many it left out because the host could
// not store them (see [connectionKeysIn]), and how many it left out because the table refuses them. Each key the plugin lists is one of the three: a key, a withheld one or a refused one.
func configuredKeysOf(connection types.Connection, policy *GraphKeyPolicy, prepare func() graphextract.KeyHasher) ([]graphhistory.Key, int, int) {
	if len(connection.Keys) == 0 {
		return nil, 0, 0
	}
	keys, withheld := connectionKeysIn(link.Core(), connection.Keys, policy, prepare)
	return keys, withheld, len(connection.Keys) - len(keys) - withheld
}

// signInKeys are the values that the ways a connection signs in name, as keys: their kinds and values. The settings of a way to sign in (a cluster, a region, a role) are no part of them, and reach nothing of
// the history.
func signInKeys(connection types.Connection) []link.ConnectionKey {
	if len(connection.SignIn) == 0 {
		return nil
	}
	keys := make([]link.ConnectionKey, len(connection.SignIn))
	for i, signIn := range connection.SignIn {
		keys[i] = link.ConnectionKey{Kind: signIn.Kind, Value: signIn.Value}
	}
	return keys
}

// configuredReferencesOf returns the values that a connection refers to under authenticates_with, as its plugin's own configuration says it signs in with them ([types.Connection.SignIn]), as
// [configuredKeysOf] returns the keys it holds: each written as its kind writes it, how many the host could not store, and how many the core table refuses. A connection that signs in with a
// profile is linked to the connections that hold the profile, and holds nothing of it itself: two connections that sign in with one profile are not one thing.
func configuredReferencesOf(connection types.Connection, policy *GraphKeyPolicy, prepare func() graphextract.KeyHasher) ([]graphhistory.Key, int, int) {
	listed := signInKeys(connection)
	if len(listed) == 0 {
		return nil, 0, 0
	}
	keys, withheld := connectionKeysIn(link.Core(), listed, policy, prepare)
	refused := len(listed) - len(keys) - withheld
	for i := range keys {
		keys[i].Relationship = string(resourcev2.RelAuthenticatesWith)
	}
	return keys, withheld, refused
}

// configuredKinds are the kinds of the keys that a connection holds from its plugin's own configuration, and of the values that it refers to from it, each sorted and once each.
type configuredKinds struct{ held, referred []string }

func (k configuredKinds) none() bool { return len(k.held) == 0 && len(k.referred) == 0 }

func (k configuredKinds) equal(other configuredKinds) bool {
	return slices.Equal(k.held, other.held) && slices.Equal(k.referred, other.referred)
}

// configuredKindsOf returns the kinds of the keys and references that a plugin lists with a connection from its own configuration and that the core table accepts: what the rules need of the
// connection. It reads them as [configuredKeysOf] and [configuredReferencesOf] do and asks nothing of the key custody, so that what the rules need of a connection does not depend on whether a value
// can be hashed now.
func configuredKindsOf(connection types.Connection) configuredKinds {
	return configuredKinds{held: coreKindsOf(connection.Keys), referred: coreKindsOf(signInKeys(connection))}
}

// coreKindsOf returns the kinds of the keys that the core table accepts, sorted, once each.
func coreKindsOf(keys []link.ConnectionKey) []string {
	core := link.Core()
	var kinds []string
	for _, key := range keys {
		if kind, known := core.Lookup(key.Kind); known {
			if _, accepted := kind.Normalize(key.Value); accepted {
				kinds = append(kinds, kind.Name)
			}
		}
	}
	slices.Sort(kinds)
	return slices.Compact(kinds)
}

// configuredKeyContribution is what the configured keys of the connections of a plugin add to the rules that join keys (see [keyRulesOf]): the kinds that the connections hold and refer to, and nothing of
// their values. configured holds the kinds of each connection (see [configuredKindsOf]). A connection holds the kinds of its own keys, so that a pair of kinds is in force when one
// connection holds both, as it is for the resources of a catalog; connections that hold the same kinds are one holder, so that what the connections of a plugin add does not depend on how many there are.
// A kind that a connection refers to is a reference under authenticates_with, which links the connection to what holds the value. It is none when no connection holds or refers to a key.
func configuredKeyContribution(plugin string, configured []configuredKinds) *keyContribution {
	core := link.Core()
	var kinds []keyKind
	var holders []keyHolder
	var references []keyReference
	listKind := func(name string) {
		if kind, known := core.Lookup(name); known && !slices.ContainsFunc(kinds, func(listed keyKind) bool { return listed.name == name }) {
			kinds = append(kinds, keyKind{name: kind.Name, cardinality: kind.Cardinality, strength: kind.Strength})
		}
	}
	for _, connection := range configured {
		for _, name := range connection.referred {
			reference := keyReference{kind: name, relationship: string(resourcev2.RelAuthenticatesWith)}
			if !slices.Contains(references, reference) {
				references = append(references, reference)
				listKind(name)
			}
		}
		if len(connection.held) == 0 || slices.ContainsFunc(holders, func(known keyHolder) bool { return slices.Equal(known.kinds, connection.held) }) {
			continue
		}
		holders = append(holders, keyHolder{name: plugin + "/", connection: true, kinds: connection.held})
		for _, name := range connection.held {
			listKind(name)
		}
	}
	if len(holders) == 0 && len(references) == 0 {
		return nil
	}
	slices.SortFunc(kinds, func(a, b keyKind) int { return cmp.Compare(a.name, b.name) })
	slices.SortFunc(holders, func(a, b keyHolder) int { return slices.Compare(a.kinds, b.kinds) })
	slices.SortFunc(references, func(a, b keyReference) int { return cmp.Compare(a.kind, b.kind) })
	return &keyContribution{plugin: plugin, specs: nil, kinds: kinds, references: references, holders: holders}
}

// onceKeyHasher returns what asks the key custody for its key at most once in a call, when the first value of a sensitive kind is hashed, and not before: the connections of one listing share the answer,
// so that a custody that does not answer costs one wait and not one for each connection, and a listing whose keys are none of a sensitive kind never touches it. It is for one goroutine.
func (g *GraphIngest) onceKeyHasher() func() graphextract.KeyHasher {
	var hasher graphextract.KeyHasher
	asked := false
	return func() graphextract.KeyHasher {
		if !asked {
			asked = true
			hasher = g.keyPolicy().prepared(g.ctx, g.clock)
		}
		return hasher
	}
}

// configuredKindsHeld says, for each plugin that the topic names (all of them when it is empty) that runs and whose list the host knows, the kinds that each connection holds and refers to from its plugin's
// own configuration: the connections that are inside the bound of a plugin, whatever order it lists them in, and none that the person does not record. A connection with no such kind is not among them, nor
// is a plugin that is not running. It reads the switches as they are in recording, and holds only kinds.
func (g *GraphIngest) configuredKindsHeld(topic string, recording func(pluginID, connection string) bool) map[ingestConnectionKey]configuredKinds {
	held := make(map[ingestConnectionKey]configuredKinds)
	for _, pluginID := range g.listedPlugins(topic) {
		// A plugin that is not running is not vouched for, whatever list the host still holds of it.
		if _, err := g.ctrl.getProvider(pluginID); err != nil {
			continue
		}
		connections := g.ctrl.getConnections(pluginID)
		_, chosen := chooseRecorded(pluginID, connections, hostgraph.MaxPerPlugin, recording)
		for _, i := range chosen {
			if kinds := configuredKindsOf(connections[i]); !kinds.none() {
				held[ingestConnectionKey{pluginID: pluginID, connection: connections[i].ID}] = kinds
			}
		}
	}
	return held
}

// followConfiguredKeys gives the key catalog what the connections that the person records hold from their plugins' own configuration, for the plugins that the topic names, or all of them when it is
// empty, and sends the rules to the history when they are not the ones it holds. A plugin that is not among them, because it stopped, was removed, or has no recorded connection that holds a key,
// adds nothing any more. The rules follow what is recorded: they are asked for by no connection that the person does not record, and a connection that is closed holds its configured keys all the same,
// so that a pair of kinds that one connection holds stays in force while every connection that holds it is closed. It is called with the listing that the host environment makes of the connections, on
// the goroutine of the writers, and never from the controller; the catalog sends only a set that is not the one in force, so opening and closing connections moves nothing.
func (g *GraphIngest) followConfiguredKeys(topic string, recording func(pluginID, connection string) bool) {
	if g.ruleSet == nil || g.ctrl == nil {
		return
	}
	g.ruleSet.replaceConfigured(topic, g.configuredKindsHeld(topic, recording))
	g.ruleSet.send(g.ctx)
}

// refreshConfiguredKeys makes again what the connections that the person records hold from their plugins' own configuration add to the rules, from the switches and the lists as they are now. It is
// called when the connections decide again, before any of them does: a connection that decides sends every contribution there is, and what the switches no longer ask for, or a list no longer holds, must
// not be among them, while the history was off or being cleared and the writers listed nothing. It tells the history nothing: the connections that decide send the set, and the writers do when none does.
func (g *GraphIngest) refreshConfiguredKeys() {
	if g.ruleSet == nil || g.ctrl == nil {
		return
	}
	g.ruleSet.replaceConfigured("", g.configuredKindsHeld("", g.settings.Recording()))
}
