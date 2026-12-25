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
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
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
		}}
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
	batch.Targets[0].Reference.Incarnation = nil
	_, err = ownDeleteBatch(batch)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
}

func TestDeleteTargetRejectsAliasesAndInjectedEvidence(t *testing.T) {
	const reference = `"reference":{"address":{"provider":"p","authority":"a","type":"t","scope":[],"id":"i"},"incarnation":"uid"}`
	for _, extra := range []string{
		`"Reference":{}`,
		`"expectedRevision":"revision"`,
		`"evidence":{"warnings":["fake warning"]}`,
		`"label":"Wrong target"`,
		`"displayName":"Wrong target"`,
		`"kind":"Wrong type"`,
		`"qualifier":"Wrong scope"`,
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
}

// The history digest of a delete run is the hash of the native action namespace and the delete id, and of nothing a catalog pins.
func TestDeleteRunDigestIsTheHashOfTheDeleteID(t *testing.T) {
	sum := sha256.Sum256([]byte("omniview/native/action/v1:" + DeleteActionID))
	require.Equal(t, deleteRunDigest, hex.EncodeToString(sum[:]))

	request := resourcev2.ActionRequest{Action: DeleteActionID}
	require.Equal(t, deleteRunDigest, descriptorDigest(&request, nil))

	// A run recorded before the id changed carries the hash of the old string. Nothing matches it to a run of the delete now.
	old := sha256.Sum256([]byte("omniview/native/action/v1:" + "@" + "host/delete"))
	require.Equal(t, "c2f92e7e549aec1ff5b1ab6378a3cee0748eb37dd37095a710abbea8440c482a", hex.EncodeToString(old[:]), "the digest a run of the old id carried")
	require.NotEqual(t, deleteRunDigest, hex.EncodeToString(old[:]))
}

// The old delete string is accepted by nothing. A request with it is refused as an action that the provider does not advertise, and the request
// for an id the provider does advertise resolves, so that the refusal is the id's.
func TestTheOldDeleteStringIsAnUnknownAction(t *testing.T) {
	oldDeleteID := "@" + "host/delete" // Written in two parts so that a search for the old prefix finds only the migration note.
	fixture := newRegistryFixture(t, 1, 1)
	ctx := t.Context()
	source := fixture.source(ctx)
	registry := NewRegistry()

	control := fixture.request()
	_, err := registry.Resolve(ctx, source, registryTestPlugin, control, nil)
	require.NoError(t, err, "the fixture's own id resolves")

	request := fixture.request()
	request.Action = oldDeleteID
	_, err = registry.Resolve(ctx, source, registryTestPlugin, request, nil)
	require.Error(t, err)
	unadvertised := fixture.request()
	unadvertised.Action = "never-advertised"
	_, want := registry.Resolve(ctx, source, registryTestPlugin, unadvertised, nil)
	require.Equal(t, resourcev2.ErrorCode(want), resourcev2.ErrorCode(err), "the old id answers as an id that never existed")
	require.Equal(t, want.Error(), err.Error())
}

// Recorded history holds rows under the old delete string that mean the host's delete. The string is retired, not aliased: no provider may advertise an id
// that begins with it, so that no new row can be made under it, and nothing accepts it.
func TestProviderCannotAdvertiseTheRetiredHostPrefix(t *testing.T) {
	for _, id := range []string{"@" + "host/delete", "@" + "host/other", "@" + "host/"} {
		t.Run(id, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].ID = id
			ctx := t.Context()
			source := fixture.source(ctx)
			request := fixture.request()
			registry := NewRegistry()
			list, err := registry.List(ctx, source, registryTestPlugin, request.Route, request.TypeTarget.Type)
			require.Equal(t, "PROVIDER_ERROR", resourcev2.ErrorCode(err))
			require.Empty(t, list)
			_, err = registry.Resolve(ctx, source, registryTestPlugin, request, nil)
			require.Error(t, err, "a catalog that advertises the retired id plans nothing")
		})
	}
}

// A bulk member of either kind of reserved id is refused. The member is an exact instance request that the same check passes under an id of the provider's own, so the
// refusal is the id's.
func TestBulkMemberRefusesEveryReservedID(t *testing.T) {
	control := newBulkTestFixture(t, 1, false, nil)
	_, _, err := validateBulkMember(control.ctx, control.input.Requests[0])
	require.NoError(t, err, "the member passes under the provider's own id")

	for _, id := range []string{DeleteActionID, "omniview/dev.plugins.v0", "omniview/anything", "@" + "host/delete"} {
		t.Run(id, func(t *testing.T) {
			f := newBulkTestFixture(t, 1, false, nil)
			request := f.input.Requests[0]
			request.Action = id
			descriptor := request.ExpectedDescriptor.Clone()
			descriptor.ID = id
			request.ExpectedDescriptor = &descriptor
			_, _, refused := validateBulkMember(f.ctx, request)
			require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(refused))
			require.Contains(t, refused.Error(), "Bulk actions require an exact advertised instance action for every resource.")
		})
	}
}

func TestProviderCannotClaimHostActionNamespace(t *testing.T) {
	for _, id := range []string{
		DeleteActionID, "omniview/resource.apply.v1", "omniview/dev.plugins.v1", "omniview/graph.action_runs.v2147483647",
		"omniview/dev.plugins.v0", "omniview/Delete.v1", "omniview/anything", "omniview/",
	} {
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

// The reserved namespace is the prefix `omniview/`. An id that only looks like it is the provider's own.
func TestProviderCanUseIDsOutsideTheHostNamespace(t *testing.T) {
	for _, id := range []string{"omniview", "omniview-dev/x", "omniview.dev.plugins.v1", "acme/omniview/x", "Omniview/x"} {
		t.Run(id, func(t *testing.T) { providerMayUseID(t, id) })
	}
}

func providerMayUseID(t *testing.T, id string) {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].ID = id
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
		require.ErrorIs(t, flights.begin(ctx, key, cancel, false), context.DeadlineExceeded)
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
		return flights.begin(t.Context(), key, cancel, false)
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
	err = flights.begin(ctx, key, cancel, false)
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
		require.NoError(t, flights.begin(ctx, key, cancel, false))
		time.Sleep(deleteTokenRetention)
		require.NoError(t, flights.withdraw(key))
		require.ErrorIs(t, ctx.Err(), context.Canceled)
	})
}

// A question is asked again for what it did not show: a dependent that took the place of another, under the same count, and a linked resource that was not listed. A
// graph that read no links the first time says nothing of which are new.
func TestDeleteAsksAgainForAnotherDependentOrLink(t *testing.T) {
	dependent := func(uid string) resourcev2.ResourceReference {
		return resourcev2.ResourceReference{
			Address:     resourcev2.ResourceAddress{Provider: "provider", Authority: "authority", Type: "pods", Scope: nil, ID: "member"},
			Incarnation: new(uid),
		}
	}
	link := access.LinkedResource{Direction: "from", Relationship: "uses", Plugin: "p1", Type: "pods", Connection: "", Name: "consumer", Hidden: false}
	evidence := func(uid string, linked *access.LinkedEvidence) *DeleteEvidence {
		out := new(DeleteEvidence)
		out.Dependents, out.LinkedEvidence = []resourcev2.ResourceReference{dependent(uid)}, linked
		return out
	}
	links := &access.LinkedEvidence{Items: []access.LinkedResource{link}, Omitted: 0, Partial: false, Reason: ""}
	changes := func(before, after *DeleteEvidence) string {
		return deleteChanges([]*DeleteEvidence{before}, DeleteRecheck{Evidence: []*DeleteEvidence{after}, Lost: nil}, func(typ string) string {
			return map[string]string{"pods": "Pod"}[typ]
		})
	}

	require.Empty(t, changes(evidence("first", links), evidence("first", links)))
	require.Equal(t, "New dependent: Pod member.", changes(evidence("first", nil), evidence("second", nil)))
	require.Equal(t, "New linked resource: Pod consumer.", changes(evidence("first", nil), evidence("first", links)))
	hidden := access.LinkedResource{Direction: "", Relationship: "uses", Plugin: "p1", Type: "pods", Connection: "", Name: "", Hidden: true}
	hiddenLinks := func(n int) *access.LinkedEvidence {
		return &access.LinkedEvidence{Items: slices.Repeat([]access.LinkedResource{hidden}, n), Omitted: 0, Partial: false, Reason: ""}
	}
	require.Equal(t, "New linked resource: Pod (hidden).", changes(evidence("first", hiddenLinks(1)), evidence("first", hiddenLinks(2))), "a second one like the first")
	require.Empty(t, changes(evidence("first", hiddenLinks(2)), evidence("first", hiddenLinks(1))))

	counted := func(uid string, cut bool, types ...access.DependentCount) *DeleteEvidence {
		out := evidence(uid, nil)
		out.DependentsCut = cut
		out.DependentCounts = &access.DependentCounts{Total: &access.DependentNumber{N: 20, AtLeast: false}, ByType: types, OmittedTypes: 0, Partial: false, Reason: ""}
		return out
	}
	of := func(typ string, n int) access.DependentCount {
		return access.DependentCount{Type: typ, DependentNumber: access.DependentNumber{N: n, AtLeast: false}}
	}
	require.Equal(t, "New dependent: 1 more.", changes(counted("first", false, of("pods", 20)), counted("first", false, of("jobs", 1), of("pods", 19))), "another type under one total")
	require.Empty(t, changes(counted("first", true, of("pods", 20)), counted("second", true, of("pods", 20))), "a member that the cut list did not hold is not new")
	require.Equal(t, "New dependent: 1 more.", changes(counted("first", true, of("pods", 20)), counted("second", true, of("jobs", 1), of("pods", 19))))

	unread := access.LinksNotChecked()
	require.Empty(t, changes(evidence("first", &unread), evidence("first", links)))
}

// The question names a few of what is new and counts the rest, each name cleaned as a question's names are.
func TestDeleteQuestionNamesWhatIsNew(t *testing.T) {
	evidence := func(finalizers []string, members ...string) *DeleteEvidence {
		out := new(DeleteEvidence)
		out.Finalizers = finalizers
		for _, finalizer := range finalizers {
			out.FinalizersDigest.Add(finalizer)
		}
		for _, id := range members {
			out.Dependents = append(out.Dependents, resourcev2.ResourceReference{
				Address:     resourcev2.ResourceAddress{Provider: "provider", Authority: "authority", Type: "sets", Scope: nil, ID: id},
				Incarnation: new("uid-" + id),
			})
		}
		return out
	}
	before := []*DeleteEvidence{evidence(nil), evidence([]string{"example.com/old"})}
	after := []*DeleteEvidence{evidence([]string{"example.com/hold"}, "web-\u202e7c9f", "b", "c", "d", "e"), evidence([]string{"example.com/hold"})}

	said := deleteChanges(before, DeleteRecheck{Evidence: after, Lost: nil}, func(string) string { return "ReplicaSet" })

	require.Equal(t, "New dependents: ReplicaSet web-7c9f, ReplicaSet b, ReplicaSet c and 2 more. New finalizer: example.com/hold. Finalizer removed: example.com/old.", said)
}

// What a question could not show, or what a later reading no longer gives, is compared all the same.
func TestDeleteAsksAgainForWhatWasNotShownOrNotReadAgain(t *testing.T) {
	member := func(id string) resourcev2.ResourceReference {
		return resourcev2.ResourceReference{
			Address:     resourcev2.ResourceAddress{Provider: "provider", Authority: "authority", Type: "pods", Scope: nil, ID: id},
			Incarnation: new("uid-" + id),
		}
	}
	evidence := func(change func(*DeleteEvidence)) *DeleteEvidence {
		out := new(DeleteEvidence)
		change(out)
		return out
	}
	owned := func(listed string, all ...string) *DeleteEvidence {
		return evidence(func(e *DeleteEvidence) {
			e.Dependents = []resourcev2.ResourceReference{member(listed)}
			for _, id := range all {
				e.Owned = append(e.Owned, DependentFingerprint(member(id)))
			}
		})
	}
	linked := func(omitted int, every ...uint64) *DeleteEvidence {
		return evidence(func(e *DeleteEvidence) {
			e.LinkedEvidence = &access.LinkedEvidence{Items: nil, Omitted: omitted, Partial: false, Reason: "", Every: every}
		})
	}
	changes := func(before, after *DeleteEvidence) string {
		return deleteChanges([]*DeleteEvidence{before}, DeleteRecheck{Evidence: []*DeleteEvidence{after}, Lost: nil}, func(typ string) string { return typ })
	}
	nothing := evidence(func(*DeleteEvidence) {})

	require.Equal(t, "New dependent: 1 more.", changes(owned("a", "a", "b"), owned("a", "a", "c")))
	require.Empty(t, changes(owned("a", "a", "b"), owned("a", "a")), "one that left")
	require.Equal(t, "New linked resource: 1 more.", changes(linked(2, 1, 2), linked(2, 1, 3)))
	require.Empty(t, changes(linked(2, 1, 2), linked(1, 1)), "one that left")

	failed := evidence(func(e *DeleteEvidence) { e.RecheckFailed, e.DependentsUnread = true, true })
	require.Equal(t, "The resource could not be read again. The dependents could not be read again.", changes(nothing, failed))
	require.Empty(t, changes(failed, failed), "it is asked about once")
	unchecked := evidence(func(e *DeleteEvidence) { e.LinkedEvidence = new(access.LinksNotChecked()) })
	require.Equal(t, "Linked resources could not be checked again.", changes(nothing, unchecked))
	require.Empty(t, changes(unchecked, unchecked))
	// The host's own warning is said when it is new, whether or not the record's warnings can be named.
	limited := evidence(func(e *DeleteEvidence) { e.Warnings, e.Limited = []string{"Not all of it could be shown."}, true })
	require.Equal(t, "New warning: Not all of it could be shown.", changes(nothing, limited))
}
