package applypolicy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/stretchr/testify/require"
)

type testItems struct {
	data    map[[sha256.Size]byte][]byte
	locked  bool
	failAdd [sha256.Size]byte
}

func (s *testItems) Read(_ context.Context, account [sha256.Size]byte, limit int) ([]byte, error) {
	if s.locked {
		return nil, keycustody.ErrLocked
	}
	data, ok := s.data[account]
	if !ok {
		return nil, keycustody.ErrNoKey
	}
	if len(data) == 0 || len(data) > limit {
		return nil, keycustody.ErrDamaged
	}
	return data, nil
}

func (s *testItems) Add(_ context.Context, account [sha256.Size]byte, data []byte) error {
	if s.locked {
		return keycustody.ErrLocked
	}
	if account == s.failAdd {
		return keycustody.ErrUnavailable
	}
	if _, exists := s.data[account]; exists {
		return keycustody.ErrKeyExists
	}
	s.data[account] = slices.Clone(data)
	return nil
}

func (s *testItems) Remove(_ context.Context, account [sha256.Size]byte) error {
	if s.locked {
		return keycustody.ErrLocked
	}
	delete(s.data, account)
	return nil
}

var deployments = GVR{Group: "apps", Version: "v1", Resource: "deployments"}

func testProfile(t *testing.T) devcontract.InstanceDescriptor {
	return devcontract.InstanceDescriptor{Kind: "production", Channel: "stable", InstanceID: "stable", StateRoot: t.TempDir()}
}

func policyFixture(t *testing.T) (devcontract.InstanceDescriptor, *testItems, *Store, Scope) {
	t.Helper()
	profile := testProfile(t)
	items := &testItems{data: make(map[[sha256.Size]byte][]byte)}
	store := open(profile, items)
	require.NotNil(t, store)
	return profile, items, store, Scope{Owner: "kubernetes", Provider: "kubernetes", Connection: "fixture", Continuity: "cluster-uid\x00local:binding"}
}

func TestApplyPolicyEnrollmentIsScopedToExactServedGVR(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	absent := store.Current(ctx, scope, deployments)
	require.True(t, absent.RequireReview)
	require.False(t, absent.Enrolled)
	require.True(t, absent.Editable)

	namespaces := GVR{Version: "v1", Resource: "namespaces"}
	require.NoError(t, store.Enroll(ctx, scope, deployments, absent, []GVR{deployments, namespaces}))
	for _, gvr := range []GVR{deployments, namespaces} {
		decision := store.Current(ctx, scope, gvr)
		require.True(t, decision.Enrolled)
		require.True(t, decision.RequireReview)
	}
	for _, gvr := range []GVR{
		{Group: "apps", Version: "v2", Resource: "deployments"},
		{Group: "apps", Version: "v1", Resource: "statefulsets"},
		{Group: "example.test", Version: "v1", Resource: "deployments"},
		{Group: "example.test", Version: "v1", Resource: "namespaces"},
	} {
		decision := store.Current(ctx, scope, gvr)
		require.True(t, decision.Enrolled)
		require.False(t, decision.RequireReview)
	}

	profile.Generation = "new-profile-process"
	reopened := open(profile, items)
	routine := GVR{Version: "v1", Resource: "configmaps"}
	expected := store.Current(ctx, scope, routine)
	require.Equal(t, expected, reopened.Current(ctx, scope, routine))
	dispatched := false
	consume := func() error {
		dispatched = true
		return nil
	}
	require.ErrorIs(t, reopened.IfCurrent(ctx, scope, GVR{Version: "v1", Resource: "pods"}, expected, consume), ErrChanged)
	require.False(t, dispatched, "another routine GVR cannot consume this activation")
	require.NoError(t, reopened.IfCurrent(ctx, scope, routine, expected, consume))
	require.True(t, dispatched)
	for _, other := range []Scope{
		{Owner: "other", Provider: scope.Provider, Connection: scope.Connection, Continuity: scope.Continuity},
		{Owner: scope.Owner, Provider: "other", Connection: scope.Connection, Continuity: scope.Continuity},
		{Owner: scope.Owner, Provider: scope.Provider, Connection: "other", Continuity: scope.Continuity},
	} {
		require.True(t, reopened.Current(ctx, other, routine).RequireReview)
	}
	profile.StateRoot = t.TempDir()
	require.True(t, open(profile, items).Current(ctx, scope, routine).RequireReview)
}

func TestApplyPolicyExactOptOutDoesNotEnrollTheCluster(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	before := store.Current(ctx, scope, deployments)
	require.NoError(t, store.SetReview(ctx, scope, deployments, before, false))
	reopened := open(profile, items)
	selected := reopened.Current(ctx, scope, deployments)
	require.False(t, selected.RequireReview)
	require.False(t, selected.Enrolled)
	unselected := GVR{Group: "apps", Version: "v2", Resource: "deployments"}
	require.True(t, reopened.Current(ctx, scope, unselected).RequireReview)
	require.NoError(t, reopened.Enroll(ctx, scope, deployments, selected, []GVR{deployments}))
	require.True(t, reopened.Current(ctx, scope, deployments).RequireReview)
	require.False(t, reopened.Current(ctx, scope, unselected).RequireReview)
}

func TestApplyPolicyRetargetAndWithdrawalRequireExplicitEnrollment(t *testing.T) {
	ctx := t.Context()
	_, _, store, scope := policyFixture(t)
	require.NoError(t, store.Enroll(ctx, scope, deployments, store.Current(ctx, scope, deployments), nil))
	before := store.Current(ctx, scope, deployments)
	require.False(t, before.RequireReview)

	unknown := scope
	unknown.Continuity = ""
	require.True(t, store.Current(ctx, unknown, deployments).RequireReview)
	require.False(t, store.Current(ctx, unknown, deployments).Editable)
	require.ErrorIs(t, store.Enroll(ctx, unknown, deployments, store.Current(ctx, unknown, deployments), nil), ErrInvalid)

	for _, continuity := range []string{"other-uid\x00local:binding", "cluster-uid\x00local:other-binding"} {
		retarget := scope
		retarget.Continuity = continuity
		decision := store.Current(ctx, retarget, deployments)
		require.True(t, decision.RequireReview)
		require.False(t, decision.Enrolled)
		require.True(t, decision.Editable)
	}
	retarget := scope
	retarget.Continuity = "cluster-uid\x00local:other-binding"
	require.NoError(t, store.Enroll(ctx, retarget, deployments, store.Current(ctx, retarget, deployments), nil))
	require.True(t, store.Current(ctx, scope, deployments).RequireReview, "fresh enrollment must not preserve the former cluster's grant")
	require.False(t, store.Current(ctx, retarget, deployments).RequireReview)

	require.NoError(t, store.Invalidate(ctx, unknown))
	require.True(t, store.Current(ctx, retarget, deployments).RequireReview)
	require.NoError(t, store.Enroll(ctx, scope, deployments, store.Current(ctx, scope, deployments), nil))
	require.ErrorIs(t, store.IfCurrent(ctx, scope, deployments, before, func() error {
		t.Fatal("a newly enrolled route consumed an old activation")
		return nil
	}), ErrChanged)
}

func TestApplyPolicyLockAndReplayedBodyNeverAllowRoutine(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	require.NoError(t, store.Enroll(ctx, scope, deployments, store.Current(ctx, scope, deployments), nil))
	routine := store.Current(ctx, scope, deployments)
	require.False(t, routine.RequireReview)
	route, ok := store.route(scope)
	require.True(t, ok)
	oldBody := items.data[route]

	items.locked = true
	locked := store.Current(ctx, scope, deployments)
	require.True(t, locked.RequireReview)
	require.False(t, locked.Enrolled)
	require.False(t, locked.Editable)
	require.ErrorIs(t, store.Enroll(ctx, scope, deployments, locked, nil), ErrNotEditable)
	items.locked = false

	require.NoError(t, store.SetReview(ctx, scope, deployments, routine, true))
	tightened := store.Current(ctx, scope, deployments)
	require.True(t, tightened.Enrolled)
	require.True(t, tightened.RequireReview)
	require.ErrorIs(t, store.IfCurrent(ctx, scope, deployments, routine, func() error {
		t.Fatal("policy tightening must reject the staged routine action")
		return nil
	}), ErrChanged)

	items.data[route] = oldBody
	replayed := open(profile, items).Current(ctx, scope, deployments)
	require.True(t, replayed.RequireReview)
	require.False(t, replayed.Enrolled)
	delete(items.data, headAccount(route))
	require.True(t, open(profile, items).Current(ctx, scope, deployments).RequireReview, "body alone must not enroll")
}

func TestApplyPolicyRejectsInvalidRecordsEvenWithMatchingCommitment(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	target, ok := store.target(scope, deployments)
	require.True(t, ok)
	good, err := encodeRecord(target, true, []GVR{deployments})
	require.NoError(t, err)
	badVersion := slices.Clone(good)
	badVersion[0]++
	invalidRule, err := encodeRecord(target, true, []GVR{{Group: "*", Version: "v1", Resource: "deployments"}})
	require.NoError(t, err)

	other := scope
	other.Connection = "foreign"
	foreign, ok := store.target(other, deployments)
	require.True(t, ok)
	foreignBody, err := encodeRecord(foreign, true, nil)
	require.NoError(t, err)
	for name, data := range map[string][]byte{
		"absent": nil, "prior version": badVersion, "truncated": good[:len(good)-1], "oversized": make([]byte, maxBytes+1),
		"trailing bytes": append(slices.Clone(good), 0), "wildcard": invalidRule, "foreign route": foreignBody,
	} {
		t.Run(name, func(t *testing.T) {
			body := data
			if body == nil {
				body = good
				delete(items.data, target.route)
			} else {
				items.data[target.route] = body
			}
			head := recordHead(body)
			items.data[headAccount(target.route)] = head[:]
			decision := open(profile, items).Current(ctx, scope, deployments)
			require.True(t, decision.RequireReview)
			require.False(t, decision.Enrolled)
		})
	}
}

func TestApplyPolicyFailedPublicationLeavesReviewRequired(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	require.NoError(t, store.Enroll(ctx, scope, deployments, store.Current(ctx, scope, deployments), nil))
	route, ok := store.route(scope)
	require.True(t, ok)
	items.failAdd = headAccount(route)
	err := store.SetReview(ctx, scope, deployments, store.Current(ctx, scope, deployments), true)
	require.ErrorIs(t, err, keycustody.ErrUnavailable)
	after := open(profile, items).Current(ctx, scope, deployments)
	require.True(t, after.RequireReview)
	require.False(t, after.Enrolled)
}

func TestApplyPolicyRuleBoundsDoNotPublishPartialEnrollment(t *testing.T) {
	ctx := t.Context()
	_, _, store, scope := policyFixture(t)
	absent := store.Current(ctx, scope, deployments)
	tooMany := make([]GVR, maxRules+1)
	require.ErrorIs(t, store.Enroll(ctx, scope, deployments, absent, tooMany), ErrLimit)
	wide := make([]GVR, maxRules)
	for i := range wide {
		wide[i] = GVR{Group: strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + fmt.Sprintf(".g%d", i), Version: "v1", Resource: "deployments"}
	}
	require.ErrorIs(t, store.Enroll(ctx, scope, deployments, absent, wide), ErrLimit)
	require.ErrorIs(t, store.Enroll(ctx, scope, deployments, absent, []GVR{deployments, deployments}), ErrInvalid)
	require.True(t, store.Current(ctx, scope, deployments).RequireReview)

	rules := make([]GVR, maxRules)
	for i := range rules {
		rules[i] = GVR{Version: "v1", Resource: fmt.Sprintf("resources%d", i)}
	}
	require.NoError(t, store.Enroll(ctx, scope, deployments, absent, rules))
	before := store.Current(ctx, scope, deployments)
	require.ErrorIs(t, store.SetReview(ctx, scope, deployments, before, true), ErrLimit)
	require.True(t, store.Current(ctx, scope, rules[len(rules)-1]).RequireReview)
}

func TestApplyPolicyTwoSettersCannotUseTheSameGeneration(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	require.NoError(t, store.Enroll(ctx, scope, deployments, store.Current(ctx, scope, deployments), nil))
	before := store.Current(ctx, scope, deployments)
	other := open(profile, items)
	result := make(chan error, 2)
	start := make(chan struct{})
	for _, handle := range []*Store{store, other} {
		go func() {
			<-start
			result <- handle.SetReview(ctx, scope, deployments, before, true)
		}()
	}
	close(start)
	first, second := <-result, <-result
	if first != nil {
		first, second = second, first
	}
	require.NoError(t, first)
	require.ErrorIs(t, second, ErrChanged)
	tightened := store.Current(ctx, scope, deployments)
	require.True(t, tightened.RequireReview)
	require.NoError(t, store.SetReview(ctx, scope, deployments, tightened, false))
	require.ErrorIs(t, store.IfCurrent(ctx, scope, deployments, before, func() error {
		t.Fatal("return to the same setting must not revive the old activation")
		return nil
	}), ErrChanged)
}
