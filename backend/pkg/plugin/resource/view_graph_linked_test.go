package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// The `linked` graph binding: what the resources of a list are linked to, in one view that the host keeps current.

// linkedBinding asks what the pod of busy is linked to among pods. The reference names no incarnation, as that of a resource whose source has none.
func (r *graphArmRig) linkedBinding() string {
	target := r.podTarget("busy")
	root := *target.Reference
	root.Incarnation = nil
	target.Reference = nil
	return graphBindingText("linked", map[string]any{"target": target, "roots": []any{root}, "types": []string{"pods"}})
}

func TestALinkedBindingIsToldAgainWhenWhatItsRootsAreLinkedToChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.certifies = true
		rig.linkPods()
		reader := rig.hostReader(host)

		opened := rig.open(reader, rig.linkedBinding())
		first := viewAnswerOf(t, firstTold(reader, opened))
		assert.Contains(t, first, "pod-quiet")

		// The far pod comes to hold another value, so that nothing links the two.
		other := graphhistory.Key{Kind: link.KindAWSVPCID, Value: "vpc-2", Relationship: ""}
		var pod graphhistory.Upsert
		pod.Name, pod.Incarnation, pod.Keys = "pod-quiet", "uid-quiet", []graphhistory.Key{other}
		rig.history.Advance(time.Minute)
		require.NoError(t, rig.history.Update(graphhistory.Population{Environment: rig.sink.named("quiet"), Type: "pods", Scope: ""}, []graphhistory.Upsert{pod}, nil))
		require.True(t, rig.history.Drain(time.Minute))
		indexMember(rig, "quiet", "pod-quiet", "uid-quiet", other)
		rig.settle()

		told := lastTold(reader, opened)
		require.Equal(t, viewdata.KindAnswer, told.Kind)
		assert.NotContains(t, viewAnswerOf(t, told), "pod-quiet")
	})
}

// A root the reader may not read is answered as not found, in its place, as the service answers it.
func TestALinkedBindingAsksAtMostWhatTheServiceAllows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.linkPods()
		reader := rig.hostReader(host)
		target := rig.podTarget("busy")
		target.Reference = nil

		_, err := rig.openOnly(reader, graphBindingText("linked", map[string]any{"target": target, "types": []string{"pods"}}))

		require.Error(t, err, "a list names its roots")
	})
}

