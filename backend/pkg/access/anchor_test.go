package access_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The anchor is the one resource of another plugin that the UI of a plugin reads as the root of what it reads of its own plugin's connections.

// address names a pod of a connection, in the namespace the tests use.
func address(plugin, connection, name string) resourcev2.ResourceAddress {
	return resourcev2.ResourceAddress{
		Provider: plugin, Authority: "authority-of-" + connection, Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}, ID: name,
	}
}

func anchorOf(plugin, connection, name string) invocation.Target {
	return access.AnchorTarget(plugin, connection, address(plugin, connection, name))
}

func referenceOf(plugin, connection, name string) resourcev2.ResourceReference {
	return resourcev2.ResourceReference{Address: address(plugin, connection, name), Incarnation: nil}
}

// scopeOfDefault is the scope key of the namespace the tests use.
func scopeOfDefault() string {
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "default"}})
}

// anchoredEstate is a host with the cluster of plugin p1, which a page of plugin p2 is about, two of p2's own connections, and a second cluster of p1.
func anchoredEstate() *accesstest.Sources {
	return accesstest.NewSources(
		accesstest.Observing("p1", "a", "env-1", "pods", "nodes"),
		accesstest.Observing("p1", "b", "env-3", "pods"),
		accesstest.Observing("p2", "c", "env-2", "deployments"),
		accesstest.Observing("p2", "d", "env-4", "services"),
	)
}

func TestOnlyAPluginsUICanNameAnAnchor(t *testing.T) {
	for kind, may := range map[invocation.Kind]bool{
		invocation.KindPluginUI: true, invocation.KindPlugin: false, invocation.KindWindow: false,
		invocation.KindHost: false, invocation.KindAgent: false, invocation.KindAutomation: false,
	} {
		assert.Equal(t, may, access.Anchors(kind), kind)
	}
	assert.False(t, access.Anchors(""), "a kind that is not declared names none")
	assert.False(t, access.Anchors("pluginui"))
}

func TestAPluginUIReadsItsOwnConnectionsAndTheResourceItsPageIsAboutAndNothingMore(t *testing.T) {
	policy := access.New(anchoredEstate())

	reach, err := policy.Reach(t.Context(), pluginUI("p2"), []invocation.Target{anchorOf("p1", "a", "web-0")})

	require.NoError(t, err)
	assert.Equal(t, []graphhistory.Population{population("env-2", "deployments"), population("env-4", "services")}, reach.Allow(), "what it reads is its own plugin's, and none of the anchor's")
	anchor, anchored := reach.Anchor()
	require.True(t, anchored)
	assert.Equal(t, key("p1", "a"), anchor.Key)
	root := graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: scopeOfDefault(), Name: "web-0"}
	assert.Equal(t, root, anchor.Root)
	assert.Equal(t, []graphhistory.Population{{Environment: "env-1", Type: "pods", Scope: scopeOfDefault()}}, anchor.Populations, "the one population of the resource, in its scope, and not the rest of the type or of the connection")
	assert.Equal(t, []access.Key{key("p1", "a"), key("p2", "c"), key("p2", "d")}, keysOf(reach), "the anchor's connection is the first of the call")
	for _, connection := range reach.Connections() {
		assert.Equal(t, access.Reads, connection.Reason, connection.Key)
	}

	ref, why := reach.Ref("p1", resourcev2.AccessRoute{Connection: "a"}, referenceOf("p1", "a", "web-0"))
	assert.Equal(t, access.Reads, why)
	assert.Equal(t, root, ref)
	location, named := reach.Locate(root)
	require.True(t, named)
	assert.Equal(t, "p1", location.PluginID)
	assert.Equal(t, "a", location.Route.Connection)
	assert.Equal(t, "web-0", location.Reference.Address.ID)
}

func TestTheAnchorIsNamedAndNoOtherResourceOfItsConnectionIs(t *testing.T) {
	policy := access.New(anchoredEstate())
	reach, err := policy.Reach(t.Context(), pluginUI("p2"), []invocation.Target{anchorOf("p1", "a", "web-0")})
	require.NoError(t, err)

	other := referenceOf("p1", "a", "web-1")
	otherScope := referenceOf("p1", "a", "web-0")
	otherScope.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "kube-system"}}
	otherType := referenceOf("p1", "a", "web-0")
	otherType.Address.Type = "nodes"
	otherAuthority := referenceOf("p1", "a", "web-0")
	otherAuthority.Address.Authority = "elsewhere"
	for name, reference := range map[string]resourcev2.ResourceReference{
		"another resource of the connection":        other,
		"the same name in another scope":            otherScope,
		"the same name of another type":             otherType,
		"the same name under another authority":     otherAuthority,
		"a resource that is not there at all":       referenceOf("p1", "a", "nothing"),
		"the same name in another connection":       referenceOf("p1", "b", "web-0"),
		"the same name in a plugin that is not one": referenceOf("p9", "a", "web-0"),
	} {
		_, why := reach.Ref(reference.Address.Provider, resourcev2.AccessRoute{Connection: connectionOf(name)}, reference)
		assert.Equal(t, access.NotPermitted, why, name)
	}
	_, why := reach.Ref("p1", resourcev2.AccessRoute{Connection: "a"}, other)
	assert.Equal(t, access.NotPermitted, why, "a resource that exists and one that does not are told alike")

	for name, ref := range map[string]graphhistory.Ref{
		"another resource of the population": {Environment: "env-1", Type: "pods", Scope: scopeOfDefault(), Name: "web-1"},
		"another type":                       {Environment: "env-1", Type: "nodes", Scope: "", Name: "node-1"},
		"another scope":                      {Environment: "env-1", Type: "pods", Scope: "", Name: "web-0"},
		"another environment":                {Environment: "env-3", Type: "pods", Scope: scopeOfDefault(), Name: "web-0"},
	} {
		_, named := reach.Locate(ref)
		assert.False(t, named, name)
	}
	_, named := reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: scopeOfDefault(), Name: ""})
	assert.True(t, named, "the population that holds the anchor is named, as it is in the coverage of an answer")
}

// connectionOf is the connection that a case of the table above names: the cases that name another connection say so.
func connectionOf(name string) string {
	if name == "the same name in another connection" {
		return "b"
	}
	return "a"
}

func TestTheAnchorKeepsItsOwnAddressWhenTwoPluginsObserveTheSamePopulation(t *testing.T) {
	policy := access.New(accesstest.NewSources(accesstest.Observing("p1", "a", "shared", "pods"), accesstest.Observing("p2", "b", "shared", "pods")))
	reach, err := policy.Reach(t.Context(), pluginUI("p2"), []invocation.Target{anchorOf("p1", "a", "root")})
	require.NoError(t, err)
	anchor, ok := reach.Anchor()
	require.True(t, ok)
	location, ok := reach.Locate(anchor.Root)
	require.True(t, ok)
	assert.Equal(t, "p1", location.PluginID, "an anchor must not turn into a clear-text address under the caller's own plugin")
	other := anchor.Root
	other.Name = "other"
	location, ok = reach.Locate(other)
	require.True(t, ok)
	assert.Equal(t, "p2", location.PluginID)
}

func TestAnAnchorMustMatchTheObservedProviderAndAuthority(t *testing.T) {
	connection := accesstest.Observing("p1", "a", "env-1", "pods")
	connection.Provider = "native"
	policy := access.New(accesstest.NewSources(connection))
	for _, changed := range []string{"", "provider", "authority"} {
		resource := referenceOf("p1", "a", "web-0")
		resource.Address.Provider = "native"
		switch changed {
		case "provider":
			resource.Address.Provider = "old"
		case "authority":
			resource.Address.Authority = "old"
		}
		target := access.AnchorTarget("p1", "a", resource.Address)
		reach, err := policy.Reach(t.Context(), pluginUI("p2"), []invocation.Target{target})
		require.NoError(t, err)
		_, anchored := reach.Anchor()
		_, why := reach.Ref("p1", resourcev2.AccessRoute{Connection: "a"}, resource)
		assert.Equal(t, changed == "", anchored, changed)
		assert.Equal(t, changed == "", why == access.Reads, changed)
	}
}

func TestAnAnchorIsNeverReadBeyondItsOwnTarget(t *testing.T) {
	sources := &recordingSources{Sources: anchoredEstate()}
	policy := access.New(sources)

	_, err := policy.Reach(t.Context(), pluginUI("p2"), []invocation.Target{anchorOf("p1", "a", "web-0")})

	require.NoError(t, err)
	assert.ElementsMatch(t, []access.Key{key("p1", "a"), key("p2", "c"), key("p2", "d")}, sources.asked(), "the host is asked of the connection of the anchor and of the caller's own, and of none other")
}

// recordingSources records the connections that the host was asked about.
type recordingSources struct {
	*accesstest.Sources
	mu   sync.Mutex
	keys []access.Key
}

func (s *recordingSources) Observe(ctx context.Context, plugin, connection string) (access.Observation, error) {
	s.mu.Lock()
	s.keys = append(s.keys, key(plugin, connection))
	s.mu.Unlock()
	return s.Sources.Observe(ctx, plugin, connection)
}

func (s *recordingSources) asked() []access.Key {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]access.Key(nil), s.keys...)
}

func TestAnAnchorBesideTargetsReadsOnlyThoseTargetsOfTheCallersOwnPlugin(t *testing.T) {
	policy := access.New(anchoredEstate())

	reach, err := policy.Reach(t.Context(), pluginUI("p2"), []invocation.Target{anchorOf("p1", "a", "web-0"), target("p2", "d")})

	require.NoError(t, err)
	assert.Equal(t, []graphhistory.Population{population("env-4", "services")}, reach.Allow())
	_, anchored := reach.Anchor()
	assert.True(t, anchored)
	assert.Equal(t, []access.Key{key("p1", "a"), key("p2", "d")}, keysOf(reach))
}

func TestACallerThatMayNotNameAnAnchorIsRefusedTheResourceAsItIsRefusedTheConnection(t *testing.T) {
	policy := access.New(anchoredEstate())
	for name, caller := range map[string]invocation.Principal{
		"the backend of the plugin": plugin("p2"),
		"a plugin that has no name": pluginUI(""),
	} {
		reach, err := policy.Reach(t.Context(), caller, []invocation.Target{anchorOf("p1", "a", "web-0")})
		if err != nil {
			require.ErrorIs(t, err, access.ErrDenied, name)
			continue
		}
		_, anchored := reach.Anchor()
		assert.False(t, anchored, name)
		assert.Empty(t, reach.Allow(), name)
		assert.Equal(t, access.NotPermitted, reasons(reach)[key("p1", "a")], name)
		_, why := reach.Ref("p1", resourcev2.AccessRoute{Connection: "a"}, referenceOf("p1", "a", "web-0"))
		assert.Equal(t, access.NotPermitted, why, name)
	}
}

func TestAWindowIsReadTheConnectionOfTheTargetAsItAlwaysWasAndNamesNoAnchor(t *testing.T) {
	policy := access.New(anchoredEstate())

	reach, err := policy.Reach(t.Context(), window(), []invocation.Target{anchorOf("p1", "a", "web-0")})

	require.NoError(t, err)
	_, anchored := reach.Anchor()
	assert.False(t, anchored, "a window reads the connection, and the resource of a call is not an anchor of it")
	assert.Equal(t, []graphhistory.Population{population("env-1", "pods")}, reach.Allow(), "the target narrows the connection to its type, as every target may, and no more")
}

func TestTheAnchorMustBeInAnotherPluginAndNotInTheHostsOwnSource(t *testing.T) {
	policy := access.New(anchoredEstate())
	for name, anchor := range map[string]invocation.Target{
		"a resource of the caller's own plugin":   anchorOf("p2", "c", "web-0"),
		"a connection of the host's own source":   anchorOf(access.HostPlugin, access.HostConnection, "web-0"),
		"a target with no object":                 invocation.Target{Provider: "p1", Connection: "a", ResourceType: "pods", Object: "", Action: "", Scope: anchorOf("p1", "a", "web-0").Scope},
		"a target with no type":                   invocation.Target{Provider: "p1", Connection: "a", ResourceType: "", Object: "web-0", Action: "", Scope: anchorOf("p1", "a", "web-0").Scope},
		"a target that names no scope":            invocation.Target{Provider: "p1", Connection: "a", ResourceType: "pods", Object: "web-0", Action: "", Scope: nil},
		"a target whose scope is not an identity": invocation.Target{Provider: "p1", Connection: "a", ResourceType: "pods", Object: "web-0", Action: "", Scope: map[string]string{"resource-scope": "{", "authority": "x"}},
	} {
		reach, err := policy.Reach(t.Context(), pluginUI("p2"), []invocation.Target{anchor})
		require.NoError(t, err, name)
		_, anchored := reach.Anchor()
		assert.False(t, anchored, name)
	}
}

func TestASecondAnchorIsRefusedAsEveryConnectionOfAnotherPluginIs(t *testing.T) {
	policy := access.New(anchoredEstate())

	reach, err := policy.Reach(t.Context(), pluginUI("p2"), []invocation.Target{anchorOf("p1", "a", "web-0"), anchorOf("p1", "b", "web-0")})

	require.NoError(t, err)
	anchor, anchored := reach.Anchor()
	require.True(t, anchored)
	assert.Equal(t, key("p1", "a"), anchor.Key, "the first is the anchor")
	assert.Equal(t, access.NotPermitted, reasons(reach)[key("p1", "b")])
	_, why := reach.Ref("p1", resourcev2.AccessRoute{Connection: "b"}, referenceOf("p1", "b", "web-0"))
	assert.Equal(t, access.NotPermitted, why)
	assert.Empty(t, reach.Allow(), "the second names a connection, and that is not the caller's own: the caller reads none of its own either, when it names this one")
}

func TestAnAnchorThatTheConnectionDoesNotReadSaysWhyAndIsNoAnchor(t *testing.T) {
	idle := accesstest.Observing("p1", "idle", "env-5")
	idle.Unobserved = []access.Unobserved{{Type: "pods", Reason: access.Pending}}
	listed := accesstest.Connection{
		Key: key("p1", "narrow"), Provider: "p1", Unobserved: nil,
		Observed: []access.Observed{{Type: "pods", Authority: "authority-of-narrow", Environment: "env-6", Scopes: []string{graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "other"}})}}},
	}
	policy := access.New(accesstest.NewSources(accesstest.Observing("p1", "empty", "env-7", "nodes"), idle, listed, accesstest.Observing("p2", "c", "env-2", "deployments")))

	for name, expected := range map[string]struct {
		connection string
		why        access.Reason
	}{
		"a connection that is not open":                     {"closed", access.NotConnected},
		"a connection that does not observe the type":       {"empty", access.NeverRecorded},
		"a type that the connection does not read just now": {"idle", access.NotObserved},
		"a scope that the connection did not list":          {"narrow", access.Unlisted},
	} {
		reach, err := policy.Reach(t.Context(), pluginUI("p2"), []invocation.Target{anchorOf("p1", expected.connection, "web-0")})

		require.NoError(t, err, name)
		_, anchored := reach.Anchor()
		assert.False(t, anchored, name)
		_, why := reach.Ref("p1", resourcev2.AccessRoute{Connection: expected.connection}, referenceOf("p1", expected.connection, "web-0"))
		assert.Equal(t, expected.why, why, name)
		assert.Equal(t, []graphhistory.Population{population("env-2", "deployments")}, reach.Allow(), "what the caller reads of its own plugin does not change with what its anchor is: %s", name)
	}
}

func TestTheAnchorIsNotAConnectionThatTheCallerReads(t *testing.T) {
	policy := access.New(anchoredEstate())
	caller := pluginUI("p2")
	reach, err := policy.Reach(t.Context(), caller, []invocation.Target{anchorOf("p1", "a", "web-0")})
	require.NoError(t, err)

	assert.False(t, policy.Permits(caller, key("p1", "a")), "the rules say whether a caller reads a connection, and it does not read the connection of its anchor")
	assert.NotContains(t, reach.Allow(), population("env-1", "pods"))
	assert.NotContains(t, reach.Allow(), graphhistory.Population{Environment: "env-1", Type: "pods", Scope: scopeOfDefault()})
}
