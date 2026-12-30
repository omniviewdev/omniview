package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

// A follower that lost its turn to a successor while it took a schema declares nothing over what the successor did.
func TestAFollowerThatLostItsTurnDeclaresNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := listedCanary(t)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		env, err := rig.host.feed.Schema(t.Context(), f.connection, "pods")
		require.NoError(t, err)
		require.NotNil(t, env.Body)
		rig.host.feed.claim(f.connection, "pods", f.stands)
		rig.host.feed.describeBody(f.connection, "pods", env.Body)

		nothing := f.schema
		nothing.document, nothing.declared = nil, nil
		f.adopt(nothing)

		after, err := rig.host.feed.Schema(t.Context(), f.connection, "pods")
		require.NoError(t, err)
		require.Same(t, env.Body, after.Body)
	})
}
