package networker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/networker"
)

// tunnels is a plugin whose forwards end when a test says so.
type tunnels struct {
	Provider
	mu      sync.Mutex
	started []networker.PortForwardSessionOptions
	states  map[string]networker.SessionState
	// stands is how the tunnel of an id stands, where the plugin says more than its state.
	stands   map[string]networker.ForwarderUpdate
	lists    int
	listErr  error
	startErr error
	getErr   error
	// starting is told when a start came in, which then waits for its answer.
	starting chan struct{}
	answer   chan struct{}
	closed   []string
	closeErr map[string]error
	// closing runs before a close is answered.
	closing func()
	// oneID: every forward is given the id that the first one had.
	oneID bool
}

func (p *tunnels) StartPortForwardSession(_ *sdktypes.PluginContext, opts networker.PortForwardSessionOptions) (*networker.PortForwardSession, error) {
	if p.starting != nil {
		p.starting <- struct{}{}
		<-p.answer
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.startErr != nil {
		return nil, p.startErr
	}
	p.started = append(p.started, opts)
	id := string(rune('a' + len(p.started) - 1))
	if p.oneID {
		id = "a"
	}
	p.states[id] = networker.SessionStateActive
	port := opts.LocalPort
	if port == 0 {
		port = 40000
	}
	return &networker.PortForwardSession{ID: id, State: networker.SessionStateActive, LocalPort: port, CreatedAt: time.UnixMilli(int64(len(p.started)) * 1000)}, nil
}

func (p *tunnels) ListPortForwardSessions(*sdktypes.PluginContext) ([]*networker.PortForwardSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lists++
	if p.listErr != nil {
		return nil, p.listErr
	}
	var all []*networker.PortForwardSession
	for id, state := range p.states {
		all = append(all, &networker.PortForwardSession{ID: id, State: state, Reconnecting: p.stands[id].Reconnecting, Reason: p.stands[id].Reason})
	}
	return all, nil
}

func (p *tunnels) GetPortForwardSession(_ *sdktypes.PluginContext, id string) (*networker.PortForwardSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.getErr != nil {
		return nil, p.getErr
	}
	return &networker.PortForwardSession{ID: id, State: p.states[id]}, nil
}

func (p *tunnels) ClosePortForwardSession(_ *sdktypes.PluginContext, id string) (*networker.PortForwardSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closing != nil {
		p.closing()
	}
	if err := p.closeErr[id]; err != nil {
		return nil, err
	}
	p.closed = append(p.closed, id)
	delete(p.states, id)
	return &networker.PortForwardSession{ID: id, State: networker.SessionStateStopped}, nil
}

func (p *tunnels) set(change func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change()
}

func (p *tunnels) asked() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lists
}

type told struct{ event, id, state string }

func watched(t *testing.T) (*controller, *tunnels, func() []told) {
	t.Helper()
	provider := &tunnels{states: map[string]networker.SessionState{}}
	c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
	var mu sync.Mutex
	var heard []told
	c.told = func(event string, session *networker.PortForwardSession) {
		mu.Lock()
		defer mu.Unlock()
		if event == PortForwardSessionEnded {
			heard = append(heard, told{event, session.ID, string(session.State)})
		}
	}
	return c, provider, func() []told {
		mu.Lock()
		defer mu.Unlock()
		return heard
	}
}

func start(t *testing.T, c *controller) string {
	t.Helper()
	session, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{Params: map[string]string{"k": "v"}})
	require.NoError(t, err)
	return session.ID
}

// pass lets one check happen.
func pass() {
	time.Sleep(endCheck)
	synctest.Wait()
}

func TestAForwardThatEndsByItselfIsToldOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, heard := watched(t)
		broken, stopped, runs := start(t, c), start(t, c), start(t, c)
		pass()
		require.Empty(t, heard())
		plugin.set(func() {
			plugin.states[broken] = networker.SessionStateFailed
			plugin.states[stopped] = networker.SessionStateStopped
			plugin.states[runs] = networker.SessionStatePaused
		})
		pass()
		pass()
		require.ElementsMatch(t, []told{{PortForwardSessionEnded, broken, "FAILED"}, {PortForwardSessionEnded, stopped, "STOPPED"}}, heard())
		require.Equal(t, 3, plugin.asked(), "one question for all of a plugin")
		require.Equal(t, 1, c.CountSessions("p", "c"), "an ended forward does not run")
		require.Len(t, c.sessionIndex, 3, "and stays listed until it is closed")
		_, err := c.ClosePortForwardSession(runs, 0)
		require.NoError(t, err)
		pass()
		before := plugin.asked()
		pass()
		require.Equal(t, before, plugin.asked(), "nothing runs, so nothing is asked")
	})
}

func TestAForwardThatLooksForItsTunnelIsToldAndWhyItEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		var heard []string
		c.told = func(event string, session *networker.PortForwardSession) {
			if event == PortForwardSessionChanged || event == PortForwardSessionEnded {
				heard = append(heard, fmt.Sprint(event, " ", session.State, " ", session.Reconnecting, " ", session.Reason, " ", session.LocalPort))
			}
		}
		id := start(t, c)
		stands := func(update networker.ForwarderUpdate) {
			plugin.set(func() { plugin.stands = map[string]networker.ForwarderUpdate{id: update} })
			pass()
			pass()
		}
		pass()
		stands(networker.ForwarderUpdate{Reconnecting: true})
		stands(networker.ForwarderUpdate{Reconnecting: true, Reason: networker.ReasonUnreachable})
		stands(networker.ForwarderUpdate{})
		plugin.set(func() { plugin.states[id] = networker.SessionStateFailed })
		stands(networker.ForwarderUpdate{Reason: networker.ReasonLoginFailed})
		require.Equal(t, []string{
			PortForwardSessionChanged + " ACTIVE true  40000",
			PortForwardSessionChanged + " ACTIVE true UNREACHABLE 40000",
			PortForwardSessionChanged + " ACTIVE false  40000",
			PortForwardSessionEnded + " FAILED false LOGIN_FAILED 40000",
		}, heard, "each once")
	})
}

func TestAnAnswerThatDoesNotCountIsNoEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, heard := watched(t)
		id := start(t, c)
		plugin.set(func() { plugin.listErr = errors.New("busy") })
		pass()
		plugin.set(func() { plugin.listErr = nil; delete(plugin.states, id) })
		pass()
		require.Empty(t, heard(), "its close may be on its way")
		plugin.set(func() { plugin.states[id] = networker.SessionStateActive })
		pass()
		plugin.set(func() { delete(plugin.states, id) })
		pass()
		require.Empty(t, heard())
		pass()
		require.Equal(t, []told{{PortForwardSessionEnded, id, "STOPPED"}}, heard())
		pass()
	})
}

func TestAPluginThatStopsIsNotAskedAndOneThatRunsAgainIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, heard := watched(t)
		start(t, c)
		c.mu.Lock()
		delete(c.clients, "p")
		c.mu.Unlock()
		pass()
		require.Zero(t, plugin.asked())
		c.mu.Lock()
		c.clients["p"] = plugin
		c.mu.Unlock()
		id := start(t, c)
		plugin.set(func() { plugin.states[id] = networker.SessionStateFailed })
		pass()
		require.Contains(t, heard(), told{PortForwardSessionEnded, id, "FAILED"})
		for sessionID := range c.held {
			_, err := c.ClosePortForwardSession(sessionID, 0)
			require.NoError(t, err)
		}
		pass()
	})
}

func TestAnEndedForwardStartsAgainAsItWasStarted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		id := start(t, c)
		_, err := c.RestartPortForwardSession(context.Background(), id, 0)
		var refused *apperror.AppError
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, apperror.TypeResourceConflict, refused.Type, "it still runs")

		plugin.set(func() { plugin.states[id] = networker.SessionStateFailed; plugin.startErr = errors.New("no target") })
		_, err = c.RestartPortForwardSession(context.Background(), id, 0)
		require.ErrorContains(t, err, "The provider could not complete the operation.")
		require.Len(t, c.sessionIndex, 1, "one that did not start again stays")

		plugin.set(func() { plugin.startErr = nil })
		again, err := c.RestartPortForwardSession(context.Background(), id, 0)
		require.NoError(t, err)
		require.NotEqual(t, id, again.ID)
		require.Equal(t, int32(40000), plugin.started[1].LocalPort, "on the port it had")
		require.Equal(t, map[string]string{"k": "v"}, plugin.started[1].Params)
		require.Equal(t, 1, c.CountSessions("p", "c"))
		_, err = c.RestartPortForwardSession(context.Background(), id, 0)
		require.Error(t, err)
		_, err = c.ClosePortForwardSession(again.ID, 0)
		require.NoError(t, err)
		pass()
	})
}

// ended is a forward that ended, on a plugin whose next start waits for the test.
func ended(t *testing.T, c *controller, plugin *tunnels) string {
	t.Helper()
	id := start(t, c)
	plugin.set(func() { plugin.states[id] = networker.SessionStateFailed })
	plugin.starting, plugin.answer = make(chan struct{}), make(chan struct{})
	return id
}

func TestACloseEndsTheStartThatIsUnderWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		id := ended(t, c, plugin)
		var created []string
		c.told = func(event string, session *networker.PortForwardSession) {
			if event == PortForwardSessionCreated {
				created = append(created, session.ID)
			}
		}
		refused := make(chan error)
		go func() {
			_, err := c.RestartPortForwardSession(context.Background(), id, 0)
			refused <- err
		}()
		<-plugin.starting
		_, err := c.RestartPortForwardSession(context.Background(), id, 0)
		require.Error(t, err, "it is started once")
		_, err = c.ClosePortForwardSession(id, 0)
		require.NoError(t, err)
		close(plugin.answer)
		require.Error(t, <-refused)
		require.Empty(t, created, "no window hears of a forward that was stopped before it ran")
		require.Equal(t, []string{"a", "b"}, plugin.closed)
		require.Empty(t, c.sessionIndex)
		pass()
	})
}

func TestAStartThatCannotBeTakenBackIsListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		id := ended(t, c, plugin)
		plugin.closeErr = map[string]error{"b": errors.New("busy")}
		started := make(chan *networker.PortForwardSession)
		go func() {
			session, _ := c.RestartPortForwardSession(context.Background(), id, 0)
			started <- session
		}()
		<-plugin.starting
		_, err := c.ClosePortForwardSession(id, 0)
		require.NoError(t, err)
		close(plugin.answer)
		require.Equal(t, "b", (<-started).ID)
		require.Equal(t, 1, c.CountSessions("p", "c"), "it runs, so a person has to see it")
		plugin.set(func() { plugin.closeErr = nil })
		_, err = c.ClosePortForwardSession("b", 0)
		require.NoError(t, err)
		pass()
	})
}

func TestACloseThatComesAsTheNewOneIsFiledClosesBoth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		id := start(t, c)
		plugin.set(func() { plugin.states[id] = networker.SessionStateFailed })
		c.told = func(event string, _ *networker.PortForwardSession) {
			if event == PortForwardSessionCreated {
				c.told = nil
				_, err := c.ClosePortForwardSession(id, 0)
				assert.NoError(t, err)
			}
		}
		_, _ = c.RestartPortForwardSession(context.Background(), id, 0)
		require.ElementsMatch(t, []string{"a", "b"}, plugin.closed)
		require.Empty(t, c.sessionIndex)
		pass()
	})
}

func (p *tunnels) StopAll() {}

// A plugin's forwards end with its process, and the host is the one that still knows of them: they stay on the list, and say why they ended.
func TestAForwardOfAPluginThatStoppedStaysAndStartsAgain(t *testing.T) {
	for name, stop := range map[string]func(*controller) error{
		"it was stopped": func(c *controller) error { return c.OnPluginStop("p", config.PluginMeta{}) },
		"it was lost":    func(c *controller) error { c.OnPluginLost("p"); return c.OnPluginStop("p", config.PluginMeta{}) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, plugin, heard := watched(t)
				first, second := start(t, c), start(t, c)
				plugin.set(func() {
					plugin.states[second] = networker.SessionStateFailed
					plugin.stands = map[string]networker.ForwarderUpdate{second: {Reason: networker.ReasonTargetDeleted}}
				})
				pass()
				require.NoError(t, stop(c))
				require.NoError(t, stop(c))
				pass()
				require.Equal(t, []told{{PortForwardSessionEnded, second, "FAILED"}, {PortForwardSessionEnded, first, "FAILED"}}, heard(), "each ends once")
				require.Zero(t, c.CountSessions("p", "c"))
				why := func() map[string]networker.Reason {
					sessions, err := c.ListAllPortForwardSessions()
					require.NoError(t, err)
					all := map[string]networker.Reason{}
					for _, session := range sessions {
						require.Equal(t, networker.SessionStateFailed, session.State)
						all[session.ID] = session.Reason
					}
					return all
				}
				gone := map[string]networker.Reason{first: ReasonPluginStopped, second: networker.ReasonTargetDeleted}
				require.Equal(t, gone, why())

				_, err := c.RestartPortForwardSession(t.Context(), first, 0)
				var app *apperror.AppError
				require.ErrorAs(t, err, &app)
				require.Equal(t, string(ReasonPluginStopped), app.Code, "it is not back")

				back := &tunnels{states: map[string]networker.SessionState{}, started: make([]networker.PortForwardSessionOptions, 5)}
				c.mu.Lock()
				c.clients["p"] = back
				c.mu.Unlock()
				require.Equal(t, gone, why(), "the new process knows nothing of them")
				started, err := c.RestartPortForwardSession(t.Context(), first, 0)
				require.NoError(t, err)
				require.Equal(t, 40000, int(back.started[5].LocalPort), "on the port it had")
				require.Empty(t, back.closed, "it never had the old one")
				require.False(t, c.holds(first))
				require.Equal(t, 1, c.CountSessions("p", "c"))
				_, err = c.ClosePortForwardSession(started.ID, 0)
				require.NoError(t, err)
				pass()
			})
		})
	}
}

func TestAForwardOfAPluginThatIsGoneIsRemovedWithoutIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, _ := watched(t)
		var closed []string
		tell := c.told
		c.told = func(event string, session *networker.PortForwardSession) {
			if event == PortForwardSessionClosed {
				closed = append(closed, session.ID)
			}
			tell(event, session)
		}
		first, second := start(t, c), start(t, c)
		require.NoError(t, c.OnPluginStop("p", config.PluginMeta{}))
		_, err := c.ClosePortForwardSession(first, 0)
		require.NoError(t, err)
		require.NoError(t, c.CloseSessionsOf("p", "c"), "its connection reaches another system")
		require.Equal(t, []string{first, second}, closed)
		sessions, err := c.ListAllPortForwardSessions()
		require.NoError(t, err)
		require.Empty(t, sessions)
		pass()
	})
}

func TestAStopThatThePluginDidNotLiveToAnswerIsDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		id := start(t, c)
		plugin.set(func() { plugin.closeErr = map[string]error{id: errors.New("the transport is closing")} })
		plugin.closing = func() { require.NoError(t, c.OnPluginStop("p", config.PluginMeta{})) }
		_, err := c.ClosePortForwardSession(id, 0)
		require.NoError(t, err)
		require.False(t, c.holds(id))
		pass()
	})
}

// A plugin that does not answer the list says nothing of its forwards, and they do not vanish for it.
func TestAForwardIsListedWhereItsPluginDoesNotAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		id := start(t, c)
		plugin.set(func() { plugin.listErr = errors.New("the transport is closing") })
		sessions, err := c.ListAllPortForwardSessions()
		require.NoError(t, err)
		require.Len(t, sessions, 1)
		require.Equal(t, id, sessions[0].ID)
		require.Equal(t, networker.SessionStateActive, sessions[0].State)
		_, err = c.ClosePortForwardSession(id, 0)
		require.NoError(t, err)
		pass()
	})
}

func TestACloseIsForTheForwardItNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		plugin.oneID = true
		id := start(t, c)
		require.NoError(t, c.OnPluginStop("p", config.PluginMeta{}))
		c.mu.Lock()
		c.clients["p"] = plugin
		c.mu.Unlock()
		require.Equal(t, id, start(t, c), "the plugin gives the id again")
		var gone *apperror.AppError
		_, err := c.ClosePortForwardSession(id, 1000)
		require.ErrorAs(t, err, &gone)
		require.Equal(t, apperror.TypeSessionNotFound, gone.Type)
		_, err = c.RestartPortForwardSession(context.Background(), id, 1000)
		require.ErrorAs(t, err, &gone)
		require.Equal(t, apperror.TypeSessionNotFound, gone.Type)
		require.Empty(t, plugin.closed)
		// A window may read the time a millisecond later than it is: an engine rounds what Go cuts.
		_, err = c.ClosePortForwardSession(id, 2001)
		require.NoError(t, err)
		require.Equal(t, []string{id}, plugin.closed)
		pass()
	})
}

func TestAForwardThatStartsAgainUnderItsOwnIDRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		plugin.oneID = true
		id := start(t, c)
		plugin.set(func() { plugin.states[id] = networker.SessionStateFailed })
		again, err := c.RestartPortForwardSession(context.Background(), id, 0)
		require.NoError(t, err)
		require.Equal(t, id, again.ID)
		require.Empty(t, plugin.closed)
		require.Equal(t, 1, c.CountSessions("p", "c"))
		_, err = c.ClosePortForwardSession(id, 2001)
		require.NoError(t, err)
		pass()
	})
}

func TestAForwardOfAProcessThatIsGoneIsNotFiled(t *testing.T) {
	for name, stop := range map[string]func(*controller) error{
		"it was stopped":             func(c *controller) error { return c.OnPluginStop("p", config.PluginMeta{}) },
		"it was lost and still runs": func(c *controller) error { c.OnPluginLost("p"); return nil },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, plugin, _ := watched(t)
				plugin.starting, plugin.answer = make(chan struct{}), make(chan struct{})
				refused := make(chan error)
				go func() {
					_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})
					refused <- err
				}()
				<-plugin.starting
				require.NoError(t, stop(c))
				next := &tunnels{states: map[string]networker.SessionState{}}
				c.mu.Lock()
				c.clients["p"] = next
				c.mu.Unlock()
				close(plugin.answer)
				require.Error(t, <-refused)
				require.Empty(t, c.sessionIndex)
				pass()
				plugin.set(func() {
					require.Equal(t, []string{"a"}, plugin.closed, "a process that still runs would listen with no row")
				})
				require.Empty(t, next.closed)
			})
		})
	}
}

func TestOnlyForwardsThatRunAreAnsweredAsRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		first, second := start(t, c), start(t, c)
		running := func() []string {
			sessions, err := c.RunningPortForwardSessions()
			require.NoError(t, err)
			var ids []string
			for _, session := range sessions {
				ids = append(ids, session.ID)
			}
			require.Len(t, ids, c.CountSessions("p", "c"))
			return ids
		}
		require.ElementsMatch(t, []string{first, second}, running())
		plugin.set(func() { plugin.states[second] = networker.SessionStateFailed })
		pass()
		require.Equal(t, []string{first}, running(), "its tunnel broke")
		require.NoError(t, c.OnPluginStop("p", config.PluginMeta{}))
		require.Empty(t, running(), "its plugin stopped")
		pass()
	})
}

func TestTheForwardsOfAPluginGoWithItsUninstall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, _ := watched(t)
		id := start(t, c)
		require.NoError(t, c.OnPluginStop("p", config.PluginMeta{}))
		var closed []string
		c.told = func(event string, session *networker.PortForwardSession) {
			if event == PortForwardSessionClosed {
				closed = append(closed, session.ID)
			}
		}
		require.NoError(t, c.OnPluginUninstalled("another"))
		require.True(t, c.holds(id))
		require.NoError(t, c.OnPluginUninstalled("p"))
		require.False(t, c.holds(id))
		require.Equal(t, []string{id}, closed)
		_, err := c.RestartPortForwardSession(t.Context(), id, 0)
		require.Error(t, err, "a plugin of the same id that is installed later is another")
		pass()
	})
}

// The row of a forward says why it could not start again, stop or go: in the host's words for the class, and never in the plugin's.
func TestARefusalOfThePluginIsToldInTheWordsOfTheHost(t *testing.T) {
	const words = "Enter WDJB-MJHT at login.test"
	for name, tc := range map[string]struct {
		refusal error
		want    string
	}{
		"with a sentence and a title": {&resourcev2.ResourceOperationError{Code: "CONFLICT", Title: words, Message: words, Suggestions: []string{words}}, "The operation conflicts with current state."},
		"wrapped":                     {fmt.Errorf("%s: %w", words, resourcev2.NewError("CONFLICT", words)), "The operation conflicts with current state."},
		"without a class":             {errors.New(words), "The provider could not complete the operation."},
	} {
		t.Run(name, func(t *testing.T) {
			c, plugin, _ := watched(t)
			id := start(t, c)
			told := func(err error) {
				t.Helper()
				var app *apperror.AppError
				require.ErrorAs(t, err, &app)
				require.Equal(t, tc.want, app.Detail)
				shown, encodeErr := json.Marshal(app)
				require.NoError(t, encodeErr)
				require.NotContains(t, string(shown)+err.Error(), "WDJB")
				require.Equal(t, tc.want, apperror.ForResource(err, "").Detail, "nor when it is read once more")
			}
			plugin.set(func() { plugin.closeErr = map[string]error{id: tc.refusal} })
			_, err := c.ClosePortForwardSession(id, 0)
			told(err)
			plugin.set(func() { plugin.states[id] = networker.SessionStateFailed; plugin.startErr = tc.refusal })
			_, err = c.RestartPortForwardSession(t.Context(), id, 0)
			told(err)
			plugin.set(func() { plugin.getErr = tc.refusal })
			_, err = c.RestartPortForwardSession(t.Context(), id, 0)
			told(err)
			// A page of the plugin starts one and shows its own plugin's sentence, as for any of its calls.
			_, err = c.StartResourcePortForwardingSession(t.Context(), "p", "c", networker.PortForwardSessionOptions{})
			require.Equal(t, tc.refusal, err)
			// The row knows by the type of the host's own refusal that the forward is gone.
			_, err = c.RestartPortForwardSession(t.Context(), "gone", 0)
			var gone *apperror.AppError
			require.ErrorAs(t, err, &gone)
			require.Equal(t, apperror.TypeSessionNotFound, gone.Type)
		})
	}
}

// A refused start says why, where the plugin knows, the first one and one again: the code is the host's for its words, beside the class of the refusal.
func TestARefusedStartHasTheReasonOfThePlugin(t *testing.T) {
	for name, tc := range map[string]struct {
		refusal error
		want    string
	}{
		"a reason":  {&networker.EndError{Reason: networker.ReasonTargetScaledToZero, Err: resourcev2.NewError("UNAVAILABLE", "Enter WDJB-MJHT")}, "TARGET_SCALED_TO_ZERO"},
		"no reason": {&networker.EndError{Err: resourcev2.NewError("UNAVAILABLE", "Enter WDJB-MJHT")}, "UNAVAILABLE"},
	} {
		t.Run(name, func(t *testing.T) {
			c, plugin, _ := watched(t)
			id := start(t, c)
			plugin.set(func() { plugin.states[id] = networker.SessionStateFailed; plugin.startErr = tc.refusal })
			_, again := c.RestartPortForwardSession(t.Context(), id, 0)
			_, first := c.StartResourcePortForwardingSession(t.Context(), "p", "c", networker.PortForwardSessionOptions{})
			refused := []error{again, first}
			if name == "no reason" {
				require.Equal(t, tc.refusal, first, "its page shows the sentence of its own plugin")
				refused = refused[:1]
			}
			for _, err := range refused {
				var app *apperror.AppError
				require.ErrorAs(t, err, &app)
				require.Equal(t, tc.want, app.Code)
				require.Equal(t, apperror.TypeConnectionFailed, app.Type)
				require.Equal(t, "The source is unavailable.", app.Detail, "for a window that has no words for the reason")
				require.NotContains(t, err.Error(), "WDJB")
			}
		})
	}
}

// The authority of a reference ends with the process of its plugin.
func TestAForwardOfAnObjectStartsAgainInTheNextProcess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, _ := watched(t)
		authority := "first"
		var refused error
		c.SetReferenceAdmitter(func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) (context.Context, error) {
			if refused != nil {
				return ctx, refused
			}
			if was, renews := resource.RenewedReferenceOf(ctx); renews {
				require.Equal(t, "the system of "+reference.Address.Authority, was.System.ID)
				reference.Address.Authority = authority
			}
			if reference.Address.Authority != authority {
				return ctx, resourcev2.NewError("RESET_REQUIRED", "Reference authority is no longer current for this route.")
			}
			return resource.WithAdmittedReference(ctx, resource.AdmittedReference{
				Reference: reference, System: resourcev2.NativeAuthorityHint{Scheme: "s", ID: "the system of " + authority, Continuity: ""},
			}), nil
		}, func(context.Context) error { return nil })
		uid := "uid-1"
		reference := resourcev2.ResourceReference{Incarnation: &uid, Address: resourcev2.ResourceAddress{Provider: "p", Authority: "first", Type: "pod", ID: "pod", Scope: []resourcev2.ScopeEntry{}}}
		started, err := c.StartResourcePortForwardingSession(t.Context(), "p", "c", networker.PortForwardSessionOptions{
			ConnectionType: networker.PortForwardConnectionTypeResource,
			Connection:     networker.PortForwardResourceConnection{Reference: &reference, Route: &resourcev2.AccessRoute{Connection: "c"}},
		})
		require.NoError(t, err)
		for _, next := range []string{"second", "third"} {
			require.NoError(t, c.OnPluginStop("p", config.PluginMeta{}))
			authority = next
			plugin := &tunnels{states: map[string]networker.SessionState{}}
			c.mu.Lock()
			c.clients["p"] = plugin
			c.mu.Unlock()

			refused = resourcev2.NewError("RESET_REQUIRED", "Observation authority retired.")
			_, err = c.RestartPortForwardSession(t.Context(), started.ID, 0)
			require.Equal(t, "The connection is changing. Try again.", apperror.ForResource(err, "").Detail, "words for a person")
			refused = nil

			started, err = c.RestartPortForwardSession(t.Context(), started.ID, 0)
			require.NoError(t, err)
			sent, ok := plugin.started[0].Connection.(networker.PortForwardResourceConnection)
			require.True(t, ok)
			require.Equal(t, next, sent.Reference.Address.Authority)
			require.Equal(t, "uid-1", *sent.Reference.Incarnation)
		}
		require.Equal(t, "first", reference.Address.Authority, "the caller's own is not written to")
		_, err = c.ClosePortForwardSession(started.ID, 0)
		require.NoError(t, err)
		pass()
	})
}

// Between its admission and the call, the plugin can start again or its connection can go elsewhere.
func TestAStartWhoseAdmissionIsOverIsNotSentToThePlugin(t *testing.T) {
	c, plugin, _ := watched(t)
	c.SetReferenceAdmitter(func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) (context.Context, error) {
		return resource.WithAdmittedReference(ctx, resource.AdmittedReference{Reference: reference, System: resourcev2.NativeAuthorityHint{Scheme: "", ID: "", Continuity: ""}}), nil
	}, func(ctx context.Context) error {
		_, admitted := resource.AdmittedReferenceOf(ctx)
		require.True(t, admitted, "it is asked with what was admitted")
		return resourcev2.NewError("RESET_REQUIRED", "Source generation retired.")
	})
	_, err := c.StartResourcePortForwardingSession(t.Context(), "p", "c", networker.PortForwardSessionOptions{
		ConnectionType: networker.PortForwardConnectionTypeResource,
		Connection: networker.PortForwardResourceConnection{
			Reference: &resourcev2.ResourceReference{Incarnation: nil, Address: resourcev2.ResourceAddress{Provider: "p", Authority: "a", Type: "pod", ID: "pod", Scope: []resourcev2.ScopeEntry{}}},
			Route:     &resourcev2.AccessRoute{Connection: "c"},
		},
	})
	require.Equal(t, "The connection is changing. Try again.", apperror.ForResource(err, "").Detail)
	require.Empty(t, plugin.started)
}
