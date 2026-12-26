package mcprelay

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The idle time of these tests, and how often a client that is there asks: far enough apart that a slow machine leaves no
// session idle for the whole of it.
const (
	testIdle = time.Second
	testAsks = testIdle / 10
)

func newIdleHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarnessWith(t, func(o *Options) { o.sessionIdle = testIdle })
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, changeToolName, ToolOverride{Enabled: new(true)}))
	return h
}

// status is how the relay answers a ping of the client: 200 while its session is there.
func (c *rawClient) status(t *testing.T) int {
	t.Helper()
	response, err := c.post(context.Background(), `{"jsonrpc":"2.0","id":99,"method":"ping"}`)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	return response.StatusCode
}

func (h *harness) sessionsEnd(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { return len(h.relay.gens.allSessions()) == 0 }, 10*testIdle, testAsks)
}

// A client may listen to no stream. Its session is there as long as it asks, and ends when it has asked nothing for the idle time.
func TestASessionThatIsUsedDoesNotEndThoughItsClientListensToNothing(t *testing.T) {
	h := newIdleHarness(t)
	c := h.rawConnect(t)
	for range 25 {
		time.Sleep(testAsks)
		require.Equal(t, http.StatusOK, c.status(t))
	}
	h.sessionsEnd(t)
	require.Equal(t, http.StatusNotFound, c.status(t))
}

// The idle time is not counted while a call is open, however long a person takes to answer it.
func TestASessionDoesNotEndDuringACall(t *testing.T) {
	h := newIdleHarness(t)
	c := h.rawConnect(t)
	_, replied := c.remove(t, 7, "api")
	question := h.presenter.next(t)
	time.Sleep(2 * testIdle)
	question.decide <- true
	require.Contains(t, receiveRelay(t, replied), "done delete_resource", "the agent has the result of what it asked for")
	require.Equal(t, http.StatusOK, c.status(t), "and its session is idle from then")
	h.sessionsEnd(t)
}

// A client that listens to the stream of its session is there while it does, though it asks nothing. The session ends once it
// has stopped listening for the idle time.
func TestASessionWhoseStreamIsListenedToDoesNotEnd(t *testing.T) {
	h := newIdleHarness(t)
	c := h.rawConnect(t)
	listening, stop := context.WithCancel(context.Background())
	defer stop()
	req, err := http.NewRequestWithContext(listening, http.MethodGet, h.url, http.NoBody)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set(sessionHeader, c.session)
	stream, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Body.Close() })
	require.Equal(t, http.StatusOK, stream.StatusCode)

	time.Sleep(2 * testIdle)
	require.Len(t, h.relay.gens.allSessions(), 1)
	require.Equal(t, http.StatusOK, c.status(t))
	stop()
	h.sessionsEnd(t)
}
