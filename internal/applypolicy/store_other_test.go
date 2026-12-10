//go:build !darwin || ios || !cgo || server

package applypolicy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplyPolicyUnavailableBuildDoesNotEnroll(t *testing.T) {
	ctx := t.Context()
	store := Open(testProfile(t))
	scope := Scope{Owner: "provider", Provider: "kubernetes", Connection: "fixture", Continuity: "verified-fixture"}
	decision := store.Current(ctx, scope, deployments)
	require.True(t, decision.RequireReview)
	require.False(t, decision.Editable)
	require.ErrorIs(t, store.SetDefault(ctx, scope, deployments, decision, true), ErrNotEditable)
	require.NoError(t, store.Invalidate(ctx, scope), "a build with no policy grant cannot block route retirement")
}
