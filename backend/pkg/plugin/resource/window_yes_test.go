package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The catalog of a plugin after the question: the same, with another type, or with another definition of the one asked about.
const (
	catalogAsAsked = iota
	catalogWithAnother
	catalogDefinedAnew
	catalogReplaced
)

func catalogMovedAfterwards(provider *mockProvider) *atomic.Int32 {
	var now atomic.Int32
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("native", "pods")
		switch now.Load() {
		case catalogWithAnother:
			catalog.Revision = "with-another"
			catalog.Types = append(catalog.Types, canonicalTestCatalog("native", "widgets").Types...)
		case catalogDefinedAnew:
			catalog.Revision = "anew"
			catalog.Types[0].DisplayName = "Other pods"
		case catalogReplaced:
			catalog.Revision = "replaced"
			catalog.Types[0].IdentityDimensions = []resourcev2.Dimension{{Name: "namespace", AllowEmpty: false}}
		}
		return catalog, nil
	})
	return &now
}

func TestAYesInTheAppHoldsWhileTheTypeIsTheSame(t *testing.T) {
	for name, tc := range map[string]struct {
		now  int32
		sent int32
	}{"another type was added": {catalogWithAnother, 2}, "its type is defined anew": {catalogDefinedAnew, 0}, "its type is another of the same name": {catalogReplaced, 0}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				newTestActionRecorder(t, ctrl)
				provider := finiteTestProvider("native")
				var sent atomic.Int32
				provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
					return batchDeleteRecord(req), nil
				}
				provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
					sent.Add(1)
					return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
				}
				now := catalogMovedAfterwards(provider)
				registerMockPlugin(ctrl, "p1", provider)
				ask, yes := deleteDialog(t, ctrl, "one", "two")
				asked := ask()
				now.Store(tc.now)
				result, err := yes(asked)
				require.Equal(t, tc.sent, sent.Load(), "%+v %v", result.Delete, err)
				ctrl.StopConsent()
			})
		})
	}
}

func TestAYesInTheHostsWindowHoldsWhileTheTypeIsTheSame(t *testing.T) {
	for name, tc := range map[string]struct {
		now  int32
		sent int32
	}{"another type was added": {catalogWithAnother, 1}, "its type is defined anew": {catalogDefinedAnew, 0}, "its type is another of the same name": {catalogReplaced, 0}} {
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			newTestActionRecorder(t, ctrl)
			provider := finiteTestProvider("native")
			var sent atomic.Int32
			var under string
			native := provider.MutateFunc
			provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
				under, _ = resourcev2.CatalogRevisionFromContext(ctx)
				sent.Add(1)
				return native(ctx, req)
			}
			now := catalogMovedAfterwards(provider)
			registerMockPlugin(ctrl, "p1", provider)
			request := deleteConsentRequest(t, ctrl)
			presented, approve := holdDeleteConsent(ctrl)
			done := make(chan error, 1)
			go func() {
				_, err := ctrl.Mutate(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", request)
				done <- err
			}()
			waitForDeleteConsent(t, presented)
			now.Store(tc.now)
			close(approve)
			err := waitForDeleteConsent(t, done)
			require.Equal(t, tc.sent, sent.Load(), "%v", err)
			if tc.sent == 0 {
				require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
				return
			}
			require.NoError(t, err)
			current, err := ctrl.Catalog(testInvocationContext(), "p1", resourcev2.CatalogRequest{Route: request.Route})
			require.NoError(t, err)
			require.Equal(t, current.Revision, under, "sent under the catalog that offers it now")
		})
	}
}

// The read right before a delete can meet a catalog that moved too, and a plugin answers it as it answers for an object that was replaced.
func TestAReadBeforeADeleteThatMetAMovedCatalogIsMadeAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		now     int32
		deleted int32
	}{"another type was added": {catalogWithAnother, 1}, "the object was replaced": {catalogAsAsked, 0}, "its type is another": {catalogReplaced, 0}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				newTestActionRecorder(t, ctrl)
				provider := finiteTestProvider("native")
				now := catalogMovedAfterwards(provider)
				var asked, refused atomic.Bool
				var sent atomic.Int32
				provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
					if asked.Load() && (tc.now == catalogAsAsked || !refused.Swap(true)) {
						now.Store(tc.now)
						return resourcev2.Record{}, resourcev2.NewError(scopeCodeResetRequired, "The accepted catalog revision is no longer current.")
					}
					return batchDeleteRecord(req), nil
				}
				provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
					sent.Add(1)
					return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
				}
				registerMockPlugin(ctrl, "p1", provider)
				ask, yes := deleteDialog(t, ctrl, "one")
				question := ask()
				asked.Store(true)
				result, err := yes(question)
				require.Equal(t, tc.deleted, sent.Load(), "%+v %v", result.Delete, err)
				ctrl.StopConsent()
			})
		})
	}
}

func TestADeleteOfTheHostsWindowThatIsProvenUnsentIsSentOnceMore(t *testing.T) {
	synctest.Test(t, testADeleteOfTheHostsWindowIsSentOnceMore)
}

func testADeleteOfTheHostsWindowIsSentOnceMore(t *testing.T) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	now := catalogMovedAfterwards(provider)
	var sent []resourcev2.MutationRequest
	native := provider.MutateFunc
	provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		if sent = append(sent, req); len(sent) == 1 {
			now.Store(catalogWithAnother)
			return resourcev2.Record{}, resourcev2.WriteRefused(resourcev2.NewError(scopeCodeResetRequired, "The accepted catalog revision is no longer current."))
		}
		return native(ctx, req)
	}
	registerMockPlugin(ctrl, "p1", provider)
	request := deleteConsentRequest(t, ctrl)
	_, approve := holdDeleteConsent(ctrl)
	close(approve)
	_, err := ctrl.Mutate(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", request)
	require.NoError(t, err)
	require.Len(t, sent, 2)
	require.Equal(t, sent[0], sent[1])
	ctrl.StopConsent()
}

func TestAYesToAnApplyHoldsWhileTheTypeIsTheSame(t *testing.T) {
	for name, tc := range map[string]struct {
		now  int32
		sent int
	}{"another type was added": {catalogWithAnother, 1}, "its type is defined anew": {catalogDefinedAnew, 0}, "its type is another of the same name": {catalogReplaced, 0}} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			now := catalogMovedAfterwards(f.provider)
			f.onAsk = func() { now.Store(tc.now) }
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			require.Len(t, f.asked, 1)
			require.Len(t, f.mutations, tc.sent, "%v", err)
			require.Equal(t, tc.sent == 0, err != nil)
		})
	}
}

func TestADeleteOfSeveralGoesOnWhenAnotherTypeIsAdded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		newTestActionRecorder(t, ctrl)
		provider := finiteTestProvider("native")
		now := catalogMovedAfterwards(provider)
		var sent atomic.Int32
		provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			return batchDeleteRecord(req), nil
		}
		provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			sent.Add(1)
			now.Store(catalogWithAnother)
			return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
		}
		registerMockPlugin(ctrl, "p1", provider)
		ask, yes := deleteDialog(t, ctrl, "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve")
		result, err := yes(ask())
		require.NoError(t, err)
		require.EqualValues(t, 12, sent.Load(), "%+v", result.Delete)
		ctrl.StopConsent()
	})
}

// Of several deletes that are on their way when a type is added, the plugin refuses those that name the catalog of before, with nothing deleted.
func TestADeleteThatIsProvenUnsentIsSentOnceMore(t *testing.T) {
	stale := resourcev2.WriteRefused(resourcev2.NewError(scopeCodeResetRequired, "The accepted catalog revision is no longer current."))
	for name, tc := range map[string]struct {
		now     int32
		answer  error
		always  bool
		after   time.Duration
		sent    int32
		deleted int
	}{
		"its type is the same": {now: catalogWithAnother, answer: stale, sent: 2, deleted: 1},
		"it is refused again":  {now: catalogWithAnother, answer: stale, always: true, sent: 2},
		"nobody proves it":     {now: catalogWithAnother, answer: resourcev2.NewError(scopeCodeResetRequired, ""), sent: 1},
		"its type is another":  {now: catalogReplaced, answer: stale, sent: 1},
		"nothing moved":        {now: catalogAsAsked, answer: stale, sent: 1},
		"at the limit":         {now: catalogWithAnother, answer: stale, after: sendAgainWithin, sent: 2, deleted: 1},
		"after the limit":      {now: catalogWithAnother, answer: stale, after: sendAgainWithin + time.Millisecond, sent: 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				newTestActionRecorder(t, ctrl)
				provider := finiteTestProvider("native")
				now := catalogMovedAfterwards(provider)
				var sent atomic.Int32
				provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
					return batchDeleteRecord(req), nil
				}
				provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
					if sent.Add(1) == 1 || tc.always {
						time.Sleep(tc.after)
						now.Store(tc.now)
						return resourcev2.Record{}, tc.answer
					}
					return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
				}
				registerMockPlugin(ctrl, "p1", provider)
				ask, yes := deleteDialog(t, ctrl, "one")
				result, err := yes(ask())
				require.NoError(t, err)
				require.Equal(t, tc.sent, sent.Load())
				deleted := 0
				for _, outcome := range result.Delete.Outcomes {
					if outcome.Status == "accepted" {
						deleted++
					}
				}
				require.Equal(t, tc.deleted, deleted, "%+v", result.Delete.Outcomes)
				ctrl.StopConsent()
			})
		})
	}
}

// untilEnding waits for an end that has its yes, which lets nothing more start.
func untilEnding(t *testing.T, f deleteEndFixture) {
	t.Helper()
	assert.Eventually(t, func() bool { return f.ctrl.Runs().Refuses("p1", "conn-1") != nil }, 10*time.Second, time.Millisecond, "nothing ends")
}

// deleteEndFixture is a delete that is on its way when something ends it.
type deleteEndFixture struct {
	ctrl     *controller
	activity *hostactivity.Service
	windows  invocation.AuthenticatedWindows
	call     context.Context
}

func deleteEnds() map[string]func(context.Context, *testing.T, deleteEndFixture) {
	return map[string]func(context.Context, *testing.T, deleteEndFixture){
		"a stop": func(_ context.Context, t *testing.T, f deleteEndFixture) {
			front := &hostactivity.FrontendService{Service: f.activity, Realm: f.windows.WindowRealm}
			for _, record := range f.activity.Snapshot().Records {
				if record.ParentID == "" {
					_, err := front.RequestCancellation(f.call, record.ID)
					assert.NoError(t, err)
				}
			}
		},
		"a quit": func(_ context.Context, t *testing.T, f deleteEndFixture) {
			quit, over := context.WithCancel(t.Context())
			t.Cleanup(over)
			go actions.NewEndings(f.ctrl.Hub, nil).StopNow(quit)
			untilEnding(t, f)
		},
		"a disconnect that was said yes to": func(_ context.Context, t *testing.T, f deleteEndFixture) {
			go func() {
				release, _, err := actions.NewEndings(f.ctrl.Hub, nil).PrepareConnection(t.Context(), "p1", "conn-1", "Disconnect", "disconnect")
				if err == nil {
					release()
				}
			}()
			untilEnding(t, f)
		},
		"a disconnect that is over": func(_ context.Context, t *testing.T, f deleteEndFixture) {
			_, err := f.ctrl.StopConnection(testInvocationContext(), "p1", "conn-1")
			assert.NoError(t, err)
		},
		"the end of the plugin": func(_ context.Context, _ *testing.T, f deleteEndFixture) { f.ctrl.Runs().StopPlugin("p1") },
		"a closed window": func(_ context.Context, t *testing.T, f deleteEndFixture) {
			if window, ok := f.call.Value(application.WindowKey).(*estatePerfWindow); assert.True(t, ok) {
				window.closing(nil)
			}
		},
	}
}

// What a person does between the refusal and the second send holds for the second send: nothing goes out after a stop, a disconnect or the end of the window.
func TestNoDeleteIsSentAgainAfterAnEnd(t *testing.T) {
	for name, end := range deleteEnds() {
		if name != "a closed window" { // A delete by the dialog outlives its window.
			t.Run(name+", in the dialog", func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { testNoDeleteIsSentAgain(t, end, true, false) })
			})
		}

		if name == "a stop" || name == "a disconnect that was said yes to" {
			t.Run(name+", while the gate is asked", func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { testNoDeleteIsSentAgain(t, end, true, true) })
			})
		}
		// The delete of the host's own window has no task to stop.
		if name != "a stop" {
			t.Run(name+", in the host's window", func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { testNoDeleteIsSentAgain(t, end, false, false) })
			})
		}
	}
}

// gateOnce lets every write pass, and runs first.
type gateOnce func(context.Context)

func (g gateOnce) Check(ctx context.Context, _ writegate.Ask) error {
	g(ctx)
	return nil
}

func testNoDeleteIsSentAgain(t *testing.T, end func(context.Context, *testing.T, deleteEndFixture), dialog, atGate bool) {
	t.Helper()
	f := deleteEndFixture{}
	f.ctrl, _ = newTestControllerWithEmitter(t)
	f.activity = newTestActionRecorder(t, f.ctrl)
	provider := finiteTestProvider("native")
	now := catalogMovedAfterwards(provider)
	var sent atomic.Int32
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(req), nil
	}
	provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		if sent.Add(1) == 1 {
			now.Store(catalogWithAnother)
			if !atGate {
				end(ctx, t, f)
			}
			return resourcev2.Record{}, resourcev2.WriteRefused(resourcev2.NewError(scopeCodeResetRequired, "The accepted catalog revision is no longer current."))
		}
		return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
	}
	registerMockPlugin(f.ctrl, "p1", provider)
	if atGate {
		f.ctrl.WriteGate().Use(gateOnce(func(ctx context.Context) {
			if sent.Load() == 1 {
				end(ctx, t, f)
			}
		}))
	}
	f.ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
	var open func(uint) context.Context
	f.windows, open = newActionTestWindows(t.Context(), t, nil)
	f.call = open(1)
	var err error
	if dialog {
		var result actions.DeleteBatchResult
		result, err = f.ctrl.RunDeleteBatch(f.windows.Context(f.call), "p1", nativeDeleteBatchRequest(t, f.ctrl, "one"))
		for _, outcome := range result.Outcomes {
			require.NotEqual(t, "accepted", outcome.Status)
			if atGate {
				require.Equal(t, "skipped", outcome.Status)
			}
		}
	} else {
		_, err = f.ctrl.Mutate(f.windows.Context(f.call), "p1", deleteConsentRequest(t, f.ctrl))
		require.Error(t, err)
	}
	require.EqualValues(t, 1, sent.Load(), "%v", err)
	f.ctrl.StopConsent()
}
