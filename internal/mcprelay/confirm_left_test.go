package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// rawClient speaks to the relay as a client whose connections the test holds: it can close one without a word.
type rawClient struct {
	h       *harness
	session string
}

// newChangeHarness is newHarness with the tool that deletes switched on, which asks a person.
func newChangeHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, changeToolName, ToolOverride{Enabled: new(true)}))
	return h
}

func (h *harness) rawConnect(t *testing.T) *rawClient {
	t.Helper()
	return h.rawConnectAs(t, "raw")
}

func (h *harness) rawConnectAs(t *testing.T, name string) *rawClient {
	t.Helper()
	c := &rawClient{h: h}
	t.Cleanup(http.DefaultClient.CloseIdleConnections)
	response, err := c.post(context.Background(), `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"`+name+`","version":"1"}}}`)
	require.NoError(t, err)
	c.session = response.Header.Get(sessionHeader)
	require.NoError(t, response.Body.Close())
	require.NotEmpty(t, c.session)
	c.notify(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return c
}

func (c *rawClient) post(ctx context.Context, body string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.h.url, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.h.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set(sessionHeader, c.session)
	}
	return http.DefaultClient.Do(req)
}

func (c *rawClient) notify(t *testing.T, body string) {
	t.Helper()
	response, err := c.post(context.Background(), body)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
}

// remove asks the relay to delete the resource of the name, and answers what closes the connection and the body of the reply, empty when there was none.
func (c *rawClient) remove(t *testing.T, id int, name string) (func(), <-chan string) {
	t.Helper()
	return c.call(t, id, changeToolName, fmt.Sprintf(`{"connection_id":"prod","name":%q}`, name))
}

func (c *rawClient) call(t *testing.T, id int, tool, arguments string) (func(), <-chan string) {
	t.Helper()
	ctx, cut := context.WithCancel(context.Background())
	t.Cleanup(cut)
	replied := make(chan string, 1)
	go func() {
		response, err := c.post(ctx, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, tool, arguments))
		if err != nil {
			replied <- ""
			return
		}
		body, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		replied <- string(body)
	}()
	return cut, replied
}

func (h *harness) endedRecords(t *testing.T, count int) []activity.Record {
	t.Helper()
	var ended []activity.Record
	require.Eventually(t, func() bool {
		ended = nil
		for _, record := range h.activity.Snapshot().Records {
			if record.FinishedAt != "" {
				ended = append(ended, record)
			}
		}
		return len(ended) >= count
	}, 5*time.Second, 5*time.Millisecond, "the run has an end")
	return ended
}

// agentLeaves are the ways of an agent to end its call, 7.
func agentLeaves() map[string]func(t *testing.T, c *rawClient, cut func()) {
	return map[string]func(t *testing.T, c *rawClient, cut func()){
		"it closes the connection": func(_ *testing.T, _ *rawClient, cut func()) { cut() },
		"it cancels the call": func(t *testing.T, c *rawClient, _ func()) {
			c.notify(t, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}`)
		},
		"it ends its session": func(t *testing.T, c *rawClient, _ func()) {
			req, err := http.NewRequest(http.MethodDelete, c.h.url, nil)
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+c.h.token)
			req.Header.Set(sessionHeader, c.session)
			response, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			require.NoError(t, response.Body.Close())
		},
	}
}

func TestAQuestionEndsWithTheAgentThatAsked(t *testing.T) {
	for name, leave := range agentLeaves() {
		t.Run(name, func(t *testing.T) {
			h := newChangeHarness(t)
			c := h.rawConnect(t)
			cut, _ := c.remove(t, 7, "api")
			question := h.presenter.next(t)
			leave(t, c, cut)
			select {
			case <-question.ctx.Done():
			case <-time.After(2 * time.Second):
				t.Error("the question is still open")
			}
			question.decide <- true // too late
			ended := h.endedRecords(t, 1)
			require.Zero(t, h.hub.callCount(), "a late yes runs nothing")
			require.Equal(t, string(sdkaction.OutcomeCancelled), ended[0].Task.State)
			require.Equal(t, "Agent left before the answer", ended[0].Presentation.Details)
		})
	}
}

// What the person said yes to while the agent listened is done to its end: half of a change is worse than one that nobody hears of.
func TestAWriteThatBeganOutlivesItsAgent(t *testing.T) {
	for name, leave := range agentLeaves() {
		t.Run(name, func(t *testing.T) {
			h := newChangeHarness(t)
			began, finish := make(chan context.Context, 2), make(chan struct{})
			h.hub.callHook = sendsUntil(began, finish)
			c := h.rawConnect(t)
			cut, _ := c.remove(t, 7, "api")
			h.presenter.next(t).decide <- true
			sent := receiveRelay(t, began)
			go leave(t, c, cut) // the end of a session is answered when its calls are over
			time.Sleep(100 * time.Millisecond)
			require.NoError(t, sent.Err(), "the write goes on")
			close(finish)
			require.Equal(t, string(sdkaction.OutcomeSucceeded), h.endedRecords(t, 1)[0].Task.State)
		})
	}
}

// sendsUntil is a write as the hub sends it: from the send on it no longer follows its caller. It says when it began, and ends with finish or its context.
func sendsUntil(began chan<- context.Context, finish <-chan struct{}) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := actions.KeepRunning(ctx); err != nil {
			return err
		}
		began <- ctx
		select {
		case <-finish:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// The person's rules end what began, as they always did.
func TestAWriteThatBeganEndsWithThePolicyItBeganUnder(t *testing.T) {
	h := newChangeHarness(t)
	began, finish := make(chan context.Context, 2), make(chan struct{})
	defer close(finish)
	h.hub.callHook = sendsUntil(began, finish)
	h.rawConnect(t).remove(t, 7, "api")
	h.presenter.next(t).decide <- true
	sent := receiveRelay(t, began)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, changeToolName, ToolOverride{Enabled: new(false)}))
	receiveRelay(t, sent.Done())
}

func TestTheSameRequestIsNotRunTwiceAtOnce(t *testing.T) {
	h := newChangeHarness(t)
	began, finish := make(chan context.Context, 2), make(chan struct{})
	h.hub.callHook = sendsUntil(began, finish)
	c := h.rawConnect(t)
	cut, _ := c.remove(t, 7, "api")
	h.presenter.next(t).decide <- true
	receiveRelay(t, began)
	cut() // its agent gave up, and asks again
	_, again := c.remove(t, 8, "api")
	require.Contains(t, receiveRelay(t, again), "already running")
	require.Empty(t, h.presenter.shown, "nobody is asked")
	_, anew := h.rawConnect(t).remove(t, 8, "api")
	require.Contains(t, receiveRelay(t, anew), "already running", "an agent that connected anew is the same change")
	require.Empty(t, h.presenter.shown)

	close(finish)
	h.endedRecords(t, 3)
	_, later := c.remove(t, 9, "api")
	h.presenter.next(t).decide <- true
	require.Contains(t, receiveRelay(t, later), "done delete_resource", "when the first is over it is a request like any other")
	require.Equal(t, 2, h.hub.callCount())
}

func TestAnEqualRequestTakesThePlaceOfTheOneThatWaits(t *testing.T) {
	h := newChangeHarness(t)
	agent, another := h.rawConnect(t), h.rawConnect(t)
	_, first := agent.remove(t, 7, "api")
	old := h.presenter.next(t)
	_, _ = another.remove(t, 7, "api")
	_, _ = agent.remove(t, 8, "web")
	require.Eventually(t, func() bool { return len(h.activity.Snapshot().Records) == 3 }, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, old.ctx.Err(), "another agent, or another object, is another request")

	_, second := agent.remove(t, 9, "api")
	select {
	case <-old.ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the old question is still open")
	}
	old.decide <- true
	require.Contains(t, receiveRelay(t, first), "asked again")
	require.Equal(t, "Agent asked again", h.endedRecords(t, 1)[0].Presentation.Details)

	for ended := range 3 {
		h.presenter.next(t).decide <- true
		h.endedRecords(t, ended+2) // the same change of another agent is refused while it runs
	}
	require.Contains(t, receiveRelay(t, second), "done delete_resource")
	h.endedRecords(t, 4)
	require.Equal(t, 3, h.hub.callCount(), "one question, one run")
}

func TestAnAgentThatWaitsIsToldThatItsCallGoesOn(t *testing.T) {
	h := newChangeHarness(t)
	h.relay.progressEvery = 10 * time.Millisecond
	c := h.rawConnect(t)
	response := make(chan *http.Response, 1)
	go func() {
		got, err := c.post(context.Background(), `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"kubernetes_delete_resource","arguments":{"connection_id":"prod","name":"api"},"_meta":{"progressToken":"p"}}}`)
		if err == nil {
			response <- got
		}
	}()
	question := h.presenter.next(t)
	got := receiveRelay(t, response) // the headers are there while the question is open
	defer got.Body.Close()
	time.Sleep(60 * time.Millisecond)
	question.decide <- true
	body, err := io.ReadAll(got.Body)
	require.NoError(t, err)

	var last float64
	var told, answered int
	for line := range strings.Lines(string(body)) {
		data, found := strings.CutPrefix(line, "data: ")
		if !found {
			continue
		}
		var message struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Token    string  `json:"progressToken"`
				Progress float64 `json:"progress"`
			} `json:"params"`
		}
		require.NoError(t, json.Unmarshal([]byte(data), &message))
		if message.Method == "notifications/progress" {
			told++
			require.Zero(t, answered, "nothing follows the answer")
			require.Equal(t, "p", message.Params.Token)
			require.Greater(t, message.Params.Progress, last)
			last = message.Params.Progress
		} else if message.ID == 7 {
			answered++
		}
	}
	require.Greater(t, told, 1)
	require.Equal(t, 1, answered)
}

// The yes and the closed connection can meet: the authority looks at the caller where it lets the call begin, after the yes.
func TestNothingBeginsForAnAgentThatHasGone(t *testing.T) {
	a, _, tool, ctx := authorityFixture(t)
	connection, cut := context.WithCancel(context.Background())
	bind := func() context.Context {
		bound, err := a.Bind(context.WithValue(ctx, callerKey{}, connection), tool, "north", []byte(`{}`))
		require.NoError(t, err)
		return bound
	}
	asked, approved := bind(), bind()
	require.NoError(t, a.Approve(approved))
	cut()
	require.ErrorIs(t, a.Approve(asked), errAuthority, "a yes that comes after")
	began := false
	require.ErrorIs(t, a.Dispatch(approved, func(context.Context) error { began = true; return nil }), errAuthority)
	require.False(t, began, "a yes that came just before")
	require.True(t, a.left(asked))
	a.Retire()
	require.False(t, a.left(asked), "a relay that was switched off ends its calls itself")
}

func TestAClientCannotNameTheConnectionOfItsCall(t *testing.T) {
	gs := newGenerations()
	gone, cut := context.WithCancel(context.Background())
	cut()
	gs.connections.Store("another", gone)
	req, err := http.NewRequest(http.MethodPost, "/", nil)
	require.NoError(t, err)
	req.Header.Set(connectionHeader, "another")
	closed := gs.connected(req)
	listens := func() error {
		ctx, leave := gs.whileItListens(context.Background(), &mcp.RequestExtra{Header: req.Header})
		defer leave()
		return ctx.Err()
	}
	require.NoError(t, listens())
	closed()
	require.Error(t, listens(), "a call that comes after its connection has nobody who waits")
}

func TestTheSameChangeOnAnotherConnectionIsAnotherRequest(t *testing.T) {
	h := newChangeHarness(t)
	c := h.rawConnect(t)
	c.remove(t, 7, "api")
	first := h.presenter.next(t)
	ctx, cut := context.WithCancel(context.Background())
	defer cut()
	go func() {
		if response, err := c.post(ctx, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"kubernetes_delete_resource","arguments":{"connection_id":"test","name":"api"}}}`); err == nil {
			_ = response.Body.Close()
		}
	}()
	require.Eventually(t, func() bool { return len(h.activity.Snapshot().Records) == 2 }, 5*time.Second, 5*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, first.ctx.Err())
}

// newGroupHarness is a relay on the host's own controller, with a change that a group of tools finds: it asks to go on, and then about the change.
func newGroupHarness(t *testing.T, hook func(context.Context, resourcev2.ActionRequest) error) *harness {
	t.Helper()
	h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}}, nil)
	provider.actionHook = hook
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true)}))
	return h
}

// clean asks for the change of the group, on the label.
func (c *rawClient) clean(t *testing.T, id int, label string) (func(), <-chan string) {
	t.Helper()
	return c.call(t, id, groupActionName, fmt.Sprintf(`{"connection_id":"route-a","operation":"action","resource_type":"opaque/items","action":"clean",`+
		`"arguments":{"input":{"kind":"map","value":{"label":{"kind":"string","value":%q}}}}}`, label))
}

func TestAWriteThatTheHostSentOutlivesItsAgent(t *testing.T) {
	for name, leave := range agentLeaves() {
		t.Run(name, func(t *testing.T) {
			began, finish := make(chan context.Context, 1), make(chan struct{})
			h := newGroupHarness(t, func(ctx context.Context, _ resourcev2.ActionRequest) error {
				began <- ctx
				select {
				case <-finish:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
			c := h.rawConnect(t)
			cut, _ := c.clean(t, 7, "one")
			h.presenter.next(t).decide <- true
			h.presenter.next(t).decide <- true
			sent := receiveRelay(t, began)
			go leave(t, c, cut)
			time.Sleep(100 * time.Millisecond)
			require.NoError(t, sent.Err())
			close(finish)
			require.Equal(t, string(sdkaction.OutcomeSucceeded), h.endedRecords(t, 1)[0].Task.State)
		})
	}
}

func TestAnEqualRequestEndsTheSecondQuestionOfTheFirst(t *testing.T) {
	var runs atomic.Int32
	h := newGroupHarness(t, func(context.Context, resourcev2.ActionRequest) error { runs.Add(1); return nil })
	c := h.rawConnect(t)
	_, first := c.clean(t, 7, "one")
	h.presenter.next(t).decide <- true
	exact := h.presenter.next(t)
	require.Equal(t, "exact", exact.request.Stage)
	_, second := c.clean(t, 8, "one")
	receiveRelay(t, exact.ctx.Done())
	exact.decide <- true
	require.Contains(t, receiveRelay(t, first), "asked again")
	h.presenter.next(t).decide <- true
	receiveRelay(t, second)
	require.EqualValues(t, 1, runs.Load())
}

// Asking, going on, yes, no, cancelling, closing and asking again in any order: never more runs than yeses, and never two at once of one request.
//
//nolint:gocognit // One round is read from its first step to its count.
func TestNoOrderOfAnAgentsStepsRunsAChangeTwiceForOneYes(t *testing.T) {
	seed := rand.Uint64()
	t.Logf("seed %d", seed)
	random := rand.New(rand.NewPCG(seed, 0))
	var running, runs, atOnce atomic.Int32
	h := newGroupHarness(t, func(context.Context, resourcev2.ActionRequest) error {
		if running.Add(1) > 1 {
			atOnce.Add(1)
		}
		defer running.Add(-1)
		runs.Add(1)
		time.Sleep(2 * time.Millisecond)
		return nil
	})
	agent := "raw"
	c := h.rawConnectAs(t, agent)
	id := 100
	paused := func() bool {
		h.relay.requests.mu.Lock()
		defer h.relay.requests.mu.Unlock()
		for _, held := range h.relay.requests.refused {
			if held.client == agent && time.Now().Before(held.until) {
				return true
			}
		}
		return false
	}
	others := 0
	for round := range 40 {
		// By chance a pause is rare: one is sure to come. The agent may have nos of the rounds before, so it is asked until it
		// is paused, and not a fixed number of times: a paused agent is asked nothing.
		if round == 20 && !paused() {
			for no := 0; no < refusalLimit && !paused(); no++ {
				id++
				_, reply := c.clean(t, id, fmt.Sprintf("no-%d", no))
				h.presenter.next(t).decide <- false
				receiveRelay(t, reply)
			}
			require.True(t, paused())
		}
		// Three nos in a row pause an agent, of which nobody is asked then: another one goes on, so that each round can ask.
		if paused() {
			agent = fmt.Sprintf("raw-%d", round)
			c = h.rawConnectAs(t, agent)
			others++
		}
		label := fmt.Sprintf("round-%d", round)
		before, yeses := runs.Load(), int32(0)
		type sent struct {
			id    int
			cut   func()
			reply <-chan string
		}
		var calls []sent
		ask := func() {
			id++
			cut, reply := c.clean(t, id, label)
			calls = append(calls, sent{id: id, cut: cut, reply: reply})
		}
		answer := func(yes bool) {
			select {
			case question := <-h.presenter.shown:
				if yes && question.request.Stage == "exact" {
					yeses++
				}
				question.decide <- yes
			case <-time.After(5 * time.Millisecond):
			}
		}
		ask()
		for range 10 {
			switch one := calls[random.IntN(len(calls))]; random.IntN(8) {
			case 0, 1:
				ask()
			case 2:
				one.cut()
			case 3:
				c.notify(t, fmt.Sprintf(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":%d}}`, one.id))
			case 4:
				answer(false)
			default:
				answer(true)
			}
		}
		for _, one := range calls {
			for over := time.Now().Add(30 * time.Second); ; answer(true) {
				require.True(t, time.Now().Before(over), "a call does not end, seed %d", seed)
				select {
				case <-one.reply:
				default:
					continue
				}
				break
			}
		}
		require.Eventually(t, func() bool {
			h.relay.requests.mu.Lock()
			defer h.relay.requests.mu.Unlock()
			return len(h.relay.requests.calls) == 0
		}, 5*time.Second, time.Millisecond, "a call is kept, seed %d", seed)
		require.Zero(t, atOnce.Load(), "two at once, seed %d", seed)
		require.LessOrEqual(t, runs.Load()-before, yeses, "seed %d", seed)
	}
	t.Logf("%d runs, %d agents more", runs.Load(), others)
	require.NotZero(t, runs.Load())
	require.NotZero(t, others)
}

func TestAYesThatMeetsTheEndOfItsAgentSaysWhyNothingRan(t *testing.T) {
	h := newChangeHarness(t)
	cut, _ := h.rawConnect(t).remove(t, 7, "api")
	h.relay.authority.SetAudit(func(event AuditEvent) {
		if event.Outcome == "consent-approved" {
			cut()
			time.Sleep(50 * time.Millisecond) // the relay learns of it before the call begins
		}
	})
	h.presenter.next(t).decide <- true
	require.Equal(t, "Agent left before the answer", h.endedRecords(t, 1)[0].Presentation.Details)
	require.Zero(t, h.hub.callCount())
}

func TestARelayThatStopsDoesNotSayThatTheAgentLeft(t *testing.T) {
	h := newChangeHarness(t)
	h.rawConnect(t).remove(t, 7, "api")
	question := h.presenter.next(t)
	h.relay.stopListener()
	receiveRelay(t, question.ctx.Done())
	require.Empty(t, h.endedRecords(t, 1)[0].Presentation.Details)
}

type yesToStop struct{}

func (yesToStop) AskStop(context.Context, *activity.Record, activity.StopCaller) (activity.StopQuestion, error) {
	return activity.StopQuestion{ID: "yes", Apart: true}, nil
}

func (yesToStop) AnswerStop(context.Context, *activity.Record, activity.StopCaller, string) (activity.StopVerdict, error) {
	return activity.StopVerdict{Yes: true, Question: nil}, nil
}

// stoppable keeps the records of the relay where a window of the host reaches them, and answers how a person stops the newest run that goes on.
func (h *harness) stoppable(t *testing.T) func() {
	t.Helper()
	realm, window := newStopWindow(t)
	records, err := activity.NewService(appstate.NewTestService(t).RootDir(), nil, activity.WithHostWindows(realm))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, records.Shutdown()) })
	h.relay.recorder, h.activity = actions.NewAgentRecorder(records, nil), records
	front := activity.FrontendService{Service: records, Realm: realm, Stops: yesToStop{}}
	return func() {
		t.Helper()
		for _, record := range records.Snapshot().Records {
			if record.FinishedAt == "" {
				answer, stopErr := front.StopRun(window, record.ID, "yes")
				require.NoError(t, stopErr)
				require.NotNil(t, answer.Record)
				return
			}
		}
		t.Fatal("nothing runs")
	}
}

func TestAPersonStopsTheWriteOfAnAgentAndBothAreTold(t *testing.T) {
	began := make(chan context.Context, 1)
	h := newGroupHarness(t, func(ctx context.Context, _ resourcev2.ActionRequest) error {
		began <- ctx
		<-ctx.Done()
		return ctx.Err()
	})
	stop := h.stoppable(t)
	_, replied := h.rawConnect(t).clean(t, 7, "one")
	h.presenter.next(t).decide <- true
	h.presenter.next(t).decide <- true
	receiveRelay(t, began)

	stop()
	require.Contains(t, receiveRelay(t, replied), writeStopped)
	ended := h.endedRecords(t, 1)[0]
	require.Equal(t, string(sdkaction.OutcomeUnknown), ended.Task.State)
	require.Equal(t, activity.StoppedByPerson, ended.Presentation.Details)
}

// newQuietHarness is a relay on the host's own controller, with a write that a group finds and that the person's rules let run without a question. began hears of each,
// which ends with its context.
func newQuietHarness(t *testing.T) (*harness, <-chan context.Context) {
	t.Helper()
	began := make(chan context.Context, 4)
	write := groupChangeDescriptor()
	write.Effect, write.Confirmation = sdkaction.EffectWrite, nil
	h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{write}}, nil)
	provider.actionHook = func(ctx context.Context, _ resourcev2.ActionRequest) error {
		began <- ctx
		<-ctx.Done()
		return ctx.Err()
	}
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	return h, began
}

func TestWhatAPersonStoppedRunsAgainOnlyAfterTheirYes(t *testing.T) {
	h, began := newQuietHarness(t)
	stop := h.stoppable(t)
	c := h.rawConnect(t)
	_, first := c.clean(t, 7, "one")
	receiveRelay(t, began)
	stop()
	require.Contains(t, receiveRelay(t, first), writeStopped)

	for id, agent := range []*rawClient{c, h.rawConnect(t)} {
		_, again := agent.clean(t, 8+id, "one")
		question := h.presenter.next(t)
		require.NotNil(t, question.request.StoppedAt, "the question says that they stopped it")
		require.WithinDuration(t, time.Now(), *question.request.StoppedAt, 5*time.Second)
		require.Empty(t, began)
		question.decide <- false
		require.Contains(t, receiveRelay(t, again), "denied")
	}
	c.clean(t, 20, "another")
	receiveRelay(t, began)
	require.Empty(t, h.presenter.shown, "another change is another request")

	c.clean(t, 21, "one")
	h.presenter.next(t).decide <- true
	receiveRelay(t, began)
}

func TestWhatAPersonStoppedDoesNotRunWhereNobodyCanBeAsked(t *testing.T) {
	h, began := newQuietHarness(t)
	h.relay.broker = actions.NewBroker(nil)
	stop := h.stoppable(t)
	c := h.rawConnect(t)
	_, first := c.clean(t, 7, "one")
	receiveRelay(t, began)
	stop()
	receiveRelay(t, first)
	_, again := c.clean(t, 8, "one")
	require.Contains(t, receiveRelay(t, again), "stopped the same request")
	require.Empty(t, began)
}

// The end and the Stop can meet: the agent hears what Activity says.
func TestAnAgentHearsHowItsStoppedWriteEnded(t *testing.T) {
	for outcome, said := range map[sdkaction.Outcome]string{
		sdkaction.OutcomeSucceeded: writeEndedFirst, sdkaction.OutcomeCancelled: writeNotBegun, sdkaction.OutcomeUnknown: writeStopped, "": writeStopped,
		sdkaction.OutcomeFailed: writeStopped, sdkaction.OutcomeDenied: writeStopped,
	} {
		_, run, err := actions.NewAgentRecorder(newRelayActivity(t), nil).Begin(t.Context(), access.Confirmation{
			PluginID: "alpha", MCPName: "alpha_note", SessionID: "05095e14-58ed-47ae-8174-d13de64b69f2", Effect: string(sdkaction.EffectWrite),
		})
		require.NoError(t, err)
		if outcome != "" {
			require.NoError(t, run.Finish(outcome))
		}
		reply, err := toolResponse(t.Context(), ToolInfo{}, nil, nil, stoppedWriteError{cause: errResultRetired, said: saidOfStopped(run)})
		require.NoError(t, err)
		encoded, err := json.Marshal(reply)
		require.NoError(t, err)
		require.Contains(t, string(encoded), said, outcome)
	}
}

func TestTheEndOfItsSessionIsSeenAtTheStartOfACall(t *testing.T) {
	a, _, tool, ctx := authorityFixture(t)
	bound, err := a.Bind(context.WithValue(ctx, callerKey{}, context.Background()), tool, "north", []byte(`{}`))
	require.NoError(t, err)
	ended, end := context.WithCancel(context.Background())
	end()
	call, ok := bound.Value(authorityContextKey{}).(*authorityCall)
	require.True(t, ok)
	call.sessionLifetime = ended // before the call itself hears of it
	require.ErrorIs(t, a.Approve(bound), errAuthority)
}

// A client that listens to nothing cannot answer a ping. Its session is not over while it waits for a call, and is found to be when it asks for nothing more.
func TestASessionIsNotClosedByAPingWhileItsCallIsOpen(t *testing.T) {
	const every = 20 * time.Millisecond
	h := newHarnessWith(t, func(o *Options) { o.keepAlive = every })
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, changeToolName, ToolOverride{Enabled: new(true)}))
	c := h.rawConnect(t)
	_, replied := c.remove(t, 7, "api")
	question := h.presenter.next(t)
	time.Sleep(10 * every)
	question.decide <- true
	require.Contains(t, receiveRelay(t, replied), "done delete_resource", "the agent has the result of what it asked for")
	require.Eventually(t, func() bool { return len(h.relay.gens.allSessions()) == 0 }, 5*time.Second, every, "a client that is gone is still found")
}

func TestAnAgentThatIsRefusedThreeTimesAsksNobodyForAWhile(t *testing.T) {
	h := newChangeHarness(t)
	c := h.rawConnect(t)
	for id := range 3 {
		_, replied := c.remove(t, 7+id, fmt.Sprint("object-", id))
		h.presenter.next(t).decide <- false
		require.Contains(t, receiveRelay(t, replied), "denied")
	}
	_, replied := c.remove(t, 10, "object-3")
	require.Contains(t, receiveRelay(t, replied), "10 minutes")
	require.Empty(t, h.presenter.shown)
	h.endedRecords(t, 4)
	require.Zero(t, h.hub.callCount())
	_, replied = h.rawConnect(t).remove(t, 7, "object-3")
	require.Contains(t, receiveRelay(t, replied), "10 minutes", "it began anew, and its first session is still there")
	require.Empty(t, h.presenter.shown)
	_, _ = h.rawConnectAs(t, "another").remove(t, 7, "object-3")
	h.presenter.next(t)
}
