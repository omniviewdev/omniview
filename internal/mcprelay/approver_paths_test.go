package mcprelay

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// relayApprover is the person: it is shown each question once, in the order the broker offers them, and answers when the test says so.
type relayApprover struct {
	asked  chan access.Confirmation
	answer chan bool
}

func newRelayApprover() *relayApprover {
	return &relayApprover{asked: make(chan access.Confirmation, 4), answer: make(chan bool, 1)}
}

func (s *relayApprover) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	select {
	case s.asked <- req:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	select {
	case approved := <-s.answer:
		return approved, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// relayRig drives one path of the relay that asks a person, through that path's own entry point.
type relayRig struct {
	// ask starts one request of the path and yields how it ended.
	ask func() <-chan string
	// closeWindow ends what the request was made from: the agent's call for an agent, the window for a settings edit.
	closeWindow func()
	// foreign makes one request from a caller that may not ask the person at all, and says how it ended.
	foreign func() string
	// kind, stage and effect are what the person is shown of the request.
	kind, stage, effect string
}

func relayOutcome(err error) string {
	var refusal consentError
	switch {
	case err == nil:
		return "ran"
	case errors.As(err, &refusal):
		return string(refusal)
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return err.Error()
	}
}

func goRelayOutcome(run func() string) <-chan string {
	done := make(chan string, 1)
	go func() { done <- run() }()
	return done
}

func openAgentRig(t *testing.T, person *relayApprover) relayRig {
	a, _, tool, session := authorityFixture(t)
	relay := &Relay{authority: a, broker: actions.NewBroker(person)}
	call, endCall := context.WithCancel(session)
	t.Cleanup(endCall)
	return relayRig{
		ask: func() <-chan string {
			bound, err := a.Bind(call, tool, "", []byte(`{"input":"immutable"}`))
			require.NoError(t, err)
			return goRelayOutcome(func() string {
				return relayOutcome(relay.askConsent(bound, a.confirmation(bound, true), a.Approve))
			})
		},
		closeWindow: endCall,
		foreign:     nil,
		kind:        string(invocation.KindAgent), stage: "exact", effect: "write",
	}
}

func openSettingsRig(t *testing.T, person *relayApprover) relayRig {
	relay := New(Options{
		Log: logging.NewNop(), Store: &memoryStore{}, Tools: &fakeTools{}, Connections: &fakeConnections{}, Version: "test",
		Broker: actions.NewBroker(person),
	})
	require.NoError(t, relay.loadConfig())
	windows, window, closeWindow := newSettingsTestWindow(t)
	service := &ServiceWrapper{Relay: relay, Windows: windows}
	run := func(ctx context.Context) string { return relayOutcome(service.ApplyPreset(ctx, Scope{}, PresetAll)) }
	return relayRig{
		ask:         func() <-chan string { return goRelayOutcome(func() string { return run(window) }) },
		closeWindow: closeWindow,
		foreign:     func() string { return run(t.Context()) },
		kind:        string(invocation.KindWindow), stage: "settings", effect: "write",
	}
}

// relayOutcomes is what a path ends with in each case, as the relay reports it.
type relayOutcomes struct {
	approved, refused, timedOut, windowGone, foreign string
	// first and second are how two requests end when the second is made while the first stands unanswered and the person approves
	// each one that is shown.
	first, second string
}

// TestEveryRelayPathThatAsksAPersonPutsItToOneApprover holds the two paths of the relay that ask a person: an agent's call, which the relay
// asks before it reaches the hub, and an edit of the relay's own settings, which only an authenticated native window may ask. Each must end as it
// has always ended when the person approves, refuses, does not answer in time, loses what the request came from, or is asked a second question
// while the first stands.
func TestEveryRelayPathThatAsksAPersonPutsItToOneApprover(t *testing.T) {
	paths := []struct {
		name string
		open func(*testing.T, *relayApprover) relayRig
		want relayOutcomes
	}{
		{"agent call", openAgentRig, relayOutcomes{
			approved: "ran", refused: "denied", timedOut: "timeout", windowGone: "cancelled", foreign: "",
			first: "ran", second: "ran",
		}},
		{"settings edit", openSettingsRig, relayOutcomes{
			approved: "ran", refused: "mcp relay settings approval denied", timedOut: "mcp relay settings approval timeout", windowGone: "cancelled",
			foreign: errSettingsWindow.Error(),
			first:   "ran", second: errSettingsStale.Error(),
		}},
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			scenario := func(name string, body func(*testing.T, *relayApprover, relayRig)) {
				t.Run(name, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						person := newRelayApprover()
						body(t, person, path.open(t, person))
						synctest.Wait()
						require.Empty(t, person.asked, "a question was put to the person and not taken")
					})
				})
			}
			scenario("approved", func(t *testing.T, person *relayApprover, rig relayRig) {
				done := rig.ask()
				question := <-person.asked
				require.Equal(t, rig.kind, question.Kind)
				require.Equal(t, rig.stage, question.Stage)
				require.Equal(t, rig.effect, question.Effect)
				require.NotEmpty(t, question.SessionID)
				require.NotEmpty(t, question.InvocationID)
				person.answer <- true
				require.Equal(t, path.want.approved, <-done)
			})
			scenario("refused", func(t *testing.T, person *relayApprover, rig relayRig) {
				done := rig.ask()
				<-person.asked
				person.answer <- false
				require.Equal(t, path.want.refused, <-done)
			})
			scenario("timed out", func(t *testing.T, person *relayApprover, rig relayRig) {
				done := rig.ask()
				<-person.asked
				time.Sleep(2 * time.Minute)
				require.Equal(t, path.want.timedOut, <-done)
			})
			scenario("window gone", func(t *testing.T, person *relayApprover, rig relayRig) {
				done := rig.ask()
				<-person.asked
				rig.closeWindow()
				require.Equal(t, path.want.windowGone, <-done)
			})
			scenario("second request while one is pending", func(t *testing.T, person *relayApprover, rig relayRig) {
				first := rig.ask()
				<-person.asked
				second := rig.ask()
				synctest.Wait()
				require.Empty(t, person.asked, "the person is asked one question at a time")
				person.answer <- true
				require.Equal(t, path.want.first, <-first)
				<-person.asked
				person.answer <- true
				require.Equal(t, path.want.second, <-second)
			})
			if path.want.foreign == "" {
				return // The agent path is asked on behalf of a caller that is not a window; the authority decides who is bound.
			}
			scenario("a caller that may not ask the person", func(t *testing.T, person *relayApprover, rig relayRig) {
				require.Equal(t, path.want.foreign, rig.foreign())
				synctest.Wait()
				require.Empty(t, person.asked, "a caller that is not the window was put to the person")
			})
		})
	}
}
