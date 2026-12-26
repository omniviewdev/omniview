package resource

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// refusingPods refuses the sources of pods until the rights are granted, and counts what was asked of them.
func refusingPods(provider *ingestProvider) (*atomic.Int32, *atomic.Bool) {
	opens, granted := new(atomic.Int32), new(atomic.Bool)
	provider.refusing(func(request resourcev2.SourceOpenRequest) error {
		if request.Target.Type != "pods" {
			return nil
		}
		opens.Add(1)
		if granted.Load() {
			return nil
		}
		return resourcev2.NewError("FORBIDDEN", "no")
	})
	return opens, granted
}

// What was refused is asked again of itself while the connection is used, as by an agent that calls every minute: after
// five minutes, then twice as long each time, to thirty. What is said of it stays meanwhile.
func TestARefusedTypeIsAskedAgainRarelyWhileTheConnectionIsUsed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		opens, _ := refusingPods(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		denied := []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageDenied}}

		var asked []int
		for minute := range 100 {
			before := opens.Load()
			rig.start(t, "p1", checkRigConnection)
			rig.judge()
			if opens.Load() != before {
				asked = append(asked, minute)
			}
			require.Equal(t, denied, rig.coverage(), "minute %d", minute)
			time.Sleep(time.Minute)
		}

		require.Equal(t, []int{0, 5, 15, 35, 65, 95}, asked)

		// A connection that nothing uses asks nothing.
		before := opens.Load()
		time.Sleep(3 * time.Hour)
		rig.judge()
		require.Equal(t, before, opens.Load())
	})
}

func TestARefreshOfAPageAsksWhatWasRefusedAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		opens, granted := refusingPods(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.judge()
		require.EqualValues(t, 1, opens.Load())
		ctx := testInvocationContext()
		view, err := rig.ctrl.ViewArm().Open(ctx, resourcesBindingOf(admittedReadTarget(t, rig.ctrl, "p1", checkRigConnection, "nodes")), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, rig.ctrl.ViewArm().Sync(ctx, view.ViewID))
		time.Sleep(10 * time.Second)
		synctest.Wait()

		granted.Store(true)
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		synctest.Wait()
		rig.judge()

		require.EqualValues(t, 2, opens.Load())
		require.NotContains(t, rig.coverage(), CheckTypeCoverage{Type: "pods", Reason: CheckCoverageDenied})
		require.NoError(t, rig.ctrl.ViewArm().Close(ctx, view.ViewID))
	})
}

func TestARefusedSignalSourceIsAskedAgainWhileTheConnectionIsUsed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSignalRig(t, nil)
		rig.run(t)
		session := rig.session(t)
		require.NoError(t, session.Sink.Send(session.Context, deniedEvents(session)))
		rig.pass(time.Minute)
		require.Contains(t, rig.why(), "denied")
		rig.start(t, "p1", checkRigConnection)
		rig.pass(5 * time.Second)
		require.Len(t, rig.source.Sessions(), 1, "not yet")

		rig.pass(5 * time.Minute)
		rig.start(t, "p1", checkRigConnection)
		rig.pass(5 * time.Second)

		require.Len(t, rig.source.Sessions(), 2)
	})
}

func TestARefusedRecordedTypeIsAskedAgainWhileTheConnectionIsUsed(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.ctrl.health.now = rig.clock.Now
	started(rig.provider)
	opens, granted := refusingPods(rig.provider)
	start := func() {
		t.Helper()
		_, err := rig.ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
		require.NoError(t, err)
	}
	start()
	require.Eventually(t, func() bool {
		return opens.Load() == 1 && rig.ingest.recording("p1", "conn-1").Types != nil
	}, 10*time.Second, time.Millisecond)

	said := func() GraphHistoryTypeState {
		for _, recorded := range rig.ingest.recording("p1", "conn-1").Types {
			if recorded.Type == "pods" {
				return recorded.State
			}
		}
		return ""
	}
	require.Eventually(t, func() bool { return said() == GraphHistoryTypeStopped }, 10*time.Second, time.Millisecond)

	// Asked again and not yet answered, the type is said as it was.
	answer := make(chan struct{})
	rig.provider.refusing(func(request resourcev2.SourceOpenRequest) error {
		if request.Target.Type == "pods" {
			opens.Add(1)
			<-answer
		}
		return nil
	})
	granted.Store(true)
	rig.clock.move(5 * time.Minute)
	require.Eventually(t, func() bool {
		start()
		return opens.Load() == 2
	}, 10*time.Second, 10*time.Millisecond)
	require.Equal(t, GraphHistoryTypeStopped, said())
	close(answer)
}
