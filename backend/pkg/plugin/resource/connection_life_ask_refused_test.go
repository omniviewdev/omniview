package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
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
		var opens, unsupported atomic.Int32
		rig.provider.refusing(func(request resourcev2.SourceOpenRequest) error {
			if request.Target.Type == "pods" {
				opens.Add(1)
				return resourcev2.NewError("FORBIDDEN", "no")
			}
			unsupported.Add(1)
			return resourcev2.NewError("UNSUPPORTED", "no source")
		})
		running := func(typ string) check.Check {
			return check.Check{
				ID: "p1/" + typ, Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
				Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: typ},
				When: `self.facts.phase == "Running"`, Message: "Resource is running",
			}
		}
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{running("pods"), running("nodes")}}}))
		told := []CheckTypeCoverage{{Type: "nodes", Reason: CheckCoverageUnsupported}, {Type: "pods", Reason: CheckCoverageDenied}}

		var asked []int
		for minute := range 100 {
			before := opens.Load()
			rig.start(t, "p1", checkRigConnection)
			rig.judge()
			for range opens.Load() - before {
				asked = append(asked, minute)
			}
			require.Equal(t, told, rig.coverage(), "minute %d", minute)
			time.Sleep(time.Minute)
		}

		require.Equal(t, []int{0, 5, 15, 35, 65, 95}, asked, "once each time")
		require.EqualValues(t, 1, unsupported.Load(), "a type that is left out as unsupported is not refused")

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
		require.EqualValues(t, 1, opens.Load(), "the page's own read has the first turn")
		time.Sleep(sourceRetrySpacing)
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

// A connection that starts asks each type once: what it is refused is not asked again by the start itself.
func TestATypeRefusedAtTheStartOfARecordingIsAskedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newIngestRig(t, resourcev2.QueryScope{})
		started(rig.provider)
		opens, _ := refusingPods(rig.provider)
		// A second decision of what to record, if the start makes one, is held until the refusal is in.
		refused := make(chan struct{})
		var plans atomic.Int32
		relationships := rig.provider.GetRelationshipsFunc
		rig.provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
			if typ == "pods" && plans.Add(1) == 2 {
				<-refused
			}
			return relationships(ctx, route, typ)
		}
		_, err := rig.ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
		require.NoError(t, err)
		time.Sleep(time.Second)
		synctest.Wait()

		close(refused)
		time.Sleep(time.Second)
		synctest.Wait()

		require.EqualValues(t, 1, opens.Load())
	})
}

// A use that comes while a refusal is still being taken in, the recording's source not yet ended, asks again all the same: the next one would be five minutes later.
func TestAUseThatComesWhileARefusalIsTakenInAsksAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newIngestRig(t, resourcev2.QueryScope{})
		rig.ctrl.health.now = rig.clock.Now
		started(rig.provider)
		opens, _ := refusingPods(rig.provider)
		// The source is held where it has said that it was refused and has not ended yet.
		held := &heldLog{message: "graph history stopped following a type", release: make(chan struct{})}
		rig.ingest.log = logging.New(logging.Config{Backend: logging.NewSinkBackend(held)})
		start := func() {
			t.Helper()
			_, err := rig.ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
			require.NoError(t, err)
		}
		start()
		time.Sleep(time.Second)
		synctest.Wait()
		require.EqualValues(t, 1, opens.Load())

		rig.clock.move(5 * time.Minute)
		start()
		synctest.Wait()
		close(held.release)
		time.Sleep(time.Second)
		synctest.Wait()

		require.EqualValues(t, 2, opens.Load())
	})
}

// The answer of the plugin is on its way while a person refreshes, or while another client comes in the place of the one that asked: it is asked again once that
// answer is a refusal.
func TestAnAskingWhileTheAnswerIsOnItsWayIsNotLost(t *testing.T) {
	for name, ask := range map[string]func(t *testing.T, rig *ingestRig){
		"a refresh": func(_ *testing.T, rig *ingestRig) { rig.ctrl.askRefused("p1", "conn-1", true) },
		"a new client": func(t *testing.T, rig *ingestRig) {
			rig.ctrl.forgetRunningClient("p1", "conn-1")
			_, err := rig.ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
			require.NoError(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newIngestRig(t, resourcev2.QueryScope{})
				started(rig.provider)
				var opens atomic.Int32
				answer := make(chan struct{})
				rig.provider.refusing(func(request resourcev2.SourceOpenRequest) error {
					if request.Target.Type != "pods" {
						return nil
					}
					if opens.Add(1) == 1 {
						<-answer
					}
					return resourcev2.NewError("FORBIDDEN", "no")
				})
				_, err := rig.ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
				require.NoError(t, err)
				time.Sleep(time.Second)
				synctest.Wait()

				ask(t, rig)
				synctest.Wait()
				close(answer)
				time.Sleep(time.Second)
				synctest.Wait()

				require.EqualValues(t, 2, opens.Load())
			})
		})
	}
}

// A client that takes the place of another, with no stop between, is asked for what the one before it was refused.
func TestAReplacedClientIsAskedForWhatTheOneBeforeItRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newIngestRig(t, resourcev2.QueryScope{})
		started(rig.provider)
		opens, _ := refusingPods(rig.provider)
		start := func() {
			t.Helper()
			_, err := rig.ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
			require.NoError(t, err)
			time.Sleep(time.Second)
			synctest.Wait()
		}
		start()
		require.EqualValues(t, 1, opens.Load())

		rig.ctrl.forgetRunningClient("p1", "conn-1")
		start()

		require.EqualValues(t, 2, opens.Load())
	})
}

// heldLog holds whoever writes the message until it is released.
type heldLog struct {
	logtest.RecordingSink
	message string
	release chan struct{}
}

func (s *heldLog) Write(ctx context.Context, record logging.Record) error {
	if record.Message == s.message {
		<-s.release
	}
	return s.RecordingSink.Write(ctx, record)
}

// The Refresh of a Graph page asks too: it says "No access" of a type that was refused.
func TestARefreshOfAGraphViewAsksWhatItsConnectionsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(1)
		view := rig.open(reader, infoBinding("busy"))

		require.NoError(t, rig.arm.Refresh(reader.ctx, view.ViewID))
		synctest.Wait()

		ctrl := rig.ingest.ctrl
		ctrl.pluginsMu.RLock()
		defer ctrl.pluginsMu.RUnlock()
		require.False(t, ctrl.plugins["p1"].refused["busy"].refreshed.IsZero())
	})
}

// What is asked again waits in a queue of its own: many refused types take a long one, and a page's source that was lost
// meanwhile comes back without waiting behind them.
func TestALostSourceOfAPageComesBackBesideManyRefusedTypesAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		_, open := r.page(ctx, t, 0)
		r.ctrl.askRefused("p1", "conn-1", true)
		for range 200 {
			r.ctrl.sources.retryTurn(askedTurns("p1", "conn-1"))
		}

		fails(open, "INTERNAL")

		require.Len(t, r.after(sourceRetryFirst+sourceRetryFirst/sourceRetryJitter+time.Second), 1)
	})
}

// A Refresh that comes too soon asks nothing, and so takes no turn that a later asking would wait behind.
func TestARefreshThatComesTooSoonTakesNoTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		registerMockPlugin(ctrl, "p1", &mockProvider{})

		for range 3 {
			ctrl.askRefused("p1", "conn-1", true)
		}

		require.Equal(t, sourceRetrySpacing, ctrl.sources.retryTurn(askedTurns("p1", "conn-1")))
	})
}

// A type that is listed and not followed waits for its turn too when it is asked again.
func TestARefusedPolledTypeIsAskedAgainInItsTurn(t *testing.T) {
	rig := polledRig(t)
	var opens atomic.Int32
	rig.provider.refusing(func(request resourcev2.SourceOpenRequest) error {
		if request.Target.Type != "gadgets" {
			return nil
		}
		opens.Add(1)
		return resourcev2.NewError("FORBIDDEN", "no")
	})
	rig.ingest.connectionReady("p1", "conn-1")
	require.Eventually(t, func() bool {
		return rig.ingest.recording("p1", "conn-1").Types != nil && opens.Load() == 1 && !polledSource(t, rig).alive()
	}, 10*time.Second, time.Millisecond)
	queue := askedTurns("p1", "conn-1")
	for range 20 {
		rig.ctrl.sources.retryTurn(queue)
	}

	require.True(t, rig.ingest.askRefused("p1", "conn-1"))
	require.Never(t, func() bool { return opens.Load() != 1 }, time.Second, 10*time.Millisecond, "its turn has not come")
	require.Eventually(t, func() bool { return opens.Load() == 2 }, 10*time.Second, 10*time.Millisecond)
}

// A view of the changes of connections names them beside its target, which is empty.
func TestARefreshOfAViewOfChangesAsksWhatTheNamedConnectionsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(1)
		view := rig.open(reader, graphBindingText("changes", map[string]any{
			"connections": []map[string]string{{"pluginID": "p1", "connection": "busy"}}, "from": rig.history.Clock(), "limit": 1,
		}))

		require.NoError(t, rig.arm.Refresh(reader.ctx, view.ViewID))
		synctest.Wait()

		ctrl := rig.ingest.ctrl
		ctrl.pluginsMu.RLock()
		defer ctrl.pluginsMu.RUnlock()
		require.False(t, ctrl.plugins["p1"].refused["busy"].refreshed.IsZero())
	})
}
