package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// restartable is a rig whose pods acme may read, with one check of acme that finds the pod and would restart it with
// the pod's name.
func restartable(t *testing.T, writes ...string) (*checkRig, *lends, string) {
	t.Helper()
	rig, lending := newLendingRig(t, "pods")
	lending.writes(writes...)
	withFix := acmeCheck("web", "pods", webLabel, nil)
	withFix.Fixes = []check.Fix{{
		ID: "restart", Title: "Restart", Action: &check.ActionRef{Plugin: "p1", ID: "restart"},
		Params:   map[string]string{"who": "self.facts.name"},
		Rollback: &check.Rollback{None: true, Reason: "it cannot be undone"},
	}}
	loadAcme(t, rig, withFix)
	ownsPods(t, rig, nil)
	rig.start(t, "p1", checkRigConnection)
	rig.list(t, "pods", resourcev2.EnumerationExhausted)
	require.Len(t, rig.live(), 1)
	return rig, lending, rig.live()[0].ID
}

// What another plugin's check would call is bound only where its plugin is lent the write of the type: a loan to read
// never leads to a write.
func TestALentFixIsBoundOnlyWhereTheWriteIsLent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _, id := restartable(t, "pods")

		judged := rig.judgeFinding(t, id)

		require.Equal(t, checks.JudgeFires, judged.State, "reason %q", judged.Reason)
		assert.Equal(t, "acme", judged.LentTo)
		assert.True(t, judged.LentWrites)
		assert.Equal(t, []string{"restart"}, judged.LentActions)
		assert.Equal(t, []string{"restart"}, rig.host.Suggestible("p1", checkRigConnection, "acme", "pods"))
		require.Len(t, judged.Fixes, 1)
		assert.JSONEq(t, `{"who":"one"}`, string(judged.Fixes[0].Params))
	})
	for name, writes := range map[string][]string{"read only": nil, "the write of another type": {"nodes"}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, _, id := restartable(t, writes...)

				judged := rig.judgeFinding(t, id)

				require.Equal(t, checks.JudgeFires, judged.State, "reason %q", judged.Reason)
				assert.Equal(t, "acme", judged.LentTo)
				assert.False(t, judged.LentWrites)
				assert.Empty(t, judged.Fixes)
				assert.Empty(t, judged.LentActions)
				assert.Empty(t, rig.host.Suggestible("p1", checkRigConnection, "acme", "pods"))
			})
		})
	}
}

// The write that is taken away stops a fix at once, before the engine has been told of the change.
func TestAWriteThatIsTakenAwayBindsNoFixAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, lending, id := restartable(t, "pods")
		require.Len(t, rig.judgeFinding(t, id).Fixes, 1)

		lending.writes()

		judged := rig.judgeFinding(t, id)
		assert.False(t, judged.LentWrites)
		assert.Empty(t, judged.Fixes)
	})
}
