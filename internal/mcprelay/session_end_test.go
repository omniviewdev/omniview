package mcprelay

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// endedSessions keeps the sessions that the authority said ended, in the order it said them.
type endedSessions struct {
	mu  sync.Mutex
	ids []string
}

func (e *endedSessions) add(session string) {
	e.mu.Lock()
	e.ids = append(e.ids, session)
	e.mu.Unlock()
}

func (e *endedSessions) list() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.ids...)
}

// The authority tells that a session ended once for each, whichever way it ended: the listener closes it, its client goes away, the credential is retired, or the relay's switch, token or port
// changes. Ending a session again, or ending the relay after it, tells nothing more of it, and a session that did not end is not told of.
func TestTheAuthorityTellsThatASessionEndedOnceWhateverEndsIt(t *testing.T) {
	for _, cause := range []string{"close", "disconnect", "retire", "relay", "token", "port"} {
		t.Run(cause, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				authority, config := reachFixture(t)
				session, other := openSession(t, authority), openSession(t, authority)
				var told endedSessions
				authority.OnSessionEnd(told.add)

				var ended []string
				switch cause {
				case "close":
					require.NoError(t, authority.CloseSession(authority.Authenticate(t.Context()), session.native))
					ended = []string{session.id}
				case "disconnect":
					require.NoError(t, session.client.Close())
					<-session.ended
					ended = []string{session.id}
				case "retire":
					authority.Retire()
					ended = []string{session.id, other.id}
				case "relay":
					config.Enabled = false
					authority.UpdatePolicy(config)
					ended = []string{session.id, other.id}
				case "token":
					config.Token = "another-secret"
					authority.UpdatePolicy(config)
					ended = []string{session.id, other.id}
				case "port":
					config.Port++
					authority.UpdatePolicy(config)
					ended = []string{session.id, other.id}
				}
				synctest.Wait()
				require.ElementsMatch(t, ended, told.list(), "each session that ended was told of, and no other")

				// The transport of a session that ended closes, and the relay ends: the session that ended is not told of again, and the one that did not is told of once.
				require.NoError(t, session.client.Close())
				authority.Retire()
				synctest.Wait()
				require.ElementsMatch(t, []string{session.id, other.id}, told.list(), "a session is told of once, however many ways it ended")
			})
		})
	}
}

// A watch that a call of an agent's session took is the session's: the next call of the session reads it, no call of another session does, and it is let go of when the session ends, whichever
// way: the hub holds it by the session that the relay issued, which the relay says ended.
func TestAWatchOfOneCallOfARelaySessionIsReadByTheNextCallAndEndsWithTheSession(t *testing.T) {
	for _, cause := range []string{"close", "disconnect", "retire"} {
		t.Run(cause, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				authority, _ := reachFixture(t)
				session, another := openSession(t, authority), openSession(t, authority)
				policy := access.New(accesstest.NewSources(accesstest.Observing("p1", "a", "env-1", "pods")), access.WithAgents(authority))
				hub, upkeep := graphquery.New(graphquery.Config{Policy: policy, Gate: relayRecording{}})
				t.Cleanup(upkeep.Close)
				allow := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
				callOf := func(id string) (context.Context, invocation.Principal) {
					scope := invocation.ForAgent(id)
					ctx, err := invocation.NewBoundary(allow).Admit(scope.Context(t.Context()), graphquery.OperationWatch, invocation.Target{})
					require.NoError(t, err)
					return ctx, scope.Principal()
				}
				takingCtx, taking := callOf(session.id)
				watched, err := hub.Watch(takingCtx, taking, graphquery.WatchRequest{State: &graphquery.WatchState{PluginID: "p1", Connection: "a"}}, graphquery.DetailFull)
				require.NoError(t, err)

				nextCtx, next := callOf(session.id)
				require.NotEqual(t, taking.Owner(), next.Owner(), "each call of a session is a principal of its own")
				_, err = hub.Next(nextCtx, next, watched.Token, "", 0, graphquery.DetailFull)
				require.NoError(t, err, "the next call of the session reads the watch that the call before it took")
				strangerCtx, stranger := callOf(another.id)
				_, err = hub.Next(strangerCtx, stranger, watched.Token, "", 0, graphquery.DetailFull)
				require.Error(t, err, "and a call of another session does not")

				switch cause {
				case "close":
					require.NoError(t, authority.CloseSession(authority.Authenticate(t.Context()), session.native))
				case "disconnect":
					require.NoError(t, session.client.Close())
					<-session.ended
				case "retire":
					authority.Retire()
				}
				synctest.Wait()

				require.False(t, upkeep.StateWatched(), "the watch went with the session")
				_, err = hub.Next(nextCtx, next, watched.Token, "", 0, graphquery.DetailFull)
				require.Error(t, err)
			})
		})
	}
}

func TestEndedSessionCannotRegisterALateGlobalStateWatch(t *testing.T) {
	authority, _ := reachFixture(t)
	session := openSession(t, authority)
	policy := access.New(accesstest.NewSources(), access.WithAgents(authority))
	hub, upkeep := graphquery.New(graphquery.Config{Policy: policy, Gate: relayRecording{}})
	t.Cleanup(upkeep.Close)
	scope := invocation.ForAgent(session.id)
	allow := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allow).Admit(scope.Context(t.Context()), graphquery.OperationWatch, invocation.Target{})
	require.NoError(t, err)
	request := graphquery.WatchRequest{State: &graphquery.WatchState{}}
	watch, err := hub.Watch(ctx, scope.Principal(), request, graphquery.DetailTrimmed)
	require.NoError(t, err, "a live session does not need a connection to watch global state")
	require.NoError(t, hub.Unwatch(ctx, scope.Principal(), watch.Token))
	require.NoError(t, authority.CloseSession(authority.Authenticate(t.Context()), session.native))

	late, err := hub.Watch(ctx, scope.Principal(), request, graphquery.DetailTrimmed)
	require.Error(t, err, "the end preceded the reservation, so no generation fence can catch it")
	require.Empty(t, late)
	require.False(t, upkeep.StateWatched())
}

// sessionKeeper is a host family that keeps something for a session, and hears that it ended.
type sessionKeeper struct {
	ended chan string
}

func (*sessionKeeper) ID() string                    { return "keeper" }
func (*sessionKeeper) Name() string                  { return "Keeper" }
func (*sessionKeeper) Tools() []actions.MCPHostTool  { return nil }
func (*sessionKeeper) Subscribe(func()) func()       { return func() {} }
func (k *sessionKeeper) SessionEnded(session string) { k.ended <- session }

// The relay tells the families that keep something for a session that it ended, with the session its principals name, and no family that keeps nothing: the authority that the relay was given
// says when, and nothing of the family is called before.
func TestTheRelayTellsTheFamiliesThatKeepSomethingForASessionThatItEnded(t *testing.T) {
	keeper := &sessionKeeper{ended: make(chan string, 1)}
	relay := New(Options{
		Log: logging.NewNop(), Store: &memoryStore{}, Tools: &fakeTools{}, Connections: &fakeConnections{}, Version: "test",
		HostTools: []actions.HostFamily{&fakeFamily{}, keeper},
	})
	config := DefaultConfig("shared-secret")
	config.Enabled = true
	relay.authority.UpdatePolicy(config)
	t.Cleanup(relay.authority.Retire)

	session := openSession(t, relay.authority)
	openSession(t, relay.authority) // Another session, which stays open.
	require.Empty(t, keeper.ended, "a session that is open is not told of")
	require.NoError(t, session.client.Close())

	require.Equal(t, session.id, <-keeper.ended, "the family is told of the session that ended, by the session its principals name")
	require.Empty(t, keeper.ended, "and of no other")
}
