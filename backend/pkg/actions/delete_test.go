package actions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestDeleteBatchRequiresOneBoundedExactSet(t *testing.T) {
	input := DeleteBatchRequest{Route: resourcev2.AccessRoute{Connection: "route"}, Targets: make([]DeleteBatchTarget, 51), Token: ""}
	for i := range input.Targets {
		input.Targets[i] = DeleteBatchTarget{Reference: resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{
				Provider: "provider", Authority: "authority", Type: "pods", ID: fmt.Sprintf("pod-%d", i),
				Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "shared"}, {Dimension: "zone", Value: "central"}},
			},
			Incarnation: new(fmt.Sprintf("uid-%d", i)),
		}, ExpectedRevision: new("revision")}
	}
	for _, size := range []int{0, 1, 3, 50, 51} {
		batch := DeleteBatchRequest{Route: input.Route, Targets: input.Targets[:size], Token: ""}
		_, err := ownDeleteBatch(batch)
		if size == 0 || size > 50 {
			require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
		} else {
			require.NoError(t, err)
		}
	}

	duplicate := input.Targets[0]
	duplicate.Reference.Incarnation = new("different-incarnation")
	duplicate.Reference.Address.Scope = slices.Clone(duplicate.Reference.Address.Scope)
	slices.Reverse(duplicate.Reference.Address.Scope)
	batch := DeleteBatchRequest{Route: input.Route, Targets: []DeleteBatchTarget{input.Targets[0], duplicate}, Token: ""}
	_, err := ownDeleteBatch(batch)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "different scope order and incarnation do not make new addresses")

	batch.Targets[1] = input.Targets[1]
	batch.Targets[1].Reference.Address.Authority = "another-authority"
	_, err = ownDeleteBatch(batch)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))

	batch.Targets = batch.Targets[:1]
	batch.Targets[0].ExpectedRevision = nil
	_, err = ownDeleteBatch(batch)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
}

func TestDeleteTargetRejectsAliasesAndInjectedEvidence(t *testing.T) {
	const reference = `"reference":{"address":{"provider":"p","authority":"a","type":"t","scope":[],"id":"i"},"incarnation":"uid"}`
	for _, extra := range []string{
		`"ExpectedRevision":"revision"`,
		`"expectedRevision":null`,
		`"expectedRevision":"first","expectedRevision":"second"`,
		`"expectedRevision":"revision","evidence":{"warnings":["fake warning"]}`,
		`"expectedRevision":"revision","label":"Wrong target"`,
		`"expectedRevision":"revision","displayName":"Wrong target"`,
		`"expectedRevision":"revision","kind":"Wrong type"`,
		`"expectedRevision":"revision","qualifier":"Wrong scope"`,
	} {
		var target DeleteBatchTarget
		require.Error(t, json.Unmarshal([]byte(`{`+reference+`,`+extra+`}`), &target))
	}
}

// The delete id is the host id form: the string the rule writes for resource.delete major 1, and one the rule reads back.
func TestDeleteActionIDIsTheHostIDForm(t *testing.T) {
	parsed, err := ident.ParseHostActionID(DeleteActionID)
	require.NoError(t, err)
	require.Equal(t, ident.HostActionID{Area: "resource", Verb: "delete", Major: 1}, parsed)
	require.Equal(t, DeleteActionID, parsed.String())
	require.True(t, isHostActionID(DeleteActionID))
}

// The history digest of a delete run is the hash of the native action namespace and the delete id, and of nothing a catalog pins.
func TestDeleteRunDigestIsTheHashOfTheDeleteID(t *testing.T) {
	sum := sha256.Sum256([]byte("omniview/native/action/v1:" + DeleteActionID))
	require.Equal(t, hex.EncodeToString(sum[:]), deleteRunDigest)

	request := resourcev2.ActionRequest{Action: DeleteActionID}
	digest, _ := (&keyedRunHistory{params: sync.OnceValue(newRunParamsHasher)}).digests(&request, nil)
	require.Equal(t, deleteRunDigest, digest)

	// A run recorded before the id changed carries the hash of the old string. Nothing matches it to a run of the delete now.
	old := sha256.Sum256([]byte("omniview/native/action/v1:" + "@" + "host/delete"))
	require.Equal(t, "c2f92e7e549aec1ff5b1ab6378a3cee0748eb37dd37095a710abbea8440c482a", hex.EncodeToString(old[:]), "the digest a run of the old id carried")
	require.NotEqual(t, hex.EncodeToString(old[:]), deleteRunDigest)
}

// The old delete string is no longer the host's. It is an id no provider advertises, so a request with it is refused as an action that does not exist, and not as a reserved one.
func TestTheOldDeleteStringIsAnUnknownAction(t *testing.T) {
	oldDeleteID := "@" + "host/delete" // Written in two parts so that a search for the old prefix finds only the migration note.
	require.False(t, isHostActionID(oldDeleteID))
	fixture := newRegistryFixture(t, 1, 1)
	ctx := t.Context()
	source := fixture.source(ctx)
	request := fixture.request()
	request.Action = oldDeleteID
	_, err := NewRegistry().Resolve(ctx, source, registryTestPlugin, request, nil)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "reserved for the host")
}

func TestProviderCannotClaimHostActionNamespace(t *testing.T) {
	for _, id := range []string{DeleteActionID, "omniview/resource.apply.v1", "omniview/dev.plugins.v1", "omniview/graph.action_runs.v2147483647"} {
		t.Run(id, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].ID = id
			fixture.list[0].Presentation.Agent = new(true)
			ctx := t.Context()
			source := fixture.source(ctx)
			request := fixture.request()
			registry := NewRegistry()
			list, err := registry.List(ctx, source, registryTestPlugin, request.Route, request.TypeTarget.Type)
			require.Equal(t, "PROVIDER_ERROR", resourcev2.ErrorCode(err))
			require.Empty(t, list)
			_, err = registry.Resolve(ctx, source, registryTestPlugin, request, nil)
			require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
		})
	}
}

func TestProviderCanUseNonHostActionSelectors(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].ID = "omniview/dev.plugins.v0" // Not a host ID: majors start at one.
	ctx := t.Context()
	source := fixture.source(ctx)
	request := fixture.request()
	registry := NewRegistry()
	list, err := registry.List(ctx, source, registryTestPlugin, request.Route, request.TypeTarget.Type)
	require.NoError(t, err)
	require.Equal(t, fixture.list, list)
	plan, err := registry.Resolve(ctx, source, registryTestPlugin, request, nil)
	require.NoError(t, err)
	require.Equal(t, request.Action, plan.Request.ExpectedDescriptor.ID)
}

func TestDeleteWithdrawalCannotExpireBeforeAnOldAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var flights deleteFlights
		wire := strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString()
		token, err := parseDeleteToken(wire)
		require.NoError(t, err)
		key := deleteFlightKey{owner: invocation.NewScope(invocation.KindWindow).Principal(), plugin: "provider", token: token}
		require.NoError(t, flights.withdraw(key))

		// The original Run reaches the host only after the withdrawal marker
		// expires. Parsing it at that point must not renew admission.
		time.Sleep(deleteTokenRetention)
		delayed, err := parseDeleteToken(wire)
		require.NoError(t, err)
		key.token = delayed
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		require.ErrorIs(t, flights.begin(ctx, key, cancel), context.DeadlineExceeded)
	})
}

func TestAWindowHasOneDeletionQuestionPendingAtATime(t *testing.T) {
	newKey := func(owner invocation.Principal) deleteFlightKey {
		token, err := parseDeleteToken(strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString())
		require.NoError(t, err)
		return deleteFlightKey{owner: owner, plugin: "provider", token: token}
	}
	begin := func(flights *deleteFlights, key deleteFlightKey) error {
		_, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		return flights.begin(t.Context(), key, cancel)
	}
	var flights deleteFlights
	window := invocation.NewScope(invocation.KindWindow).Principal()
	first := newKey(window)
	require.NoError(t, begin(&flights, first))

	// The second request is refused as it arrives, whichever token it carries, and leaves no entry that would hold a place of its own.
	second := newKey(window)
	require.Equal(t, "CONFLICT", resourcev2.ErrorCode(begin(&flights, second)))
	require.NotContains(t, flights.entries, second)

	// Another window asks its own question.
	require.NoError(t, begin(&flights, newKey(invocation.NewScope(invocation.KindWindow).Principal())))

	// A question that was answered (committed) or withdrawn frees the window.
	require.NoError(t, flights.commit(t.Context(), first))
	require.NoError(t, begin(&flights, second))
	require.NoError(t, flights.withdraw(second))
	require.NoError(t, begin(&flights, newKey(window)))
}

func TestDeleteTokenRejectsNoncanonicalAndFutureTimestamps(t *testing.T) {
	const nonce = "cd7a4fbd-3a6f-4679-8104-0224137abf5c"
	for _, malformed := range []string{
		nonce, "0." + nonce, "01." + nonce, "+1." + nonce, "-1." + nonce,
		"1." + strings.ToUpper(nonce), "1.cd7a4fbd-3a6f-3679-8104-0224137abf5c",
	} {
		_, err := parseDeleteToken(malformed)
		require.Error(t, err)
	}
	var flights deleteFlights
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wire := strconv.FormatInt(time.Now().Add(deleteTokenRetention).UnixMilli(), 10) + "." + nonce
	token, err := parseDeleteToken(wire)
	require.NoError(t, err)
	key := deleteFlightKey{owner: invocation.NewScope(invocation.KindWindow).Principal(), plugin: "provider", token: token}
	err = flights.begin(ctx, key, cancel)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(flights.withdraw(key)))
}

func TestNativeDeleteRespectsWithdrawalAfterAdmissionExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var flights deleteFlights
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		wire := strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString()
		token, err := parseDeleteToken(wire)
		require.NoError(t, err)
		key := deleteFlightKey{owner: invocation.NewScope(invocation.KindWindow).Principal(), plugin: "provider", token: token}
		require.NoError(t, flights.begin(ctx, key, cancel))
		time.Sleep(deleteTokenRetention)
		require.NoError(t, flights.withdraw(key))
		require.ErrorIs(t, ctx.Err(), context.Canceled)
	})
}
