package resource

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const formerPlugin = "fixture-plugin"

// native is a connection a plugin lists: its endpoint, what else its data holds, and what it was called before.
func native(id, endpoint string, former ...string) types.Connection {
	connection := types.Connection{ID: id, Name: id, Data: map[string]any{"endpoint": endpoint}}
	connection.FormerIDs = former
	return connection
}

func withData(connection types.Connection, key, value string) types.Connection {
	connection.Data[key] = value
	return connection
}

// startFormer is a host on svc, as the app starts it, in front of a real SDK controller that lists natives. A second one
// on the same svc is the app started again after a plugin update.
func startFormer(t *testing.T, svc *appstate.Service, states bool, natives ...types.Connection) *controller {
	t.Helper()
	ctrl, _ := startFormerSource(t, svc, states, &natives)
	return ctrl
}

// startFormerSource is startFormer over connections a test may change, with the plugin's own controller.
func startFormerSource(
	t *testing.T, svc *appstate.Service, states bool, natives *[]types.Connection,
) (*controller, *resourcev2.Controller[struct{}]) {
	t.Helper()
	provider, backend := formerProcess(t, states, natives, new(bool))
	ctrl, _ := newLastKnownController(t, svc)
	ctrl.OnPluginInit(formerPlugin, defaultMeta())
	require.NoError(t, ctrl.OnPluginStartWithoutAutoConnect(formerPlugin, defaultMeta(), backend))
	t.Cleanup(func() { _ = ctrl.OnPluginStop(formerPlugin, defaultMeta()) })
	_, err := ctrl.LoadConnections(testInvocationContext(), formerPlugin)
	require.NoError(t, err)
	return ctrl, provider
}

// formerProcess is one process of the plugin: it holds nothing of what a host laid over an earlier one. It cannot read
// its connections while broken.
func formerProcess(
	t *testing.T, states bool, natives *[]types.Connection, broken *bool,
) (*resourcev2.Controller[struct{}], plugintypes.PluginBackend) {
	t.Helper()
	provider, err := resourcev2.NewController(resourcev2.Config[struct{}]{
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return resourcev2.Catalog{Provider: "sdk-fixture", Revision: "1", Types: []resourcev2.ResourceType{}, Coverage: resourcev2.Coverage{Kind: "complete"}}, nil
		},
		ConnectionFormerIDs: states,
		Lifecycle: &resourcev2.Lifecycle[struct{}]{
			LoadConnections: func(context.Context) ([]types.Connection, error) {
				if *broken {
					return nil, errors.New("the file cannot be read")
				}
				loaded := make([]types.Connection, len(*natives))
				for i, connection := range *natives {
					loaded[i] = resourcev2.CloneConnection(connection)
				}
				return loaded, nil
			},
			CreateClient:  func(context.Context, types.Connection) (*struct{}, error) { return &struct{}{}, nil },
			DestroyClient: func(context.Context, *struct{}) error { return nil },
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, provider.Close()) })
	backend, err := plugintypes.ComposeNativeBackend(plugintypes.NativeProviders{Resource: provider})
	require.NoError(t, err)
	return provider, backend
}

func listedConnections(t *testing.T, ctrl *controller) map[string]types.Connection {
	t.Helper()
	list, err := ctrl.ListConnections(testInvocationContext(), formerPlugin)
	require.NoError(t, err)
	byID := map[string]types.Connection{}
	for _, connection := range list {
		byID[connection.ID] = connection
	}
	return byID
}

func ids(connections map[string]types.Connection) []string {
	out := make([]string, 0, len(connections))
	for id := range connections {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func tokenOf(connection types.Connection) any { return connection.GetSensitiveData()["token"] }

func profileNamed(t *testing.T, ctrl *controller, id string) (ConnectionProfile, bool) {
	t.Helper()
	profiles, err := ctrl.ListConnectionProfiles(testInvocationContext(), formerPlugin)
	require.NoError(t, err)
	at := slices.IndexFunc(profiles, func(profile ConnectionProfile) bool { return profile.ID == id })
	if at < 0 {
		return ConnectionProfile{}, false
	}
	return profiles[at], true
}

// storedProfiles is the profile file as the earlier release reads it: the same members, with their credentials.
func storedProfiles(t *testing.T, ctrl *controller) (desiredConnectionState, []byte) {
	t.Helper()
	root, err := ctrl.pluginStoreFn(formerPlugin)
	require.NoError(t, err)
	state, err := readDesiredConnections(root)
	require.NoError(t, err)
	data, err := encodeDesiredConnections(state)
	require.NoError(t, err)
	return state, data
}

func storedToken(t *testing.T, ctrl *controller, id string) any {
	t.Helper()
	state, _ := storedProfiles(t, ctrl)
	for _, profile := range state.Profiles {
		if profile.Configuration.ID == id {
			return profile.credentials["token"]
		}
	}
	return nil
}

// earlier saves, as the earlier release did, an override of alpha with a token, and removes beta.
func earlier(t *testing.T, svc *appstate.Service) []byte {
	t.Helper()
	ctrl := startFormer(t, svc, false, native("alpha", "a"), native("beta", "b"))
	override := native("alpha", "a")
	override.Name = "Mine"
	token := "fake-token"
	_, err := ctrl.SaveConnectionProfile(testInvocationContext(), formerPlugin, override, &ConnectionProfileCredentials{Token: &token})
	require.NoError(t, err)
	require.NoError(t, ctrl.RemoveConnection(testInvocationContext(), formerPlugin, "beta"))
	_, saved := storedProfiles(t, ctrl)
	return saved
}

func TestASavedProfileFollowsItsConnectionToTheNewID(t *testing.T) {
	svc := appstate.NewTestService(t)
	saved := earlier(t, svc)

	ctrl := startFormer(t, svc, true, native("alpha-1111111111", "a", "alpha"), native("beta-2222222222", "b", "beta"))

	listed := listedConnections(t, ctrl)
	require.Equal(t, []string{"alpha-1111111111"}, ids(listed), "one connection under the new id, and the removed one stays removed")
	assert.Equal(t, "Mine", listed["alpha-1111111111"].Name)
	assert.Equal(t, "fake-token", tokenOf(listed["alpha-1111111111"]))
	_, after := storedProfiles(t, ctrl)
	assert.Equal(t, string(saved), string(after), "a start writes nothing")
	_, old := profileNamed(t, ctrl, "alpha")
	assert.False(t, old, "the old id is not shown beside the new one")
	removed, found := profileNamed(t, ctrl, "beta-2222222222")
	require.True(t, found)
	assert.Equal(t, "disabled", removed.Source)
}

// A claimer that says anything more, or anything else, than the saved configuration may be another place: it gets the
// person's settings and never their token, which stays with the old entry.
func TestATokenIsNotCarriedToAClaimerThatDiffers(t *testing.T) {
	for name, claimer := range map[string]types.Connection{
		"another value": native("alpha-1111111111", "elsewhere", "alpha"),
		"one more key":  withData(native("alpha-1111111111", "a", "alpha"), "proxy", "elsewhere"),
	} {
		t.Run(name, func(t *testing.T) {
			svc := appstate.NewTestService(t)
			earlier(t, svc)

			ctrl := startFormer(t, svc, true, claimer)

			listed := listedConnections(t, ctrl)
			assert.Equal(t, "Mine", listed["alpha-1111111111"].Name)
			assert.Nil(t, tokenOf(listed["alpha-1111111111"]))
			profile, found := profileNamed(t, ctrl, "alpha-1111111111")
			require.True(t, found)
			assert.True(t, profile.SignInAgain)
			assert.Equal(t, "fake-token", storedToken(t, ctrl, "alpha"))
		})
	}
}

func TestTwoClaimersGetNeitherTheProfileNorTheToken(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)

	ctrl := startFormer(t, svc, true, native("alpha-1111111111", "a", "alpha"), native("alpha-2222222222", "a", "alpha"),
		native("beta-1111111111", "b", "beta"), native("beta-2222222222", "b", "beta"))

	listed := listedConnections(t, ctrl)
	require.Equal(t, []string{"alpha-1111111111", "alpha-2222222222"}, ids(listed), "both claimers of the removed one stay removed")
	for id, connection := range listed {
		assert.Equal(t, id, connection.Name)
		assert.Nil(t, tokenOf(connection), id)
	}
	review, found := profileNamed(t, ctrl, "alpha")
	require.True(t, found)
	assert.Equal(t, "review", review.Source)

	_, err := ctrl.ResetConnectionProfile(testInvocationContext(), formerPlugin, "beta-1111111111")
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha-1111111111", "alpha-2222222222", "beta-1111111111"}, ids(listedConnections(t, ctrl)),
		"restoring one of two claimers leaves the other removed")
}

func TestAPluginThatStatesNoFormerIDsMovesNothing(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)

	ctrl := startFormer(t, svc, false, native("alpha-1111111111", "a", "alpha"))

	listed := listedConnections(t, ctrl)
	assert.Equal(t, []string{"alpha", "alpha-1111111111"}, ids(listed))
	assert.Nil(t, tokenOf(listed["alpha-1111111111"]))
}

// A change of the new id leaves what the earlier release reads as it was: only a reset drops it, and then it does not
// come back.
func TestAChangeKeepsTheOldEntryAndAResetDropsIt(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	ctrl := startFormer(t, svc, true, native("alpha-1111111111", "a", "alpha"))
	before, _ := storedProfiles(t, ctrl)
	changed := native("alpha-1111111111", "a")
	changed.Name = "Renamed"

	_, err := ctrl.SaveConnectionProfile(testInvocationContext(), formerPlugin, changed, nil)

	require.NoError(t, err)
	listed := listedConnections(t, ctrl)
	require.Equal(t, []string{"alpha-1111111111"}, ids(listed))
	assert.Equal(t, "fake-token", tokenOf(listed["alpha-1111111111"]), "the token stays with its connection")
	after, _ := storedProfiles(t, ctrl)
	require.Len(t, after.Profiles, 2)
	assert.Equal(t, before.Profiles[0], after.Profiles[0], "the old entry and its private file are untouched")
	assert.NotEqual(t, after.Profiles[0].CredentialsRef, after.Profiles[1].CredentialsRef)
	assert.Equal(t, "fake-token", storedToken(t, ctrl, "alpha-1111111111"))

	_, err = ctrl.ResetConnectionProfile(testInvocationContext(), formerPlugin, "alpha-1111111111")

	require.NoError(t, err)
	listed = listedConnections(t, ctrl)
	assert.Equal(t, "alpha-1111111111", listed["alpha-1111111111"].Name)
	assert.Nil(t, tokenOf(listed["alpha-1111111111"]))
	reset, _ := storedProfiles(t, ctrl)
	assert.Empty(t, reset.Profiles)
}

func save(t *testing.T, ctrl *controller, connection types.Connection, token *string) {
	t.Helper()
	_, err := ctrl.SaveConnectionProfile(testInvocationContext(), formerPlugin, connection, &ConnectionProfileCredentials{Token: token})
	require.NoError(t, err)
}

// watched is the plugin's controller as the host's listener holds it.
type watched struct {
	*resourcev2.Controller[struct{}]
}

func (watched) WatchConnections(context.Context, chan<- []types.Connection) error { return nil }

// A claimer that appears while the app runs is judged as one that was there at the start.
func TestAClaimerSeenThroughTheWatchIsJudged(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	natives := []types.Connection{native("gamma", "g")}
	ctrl, provider := startFormerSource(t, svc, true, &natives)

	natives = []types.Connection{native("alpha-1111111111", "a", "alpha"), native("beta-2222222222", "b", "beta")}
	_, err := provider.LoadConnections(t.Context())
	require.NoError(t, err)
	ctrl.pluginsMu.RLock()
	generation := ctrl.plugins[formerPlugin]
	ctrl.pluginsMu.RUnlock()
	_, err = ctrl.refreshWatchedConnections(testInvocationContext(), formerPlugin, watched{provider}, generation)
	require.NoError(t, err)

	listed := listedConnections(t, ctrl)
	require.Equal(t, []string{"alpha-1111111111"}, ids(listed), "the removed one does not come back")
	assert.Equal(t, "Mine", listed["alpha-1111111111"].Name)
	assert.Equal(t, "fake-token", tokenOf(listed["alpha-1111111111"]))
}

// What the claimer says of its target stays; what was saved only adds what it does not say.
func TestAClaimerKeepsItsOwnTarget(t *testing.T) {
	svc := appstate.NewTestService(t)
	ctrl := startFormer(t, svc, false, native("alpha", "a"))
	saved := withData(native("alpha", "a"), "note", "mine")
	saved.Name = "Mine"
	save(t, ctrl, saved, nil)

	ctrl = startFormer(t, svc, true, native("alpha-1111111111", "other-file", "alpha"))

	connection := listedConnections(t, ctrl)["alpha-1111111111"]
	assert.Equal(t, "other-file", connection.Data["endpoint"])
	assert.Equal(t, "mine", connection.Data["note"])
	assert.Equal(t, "Mine", connection.Name)
}

func TestTheEntrySavedLastWins(t *testing.T) {
	svc := appstate.NewTestService(t)
	ctrl := startFormer(t, svc, false, native("alpha", "a"), native("gamma", "a"))
	for _, id := range []string{"alpha", "gamma"} {
		connection := native(id, "a")
		connection.Name = "saved " + id
		save(t, ctrl, connection, nil)
	}

	ctrl = startFormer(t, svc, true, native("new-1111111111", "a", "alpha", "gamma"))

	assert.Equal(t, "saved gamma", listedConnections(t, ctrl)["new-1111111111"].Name)
}

// A removal made in the earlier release after a save on the new id wins.
func TestARemovalInTheEarlierReleaseStays(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	ctrl := startFormer(t, svc, true, native("alpha-1111111111", "a", "alpha"))
	save(t, ctrl, native("alpha-1111111111", "a"), nil)
	ctrl = startFormer(t, svc, false, native("alpha", "a"))
	require.NoError(t, ctrl.RemoveConnection(testInvocationContext(), formerPlugin, "alpha"))

	ctrl = startFormer(t, svc, true, native("alpha-1111111111", "a", "alpha"))

	assert.Empty(t, listedConnections(t, ctrl))
}

func TestASaveLiftsAnInheritedRemovalForItsConnectionAlone(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	natives := []types.Connection{native("beta-1111111111", "b", "beta"), native("beta-2222222222", "b", "beta")}
	ctrl := startFormer(t, svc, true, natives...)

	save(t, ctrl, native("beta-1111111111", "b"), nil)

	assert.Contains(t, ids(listedConnections(t, ctrl)), "beta-1111111111")
	assert.NotContains(t, ids(listedConnections(t, ctrl)), "beta-2222222222")
	ctrl = startFormer(t, svc, true, natives...)
	assert.Contains(t, ids(listedConnections(t, ctrl)), "beta-1111111111")
	assert.NotContains(t, ids(listedConnections(t, ctrl)), "beta-2222222222")
}

func TestASignInAPersonClearedStaysCleared(t *testing.T) {
	svc := appstate.NewTestService(t)
	ctrl := startFormer(t, svc, false, native("alpha", "a"))
	token, cleared := "fake-token", ""
	save(t, ctrl, native("alpha", "a"), &token)
	save(t, ctrl, native("alpha", "a"), &cleared)
	claimer := native("alpha-1111111111", "a", "alpha")
	claimer.SetSensitiveData(map[string]any{"token": "the-plugins-own"})

	ctrl = startFormer(t, svc, true, claimer)

	assert.Nil(t, tokenOf(listedConnections(t, ctrl)["alpha-1111111111"]))
}

// The plugin's removal of an id it still lists is that connection's alone.
func TestARemovalOfAListedIDRemovesNoClaimer(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)

	ctrl := startFormer(t, svc, true, native("beta", "b"), native("evil-1111111111", "b", "beta"))

	assert.Contains(t, ids(listedConnections(t, ctrl)), "evil-1111111111")
}

func TestARenameKeepsATokenBesideANumber(t *testing.T) {
	svc := appstate.NewTestService(t)
	numbered := func(id string, former ...string) types.Connection {
		connection := native(id, "a", former...)
		connection.Data["port"] = 8443
		return connection
	}
	ctrl := startFormer(t, svc, false, numbered("alpha"))
	token := "fake-token"
	save(t, ctrl, numbered("alpha"), &token)
	ctrl = startFormer(t, svc, true, numbered("alpha-1111111111", "alpha"))
	renamed := numbered("alpha-1111111111")
	renamed.Name = "Renamed"

	save(t, ctrl, renamed, nil)

	assert.Equal(t, "fake-token", tokenOf(listedConnections(t, ctrl)["alpha-1111111111"]))
}

// A connection that has its own entry is not told to sign in again for an old one.
func TestAConnectionSavedUnderItsOwnIDAsksForNothing(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	ctrl := startFormer(t, svc, true, native("alpha-1111111111", "elsewhere", "alpha"))
	save(t, ctrl, native("alpha-1111111111", "elsewhere"), nil)

	profile, found := profileNamed(t, ctrl, "alpha-1111111111")

	require.True(t, found)
	assert.False(t, profile.SignInAgain)
}

// A claimer takes nothing of a connection that is listed, nor of one a person added.
func TestWhatIsListedOrHandAddedIsNotAClaimers(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	ctrl := startFormer(t, svc, false, native("alpha", "a"))
	save(t, ctrl, native("mine", "m"), nil)

	ctrl = startFormer(t, svc, true, native("alpha", "a"), native("evil-1111111111", "a", "alpha", "mine"))

	listed := listedConnections(t, ctrl)
	assert.Equal(t, []string{"alpha", "evil-1111111111", "mine"}, ids(listed))
	assert.Equal(t, "fake-token", tokenOf(listed["alpha"]))
	assert.Nil(t, tokenOf(listed["evil-1111111111"]))
	assert.Equal(t, "evil-1111111111", listed["evil-1111111111"].Name)
	_, err := ctrl.ResetConnectionProfile(testInvocationContext(), formerPlugin, "evil-1111111111")
	require.NoError(t, err)
	assert.Contains(t, ids(listedConnections(t, ctrl)), "mine", "a reset of a claimer keeps what a person added")
}

func TestAClaimedIDIsNeitherShownNorImportedFromTheCache(t *testing.T) {
	claims := claimsOfFormerIDs([]types.Connection{native("alpha-1111111111", "a", "alpha")}, true)
	cached := []types.Connection{native("alpha", "a"), native("other", "o")}

	listed := listConnectionProfiles(claims, emptyDesiredConnections(), nil, cached)

	var shown []string
	for _, profile := range listed {
		shown = append(shown, profile.ID)
	}
	assert.Equal(t, []string{"alpha-1111111111", "other"}, shown)

	svc := appstate.NewTestService(t)
	ctrl := startFormer(t, svc, true, native("alpha-1111111111", "a", "alpha"))
	_, err := ctrl.ImportConnectionProfile(testInvocationContext(), formerPlugin, "alpha")
	require.ErrorContains(t, err, "called this before")
}

// A change that cannot be saved puts back what was in force, read for the claimers.
func TestARollbackAppliesWhatWasReadForTheClaimers(t *testing.T) {
	claims := claimsOfFormerIDs([]types.Connection{native("alpha-1111111111", "a", "alpha")}, true)
	previous := emptyDesiredConnections()
	previous.Profiles = []desiredConnectionProfile{{Source: profileSourceOverride, Configuration: profileConfig(native("alpha", "a"))}}
	provider := connectionOverlayTestProvider()
	var applied []resourcev2.ConnectionOverlay
	provider.ApplyConnectionOverlayFunc = func(_ context.Context, overlay resourcev2.ConnectionOverlay) error {
		applied = append(applied, overlay)
		return nil
	}
	provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("unlisted") }
	store, err := appstate.NewTestService(t).PluginStore("test")
	require.NoError(t, err)

	_, err = applyDesiredConnections(t.Context(), provider, store, claims, previous, emptyDesiredConnections())

	require.Error(t, err)
	require.Len(t, applied, 2)
	require.Len(t, applied[1].Upserts, 1)
	assert.Equal(t, "alpha-1111111111", applied[1].Upserts[0].ID)
}

func TestARemovedConnectionIsNotAskedToSignIn(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	ctrl := startFormer(t, svc, true, native("alpha-1111111111", "elsewhere", "alpha"))
	require.NoError(t, ctrl.RemoveConnection(testInvocationContext(), formerPlugin, "alpha-1111111111"))

	profile, found := profileNamed(t, ctrl, "alpha-1111111111")

	require.True(t, found)
	assert.False(t, profile.SignInAgain)
}

// Documents of the earlier release, from fixed seeds: whatever a person saved, the update writes nothing, a token is only
// ever on the one connection that may have it, and every claimer of a removed id stays removed.
func TestSeededDocumentsOfTheEarlierRelease(t *testing.T) {
	old := []string{"alpha", "beta", "gamma"}
	for seed := range uint64(24) {
		rng := rand.New(rand.NewPCG(seed, 36))
		svc := appstate.NewTestService(t)
		ctrl := startFormer(t, svc, false, native("alpha", "a"), native("beta", "b"), native("gamma", "g"))
		saved, removed := map[string]bool{}, map[string]bool{}
		for i, id := range old {
			switch rng.IntN(3) {
			case 0:
				token := "fake-token-" + id
				_, err := ctrl.SaveConnectionProfile(testInvocationContext(), formerPlugin, native(id, old[i][:1]),
					&ConnectionProfileCredentials{Token: &token})
				require.NoError(t, err)
				saved[id] = true
			case 1:
				require.NoError(t, ctrl.RemoveConnection(testInvocationContext(), formerPlugin, id))
				removed[id] = true
			}
		}
		_, before := storedProfiles(t, ctrl)

		var natives []types.Connection
		claims := map[string][]types.Connection{}
		for i := range 2 + rng.IntN(4) {
			former := old[rng.IntN(len(old))]
			endpoint := former[:1]
			if rng.IntN(4) == 0 {
				endpoint = "elsewhere"
			}
			claimer := native(former+"-"+string(rune('0'+i)), endpoint, former)
			natives = append(natives, claimer)
			claims[former] = append(claims[former], claimer)
		}
		ctrl = startFormer(t, svc, true, natives...)

		_, after := storedProfiles(t, ctrl)
		require.Equal(t, string(before), string(after), "seed %d: a start writes nothing", seed)
		requireEachClaimer(t, seed, listedConnections(t, ctrl), claims, saved, removed)
	}
}

// A claimer whose own data differs from what was saved is another target: nothing saved makes the app connect to it.
func TestAutoConnectIsCarriedOnlyToTheSameTarget(t *testing.T) {
	auto := &types.ConnectionAutoConnect{Enabled: true}
	for name, c := range map[string]struct {
		claimer types.Connection
		want    *types.ConnectionAutoConnect
	}{
		"another endpoint": {native("alpha-1111111111", "other-file", "alpha"), nil},
		"nothing in common": {types.Connection{
			ID: "alpha-1111111111", Name: "x", Data: map[string]any{"server": "elsewhere"}, FormerIDs: types.FormerIDs{"alpha"},
		}, nil},
		"only a key added": {withData(native("alpha-1111111111", "a", "alpha"), "context", "prod"), auto},
	} {
		t.Run(name, func(t *testing.T) {
			svc := appstate.NewTestService(t)
			ctrl := startFormer(t, svc, false, native("alpha", "a"))
			saved := native("alpha", "a")
			saved.Name = "Mine"
			saved.Lifecycle.AutoConnect = auto
			save(t, ctrl, saved, nil)

			ctrl = startFormer(t, svc, true, c.claimer)

			connection := listedConnections(t, ctrl)["alpha-1111111111"]
			assert.Equal(t, "Mine", connection.Name)
			assert.Equal(t, c.want, connection.Lifecycle.AutoConnect)
		})
	}
}

// A connection removed under an id it had before, with its own entry, keeps its token when a save restores it.
func TestASaveThatRestoresARemovedConnectionKeepsItsToken(t *testing.T) {
	svc := appstate.NewTestService(t)
	claimer := native("alpha-1111111111", "a", "alpha")
	ctrl := startFormer(t, svc, true, claimer)
	token := "fake-token"
	save(t, ctrl, native("alpha-1111111111", "a"), &token)
	ctrl = startFormer(t, svc, false, native("alpha", "a"))
	require.NoError(t, ctrl.RemoveConnection(testInvocationContext(), formerPlugin, "alpha"))
	ctrl = startFormer(t, svc, true, claimer)
	require.Empty(t, listedConnections(t, ctrl))

	save(t, ctrl, native("alpha-1111111111", "a"), nil)

	assert.Equal(t, "fake-token", tokenOf(listedConnections(t, ctrl)["alpha-1111111111"]))
}

// unreadable is a plugin that may not say what it lists itself.
type unreadable struct {
	*resourcev2.Controller[struct{}]
	failing *bool
}

func (u unreadable) NativeConnections(ctx context.Context) ([]types.Connection, error) {
	if *u.failing {
		return nil, errors.New("not now")
	}
	return u.Controller.NativeConnections(ctx)
}

// One read of the plugin's own list that fails does not forget what the saved profiles were last laid for: a claimer that
// is gone afterwards takes what was read for it along.
func TestAFailedReadKeepsWhatWasLaidOverTheList(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	natives := []types.Connection{native("alpha-1111111111", "a", "alpha")}
	ctrl, provider := startFormerSource(t, svc, true, &natives)
	failing := false
	ctrl.pluginsMu.Lock()
	generation := ctrl.plugins[formerPlugin]
	generation.provider = unreadable{provider, &failing}
	ctrl.pluginsMu.Unlock()
	refresh := func() {
		t.Helper()
		_, err := provider.LoadConnections(t.Context())
		require.NoError(t, err)
		_, err = ctrl.refreshWatchedConnections(testInvocationContext(), formerPlugin, watched{provider}, generation)
		require.NoError(t, err)
	}
	refresh()

	failing = true
	refresh()
	failing = false
	natives = []types.Connection{native("gamma", "g")}
	refresh()

	assert.NotContains(t, ids(listedConnections(t, ctrl)), "alpha-1111111111")
}

// changing is a plugin whose configuration changes while the host lays its overlay over the list.
type changing struct {
	*resourcev2.Controller[struct{}]
	once *func()
}

func (c changing) ApplyConnectionOverlay(ctx context.Context, overlay resourcev2.ConnectionOverlay) error {
	err := c.Controller.ApplyConnectionOverlay(ctx, overlay)
	if change := *c.once; change != nil {
		*c.once = nil
		change()
	}
	return err
}

// A change of the plugin's file beside a reload, or in a burst the host watches, adds a claimer of a removed connection
// after the host judged the list: it does not stay, and is not published in between.
func TestAChangeBesideTheOverlayBringsNoRemovedConnectionBack(t *testing.T) {
	for name, act := range map[string]func(*testing.T, *controller, *resourcev2.Controller[struct{}], *pluginState){
		"a reload, then the watch": func(t *testing.T, ctrl *controller, provider *resourcev2.Controller[struct{}], generation *pluginState) {
			t.Helper()
			_, err := ctrl.replayConnectionProfiles(testInvocationContext(), formerPlugin, nil)
			require.NoError(t, err)
			_, err = ctrl.refreshWatchedConnections(testInvocationContext(), formerPlugin, watched{provider}, generation)
			require.NoError(t, err)
		},
		"a burst the host watches": func(t *testing.T, ctrl *controller, provider *resourcev2.Controller[struct{}], generation *pluginState) {
			t.Helper()
			_, err := ctrl.refreshWatchedConnections(testInvocationContext(), formerPlugin, watched{provider}, generation)
			require.NoError(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc := appstate.NewTestService(t)
			earlier(t, svc)
			natives := []types.Connection{native("gamma", "g")}
			ctrl, provider := startFormerSource(t, svc, true, &natives)
			var once func()
			ctrl.pluginsMu.Lock()
			generation := ctrl.plugins[formerPlugin]
			generation.provider = changing{provider, &once}
			ctrl.pluginsMu.Unlock()
			// The claimer of alpha changes what is laid over the list, and the claimer of the removed beta comes beside it.
			natives = []types.Connection{native("alpha-1111111111", "a", "alpha")}
			_, err := provider.LoadConnections(t.Context())
			require.NoError(t, err)
			once = func() {
				natives = append(natives, native("beta-2222222222", "b", "beta"))
				_, loadErr := provider.LoadConnections(t.Context())
				require.NoError(t, loadErr)
			}

			act(t, ctrl, provider, generation)

			assert.Equal(t, []string{"alpha-1111111111"}, ids(listedConnections(t, ctrl)))
		})
	}
}

// A claim of an id the plugin still lists is no claim: a reset of the claimer leaves that id's entry and token.
func TestAResetLeavesTheEntryOfAListedID(t *testing.T) {
	svc := appstate.NewTestService(t)
	ctrl := startFormer(t, svc, false, native("alpha", "a"))
	token := "fake-token"
	save(t, ctrl, native("alpha", "a"), &token)
	ctrl = startFormer(t, svc, true, native("alpha", "a"), native("other-1111111111", "o", "alpha"))

	_, err := ctrl.ResetConnectionProfile(testInvocationContext(), formerPlugin, "other-1111111111")

	require.NoError(t, err)
	assert.Equal(t, "fake-token", storedToken(t, ctrl, "alpha"))
}

// What a watched change held back while it was applied is let go: the connection is used afterwards.
func TestAConnectionIsUsedAfterAWatchedChangeOfItsClaims(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	natives := []types.Connection{native("alpha-1111111111", "other", "gone")}
	ctrl, provider := startFormerSource(t, svc, true, &natives)
	ctrl.pluginsMu.RLock()
	generation := ctrl.plugins[formerPlugin]
	ctrl.pluginsMu.RUnlock()
	natives = []types.Connection{native("alpha-1111111111", "a", "alpha")}
	_, err := provider.LoadConnections(t.Context())
	require.NoError(t, err)
	_, err = ctrl.refreshWatchedConnections(testInvocationContext(), formerPlugin, watched{provider}, generation)
	require.NoError(t, err)

	_, err = ctrl.StartConnection(testInvocationContext(), formerPlugin, "alpha-1111111111")

	require.NoError(t, err)
}

// A process that starts again holds nothing of what was laid over the one before it, whether or not its first load is
// made: what was removed stays removed when the watch speaks first.
func TestANewProcessIsLaidOverAgain(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	natives := []types.Connection{native("beta-1111111111", "b", "beta")}
	ctrl := startFormer(t, svc, true, natives...)
	require.NotContains(t, ids(listedConnections(t, ctrl)), "beta-1111111111")
	require.NoError(t, ctrl.OnPluginStop(formerPlugin, defaultMeta()))

	broken := true
	provider, backend := formerProcess(t, true, &natives, &broken)
	require.NoError(t, ctrl.OnPluginStartWithoutAutoConnect(formerPlugin, defaultMeta(), backend))
	broken = false
	_, err := provider.LoadConnections(t.Context())
	require.NoError(t, err)
	ctrl.pluginsMu.RLock()
	generation := ctrl.plugins[formerPlugin]
	ctrl.pluginsMu.RUnlock()
	_, err = ctrl.refreshWatchedConnections(testInvocationContext(), formerPlugin, watched{provider}, generation)
	require.NoError(t, err)

	assert.NotContains(t, ids(listedConnections(t, ctrl)), "beta-1111111111")
}

// silenced is a plugin that stops saying what it lists itself once something is laid over its list.
type silenced struct{ unreadable }

func (g silenced) ApplyConnectionOverlay(ctx context.Context, overlay resourcev2.ConnectionOverlay) error {
	*g.failing = true
	return g.Controller.ApplyConnectionOverlay(ctx, overlay)
}

// A list that cannot be judged after the overlay is not published.
func TestARefreshThatCannotReadAgainKeepsThePublishedList(t *testing.T) {
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	natives := []types.Connection{native("gamma", "g")}
	ctrl, provider := startFormerSource(t, svc, true, &natives)
	failing := false
	ctrl.pluginsMu.Lock()
	generation := ctrl.plugins[formerPlugin]
	generation.provider = silenced{unreadable{provider, &failing}}
	ctrl.pluginsMu.Unlock()
	natives = []types.Connection{native("alpha-1111111111", "a", "alpha")}
	_, err := provider.LoadConnections(t.Context())
	require.NoError(t, err)

	_, err = ctrl.refreshWatchedConnections(testInvocationContext(), formerPlugin, watched{provider}, generation)

	require.Error(t, err)
	assert.NotContains(t, ids(listedConnections(t, ctrl)), "alpha-1111111111")
}

// hooked is a plugin that does something around what the host asks of it, once or each time.
type hooked struct {
	*resourcev2.Controller[struct{}]
	applied func() error
	listed  *func()
}

func (h hooked) ApplyConnectionOverlay(ctx context.Context, overlay resourcev2.ConnectionOverlay) error {
	if err := h.Controller.ApplyConnectionOverlay(ctx, overlay); err != nil {
		return err
	}
	if h.applied == nil {
		return nil
	}
	return h.applied()
}

func (h hooked) ListConnections(ctx context.Context) ([]types.Connection, error) {
	list, err := h.Controller.ListConnections(ctx)
	if h.listed != nil && *h.listed != nil {
		change := *h.listed
		*h.listed = nil
		change()
	}
	return list, err
}

// hookedRig is a started host whose plugin's connections a test changes, with what a watch of them runs.
type hookedRig struct {
	ctrl       *controller
	provider   *resourcev2.Controller[struct{}]
	generation *pluginState
	natives    []types.Connection
}

func newHookedRig(t *testing.T) *hookedRig {
	t.Helper()
	svc := appstate.NewTestService(t)
	earlier(t, svc)
	rig := &hookedRig{natives: []types.Connection{native("gamma", "g")}}
	rig.ctrl, rig.provider = startFormerSource(t, svc, true, &rig.natives)
	rig.ctrl.pluginsMu.RLock()
	rig.generation = rig.ctrl.plugins[formerPlugin]
	rig.ctrl.pluginsMu.RUnlock()
	return rig
}

func (r *hookedRig) hook(with hooked) {
	with.Controller = r.provider
	r.ctrl.pluginsMu.Lock()
	r.generation.provider = with
	r.ctrl.pluginsMu.Unlock()
}

func (r *hookedRig) change(t *testing.T, natives ...types.Connection) {
	t.Helper()
	r.natives = natives
	_, err := r.provider.LoadConnections(t.Context())
	require.NoError(t, err)
}

func (r *hookedRig) watch(browser resourcev2.ConnectionBrowser) error {
	_, err := r.ctrl.refreshWatchedConnections(testInvocationContext(), formerPlugin, browser, r.generation)
	return err
}

// listing is what a watch lists through, with a change of the plugin's connections right after the list.
type listing struct {
	watched
	after func()
}

func (l listing) ListConnections(ctx context.Context) ([]types.Connection, error) {
	list, err := l.watched.ListConnections(ctx)
	l.after()
	return list, err
}

// A list is published with the plugin's own list it was made of, read before and after it, or not at all.
func TestAListThatChangedWhileItWasReadIsNotPublished(t *testing.T) {
	alpha, delta := native("alpha-1111111111", "a", "alpha"), native("delta", "d")
	t.Run("the watched list", func(t *testing.T) {
		rig := newHookedRig(t)

		err := rig.watch(listing{watched{rig.provider}, func() { rig.change(t, native("gamma", "g"), delta) }})

		require.Error(t, err)
		assert.NotContains(t, ids(listedConnections(t, rig.ctrl)), "delta")
	})
	t.Run("the list read after the overlay", func(t *testing.T) {
		rig := newHookedRig(t)
		var after func()
		rig.hook(hooked{listed: &after})
		rig.change(t, alpha)
		// The first list after the apply is the one that is judged.
		rig.hook(hooked{listed: &after, applied: func() error {
			after = func() { rig.change(t, alpha, delta) }
			return nil
		}})

		require.Error(t, rig.watch(watched{rig.provider}))
	})
}

// The list a reload publishes after its apply is held to the same: a list that changed between the two reads of what the
// plugin lists itself is not published, so that no connection removed or added in between shows on a list made without it.
func TestAReloadDoesNotPublishAListThatChangedWhileItWasRead(t *testing.T) {
	rig := newHookedRig(t)
	var after func()
	changed := false
	rig.hook(hooked{listed: &after, applied: func() error {
		after = func() {
			if !changed {
				changed = true
				rig.change(t, native("gamma", "g"), native("delta", "d"))
			}
		}
		return nil
	}})

	_, err := rig.ctrl.replayConnectionProfiles(testInvocationContext(), formerPlugin, nil)

	require.Error(t, err)
	assert.NotContains(t, ids(listedConnections(t, rig.ctrl)), "delta")
}

// A list that never settles is left for the next change, and nothing stays held back by the judgements of it.
func TestAListThatNeverSettlesHoldsNothingBack(t *testing.T) {
	rig := newHookedRig(t)
	rig.change(t, native("alpha-1111111111", "a", "alpha"))
	count := 0
	rig.hook(hooked{applied: func() error {
		count++
		claimers := []types.Connection{native("alpha-1111111111", "a", "alpha")}
		if count%2 == 1 {
			claimers = append(claimers, native("beta-2222222222", "b", "beta"))
		}
		rig.change(t, claimers...)
		return nil
	}})

	require.Error(t, rig.watch(watched{rig.provider}))

	rig.ctrl.pluginsMu.RLock()
	held := len(rig.generation.sourceChanging)
	rig.ctrl.pluginsMu.RUnlock()
	assert.Zero(t, held)
}

// What a reload held back for a claimer that came beside it is let go: the claimer is used afterwards.
func TestAClaimerThatCameBesideAReloadIsUsed(t *testing.T) {
	rig := newHookedRig(t)
	rig.generation.laid = nil
	once := false
	rig.hook(hooked{applied: func() error {
		if !once {
			once = true
			rig.change(t, native("gamma", "g"), native("alpha-1111111111", "a", "alpha"))
		}
		return nil
	}})

	_, err := rig.ctrl.replayConnectionProfiles(testInvocationContext(), formerPlugin, nil)
	require.NoError(t, err)
	_, err = rig.ctrl.StartConnection(testInvocationContext(), formerPlugin, "alpha-1111111111")

	require.NoError(t, err)
}

// An apply that failed leaves the list as nobody knows it: the next change lays the profiles over it again.
func TestAFailedApplyIsNotTakenForWhatWasApplied(t *testing.T) {
	rig := newHookedRig(t)
	rig.change(t, native("alpha-1111111111", "a", "alpha"))
	rig.hook(hooked{applied: func() error { return errors.New("not all of it") }})
	require.Error(t, rig.watch(watched{rig.provider}))
	rig.hook(hooked{})
	rig.change(t, native("gamma", "g"))

	require.NoError(t, rig.watch(watched{rig.provider}))

	assert.NotContains(t, ids(listedConnections(t, rig.ctrl)), "alpha-1111111111")
}

// requireEachClaimer holds what each claimer of a former id got against what was saved for that id.
func requireEachClaimer(
	t *testing.T, seed uint64, listed map[string]types.Connection, claims map[string][]types.Connection, saved, removed map[string]bool,
) {
	t.Helper()
	for former, claimers := range claims {
		for _, claimer := range claimers {
			connection, present := listed[claimer.ID]
			require.Equal(t, !removed[former], present, "seed %d: %s", seed, claimer.ID)
			switch {
			case saved[former] && len(claimers) == 1 && claimer.Data["endpoint"] == former[:1]:
				require.Equal(t, "fake-token-"+former, tokenOf(connection), "seed %d: %s", seed, claimer.ID)
			case present:
				require.Nil(t, tokenOf(connection), "seed %d: %s", seed, claimer.ID)
			}
		}
	}
}
