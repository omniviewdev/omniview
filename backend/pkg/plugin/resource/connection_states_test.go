package resource

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// takenToRun has the host take the connections of the plugin to be running.
func takenToRun(ctrl *controller, pluginID string, connectionIDs ...string) {
	state := ctrl.plugins[pluginID]
	if state.borrowableStarts == nil {
		state.borrowableStarts = map[string]uint64{}
	}
	for _, id := range connectionIDs {
		state.borrowableStarts[id] = state.sourceEpoch[id]
	}
}

func TestAPluginThatDoesNotSayItsStatesCostsItsOwnRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		for plugin, status := range map[string]func(context.Context, string) (types.ConnectionStatus, error){
			"hung": func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
				<-ctx.Done()
				return types.ConnectionStatus{}, ctx.Err()
			},
			"other": func(context.Context, string) (types.ConnectionStatus, error) {
				return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
			},
		} {
			provider := &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: status}
			registerMockPlugin(ctrl, plugin, provider)
			ctrl.connections[plugin] = []types.Connection{{ID: "one", Name: "one"}, {ID: "two", Name: "two"}}
			takenToRun(ctrl, plugin, "one", "two")
		}

		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.Len(t, states["hung"], 2)
		for _, state := range states["hung"] {
			require.Equal(t, types.ConnectionStatusFailed, state.Readiness)
			require.Equal(t, pluginSilent, state.ReadinessError.Detail)
			require.True(t, state.Unanswered)
		}
		require.Len(t, states["other"], 2)
		for _, state := range states["other"] {
			require.Equal(t, types.ConnectionStatusConnected, state.Readiness)
		}

		// The host's availability view does without what it could not read.
		discovered, err := ctrl.DiscoverConnectionStates(testInvocationContext(), "hung")
		require.NoError(t, err)
		require.NotContains(t, discovered, "hung")

		// One plugin that is asked for by itself holds up nobody, and has longer than a window gives it.
		slow := &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: func(context.Context, string) (types.ConnectionStatus, error) {
			time.Sleep(connectionReadTimeout + time.Second)
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
		}}
		registerMockPlugin(ctrl, "slow", slow)
		ctrl.connections["slow"] = []types.Connection{{ID: "one", Name: "one"}}
		late, err := ctrl.DiscoverConnectionStates(testInvocationContext(), "slow")
		require.NoError(t, err)
		require.Len(t, late["slow"], 1)
		require.Equal(t, types.ConnectionStatusConnected, late["slow"][0].Readiness)
	})
}

// What the host knows itself of a connection is said also while its plugin does not answer: one that was never started is not
// failed, and one whose login was refused still asks for it.
func TestASilentPluginHidesNothingTheHostKnows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		provider := &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
			<-ctx.Done()
			return types.ConnectionStatus{}, ctx.Err()
		}}
		registerMockPlugin(ctrl, "hung", provider)
		ctrl.connections["hung"] = []types.Connection{{ID: "never", Name: "a"}, {ID: "refused", Name: "b"}, {ID: "lost", Name: "c"}}
		refusal, loss := loginRefusal(), &apperror.AppError{Detail: "lost"}
		ctrl.startFailures = map[string]map[string]*apperror.AppError{"hung": {"refused": refusal}}
		takenToRun(ctrl, "hung", "lost")
		ctrl.health.entries = map[healthKey]*healthEntry{{"hung", "lost"}: {lost: loss}}

		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.Len(t, states["hung"], 3)
		assert.Equal(t, types.ConnectionStatusDisconnected, states["hung"][0].Readiness)
		assert.Nil(t, states["hung"][0].ReadinessError)
		assert.Same(t, refusal, states["hung"][1].ReadinessError)
		assert.Same(t, loss, states["hung"][2].ReadinessError)
		for _, state := range states["hung"] {
			assert.False(t, state.Unanswered, "what the host knows is its word, not the plugin's silence")
		}
		time.Sleep(2 * silenceFollowTimeout)
	})
}

// A plugin that answers late has the windows read again, once: one that is always slow is not read over and over.
func TestASilentPluginThatAnswersLaterHasTheWindowsReadAgainOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, emitter := newTestControllerWithEmitter(t)
		provider := &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
			select {
			case <-time.After(connectionReadTimeout + time.Second):
				return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
			case <-ctx.Done():
				return types.ConnectionStatus{}, ctx.Err()
			}
		}}
		registerMockPlugin(ctrl, "slow", provider)
		ctrl.connections["slow"] = []types.Connection{{ID: "one", Name: "one"}}
		takenToRun(ctrl, "slow", "one")
		syncs := func() int { return emitter.CountEvents("slow/connection/sync") }
		read := func() {
			_, err := ctrl.GetAllConnectionStates(testInvocationContext())
			require.NoError(t, err)
			time.Sleep(2 * silenceFollowTimeout)
		}

		read()
		require.Equal(t, 1, syncs())
		read() // The window reads because it was told to, and the plugin is as slow as before.
		require.Equal(t, 1, syncs())
	})
}

// A failure of the whole read, which is the host's refusal of the caller, is told at once, not after a silent plugin has had
// its time.
func TestAFailedReadDoesNotWaitForASilentPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
			if operation == "resource.GetConnectionStatus" && target.Provider == "refused" {
				return errors.New("denied")
			}
			return nil
		}))
		for _, plugin := range []string{"hung", "refused"} {
			registerMockPlugin(ctrl, plugin, &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
				<-ctx.Done()
				return types.ConnectionStatus{}, ctx.Err()
			}})
			ctrl.connections[plugin] = []types.Connection{{ID: "one", Name: "one"}}
		}

		begun := time.Now()
		_, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.Error(t, err)
		require.NotContains(t, err.Error(), "context canceled")
		require.Zero(t, time.Since(begun))
	})
}

// While a plugin's connections are changing, which lasts as long as its list takes to come, its states cannot be read: that
// costs its own rows and no other plugin's, and a change that ends in time costs none.
func TestAPluginWhoseConnectionsAreChangingCostsItsOwnRows(t *testing.T) {
	for name, listTakes := range map[string]time.Duration{"its list does not come": time.Hour, "its list comes soon": time.Second} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				listed := []types.Connection{{ID: "one", Name: "one"}, {ID: "two", Name: "two"}}
				connected := func(context.Context, string) (types.ConnectionStatus, error) {
					return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
				}
				for _, plugin := range []string{"slow", "other"} {
					provider := &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: connected}
					provider.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) { return listed, nil }
					provider.ListConnectionsFunc = provider.NativeConnectionsFunc
					provider.LoadConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
						select {
						case <-time.After(listTakes):
							return listed, nil
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					}
					registerMockPlugin(ctrl, plugin, provider)
					ctrl.connections[plugin] = listed
					takenToRun(ctrl, plugin, "one", "two")
				}
				loaded := make(chan struct{})
				go func() {
					defer close(loaded)
					_, _ = ctrl.LoadConnections(testInvocationContext(), "slow")
				}()
				synctest.Wait()

				states, err := ctrl.GetAllConnectionStates(testInvocationContext())
				require.NoError(t, err)
				require.Len(t, states["slow"], 2)
				for _, state := range states["slow"] {
					require.Equal(t, listTakes > time.Second, state.Unanswered, state.Readiness)
				}
				require.Len(t, states["other"], 2)
				for _, state := range states["other"] {
					require.Equal(t, types.ConnectionStatusConnected, state.Readiness)
				}
				<-loaded
				synctest.Wait()
			})
		})
	}
}

// A start that begins while the plugin is asked for a state it never says is said to be connecting, not to have failed.
func TestAStartThatBeginsDuringASilentReadIsSaidToBeConnecting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		provider := &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: func(ctx context.Context, id string) (types.ConnectionStatus, error) {
			ctrl.ExpectStart("hung", id)
			<-ctx.Done()
			return types.ConnectionStatus{}, ctx.Err()
		}}
		registerMockPlugin(ctrl, "hung", provider)
		ctrl.connections["hung"] = []types.Connection{{ID: "one", Name: "one"}}

		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.Len(t, states["hung"], 1)
		assert.Equal(t, types.ConnectionStatusPending, states["hung"][0].Readiness)
		assert.Nil(t, states["hung"][0].ReadinessError)
		time.Sleep(silenceFollowTimeout) // The plugin is asked once more, and then given up.
		synctest.Wait()
	})
}

// A window that reads while another loads the list reads the connections as unanswered. A load that a person asked for tells
// no other window, so the plugin is asked once more when the change is over, and the windows read again.
func TestAWindowThatReadDuringALoadIsToldWhenTheChangeIsOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, emitter := newTestControllerWithEmitter(t)
		listed := []types.Connection{{ID: "one", Name: "one"}}
		provider := &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: answersConnected}
		provider.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) { return listed, nil }
		provider.ListConnectionsFunc = provider.NativeConnectionsFunc
		provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) {
			time.Sleep(connectionReadTimeout + time.Second)
			return listed, nil
		}
		registerMockPlugin(ctrl, "slow", provider)
		ctrl.connections["slow"] = listed
		takenToRun(ctrl, "slow", "one")
		loaded := make(chan struct{})
		go func() {
			defer close(loaded)
			_, err := ctrl.LoadConnections(testInvocationContext(), "slow")
			assert.NoError(t, err)
		}()
		synctest.Wait()

		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.True(t, states["slow"][0].Unanswered)
		told := emitter.CountEvents("slow/connection/sync")
		<-loaded
		time.Sleep(silenceFollowTimeout)
		synctest.Wait()
		require.Equal(t, told+1, emitter.CountEvents("slow/connection/sync"))
	})
}

func answersConnected(context.Context, string) (types.ConnectionStatus, error) {
	return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
}

// exited is the backend of a process that has ended and is not loaded again yet.
type exited struct{ plugintypes.PluginBackend }

func (exited) Exited() bool { return true }

// A plugin that is stopped, retired or dead while it is read answers with whatever its end makes of the call. That is no
// failure of the read of the other plugins, and a plugin whose stop has begun when the read ends is left out of it.
func TestAPluginThatEndsWhileItIsReadCostsNoOtherPlugin(t *testing.T) {
	for name, tc := range map[string]struct {
		// end ends the plugin, from within the call that asks for a state.
		end    func(ctx context.Context, ctrl *controller) (types.ConnectionStatus, error)
		isGone bool
	}{
		"stopped": {isGone: true, end: func(ctx context.Context, ctrl *controller) (types.ConnectionStatus, error) {
			go func() { _ = ctrl.OnPluginStop("ending", defaultMeta()) }()
			<-ctx.Done()
			return types.ConnectionStatus{}, ctx.Err()
		}},
		"its transport is retired": {end: func(_ context.Context, ctrl *controller) (types.ConnectionStatus, error) {
			ctrl.pluginsMu.Lock()
			defer ctrl.pluginsMu.Unlock()
			ctrl.plugins["ending"].provider = nil
			return answersConnected(context.Background(), "")
		}},
		"its process is dead": {end: func(_ context.Context, ctrl *controller) (types.ConnectionStatus, error) {
			ctrl.pluginsMu.Lock()
			defer ctrl.pluginsMu.Unlock()
			ctrl.plugins["ending"].backend = exited{}
			return types.ConnectionStatus{}, errors.New("transport is closing")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				ending := &readinessTestProvider{mockProvider: connectionOverlayTestProvider()}
				ending.statusFunc = func(ctx context.Context, _ string) (types.ConnectionStatus, error) { return tc.end(ctx, ctrl) }
				registerMockPlugin(ctrl, "ending", ending)
				registerMockPlugin(ctrl, "other", &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: answersConnected})
				for _, plugin := range []string{"ending", "other"} {
					ctrl.connections[plugin] = []types.Connection{{ID: "one", Name: "one"}, {ID: "two", Name: "two"}}
					takenToRun(ctrl, plugin, "one", "two")
				}
				// A stop is held where it has ended the process and not yet let go of the plugin, until the read is over.
				answered := make(chan struct{})
				require.NoError(t, OnConnectionsChange(ctrl, func() { <-answered }))

				states, err := ctrl.GetAllConnectionStates(testInvocationContext())
				close(answered)
				require.NoError(t, err)
				require.Len(t, states["other"], 2)
				for _, state := range states["other"] {
					require.Equal(t, types.ConnectionStatusConnected, state.Readiness)
				}
				if tc.isGone {
					require.NotContains(t, states, "ending")
				} else {
					require.Len(t, states["ending"], 2)
					for _, state := range states["ending"] {
						require.NotEqual(t, types.ConnectionStatusConnected, state.Readiness)
					}
				}
				time.Sleep(silenceFollowTimeout)
				synctest.Wait()
			})
		})
	}
}

// A change of a connection that ends while its state is asked for makes the answer worthless, not the read: it is asked again.
func TestAChangeThatEndsDuringTheAskCostsNoRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		var changed atomic.Bool
		provider := &readinessTestProvider{mockProvider: connectionOverlayTestProvider()}
		provider.statusFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
			if changed.CompareAndSwap(false, true) {
				ctrl.pluginsMu.Lock()
				defer ctrl.pluginsMu.Unlock()
				state := ctrl.plugins["changed"]
				if state.sourceEpoch == nil {
					state.sourceEpoch = map[string]uint64{}
				}
				state.sourceEpoch[id]++
				state.borrowableStarts[id] = state.sourceEpoch[id]
			}
			return answersConnected(ctx, id)
		}
		registerMockPlugin(ctrl, "changed", provider)
		ctrl.connections["changed"] = []types.Connection{{ID: "one", Name: "one"}}
		takenToRun(ctrl, "changed", "one")

		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.Equal(t, types.ConnectionStatusConnected, states["changed"][0].Readiness)
	})
}

// What a plugin itself says to a read of a state is its word, also with the class the host has for a changing connection: it
// is not asked again until it counts as silent.
func TestAPluginsOwnRefusalIsNotTakenForAChange(t *testing.T) {
	for _, code := range []string{"UNAVAILABLE", "RESET_REQUIRED"} {
		t.Run(code, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				refusal := resource.NewError(code, "The plugin's own word.")
				registerMockPlugin(ctrl, "own", &readinessTestProvider{
					mockProvider: connectionOverlayTestProvider(),
					statusFunc: func(context.Context, string) (types.ConnectionStatus, error) {
						return types.ConnectionStatus{}, refusal
					},
				})
				ctrl.connections["own"] = []types.Connection{{ID: "one", Name: "one"}}

				begun := time.Now()
				states, err := ctrl.GetAllConnectionStates(testInvocationContext())
				require.NoError(t, err)
				require.ErrorContains(t, states["own"][0].ReadinessError, "The plugin's own word.")
				require.Zero(t, time.Since(begun))
			})
		})
	}
}

// A connection that is well is checked without a word, so one error of its plugin would stay on the row.
func TestAPluginThatFailsOnceHasTheWindowsReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, emitter := newTestControllerWithEmitter(t)
		asked := 0
		registerMockPlugin(ctrl, "once", &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: func(context.Context, string) (types.ConnectionStatus, error) {
			if asked++; asked == 1 {
				return types.ConnectionStatus{}, errors.New("once")
			}
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
		}})
		ctrl.connections["once"] = []types.Connection{{ID: "one", Name: "one"}}
		takenToRun(ctrl, "once", "one")

		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.Equal(t, types.ConnectionStatusFailed, states["once"][0].Readiness)
		time.Sleep(2 * silenceFollowTimeout)
		require.Equal(t, 1, emitter.CountEvents("once/connection/sync"))
	})
}

// That the server went away says more than the error of the plugin that was asked about it.
func TestAKnownLossSaysMoreThanTheErrorOfThePlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		registerMockPlugin(ctrl, "fails", &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: func(context.Context, string) (types.ConnectionStatus, error) {
			return types.ConnectionStatus{}, errors.New("no")
		}})
		ctrl.connections["fails"] = []types.Connection{{ID: "lost", Name: "a"}}
		takenToRun(ctrl, "fails", "lost")
		loss, since := &apperror.AppError{Detail: "The server went away."}, time.Now()
		ctrl.health.entries = map[healthKey]*healthEntry{{"fails", "lost"}: {lost: loss, since: since}}

		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		state := states["fails"][0]
		require.Equal(t, types.ConnectionStatusFailed, state.Readiness)
		require.Same(t, loss, state.ReadinessError)
		require.NotNil(t, state.ReadinessSince)
		require.False(t, state.Unanswered)
		time.Sleep(2 * silenceFollowTimeout)
	})
}

// failsUntil is a plugin whose states of the connections for which it says so fail.
func failsUntil(ctrl *controller, asked *atomic.Int64, fails func(connectionID string) bool, ids ...string) {
	registerMockPlugin(ctrl, "flaky", &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: func(_ context.Context, id string) (types.ConnectionStatus, error) {
		asked.Add(1)
		if fails(id) {
			return types.ConnectionStatus{}, errors.New("not yet")
		}
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
	}})
	for _, id := range ids {
		ctrl.connections["flaky"] = append(ctrl.connections["flaky"], types.Connection{ID: id, Name: id})
	}
	takenToRun(ctrl, "flaky", ids...)
}

// A plugin that errors for a moment errs again when it is asked at once, and a row that never recovers hides no one that does.
func TestEachRowThatFailedIsAskedAgainForAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, emitter := newTestControllerWithEmitter(t)
		var asked atomic.Int64
		began := time.Now()
		failsUntil(ctrl, &asked, func(id string) bool { return id == "never" || time.Since(began) < 2*time.Second }, "never", "later")

		_, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		time.Sleep(10 * time.Second)
		require.Equal(t, 1, emitter.CountEvents("flaky/connection/sync"))
		time.Sleep(silenceFollowTimeout)
		after := asked.Load()
		time.Sleep(time.Hour)
		require.Equal(t, after, asked.Load(), "a row that fails for ever is given up")
		require.Less(t, after, int64(20))
		require.Equal(t, 1, emitter.CountEvents("flaky/connection/sync"))
	})
}

func TestAStoppedPluginIsNotAskedOfARowThatFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		var asked atomic.Int64
		failsUntil(ctrl, &asked, func(string) bool { return true }, "one")
		ctx, stop := context.WithCancel(context.Background())
		ctrl.plugins["flaky"].ctx = ctx

		_, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		synctest.Wait()
		stop()
		after := asked.Load()
		time.Sleep(silenceFollowTimeout)
		require.Equal(t, after, asked.Load())
	})
}
