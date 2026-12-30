package resource

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// clientNaming is a plugin that names its clients: a start answers as told, and a read of the state says what runs.
type clientNaming struct {
	*mockProvider

	answer  types.ConnectionStatus
	failure error
	running types.ConnectionStatus
	// unread fails the read of the state.
	unread error
	// read, when set, answers a read of the state instead.
	read func(context.Context) (types.ConnectionStatus, error)
	// limited says whether the last read of the state had a time limit of its own.
	limited atomic.Bool
}

func (p *clientNaming) GetConnectionStatus(ctx context.Context, _ string) (types.ConnectionStatus, error) {
	until, bounded := ctx.Deadline()
	p.limited.Store(bounded && time.Until(until) <= healthProbeTimeout) // the watches of two starts may ask at once
	if p.read != nil {
		return p.read(ctx)
	}
	return p.running, p.unread
}

// newClientNaming is a registered plugin whose first start answers client "1".
func newClientNaming(t *testing.T) (*controller, *recordingEmitter, *clientNaming) {
	t.Helper()
	ctrl, emitter := newTestControllerWithEmitter(t)
	plugin := &clientNaming{mockProvider: &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			return resource.Catalog{Provider: "connections", Revision: "inventory", Types: []resource.ResourceType{}, Coverage: resource.Coverage{Kind: "complete", Paths: []string{}}}, nil
		},
	}, answer: answeredBy("1"), running: answeredBy("1")}
	plugin.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		return plugin.answer, plugin.failure
	}
	registerMockPlugin(ctrl, "p1", plugin)
	return ctrl, emitter, plugin
}

func answeredBy(id string) types.ConnectionStatus {
	status := lockScopeConnected("a")
	status.ClientID = id
	return status
}

// refusedTo is a status that is a failure, of the client id.
func refusedTo(id string) types.ConnectionStatus {
	return types.ConnectionStatus{Connection: &types.Connection{ID: "a"}, Status: types.ConnectionStatusUnauthorized, ClientID: id}
}

// toldOff counts the statuses other than CONNECTED that the windows were told, without the word that a start begins.
func toldOff(emitter *recordingEmitter) int {
	off := 0
	for _, event := range emitter.EventsWithKey(EventConnectionStatus) {
		if payload, ok := event.Data[0].(ConnectionStatusPayload); ok && payload.Status != "CONNECTED" && payload.Status != "PENDING" {
			off++
		}
	}
	return off
}

// A start answer can be lost, or come from a client that another has replaced since. Nothing of a live connection is ended
// for either: the plugin is asked which client runs.
func TestAStartAnswerThatIsNotOfTheHeldClientEndsNothingThatRuns(t *testing.T) {
	lost := errors.New("the transport lost the answer")
	overtaken := resource.NewError("CANCELLED", "Connection is stopping.")
	stopped := types.ConnectionStatus{Connection: &types.Connection{ID: "a"}, Status: types.ConnectionStatusDisconnected}
	for name, c := range map[string]struct {
		answer  types.ConnectionStatus
		failure error
		running types.ConnectionStatus
		unread  error
		// off says that the start answers that no client is connected.
		off bool
		// ended counts the changes of client that the start makes, and failed says that it fails.
		ended  int
		failed bool
		// next is the client that the host holds after it: a start that answers it changes nothing.
		next string
	}{
		"the answer of a start is lost": {failure: lost, running: answeredBy("1"), next: "1"},
		"a start that was overtaken":    {failure: overtaken, running: answeredBy("1"), next: "1"},
		"a refused login of the running client": {
			failure: resource.NewError("UNAUTHORIZED", ""), running: answeredBy("1"), ended: 1, failed: true,
		},
		"a late answer of the client before":          {answer: answeredBy("0"), running: answeredBy("1"), next: "1"},
		"a late failure, after another client":        {failure: lost, running: answeredBy("2"), ended: 1, next: "2"},
		"a late failure status of the client before":  {answer: refusedTo("0"), running: answeredBy("1"), next: "1"},
		"another client":                              {answer: answeredBy("2"), running: answeredBy("2"), ended: 1, next: "2"},
		"another client, and the read says none runs": {answer: answeredBy("2"), running: stopped, off: true, ended: 1},
		"another client, and the state is not read":   {answer: answeredBy("2"), unread: lost, ended: 1, next: "2"},
		"a lost answer, and the state is not read":    {failure: lost, running: answeredBy("1"), unread: lost, ended: 1, failed: true},
		"a lost answer, and the read of the state hangs": {
			failure: lost, unread: context.DeadlineExceeded, ended: 1, failed: true,
		},
		"a failure, and no client runs": {failure: lost, running: stopped, ended: 1, failed: true},
		"a plugin that names none":      {answer: answeredBy(""), running: answeredBy(""), next: "1"},
		"a failure of a plugin that names none": {
			failure: lost, running: answeredBy(""), ended: 1, failed: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, emitter, plugin := newClientNaming(t)
			var changes int
			ctrl.SetConnectionChangeHook(func(string, string) func() { changes++; return nil })
			_, err := ctrl.StartConnection(testInvocationContext(), "p1", "a")
			require.NoError(t, err)
			require.Equal(t, 1, changes)

			plugin.answer, plugin.failure, plugin.running, plugin.unread = c.answer, c.failure, c.running, c.unread
			status, err := ctrl.StartConnection(testInvocationContext(), "p1", "a")
			require.Equal(t, 1+c.ended, changes, "changes of client")
			if c.unread != nil || c.off {
				require.True(t, plugin.limited.Load(), "the read of the state has no limit of its own")
			}
			if c.off {
				require.NoError(t, err)
				require.Equal(t, types.ConnectionStatusDisconnected, status.Status)
				return
			}
			if c.failed {
				require.Error(t, err)
				require.Equal(t, 1, toldOff(emitter))
				return
			}
			require.NoError(t, err)
			require.Equal(t, types.ConnectionStatusConnected, status.Status)
			require.Zero(t, toldOff(emitter), "the live connection is told as off")

			plugin.answer, plugin.failure, plugin.running, plugin.unread = answeredBy(c.next), nil, answeredBy(c.next), nil
			_, err = ctrl.StartConnection(testInvocationContext(), "p1", "a")
			require.NoError(t, err)
			require.Equal(t, 1+c.ended, changes, "the host holds another client")
		})
	}
}

// The start that makes a client can lose its answer too: the host holds no client yet, and asks all the same.
func TestALostAnswerOfTheStartThatMadeTheClientIsAskedFor(t *testing.T) {
	ctrl, emitter, plugin := newClientNaming(t)
	var changes int
	ctrl.SetConnectionChangeHook(func(string, string) func() { changes++; return nil })
	plugin.failure = errors.New("the transport lost the answer")

	status, err := ctrl.StartConnection(testInvocationContext(), "p1", "a")
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, status.Status)
	require.True(t, ctrl.connectionStarted("p1", "a"))
	require.Len(t, emitter.EventsWithKey(EventConnectionStatus), 2, "that it begins, and that it is connected")

	plugin.failure = nil
	_, err = ctrl.StartConnection(testInvocationContext(), "p1", "a")
	require.NoError(t, err)
	require.Equal(t, 1, changes, "the client that the lost answer was of is held")
}

// While nobody knows what became of a start whose answer says nothing, the connection is being started, for whoever asks. Then it is what the plugin
// says, and what the plugin never comes to say is a failure.
//
//nolint:gocognit // One table over what the plugin says after the answer.
func TestAStartWithoutAnAnswerIsPendingUntilThePluginSaysWhatRuns(t *testing.T) {
	lost := errors.New("the transport lost the answer")
	overtaken := resource.NewError("CANCELLED", "Connection is stopping.")
	pending := types.ConnectionStatus{Connection: &types.Connection{ID: "a"}, Status: types.ConnectionStatusPending}
	stopped := types.ConnectionStatus{Connection: &types.Connection{ID: "a"}, Status: types.ConnectionStatusDisconnected}
	for name, c := range map[string]struct {
		failure error
		// says is what the reads of the state answer, the last one from then on. None: a read hangs.
		says []types.ConnectionStatus
		// up says that a client runs before, and that the late answer of another is what the start gets.
		up bool
		// silent says that every read after the first hangs.
		silent bool
		told   []string
	}{
		"overtaken, and the newer one comes up":     {failure: overtaken, says: []types.ConnectionStatus{pending, pending, answeredBy("2")}, told: []string{"PENDING", "CONNECTED"}},
		"overtaken, and the newer one never ends":   {failure: overtaken, says: []types.ConnectionStatus{pending}, told: []string{"PENDING", "FAILED"}},
		"overtaken, and nothing runs":               {failure: overtaken, says: []types.ConnectionStatus{stopped}, told: []string{"PENDING", "FAILED"}},
		"a lost answer, and it comes up":            {failure: lost, says: []types.ConnectionStatus{pending, answeredBy("1")}, told: []string{"PENDING", "CONNECTED"}},
		"a lost answer, and the plugin is silent":   {failure: lost, told: []string{"PENDING", "FAILED"}},
		"a late answer, and the newer one comes up": {up: true, says: []types.ConnectionStatus{pending, answeredBy("2")}, told: []string{"CONNECTED"}},
		"a late answer, and then no word":           {up: true, silent: true, says: []types.ConnectionStatus{pending}, told: []string{"FAILED"}},
		"a late answer, and it never ends":          {up: true, says: []types.ConnectionStatus{pending}, told: []string{"FAILED"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, emitter, plugin := newClientNaming(t)
				ctrl.connsMu.Lock()
				ctrl.connections["p1"] = []types.Connection{{ID: "a"}}
				ctrl.connsMu.Unlock()
				wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
				if c.up {
					_, err := ctrl.StartConnection(testInvocationContext(), "p1", "a")
					require.NoError(t, err)
				}
				before := len(emitter.EventsWithKey(EventConnectionStatus))
				plugin.answer, plugin.failure = answeredBy("0"), c.failure
				asked := 0
				plugin.read = func(ctx context.Context) (types.ConnectionStatus, error) {
					if !c.up {
						status, err := wrapper.CheckConnection(context.Background(), "p1", "a")
						require.NoError(t, err)
						require.Equal(t, types.ConnectionStatusPending, status.Status)
						state := listedState(t, ctrl, "a") // It does not wait for the plugin.
						require.Equal(t, types.ConnectionStatusPending, state.Readiness)
						require.Nil(t, state.ReadinessError)
					}
					if len(c.says) == 0 {
						<-ctx.Done()
						return types.ConnectionStatus{}, ctx.Err()
					}
					if asked++; asked > 1 && c.silent {
						<-ctx.Done()
						return types.ConnectionStatus{}, ctx.Err()
					}
					return c.says[min(asked, len(c.says))-1], nil
				}
				begun := time.Now()
				_, _ = ctrl.StartConnection(testInvocationContext(), "p1", "a")
				require.LessOrEqual(t, time.Since(begun), healthProbeTimeout)

				var told []string
				for _, event := range emitter.EventsWithKey(EventConnectionStatus)[before:] {
					payload, isStatus := event.Data[0].(ConnectionStatusPayload)
					require.True(t, isStatus)
					told = append(told, payload.Status)
				}
				require.Equal(t, c.told, told)
				require.False(t, ctrl.FirstStartRuns("p1", "a"))
				require.Equal(t, c.told[len(c.told)-1] == "CONNECTED", ctrl.connectionStarted("p1", "a"))
			})
		})
	}
}

// A start can run a login program that waits for a person, also one that nobody pressed: whoever sees the browser has to find who asks. It is told as
// soon as the plugin says so, over a failure that stands too, and Start over ends that login and begins another.
//
//nolint:gocognit // One table over a start with and without a login, and a press during it.
func TestAStartWhoseLoginWaitsForAPersonIsTold(t *testing.T) {
	for name, c := range map[string]struct{ failedBefore, waits, startsOver bool }{
		"a first start":                 {waits: true},
		"a try that nobody pressed":     {failedBefore: true, waits: true},
		"such a try, and Start over":    {failedBefore: true, waits: true, startsOver: true},
		"a try that waits for no login": {failedBefore: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, emitter, plugin := newClientNaming(t)
				ctrl.connsMu.Lock()
				ctrl.connections["p1"] = []types.Connection{{ID: "a"}}
				ctrl.connsMu.Unlock()
				wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
				if c.failedBefore {
					plugin.failure = resource.NewError("UNAVAILABLE", "")
					plugin.running = types.ConnectionStatus{Status: types.ConnectionStatusDisconnected}
					_, err := wrapper.StartConnection(context.Background(), "p1", "a")
					require.Error(t, err)
				}
				plugin.running = types.ConnectionStatus{Status: types.ConnectionStatusPending}
				if c.waits {
					plugin.running.WaitsFor = types.ConnectionWaitsForLogin
				}
				starts, ended, signedIn := 0, 0, make(chan struct{})
				plugin.StartConnectionFunc = func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
					starts++
					select {
					case <-signedIn:
						return answeredBy("1"), nil
					case <-ctx.Done():
						ended++
						return types.ConnectionStatus{}, ctx.Err()
					}
				}
				done := make(chan error, 2)
				go func() {
					_, err := wrapper.StartConnection(context.Background(), "p1", "a")
					done <- err
				}()
				time.Sleep(loginToldAfter - time.Second)
				require.Empty(t, listedState(t, ctrl, "a").Pending, "a login that is soon done is no word")
				before := len(emitter.EventsWithKey("p1/connection/sync"))
				time.Sleep(3 * time.Second)
				synctest.Wait()
				state := listedState(t, ctrl, "a")
				require.Equal(t, c.failedBefore, state.Readiness == types.ConnectionStatusFailed)
				require.Equal(t, c.waits, state.Pending == pendingLogin)
				require.Equal(t, c.waits, ctrl.LoginPending("p1", "a"))
				time.Sleep(5 * loginAskedEvery)
				synctest.Wait()
				told := len(emitter.EventsWithKey("p1/connection/sync")) - before
				if c.waits {
					require.Equal(t, 1, told, "the windows read the list once for it")
				} else {
					require.Zero(t, told)
				}
				if c.startsOver {
					go func() {
						_, err := wrapper.StartOverConnection(context.Background(), "p1", "a")
						done <- err
					}()
					synctest.Wait()
					require.Error(t, <-done)
					require.Equal(t, 1, ended)
					require.Equal(t, 2, starts)
				}
				close(signedIn)
				require.NoError(t, <-done)
				plugin.running = answeredBy("1")
				state = listedState(t, ctrl, "a")
				require.Empty(t, state.Pending)
				require.False(t, ctrl.LoginPending("p1", "a"))
			})
		})
	}
}

// Start over ends the start that runs. Whoever waited behind it, a window or an agent, begins no login before the person's own start.
func TestStartOverIsTheNextStartForAllThatWait(t *testing.T) {
	background := context.Background()
	for name, waits := range map[string]func(*ServiceWrapper) error{
		"another window": func(w *ServiceWrapper) error {
			_, err := w.StartConnection(background, "p1", "a")
			return err
		},
		"the host by itself": func(w *ServiceWrapper) error {
			_, err := w.Ctrl.StartConnection(byItself(w.realmContext(background)), "p1", "a")
			return err
		},
		"an agent": func(w *ServiceWrapper) error {
			_, err := w.Ctrl.StartConnection(invocation.ForAgent("session").Context(background), "p1", "a")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			for range 20 { // Who takes the turn is by chance.
				synctest.Test(t, func(t *testing.T) {
					ctrl, _, plugin := newClientNaming(t)
					ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
					ctrl.connsMu.Lock()
					ctrl.connections["p1"] = []types.Connection{{ID: "a"}}
					ctrl.connsMu.Unlock()
					wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
					plugin.running = types.ConnectionStatus{Status: types.ConnectionStatusPending, WaitsFor: types.ConnectionWaitsForLogin}
					signedIn := make(chan struct{})
					var logins []string
					plugin.StartConnectionFunc = func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
						who := "nobody's"
						if startsByPress(ctx) {
							who = "a person's"
						}
						logins = append(logins, who)
						select {
						case <-signedIn:
							return answeredBy("1"), nil
						case <-ctx.Done():
							return types.ConnectionStatus{}, ctx.Err()
						}
					}
					go func() { _, _ = wrapper.StartConnection(background, "p1", "a") }()
					synctest.Wait()
					waited, pressed := make(chan error, 1), make(chan error, 1)
					go func() { waited <- waits(wrapper) }()
					time.Sleep(loginToldAfter + 2*time.Second)
					go func() {
						_, err := wrapper.StartOverConnection(background, "p1", "a")
						pressed <- err
					}()
					synctest.Wait()
					require.Equal(t, []string{"nobody's", "a person's"}, logins)
					close(signedIn)
					require.NoError(t, <-pressed)
					require.NoError(t, <-waited, "it heard that one is under way, or joined it")
				})
			}
		})
	}
}

// waitingLogins are the logins of a plugin's starts, each of which waits for a person. givesUp has the first one end by itself.
type waitingLogins struct {
	signedIn     chan struct{}
	begun, ended atomic.Int32
	givesUp      bool
}

func (l *waitingLogins) start(ctx context.Context, _ string) (types.ConnectionStatus, error) {
	if l.begun.Add(1) == 1 && l.givesUp {
		l.ended.Add(1)
		return types.ConnectionStatus{}, resource.NewError("CONFLICT", "")
	}
	select {
	case <-l.signedIn:
		return answeredBy("1"), nil
	case <-ctx.Done():
		l.ended.Add(1)
		return types.ConnectionStatus{}, ctx.Err()
	}
}

// A person closes the page of the login once more, and once more after that: each press of Start over ends the login that waits, and begins
// another, whichever start waits for it.
func TestStartOverWorksEachTime(t *testing.T) {
	background := context.Background()
	for name, first := range map[string]func(*ServiceWrapper){
		"after a page's start":  func(w *ServiceWrapper) { _, _ = w.StartConnection(background, "p1", "a") },
		"after a press":         func(w *ServiceWrapper) { _, _ = w.ConnectConnection(background, "p1", "a") },
		"after a first of them": func(w *ServiceWrapper) { _, _ = w.StartOverConnection(background, "p1", "a") },
	} {
		for _, gaveUp := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, gave up before: %t", name, gaveUp), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctrl, _, plugin := newClientNaming(t)
					ctrl.connsMu.Lock()
					ctrl.connections["p1"] = []types.Connection{{ID: "a"}}
					ctrl.connsMu.Unlock()
					wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
					plugin.running = types.ConnectionStatus{Status: types.ConnectionStatusPending, WaitsFor: types.ConnectionWaitsForLogin}
					logins := &waitingLogins{signedIn: make(chan struct{}), givesUp: gaveUp}
					plugin.StartConnectionFunc = logins.start
					if gaveUp {
						_, _ = wrapper.ConnectConnection(background, "p1", "a")
					}
					go first(wrapper)
					time.Sleep(time.Minute)
					var last chan error
					for range 3 {
						before := logins.begun.Load()
						answered := make(chan error, 1)
						last = answered
						go func() {
							_, err := wrapper.StartOverConnection(background, "p1", "a")
							answered <- err
						}()
						time.Sleep(time.Minute)
						require.Equal(t, before+1, logins.begun.Load(), "no other login was begun")
						require.Equal(t, before, logins.ended.Load(), "the login before still runs")
					}
					close(logins.signedIn)
					require.NoError(t, <-last)
				})
			})
		}
	}
}

// A start that comes beside one that runs is not taken for a Retry: it waits out the pause after that one failed.
func TestAPagesStartBesideOneThatRunsKeepsThePause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, plugin := newClientNaming(t)
		ctrl.connsMu.Lock()
		ctrl.connections["p1"] = []types.Connection{{ID: "a"}}
		ctrl.connsMu.Unlock()
		wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
		plugin.running = types.ConnectionStatus{Status: types.ConnectionStatusPending, WaitsFor: types.ConnectionWaitsForLogin}
		starts := 0
		plugin.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
			starts++
			time.Sleep(time.Minute)
			return types.ConnectionStatus{}, resource.NewError("UNAVAILABLE", "")
		}
		ended := make(chan error, 2)
		start := func() {
			_, err := wrapper.StartConnection(context.Background(), "p1", "a")
			ended <- err
		}
		go start()
		time.Sleep(20 * time.Second)
		go start()
		require.Error(t, <-ended)
		require.Error(t, <-ended)
		require.Equal(t, 1, starts)
	})
}
