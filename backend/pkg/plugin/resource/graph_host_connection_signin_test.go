package resource

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	signInProfile = "prod@0123456789abcdef"
	signInRole    = "arn:aws:iam::123456789012:role/deploy"
	signInSetting = "sentinel-setting"
	profileRule   = "authenticates_with " + link.KindAWSProfile
	roleRule      = "authenticates_with " + link.KindAWSARN
)

// signingIn is a connection of the cluster plugin that says it signs in with the profile, and with the role.
func signingIn(id string) types.Connection {
	parameters := map[string]string{"cluster": signInSetting, "region": signInSetting}
	return types.Connection{ID: id, Name: "Connection " + id, SignIn: link.SignIns{
		{Kind: link.KindAWSProfile, Value: signInProfile, Parameters: parameters},
		{Kind: link.KindAWSARN, Value: signInRole, Parameters: nil},
	}}
}

// referred is a value of a kind that a connection refers to as it signs in with it.
func referred(kind, value string) graphhistory.Key {
	return graphhistory.Key{Kind: kind, Value: value, Relationship: "authenticates_with"}
}

// signInWorld is a connection that signs in with a profile that the connections of two other plugins hold, all of them recorded and closed.
func signInWorld(t *testing.T) *hostRig {
	t.Helper()
	rig := startKeysRig(t, "acme", "widgets", "gadgets")
	rig.settings.set(true, "acme/north", "widgets/prod", "gadgets/prod")
	profile := configuredKey(link.KindAWSProfile, signInProfile)
	rig.connections("acme", signingIn("north"))
	rig.connections("widgets", acmeConnection("prod", profile))
	rig.connections("gadgets", acmeConnection("prod", profile))
	for _, plugin := range []string{"acme", "widgets", "gadgets"} {
		rig.ctrl.emitConnectionSync(plugin)
		rig.waitEvents(t, 1)
	}
	rig.settle()
	return rig
}

func (r *hostRig) connectionNode(t *testing.T, plugin, connection string) graphhistory.Ref {
	t.Helper()
	return graphhistory.Ref{
		Environment: r.environment(t), Type: hostgraph.ConnectionType, Scope: hostgraph.ConnectionScope(plugin, connection), Name: plugin + "/" + connection,
	}
}

// linksOf are the links of the neighbourhood of a connection, strong ones alone or all of them.
func (r *hostRig) linksOf(t *testing.T, root graphhistory.Ref, weak bool) []graphhistory.Link {
	t.Helper()
	result, err := r.sink.Neighbourhood(t.Context(), graphhistory.NeighbourhoodQuery{
		Root: root, Up: 2, Down: 2, Links: true, Weak: weak,
		Allow: []graphhistory.Population{{Environment: root.Environment, Type: hostgraph.ConnectionType, Scope: ""}},
	})
	require.NoError(t, err)
	return result.Links
}

func TestAConnectionRefersToWhatItSignsInWithAndIsLinkedToTheConnectionsThatHoldItWeakly(t *testing.T) {
	rig := signInWorld(t)
	north := rig.connectionNode(t, "acme", "north")

	assert.Equal(t, []string{roleRule, profileRule}, ruleNames(rig.ingest.ruleSet.rules()),
		"a reference rule for each kind that is referred to, and none that makes one thing of two connections of a profile")
	assert.Empty(t, rig.linksOf(t, north, false), "a profile is a weak link: a read of the strong links does not show it")
	linked := map[string]graphhistory.KeyStrength{}
	for _, held := range rig.linksOf(t, north, true) {
		require.NotNil(t, held.Via)
		assert.Equal(t, profileRule, held.Via.Rule)
		assert.Equal(t, "authenticates_with", held.Relationship)
		assert.Equal(t, north, held.Source, "the connection that signs in is the one that refers")
		linked[held.Target.Name] = held.Via.Strength
	}
	assert.Equal(t, map[string]graphhistory.KeyStrength{"widgets/prod": graphhistory.KeyWeak, "gadgets/prod": graphhistory.KeyWeak}, linked)
}

func TestTheReferencesOfASignInStayWhileTheConnectionIsClosedAndOpeningItSendsNoNewRules(t *testing.T) {
	rig := signInWorld(t)
	sent := len(rig.sink.ruleCalls())

	rig.connect(t, "acme", "north", heldKey(link.KindK8sCluster, acmeCluster))
	rig.waitEvents(t, 1)
	rig.ingest.connectionStopped("acme", "north")
	rig.waitEvents(t, 1)
	rig.settle()

	changes := rig.keyChanges(t)
	for _, key := range []graphhistory.Key{referred(link.KindAWSProfile, signInProfile), referred(link.KindAWSARN, signInRole)} {
		assert.Equal(t, []graphhistory.ChangeKind{graphhistory.ChangeAdded}, sequenceOf(changes, key), "opened once, and open still: %s", key.Kind)
	}
	assert.Len(t, rig.sink.ruleCalls(), sent)
}

func TestTheSettingsOfASignInReachNothingOfTheHistory(t *testing.T) {
	rig := signInWorld(t)
	north := rig.connectionNode(t, "acme", "north")

	rig.sink.mu.Lock()
	written := rig.sink.written
	rig.sink.mu.Unlock()
	seen, err := json.Marshal([]any{
		written, rig.sink.ruleCalls(), rig.keyChanges(t), rig.linksOf(t, north, true),
		rig.find(t, graphhistory.FindQuery{Key: referred(link.KindAWSProfile, signInProfile)}), rig.ingest.HostMarks(),
	})

	require.NoError(t, err)
	require.Contains(t, string(seen), `"relationship":"authenticates_with"`, "what was searched holds what the connection refers to")
	assert.NotContains(t, string(seen), signInSetting)
}

// A connection that begins to say how it signs in, with nothing else of it changed, gives the history the rule that links it.
func TestAListingInWhichOnlyTheSignInChangesSendsItsNewRule(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north")
	rig.connections("acme", acmeConnection("north", configuredKey(link.KindHTTPOrigin, northOrigin)))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	require.NotContains(t, ruleNames(rig.ingest.ruleSet.rules()), profileRule)

	saying := acmeConnection("north", configuredKey(link.KindHTTPOrigin, northOrigin))
	saying.SignIn = link.SignIns{{Kind: link.KindAWSProfile, Value: signInProfile, Parameters: nil}}
	rig.connections("acme", saying)
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()

	assert.Contains(t, ruleNames(rig.ingest.ruleSet.rules()), profileRule)
}

// A value that a connection signs in with is counted as a key is when the host leaves it out: refused when its kind does not
// accept it, and withheld when its kind is sensitive and no key hashes it.
func TestTheReferencesThatAreLeftOutAreCounted(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(&fakeKeyHasher{ready: false}, func(kind string) bool { return kind == link.KindAWSProfile }))
	rig.settings.set(true, "acme/north")
	connection := signingIn("north")
	connection.SignIn[1].Value = "not-an-arn"
	rig.connections("acme", connection)

	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()

	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 1, Invalid: 0, KeysRefused: 1}, rig.ingest.HostMarks())
}
