package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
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
	c := &rawClient{h: h}
	response, err := c.post(context.Background(), `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"1"}}}`)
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
	ctx, cut := context.WithCancel(context.Background())
	t.Cleanup(cut)
	replied := make(chan string, 1)
	go func() {
		response, err := c.post(ctx, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"kubernetes_delete_resource","arguments":{"connection_id":"prod","name":%q}}}`, id, name))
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

func TestAQuestionEndsWithTheAgentThatAsked(t *testing.T) {
	for name, leave := range map[string]func(t *testing.T, c *rawClient, cut func()){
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
	} {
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
func TestARunThatBeganOutlivesTheConnectionOfItsAgent(t *testing.T) {
	h := newChangeHarness(t)
	began, finish := make(chan struct{}), make(chan struct{})
	h.hub.reply = func(request resourcev2.ActionRequest) resourcev2.Value {
		close(began)
		<-finish
		return fixtureReply(request)
	}
	cut, replied := h.rawConnect(t).remove(t, 7, "api")
	h.presenter.next(t).decide <- true
	receiveRelay(t, began)
	cut()
	receiveRelay(t, replied)
	time.Sleep(50 * time.Millisecond) // the relay learns of the closed connection
	close(finish)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), h.endedRecords(t, 1)[0].Task.State)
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

	for range 3 {
		h.presenter.next(t).decide <- true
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
		bound, err := a.Bind(context.WithValue(ctx, callerKey{}, &caller{request: ctx, connection: connection}), tool, "north", []byte(`{}`))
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
	extra := &mcp.RequestExtra{Header: req.Header}
	require.False(t, gs.callerOf(context.Background(), extra).gone())
	closed()
	require.True(t, gs.callerOf(context.Background(), extra).gone(), "a call that comes after its connection has nobody who waits")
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
