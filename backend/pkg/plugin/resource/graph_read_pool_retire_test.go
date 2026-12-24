package resource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The end of a session of an agent lets go of the watches that the session held, as the retirement of a window does for the watches of a window, and of no other owner's.
func TestGraphReadPoolRetireLetsGoOfTheWatchesOfTheOwnerThatEndedAndOfNoOther(t *testing.T) {
	rig := newWatchHostRig(t)
	watched, err := rig.a.service.Watch(rig.a.ctx, watchOf("busy", "load-a"))
	require.NoError(t, err)
	_, err = rig.b.service.Watch(rig.b.ctx, watchOf("quiet", "load-b"))
	require.NoError(t, err)
	pool := NewGraphReadPool(&GraphHistoryAdmission{ingest: rig.ingest})

	pool.Retire(rig.a.principal.Owner())

	_, err = rig.a.service.WatchNext(rig.a.ctx, watched.Token, "")
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(t, err), "the watch of the owner that ended is gone")
	rig.changePod(t, "quiet", rig.quiet)
	rig.b.told(t, 1)
}
