package resource

import (
	"context"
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
	provider, err := resourcev2.NewController(resourcev2.Config[struct{}]{
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return resourcev2.Catalog{Provider: "sdk-fixture", Revision: "1", Types: []resourcev2.ResourceType{}, Coverage: resourcev2.Coverage{Kind: "complete"}}, nil
		},
		ConnectionFormerIDs: states,
		Lifecycle: &resourcev2.Lifecycle[struct{}]{
			LoadConnections: func(context.Context) ([]types.Connection, error) {
				loaded := make([]types.Connection, len(natives))
				for i := range natives {
					loaded[i] = resourcev2.CloneConnection(natives[i])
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
	ctrl, _ := newLastKnownController(t, svc)
	ctrl.OnPluginInit(formerPlugin, defaultMeta())
	require.NoError(t, ctrl.OnPluginStartWithoutAutoConnect(formerPlugin, defaultMeta(), backend))
	t.Cleanup(func() { _ = ctrl.OnPluginStop(formerPlugin, defaultMeta()) })
	_, err = ctrl.LoadConnections(testInvocationContext(), formerPlugin)
	require.NoError(t, err)
	return ctrl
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
