package applypolicy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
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
	return profile, items, store, Scope{Owner: "kubernetes", Provider: "kubernetes", Connection: "fixture", Continuity: "cluster-uid"}
}

func TestApplyPolicyEnrollmentIsScopedToExactServedGVR(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	absent := store.Current(ctx, scope, deployments)
	require.True(t, absent.RequireReview)
	require.False(t, absent.DirectByDefault)
	require.True(t, absent.Editable)

	namespaces := GVR{Version: "v1", Resource: "namespaces"}
	require.NoError(t, store.SetDefault(ctx, scope, deployments, absent, true))
	for _, gvr := range []GVR{deployments, namespaces} {
		require.NoError(t, store.SetRule(ctx, scope, gvr, store.Current(ctx, scope, gvr), RuleRequire))
	}
	for _, gvr := range []GVR{deployments, namespaces} {
		decision := store.Current(ctx, scope, gvr)
		require.True(t, decision.DirectByDefault)
		require.True(t, decision.RequireReview)
	}
	for _, gvr := range []GVR{
		{Group: "apps", Version: "v2", Resource: "deployments"},
		{Group: "apps", Version: "v1", Resource: "statefulsets"},
		{Group: "example.test", Version: "v1", Resource: "deployments"},
		{Group: "example.test", Version: "v1", Resource: "namespaces"},
	} {
		decision := store.Current(ctx, scope, gvr)
		require.True(t, decision.DirectByDefault)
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

func TestApplyPolicyClusterDefaultAndExactOverridesAreIndependent(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	unlisted := GVR{Group: "apps", Version: "v2", Resource: "deployments"}
	namespaces := GVR{Version: "v1", Resource: "namespaces"}

	require.NoError(t, store.SetRule(ctx, scope, deployments, store.Current(ctx, scope, deployments), RuleDirect))
	require.NoError(t, store.SetRule(ctx, scope, namespaces, store.Current(ctx, scope, namespaces), RuleRequire))
	before := store.Current(ctx, scope, unlisted)
	require.True(t, before.RequireReview, "an exact direct rule does not enroll the cluster")
	require.NoError(t, store.SetDefault(ctx, scope, unlisted, before, true))

	reopened := open(profile, items)
	direct := reopened.Current(ctx, scope, unlisted)
	require.True(t, direct.DirectByDefault)
	require.False(t, direct.RequireReview)
	require.Equal(t, RuleInherit, direct.Rule)
	strictOverride := reopened.Current(ctx, scope, namespaces)
	require.True(t, strictOverride.RequireReview)
	require.Equal(t, RuleRequire, strictOverride.Rule)
	require.ErrorIs(t, reopened.SetDefault(ctx, scope, unlisted, before, false), ErrChanged)
	require.NoError(t, reopened.SetDefault(ctx, scope, unlisted, direct, false))

	reopened = open(profile, items)
	restored := reopened.Current(ctx, scope, unlisted)
	require.False(t, restored.DirectByDefault)
	require.True(t, restored.RequireReview)
	require.ErrorIs(t, reopened.SetRule(ctx, scope, namespaces, strictOverride, RuleDirect), ErrChanged)
	selected := reopened.Current(ctx, scope, deployments)
	require.Equal(t, RuleDirect, selected.Rule)
	require.False(t, selected.RequireReview, "restoring the default preserves explicit direct overrides")
	require.NoError(t, reopened.SetRule(ctx, scope, deployments, selected, RuleInherit))
	require.True(t, reopened.Current(ctx, scope, deployments).RequireReview)

	require.NoError(t, reopened.SetDefault(ctx, scope, unlisted, reopened.Current(ctx, scope, unlisted), true))
	selected = reopened.Current(ctx, scope, namespaces)
	require.True(t, selected.RequireReview, "explicit review survives both default changes")
	require.NoError(t, reopened.SetRule(ctx, scope, namespaces, selected, RuleInherit))
	cleared := reopened.Current(ctx, scope, namespaces)
	require.Equal(t, RuleInherit, cleared.Rule)
	require.False(t, cleared.RequireReview)
}

func TestApplyPolicyRetargetAndWithdrawalRequireExplicitEnrollment(t *testing.T) {
	ctx := t.Context()
	_, items, store, scope := policyFixture(t)
	require.NoError(t, store.SetDefault(ctx, scope, deployments, store.Current(ctx, scope, deployments), true))
	before := store.Current(ctx, scope, deployments)
	require.False(t, before.RequireReview)

	unknown := scope
	unknown.Continuity = ""
	require.True(t, store.Current(ctx, unknown, deployments).RequireReview)
	require.False(t, store.Current(ctx, unknown, deployments).Editable)
	require.ErrorIs(t, store.SetDefault(ctx, unknown, deployments, store.Current(ctx, unknown, deployments), true), ErrInvalid)

	retarget := scope
	retarget.Continuity = "other-uid"
	decision := store.Current(ctx, retarget, deployments)
	require.True(t, decision.RequireReview)
	require.False(t, decision.DirectByDefault)
	require.True(t, decision.Editable)
	require.NoError(t, store.SetDefault(ctx, retarget, deployments, decision, true))
	require.True(t, store.Current(ctx, scope, deployments).RequireReview, "fresh enrollment must not preserve the former cluster's grant")
	beforeRetirement := store.Current(ctx, retarget, deployments)
	require.False(t, beforeRetirement.RequireReview)
	incomplete := scope
	incomplete.Provider = ""
	require.ErrorIs(t, store.Invalidate(ctx, incomplete), ErrInvalid, "retirement must not wildcard the provider")
	items.locked = true
	require.ErrorIs(t, store.Invalidate(ctx, unknown), keycustody.ErrLocked, "a locked store cannot confirm revocation")
	items.locked = false

	require.NoError(t, store.Invalidate(ctx, unknown))
	reused := store.Current(ctx, retarget, deployments)
	require.True(t, reused.RequireReview, "explicit route retirement revokes policy even when the cluster UID is unchanged")
	require.NoError(t, store.SetDefault(ctx, retarget, deployments, reused, true))
	require.ErrorIs(t, store.IfCurrent(ctx, retarget, deployments, beforeRetirement, func() error {
		t.Fatal("a newly enrolled route consumed an old activation")
		return nil
	}), ErrChanged)
}

func TestApplyPolicyLockAndReplayedBodyNeverAllowRoutine(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	require.NoError(t, store.SetDefault(ctx, scope, deployments, store.Current(ctx, scope, deployments), true))
	routine := store.Current(ctx, scope, deployments)
	require.False(t, routine.RequireReview)
	route, ok := store.route(scope)
	require.True(t, ok)
	oldBody := items.data[route]

	items.locked = true
	locked := store.Current(ctx, scope, deployments)
	require.True(t, locked.RequireReview)
	require.False(t, locked.DirectByDefault)
	require.False(t, locked.Editable)
	require.ErrorIs(t, store.SetDefault(ctx, scope, deployments, locked, true), ErrNotEditable)
	items.locked = false

	require.NoError(t, store.SetRule(ctx, scope, deployments, routine, RuleRequire))
	tightened := store.Current(ctx, scope, deployments)
	require.True(t, tightened.DirectByDefault)
	require.True(t, tightened.RequireReview)
	require.ErrorIs(t, store.IfCurrent(ctx, scope, deployments, routine, func() error {
		t.Fatal("policy tightening must reject the staged routine action")
		return nil
	}), ErrChanged)

	items.data[route] = oldBody
	replayed := open(profile, items).Current(ctx, scope, deployments)
	require.True(t, replayed.RequireReview)
	require.False(t, replayed.DirectByDefault)
	delete(items.data, headAccount(route))
	require.True(t, open(profile, items).Current(ctx, scope, deployments).RequireReview, "body alone must not enroll")
}

func TestApplyPolicyRejectsInvalidRecordsEvenWithMatchingCommitment(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	target, ok := store.target(scope, deployments)
	require.True(t, ok)
	good, err := encodeRecord(target, true, []rule{{gvr: deployments, mode: RuleRequire}})
	require.NoError(t, err)
	badVersion := slices.Clone(good)
	badVersion[0]--
	badMode := slices.Clone(good)
	badMode[headerBytes] = 0
	invalidRule, err := encodeRecord(target, true, []rule{{gvr: GVR{Group: "*", Version: "v1", Resource: "deployments"}, mode: RuleDirect}})
	require.NoError(t, err)
	duplicates, err := encodeRecord(target, true, []rule{{gvr: deployments, mode: RuleDirect}, {gvr: deployments, mode: RuleRequire}})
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
		"unknown mode": badMode, "duplicate GVR": duplicates,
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
			require.False(t, decision.DirectByDefault)
		})
	}
}

func TestApplyPolicyFailedPublicationLeavesReviewRequired(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	require.NoError(t, store.SetDefault(ctx, scope, deployments, store.Current(ctx, scope, deployments), true))
	route, ok := store.route(scope)
	require.True(t, ok)
	items.failAdd = headAccount(route)
	err := store.SetDefault(ctx, scope, deployments, store.Current(ctx, scope, deployments), false)
	require.ErrorIs(t, err, keycustody.ErrUnavailable)
	after := open(profile, items).Current(ctx, scope, deployments)
	require.True(t, after.RequireReview)
	require.False(t, after.DirectByDefault)
}

func TestApplyPolicyRuleBoundsDoNotChangeExistingPolicy(t *testing.T) {
	ctx := t.Context()
	for name, group := range map[string]string{"count": "", "bytes": strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + ".test"} {
		t.Run(name, func(t *testing.T) {
			_, _, store, scope := policyFixture(t)
			first := GVR{Group: group, Version: "v1", Resource: "resources0"}
			for i := 0; i <= maxRules; i++ {
				gvr := GVR{Group: group, Version: "v1", Resource: fmt.Sprintf("resources%d", i)}
				before := store.Current(ctx, scope, gvr)
				err := store.SetRule(ctx, scope, gvr, before, RuleDirect)
				if err == nil {
					continue
				}
				require.ErrorIs(t, err, ErrLimit)
				if group == "" {
					require.Equal(t, maxRules, i)
				} else {
					require.Less(t, i, maxRules)
				}
				require.Equal(t, before, store.Current(ctx, scope, gvr), "rejected rule must not publish a new policy")
				require.False(t, store.Current(ctx, scope, first).RequireReview, "the previous valid policy remains intact")
				return
			}
			t.Fatal("rule limit was not enforced")
		})
	}
}

func TestApplyPolicyTwoSettersCannotUseTheSameGeneration(t *testing.T) {
	ctx := t.Context()
	profile, items, store, scope := policyFixture(t)
	require.NoError(t, store.SetDefault(ctx, scope, deployments, store.Current(ctx, scope, deployments), true))
	before := store.Current(ctx, scope, deployments)
	other := open(profile, items)
	result := make(chan error, 2)
	start := make(chan struct{})
	for _, handle := range []*Store{store, other} {
		go func() {
			<-start
			result <- handle.SetRule(ctx, scope, deployments, before, RuleRequire)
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
	require.NoError(t, store.SetRule(ctx, scope, deployments, tightened, RuleInherit))
	require.ErrorIs(t, store.IfCurrent(ctx, scope, deployments, before, func() error {
		t.Fatal("return to the same setting must not revive the old activation")
		return nil
	}), ErrChanged)
}

func TestApplyPolicyEditFenceCanRefuseAnOtherwiseCurrentChange(t *testing.T) {
	ctx := t.Context()
	_, _, store, scope := policyFixture(t)
	before := store.Current(ctx, scope, deployments)
	fenced := WithEditFence(ctx, func() error { return context.Canceled })
	require.ErrorIs(t, store.SetDefault(fenced, scope, deployments, before, true), context.Canceled)
	require.ErrorIs(t, store.SetRule(fenced, scope, deployments, before, RuleDirect), context.Canceled)
	require.Equal(t, before, store.Current(ctx, scope, deployments))
}

func TestApplyPolicyMissingConfiguredKeychainCannotConfirmRevocation(t *testing.T) {
	if !keycustody.ApplyPolicyKeychainSupported {
		t.Skip("requires a native Keychain build")
	}
	ctx := t.Context()
	profile := testProfile(t)
	profile.Kind, profile.Channel = "development", "local"
	profile.InstanceID, profile.WorkspaceID = "disposable", "disposable"
	scope := Scope{Owner: "kubernetes", Provider: "kubernetes", Connection: "fixture", Continuity: "cluster-uid"}
	t.Setenv("OMNIVIEW_DEV_APPLY_KEYCHAIN", filepath.Join(profile.StateRoot, "absent.keychain-db"))
	store := Open(profile)
	require.True(t, store.Current(ctx, scope, deployments).RequireReview)
	require.ErrorIs(t, store.Invalidate(ctx, scope), keycustody.ErrUnavailable)

	t.Setenv("OMNIVIEW_DEV_APPLY_KEYCHAIN", "")
	require.NoError(t, Open(profile).Invalidate(ctx, scope))
}
