package resource

import (
	"encoding/json"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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

func TestALinkedBindingNamesFromOneToFiftyRoots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.linkPods()
		reader := rig.hostReader(host)
		target := rig.podTarget("busy")
		root := *target.Reference
		target.Reference = nil

		for name, roots := range map[string][]any{"none": {}, "fifty-one": slices.Repeat([]any{root}, graphquery.MaxLinkedRoots+1)} {
			_, err := rig.openOnly(reader, graphBindingText("linked", map[string]any{"target": target, "roots": roots, "types": []string{"pods"}}))

			assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), name)
		}
	})
}

// A root that admission refuses is answered as not found, in its place, and the others are answered: the service answers a list so (see [GraphQueryService.Linked]).
func TestALinkedBindingAnswersARefusedRootAsNotFoundInItsPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.certifies = true
		rig.linkPods()
		reader := rig.hostReader(host)
		target := rig.podTarget("busy")
		admitted := *target.Reference
		admitted.Incarnation = nil
		// The policy of the host refuses the reader the first pod of busy, and not another one of it.
		rig.addPod("busy", rig.busy, "pod-second")
		refused, admitted := admitted, admitted
		admitted.Address.ID = "pod-second"
		rig.mu.Lock()
		rig.refusedObject = refused.Address.ID
		rig.mu.Unlock()
		target.Reference = nil

		opened := rig.open(reader, graphBindingText("linked", map[string]any{"target": target, "roots": []any{refused, admitted}, "types": []string{"pods"}}))

		var answer struct {
			Roots []struct {
				Found bool `json:"found"`
			} `json:"roots"`
		}
		require.NoError(t, json.Unmarshal([]byte(viewAnswerOf(t, firstTold(reader, opened))), &answer))
		require.Len(t, answer.Roots, 2)
		assert.False(t, answer.Roots[0].Found)
		assert.True(t, answer.Roots[1].Found)
	})
}

// quietHolds records and indexes the value the pod of quiet holds.
func (r *graphArmRig) quietHolds(value string) {
	r.t.Helper()
	key := graphhistory.Key{Kind: link.KindAWSVPCID, Value: value, Relationship: ""}
	var pod graphhistory.Upsert
	pod.Name, pod.Incarnation, pod.Keys, pod.Labels = "pod-quiet", "uid-quiet", []graphhistory.Key{key}, map[string]string{"revision": value}
	r.history.Advance(time.Minute)
	require.NoError(r.t, r.history.Update(graphhistory.Population{Environment: r.sink.named("quiet"), Type: "pods", Scope: ""}, []graphhistory.Upsert{pod}, nil))
	require.True(r.t, r.history.Drain(time.Minute))
	indexMember(r, "quiet", "pod-quiet", "uid-quiet", key)
}

// declaresPods has the plan of a connection say that its catalog has pods.
func (r *graphArmRig) declaresPods(connection string) {
	r.t.Helper()
	held := r.ingest.connection("p1", connection)
	require.NotNil(r.t, held)
	held.mu.Lock()
	defer held.mu.Unlock()
	held.plan.declares = []graphquery.TypeDeclaration{{Type: "pods", Holds: []string{link.KindAWSVPCID}, Refers: nil, Targets: nil}}
}

// The first match of a row may come from a connection that nothing of the first answer names: the view follows every connection whose types include one it asks about.
func TestALinkedBindingFollowsAConnectionThatCouldHoldWhatItAsksAbout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.certifies = true
		rig.linkPods()
		rig.declaresPods("quiet")
		rig.quietHolds("vpc-2")
		reader := rig.hostReader(host)
		opened := rig.open(reader, rig.linkedBinding())
		require.NotContains(t, viewAnswerOf(t, firstTold(reader, opened)), "pod-quiet", "nothing is linked yet")

		rig.quietHolds("vpc-1")
		rig.settle()

		assert.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-quiet")
	})
}

// A connection that is being listed is in no row of the first answer, only in what it says is not indexed yet: the view follows it until it is.
func TestALinkedBindingIsToldWhenAConnectionThatWasBeingIndexedIsIndexed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.certifies = true
		rig.linkPods()
		rig.declaresPods("quiet")
		rig.quietHolds("vpc-2")
		index := rig.ingest.linkIndex.index.Load()
		source := graphextract.KeySource{Plugin: "p1", Connection: "quiet", Type: "pods", Session: 1, Polled: false}
		index.Begin(source, "")
		reader := rig.hostReader(host)
		opened := rig.open(reader, rig.linkedBinding())
		require.Contains(t, viewAnswerOf(t, firstTold(reader, opened)), `"indexing"`)

		// The new member is told and read while the list is under way, so the end of the list is the second change of links in the interval.
		rig.quietHolds("vpc-1")
		rig.settle()
		require.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), `"indexing"`)
		index.End(source, "", true, time.Unix(2, 0))
		// It is held until that interval, a second, is over, which one turn of the watches does not reach, and told then.
		synctest.Wait()
		rig.clock.advance(time.Second)
		synctest.Wait()

		last := viewAnswerOf(t, lastTold(reader, opened))
		assert.Contains(t, last, "pod-quiet")
		assert.NotContains(t, last, `"indexing"`)
	})
}

// A change of a type that is neither the rows' nor one asked about reads nothing again.
func TestALinkedBindingIsNotReadAgainForATypeItDoesNotAsk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.certifies = true
		rig.linkPods()
		reader := rig.hostReader(host)
		changes := func(revision string) {
			for connection, environment := range map[string]graphhistory.Environment{"busy": rig.busy, "quiet": rig.quiet} {
				var node graphhistory.Upsert
				node.Name, node.Incarnation, node.Labels = "node-1", "uid-node-1-"+connection, map[string]string{"revision": revision}
				rig.history.Advance(time.Minute)
				require.NoError(t, rig.history.Update(graphhistory.Population{Environment: environment, Type: "nodes", Scope: ""}, []graphhistory.Upsert{node}, nil))
				require.True(t, rig.history.Drain(time.Minute))
			}
		}
		// The history holds the type before the view is opened, so that what follows is a change of its data alone.
		changes("one")
		rig.open(reader, rig.linkedBinding())
		rig.settle()
		rig.settle()
		before := rig.reads(graphquery.OperationLinked)

		changes("two")
		rig.settle()
		rig.settle()

		assert.Equal(t, before, rig.reads(graphquery.OperationLinked))
	})
}

// The roots are held to the reader's permission again before an answer is handed over, as the resource of a neighbourhood is.
func TestALinkedBindingTellsNoAnswerOfARootThatWasTakenBackBeforeHandOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.certifies = true
		rig.linkPods()
		reader := rig.hostReader(host)
		binding := rig.linkedBinding()
		gate := &graphBudgetGate{Delivery: rig.delivery, entered: make(chan struct{}), resume: make(chan struct{})}
		rig.arm.delivery = gate
		opened, err := rig.openOnly(reader, binding)
		require.NoError(t, err)
		synctest.Wait()
		require.Contains(t, string(rig.upstreamOf(reader).picture().answer), "pod-quiet")
		require.NoError(t, rig.arm.Sync(reader.ctx, opened.ViewID))
		<-gate.entered // Sync and the worker admitted the reader. Only delivery can stop this answer now.
		rig.mu.Lock()
		rig.refusedObject = "pod-busy"
		rig.mu.Unlock()
		close(gate.resume)
		synctest.Wait()

		told := reader.window.told(opened.ViewID)
		require.NotEmpty(t, told)
		for _, event := range told {
			assert.Nil(t, event.Graph, event.Kind)
		}
		assert.Equal(t, viewdata.PhaseDenied, told[len(told)-1].State.Phase)
	})
}

// Recording turned off for the connection that holds the far end takes the link with it: the view hears it, though it follows nothing of what the host says of the history.
func TestALinkedBindingLosesTheLinkOfAConnectionThatIsNoLongerRecorded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.certifies = true
		rig.linkPods()
		reader := rig.hostReader(host)
		opened := rig.open(reader, rig.linkedBinding())
		require.Contains(t, viewAnswerOf(t, firstTold(reader, opened)), "pod-quiet")

		rig.settings.silence("p1", "quiet", true)
		rig.ingest.SettingsChanged()
		rig.settleState()
		rig.settle()

		require.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-quiet")
	})
}
