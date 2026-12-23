package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// A connection that becomes ready, the first time or again, may hold what a view that is open is linked to: the view reads once more, though nothing it follows yet names the connection.

func TestAConnectionThatBecomesReadyWakesTheViewsThatFollowLinks(t *testing.T) {
	for name, c := range map[string]struct {
		operation string
		binding   func(rig *graphArmRig) string
	}{
		"what the rows of a list are linked to": {graphquery.OperationLinked, func(rig *graphArmRig) string { return rig.linkedBinding() }},
		"the neighbourhood of a resource":       {graphquery.OperationNeighbourhood, func(rig *graphArmRig) string { return rig.podNeighbourhood("busy", "", "") }},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				host := newHostWindowRealm()
				rig := newGraphArmRigOver(t, &host)
				rig.certifies = true
				rig.linkPods()
				rig.ingest.connectionStopped("p1", "quiet")
				rig.settle()
				reader := rig.hostReader(host)
				opened := rig.open(reader, c.binding(rig))
				rig.settle()
				require.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-quiet", "the connection is not there")

				// The read that the connection brings waits while its keys begin to be listed, as the ingest begins them before it says that the connection is ready.
				release := rig.hold(c.operation)
				rig.ingest.connectionReady("p1", "quiet")
				synctest.Wait()
				index := rig.ingest.linkIndex.index.Load()
				source := graphextract.KeySource{Plugin: "p1", Connection: "quiet", Type: "pods", Session: 1, Polled: false}
				index.Follow(source)
				index.Begin(source, "")
				release()
				rig.settle()
				// Disconnecting ended what the history held of it: the listing records it again, with nothing else changing.
				rig.quietHolds("vpc-1")
				index.End(source, "", true, time.Unix(2, 0))
				rig.settle()
				rig.settle()

				require.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-quiet")
			})
		})
	}
}

// However many connections become ready while a view is being read, it is read once more.
func TestAStormOfReadyConnectionsReadsAViewOnceAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.certifies = true
		rig.linkPods()
		reader := rig.hostReader(host)
		rig.open(reader, rig.linkedBinding())
		rig.settle()
		// What one read asks the host to admit.
		at := rig.reads(graphquery.OperationLinked)
		rig.arm.connectionReady()
		rig.settle()
		one := rig.reads(graphquery.OperationLinked) - at
		require.Positive(t, one)
		at += one

		release := rig.hold(graphquery.OperationLinked)
		for range 5 {
			rig.arm.connectionReady()
			synctest.Wait()
		}
		release()
		rig.settle()

		require.Equal(t, 2*one, rig.reads(graphquery.OperationLinked)-at, "the one in flight and the one owed")
	})
}
