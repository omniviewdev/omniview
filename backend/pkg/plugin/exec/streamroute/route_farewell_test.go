//go:build server && !windows

package streamroute

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hostexec "github.com/omniviewdev/omniview/backend/pkg/plugin/exec"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
)

// THE FAREWELL OF A PAGE. In the desktop build a stream is no socket: a page posts its frames and polls for the host's, and the host knows
// that a page is gone from the first poll of the page that replaces it in the window. The frame a page sends as it goes away can therefore
// come after the page was replaced, or never. The server build answers the desktop's requests too, so the page here is one of the desktop's:
// it speaks to /wails/stream/send and /wails/stream/poll with the headers that the runtime and the platform put on them.

const (
	pDetach byte = 0x05

	// The kinds of the transport's own frames.
	kindData  = 0
	kindOpen  = 1
	kindClose = 2
)

// desktopPage is one load of a page in a window of the desktop build, with its one stream. All its requests share one bound: a host that
// answers every poll and never sends what the test waits for ends the test, and not the package.
type desktopPage struct {
	t          *testing.T
	ctx        context.Context
	port       int
	window     int
	generation int
	state      streamState
	opened     bool
	closed     bool
}

func (p *desktopPage) request(method, endpoint string, body []byte, headers map[string]string) (int, []byte) {
	p.t.Helper()
	req, err := http.NewRequestWithContext(p.ctx, method, fmt.Sprintf("http://127.0.0.1:%d/wails/stream/%s", p.port, endpoint), bytes.NewReader(body))
	require.NoError(p.t, err)
	req.Header.Set("X-Wails-Window-Id", strconv.Itoa(p.window))
	req.Header.Set("X-Wails-Stream-Session", fmt.Sprintf("page-%d-%d", p.window, p.generation))
	req.Header.Set("X-Wails-Stream-Generation", strconv.Itoa(p.generation))
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	response, err := http.DefaultClient.Do(req)
	require.NoError(p.t, err)
	defer func() { _ = response.Body.Close() }()
	answer, err := io.ReadAll(response.Body)
	require.NoError(p.t, err)
	return response.StatusCode, answer
}

// post sends one frame of the page's stream and returns the status the host answers.
func (p *desktopPage) post(kind int, frame []byte) int {
	p.t.Helper()
	status, _ := p.request(http.MethodPost, "send", frame, map[string]string{
		"X-Wails-Stream-Conn": "1", "X-Wails-Stream-Kind": strconv.Itoa(kind), "X-Wails-Stream-Name": hostexec.TerminalStreamName,
	})
	return status
}

// poll takes what the host has for the page.
func (p *desktopPage) poll() {
	p.t.Helper()
	status, body := p.request(http.MethodGet, "poll", nil, nil)
	if status == http.StatusNoContent {
		return
	}
	require.Equal(p.t, http.StatusOK, status)
	// magic(4) | flags(1) | count(4) | count x ( connection(4) | kind(1) | length(4) | payload )
	require.GreaterOrEqual(p.t, len(body), 9)
	count := binary.BigEndian.Uint32(body[5:9])
	body = body[9:]
	for range count {
		kind, size := int(body[4]), binary.BigEndian.Uint32(body[5:9])
		switch kind {
		case kindOpen:
			p.opened = true
		case kindClose:
			p.closed = true
		case kindData:
			p.state.take(body[9 : 9+size])
		default:
			require.Fail(p.t, "a frame of the transport that is not known", "kind %d", kind)
		}
		body = body[9+size:]
	}
}

func (p *desktopPage) until(what string, done func(*streamState) bool) *streamState {
	p.t.Helper()
	for !done(&p.state) {
		require.False(p.t, p.closed, "%s: the host closed the stream first", what)
		p.poll()
	}
	assert.Empty(p.t, p.state.faults, "%s: the stream is as the protocol says", what)
	return &p.state
}

// loadPage loads a page in a window: its poll is what tells the host that the page before it is gone.
func loadPage(t *testing.T, port, window, generation int) *desktopPage {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), bound)
	t.Cleanup(cancel)
	p := &desktopPage{t: t, ctx: ctx, port: port, window: window, generation: generation, state: streamState{}, opened: false, closed: false}
	require.Equal(t, http.StatusNoContent, p.post(kindOpen, nil))
	for !p.opened {
		p.poll()
	}
	return p
}

// answering is a shell that says it is there and then answers each line it is typed.
const answering = `stty -echo -opost; echo there; while read -r line; do echo "got $line"; done`

// A page that is replaced and whose farewell comes late, or never, loses nothing that a person would miss: the terminal is let go when the page
// that replaces it polls, its lease runs, the next page has all the output and the count of what was typed, and what the page that is gone
// still sends is refused and takes nothing from the page that holds the terminal now.
func TestAFarewellThatComesAfterItsPageWasReplacedChangesNothingOnTheRealRoute(t *testing.T) {
	const window = 7101
	// A page numbers itself by the clock, as the runtime does: the host answers no number it has retired, and it lives as long as the process.
	generation := int(time.Now().UnixMicro())
	port, wrapper := theRoute(t)
	info := startTerminal(t, wrapper, "sh", "-c", answering)
	attached := func(is bool) func(terminal.ChannelListed) bool {
		return func(listed terminal.ChannelListed) bool { return listed.Attached == is }
	}

	old := loadPage(t, port, window, generation)
	require.Equal(t, http.StatusNoContent, old.post(kindData, attach(info.Cap, nil)))
	old.until("there", func(s *streamState) bool { return string(s.output) == "there\n" })
	require.Equal(t, http.StatusNoContent, old.post(kindData, append([]byte{pInput}, "one\n"...)))
	old.until("the first answer", func(s *streamState) bool { return strings.HasSuffix(string(s.output), "got one\n") })

	next := loadPage(t, port, window, generation+1)
	listed := waitListed(t, wrapper, info.Cap, attached(false))
	assert.NotZero(t, listed.LeaseExpiresUnixMs, "the page never said farewell, and the lease runs")

	require.Equal(t, http.StatusNoContent, next.post(kindData, attach(info.Cap, nil)))
	state := next.until("the replay", func(s *streamState) bool { return string(s.output) == "there\ngot one\n" })
	assert.Zero(t, state.ready.Lost, "the output is whole")
	assert.EqualValues(t, len("one\n"), state.ready.InputApplied, "what was typed is counted")

	assert.Equal(t, http.StatusGone, old.post(kindData, append([]byte{pInput}, "late\n"...)), "the page is gone")
	assert.Equal(t, http.StatusGone, old.post(kindData, []byte{pDetach}), "and so is its farewell")

	require.Equal(t, http.StatusNoContent, next.post(kindData, append([]byte{pInput}, "two\n"...)))
	next.until("the second answer", func(s *streamState) bool { return strings.HasSuffix(string(s.output), "got two\n") })
	assert.Equal(t, "there\ngot one\ngot two\n", string(next.state.output), "nothing of the page that is gone was typed after the next one")
	assert.Zero(t, next.state.takenOver)
	waitListed(t, wrapper, info.Cap, attached(true))
}
