//go:build wkperf

package wkperf

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/reveal"
)

// startListening starts a recorder with its listener and returns it with the capability a client sends.
func startListening(t *testing.T) (*Recorder, readiness) {
	t.Helper()
	dir := t.TempDir()
	r, err := Start(filepath.Join(dir, "trace.ndjson"), filepath.Join(dir, "ready.json"))
	require.NoError(t, err)
	t.Cleanup(r.Close)
	data, err := os.ReadFile(filepath.Join(dir, "ready.json"))
	require.NoError(t, err)
	var ready readiness
	require.NoError(t, json.Unmarshal(data, &ready))
	return r, ready
}

// listenerClient is one program of a user agent that talks to the listener over connections of its own.
type listenerClient struct {
	t         *testing.T
	base      string
	token     string
	agent     string
	transport *http.Transport
}

func newClient(t *testing.T, ready readiness, agent string) *listenerClient {
	t.Helper()
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	return &listenerClient{t: t, base: ready.URL, token: ready.Token, agent: agent, transport: transport}
}

func (c *listenerClient) get(path string, header map[string]string) int {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), http.MethodGet, c.base+path, nil)
	require.NoError(c.t, err)
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", c.agent)
	for key, value := range header {
		req.Header.Set(key, value)
	}
	resp, err := (&http.Client{Transport: c.transport, Timeout: 5 * time.Second}).Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	require.NoError(c.t, err)
	return resp.StatusCode
}

func clientKinds(status Status) []string {
	kinds := make([]string, 0, len(status.Clients))
	for _, client := range status.Clients {
		kinds = append(kinds, client.Kind+":"+client.Agent)
	}
	return kinds
}

func startRecorder(t *testing.T) *Recorder {
	t.Helper()
	r, err := Start(filepath.Join(t.TempDir(), "trace.ndjson"), "")
	require.NoError(t, err)
	t.Cleanup(r.Close)
	return r
}

func TestStatusCountsWhatTheTraceHolds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace.ndjson")
	r, err := Start(path, "")
	require.NoError(t, err)
	t.Cleanup(r.Close)
	svc := r.Service()

	before := r.status(time.Now())
	require.Equal(t, int64(2), before.Trace.Events, "the two rows Start writes")
	require.Equal(t, int64(2), before.Trace.Marks)

	r.Mark("host.test.mark")
	require.NoError(t, svc.Record([]ClientEvent{
		{Stage: "js.mark", Phase: "mark", TS: 1, Document: "doc", TimeOrigin: 1},
		{Stage: "js.call", Phase: "begin", Tx: "tx-1", TS: 2, Document: "doc", TimeOrigin: 1},
		{Stage: "js.call", Phase: "end", Tx: "tx-1", TS: 3, Document: "doc", TimeOrigin: 1},
		{Stage: overflowStage, Phase: "mark", TS: 4, Document: "doc", TimeOrigin: 1, Detail: map[string]any{"dropped": 7.0}},
		{Stage: overflowStage, Phase: "mark", TS: 5, Document: "doc", TimeOrigin: 1, Detail: map[string]any{"dropped": 5.0}},
	}))

	// A batch the host refuses writes nothing, and is counted.
	require.Error(t, svc.Record([]ClientEvent{{Stage: "bad stage", Phase: "mark", TS: 1, Document: "doc", TimeOrigin: 1}}))
	require.Error(t, svc.Record([]ClientEvent{{Stage: "js.mark", Phase: "mark", TS: 1, Document: "doc", TimeOrigin: 1, Detail: map[string]any{"text": "not a number"}}}))

	status := r.status(time.Now())
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, info.Size(), status.Trace.Bytes, "the bytes are the file's size")
	require.Equal(t, int64(8), status.Trace.Events)
	require.Equal(t, int64(6), status.Trace.Marks, "the two of Start, the host's own, and of the page's batch its plain mark and the two overflow marks; a begin and an end are no marks")
	require.Equal(t, int64(12), status.Trace.Dropped, "the events the page's queue dropped, summed")
	require.Equal(t, int64(2), status.Trace.Rejected)
	require.False(t, status.Trace.Failed)
	require.Empty(t, status.Clients)
	require.Empty(t, status.Captures)
	require.Empty(t, status.Processes)
}

func TestStatusSaysWhenTheTraceStoppedBeingWritten(t *testing.T) {
	r := startRecorder(t)

	// The file goes away under the recorder, as a full or unplugged disk takes it.
	require.NoError(t, r.file.Close())
	r.Mark("host.after.failure")

	status := r.status(time.Now())
	require.True(t, status.Trace.Failed)
	require.Equal(t, int64(2), status.Trace.Events, "nothing after the failure counts as recorded")
	require.NotEqual(t, statusKey(Status{}), statusKey(status), "the bar draws a failed trace")
	require.Equal(t, statusKey(status), r.key(), "the key read without a status is the key of the status")
}

func TestTheRateIsTheEventsOfEachSecond(t *testing.T) {
	r := startRecorder(t)
	start := r.zero

	r.sample(start)
	for range 30 {
		r.Mark("host.event")
	}
	r.sample(start.Add(time.Second))
	for range 10 {
		r.Mark("host.event")
	}
	r.sample(start.Add(3 * time.Second))

	require.Equal(t, []float64{30, 5}, r.status(start.Add(3*time.Second)).Trace.Rate, "30 in the first second, 10 over the next two")
}

func TestClientsArePrograms(t *testing.T) {
	r, ready := startListening(t)
	require.Empty(t, r.status(time.Now()).Clients)

	// The recorder names itself, or is known by the capture ID and the routes only it uses; pprof reads the Go profiles; a program that is neither is another client.
	recorder := newClient(t, ready, "wkperf-wails/0.3")
	require.Equal(t, http.StatusOK, recorder.get("/debug/wkperf/clock", nil))
	untitled := newClient(t, ready, "Go-http-client/1.1")
	require.Equal(t, http.StatusOK, untitled.get("/debug/wkperf/captures", nil))
	profiler := newClient(t, ready, "pprof")
	require.Equal(t, http.StatusOK, profiler.get("/debug/pprof/heap", nil))
	stranger := newClient(t, ready, "Mozilla/5.0 (X11)")
	require.Equal(t, http.StatusNotFound, stranger.get("/nothing-here", nil))

	require.ElementsMatch(t, []string{"wkperf:wkperf-wails", "wkperf:Go-http-client", "pprof:pprof", "other:Mozilla"}, clientKinds(r.status(time.Now())))
}

func TestAConnectionIsNeverTakenForALesserKindThanItWas(t *testing.T) {
	r, ready := startListening(t)
	tool := newClient(t, ready, "Go-http-client/1.1")
	// One connection serves both: the capture ID marks it as the profiling tool's, and the profile it then reads does not make it pprof.
	require.Equal(t, http.StatusOK, tool.get("/debug/pprof/heap", map[string]string{captureIDHeader: "cap-1"}))
	require.Equal(t, http.StatusOK, tool.get("/debug/pprof/goroutine?debug=1", nil))

	status := r.status(time.Now())
	require.Len(t, status.Clients, 1)
	require.Equal(t, ClientWKPerf, status.Clients[0].Kind)
	require.Equal(t, 1, status.Clients[0].Conns, "the transport reused its connection")
}

func TestOnlyAProgramThatSentTheCapabilityIsAClient(t *testing.T) {
	r, ready := startListening(t)
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ready.URL+"/debug/wkperf/clock", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer wrong")
	resp, err := (&http.Client{Transport: transport}).Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	require.Empty(t, r.status(time.Now()).Clients)
}

func TestAClientIsGoneWhenItsConnectionsClose(t *testing.T) {
	r, ready := startListening(t)
	// One program with two connections of its own: one client holding two connections.
	first := newClient(t, ready, "wkperf-wails/0.3")
	second := newClient(t, ready, "wkperf-wails/0.3")
	require.Equal(t, http.StatusOK, first.get("/debug/wkperf/clock", nil))
	require.Equal(t, http.StatusOK, second.get("/debug/wkperf/clock", nil))

	status := r.status(time.Now())
	require.Len(t, status.Clients, 1)
	require.Equal(t, 2, status.Clients[0].Conns)

	first.transport.CloseIdleConnections()
	require.Eventually(t, func() bool {
		clients := r.status(time.Now()).Clients
		return len(clients) == 1 && clients[0].Conns == 1
	}, 3*time.Second, 10*time.Millisecond)
	second.transport.CloseIdleConnections()
	require.Eventually(t, func() bool { return len(r.status(time.Now()).Clients) == 0 }, 3*time.Second, 10*time.Millisecond)
}

func TestTheNativeInspectorIsAClientAndAWebKitCapture(t *testing.T) {
	r := startRecorder(t)

	detach := r.AttachInspector()
	status := r.status(time.Now())
	require.Equal(t, []string{"inspector:"}, clientKinds(status))
	require.Len(t, status.Captures, 1)
	require.Equal(t, captureWebKit, status.Captures[0].Kind)
	require.Zero(t, status.Captures[0].DurationMS, "its length is the recorder tool's, not the host's")

	detach()
	detach()
	status = r.status(time.Now())
	require.Empty(t, status.Clients)
	require.Empty(t, status.Captures)

	// A host without a recorder has nothing to attach to, and says nothing.
	var none *Recorder
	none.AttachInspector()()
}

func TestACaptureInProgressIsInTheStatusWithTheLengthAskedFor(t *testing.T) {
	r := startRecorder(t)
	stopped := make(chan struct{})
	handler := r.timedCapture(captureCPU, "profile", 30, func(io.Writer) error { return nil }, func() { close(stopped) })
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/debug/pprof/profile?seconds=45", nil)
	require.NoError(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, doErr := http.DefaultClient.Do(req); doErr == nil {
			_ = resp.Body.Close()
		}
	}()

	require.Eventually(t, func() bool { return len(r.status(time.Now()).Captures) == 1 }, 3*time.Second, 5*time.Millisecond)
	status := r.status(time.Now())
	require.Equal(t, captureCPU, status.Captures[0].Kind)
	require.Equal(t, int64(45_000), status.Captures[0].DurationMS)
	require.GreaterOrEqual(t, status.UptimeMS, status.Captures[0].StartMS)

	cancel()
	<-done
	<-stopped
	require.Eventually(t, func() bool { return len(r.status(time.Now()).Captures) == 0 }, 3*time.Second, 5*time.Millisecond)
}

func TestProcessesAreTheCPUOfTheTimeBetweenReadingsAndTheMemoryHeld(t *testing.T) {
	r := startRecorder(t)
	at := r.zero

	reading := func(second int, cpu time.Duration, mib uint64) []ProcessSample {
		when := at.Add(time.Duration(second) * time.Second)
		return []ProcessSample{
			{Key: "host", Role: "host", PID: 10, CPUNS: uint64(cpu), RSS: mib << 20, At: when},
			{Key: "plugin:kube", Role: "plugin", Name: "kube", PID: 20, CPUNS: uint64(cpu) / 10, RSS: 50 << 20, At: when},
		}
	}
	r.ObserveProcesses(reading(0, 0, 300))
	r.ObserveProcesses(reading(1, 500*time.Millisecond, 301))
	r.ObserveProcesses(reading(2, 1500*time.Millisecond, 302))

	rows := r.status(time.Now()).Processes
	require.Len(t, rows, 2)
	require.Equal(t, "host", rows[0].Key, "in the order they were read")
	require.Equal(t, []float64{50, 100}, rows[0].CPU, "half a core, then a whole one: and none for the first reading, which has no time before it")
	require.Equal(t, []float64{300, 301, 302}, rows[0].RSS)
	require.Equal(t, 10, rows[0].PID)
	require.Equal(t, "kube", rows[1].Name)
	require.Equal(t, []float64{5, 10}, rows[1].CPU)

	// A process that is replaced under the same key starts a history of its own, and one that is gone leaves the list.
	next := reading(3, 0, 10)[:1]
	next[0].PID = 11
	r.ObserveProcesses(next)
	rows = r.status(time.Now()).Processes
	require.Len(t, rows, 1)
	require.Equal(t, 11, rows[0].PID)
	require.Equal(t, []float64{10}, rows[0].RSS)
	require.Empty(t, rows[0].CPU)
}

func TestASeriesKeepsTheLastMinuteInOrder(t *testing.T) {
	var s series
	require.Empty(t, s.read())
	for i := range historyLen + 25 {
		s.add(float64(i))
	}
	values := s.read()
	require.Len(t, values, historyLen)
	require.Equal(t, float64(25), values[0])
	require.Equal(t, float64(historyLen+24), values[historyLen-1])
}

func TestTheProcessListKeepsItsOldAnswerAndAddsTheProcesses(t *testing.T) {
	r, ready := startListening(t)
	r.ObserveProcesses([]ProcessSample{{Key: "host", Role: "host", PID: os.Getpid(), CPUNS: 1, RSS: 1 << 20, At: time.Now()}})
	tool := newClient(t, ready, "wkperf-wails/0.3")
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ready.URL+"/debug/wkperf/processes", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+ready.Token)
	resp, err := (&http.Client{Transport: tool.transport}).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	var answer map[string]json.RawMessage
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&answer))

	// What a recording already saves of it, unchanged: the host's parent and its attribution.
	require.Contains(t, answer, "parentPID")
	require.Contains(t, answer, "attribution")
	var rows []ProcessRow
	require.NoError(t, json.Unmarshal(answer["processes"], &rows))
	require.Len(t, rows, 1)
	require.Equal(t, "host", rows[0].Key)
}

func TestTheStatusIsTheShapeThePageReads(t *testing.T) {
	r := startRecorder(t)
	r.ObserveProcesses([]ProcessSample{{Key: "plugin:kube", Role: "plugin", Name: "kube", PID: 7, CPUNS: 0, RSS: 1 << 20, At: r.zero}})
	detach := r.AttachInspector()
	defer detach()
	data, err := json.Marshal(r.Service().Status())
	require.NoError(t, err)

	var shape map[string]any
	require.NoError(t, json.Unmarshal(data, &shape))
	require.ElementsMatch(t, []string{"seq", "uptimeMs", "trace", "clients", "captures", "processes"}, keys(shape))
	require.ElementsMatch(t, []string{"bytes", "events", "marks", "dropped", "rejected", "failed", "rate"}, keys(shape["trace"].(map[string]any)))
	require.ElementsMatch(t, []string{"kind", "conns", "sinceMs"}, keys(shape["clients"].([]any)[0].(map[string]any)))
	require.ElementsMatch(t, []string{"kind", "startMs", "durationMs"}, keys(shape["captures"].([]any)[0].(map[string]any)))
	require.ElementsMatch(t, []string{"key", "role", "name", "pid", "cpu", "rss"}, keys(shape["processes"].([]any)[0].(map[string]any)))

	// A list with nothing in it is an empty list, never null: the page reads its length.
	empty, err := json.Marshal(startRecorder(t).Service().Status())
	require.NoError(t, err)
	for _, list := range []string{`"clients":[]`, `"captures":[]`, `"processes":[]`, `"rate":[]`} {
		require.Contains(t, string(empty), list)
	}
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	return out
}

// ticks drives a publisher by hand, with the clock it is given, and holds what it told.
type ticks struct {
	r     *Recorder
	p     *publisher
	told  []Status
	names []string
}

func newTicks(t *testing.T) *ticks {
	t.Helper()
	r := startRecorder(t)
	h := &ticks{r: r}
	h.p = &publisher{recorder: r, lastKey: r.key(), emit: func(name string, data any) {
		h.names = append(h.names, name)
		status, ok := data.(Status)
		require.True(t, ok, "the payload is a Status value, as the registered event type asks")
		h.told = append(h.told, status)
	}}
	return h
}

func (h *ticks) at(seconds int) time.Time {
	return h.r.zero.Add(time.Duration(seconds) * time.Second)
}

func TestNothingIsToldWhileNothingChangesAndNoWindowWatches(t *testing.T) {
	h := newTicks(t)
	// A capture's whole length, with the trace growing and the processes busy: the bar draws none of it, so no window that shows only the bar is woken.
	for second := 1; second <= 120; second++ {
		h.r.Mark("host.busy")
		h.r.ObserveProcesses([]ProcessSample{{Key: "host", Role: "host", PID: 1, CPUNS: uint64(second) * 1e9, RSS: 1 << 20, At: h.at(second)}})
		require.False(t, h.p.tick(h.at(second)))
	}
	require.Empty(t, h.told)
}

func TestWhatTheBarDrawsIsToldOnceWhenItChanges(t *testing.T) {
	h := newTicks(t)
	require.False(t, h.p.tick(h.at(1)))

	detach := h.r.AttachInspector()
	require.True(t, h.p.tick(h.at(2)), "an Inspector attached: a client and a capture")
	require.False(t, h.p.tick(h.at(3)))
	require.False(t, h.p.tick(h.at(4)))
	detach()
	require.True(t, h.p.tick(h.at(5)), "and detached")
	require.False(t, h.p.tick(h.at(6)))

	require.Len(t, h.told, 2)
	require.Equal(t, []string{StatusEvent, StatusEvent}, h.names)
	require.Len(t, h.told[0].Clients, 1)
	require.Len(t, h.told[0].Captures, 1)
	require.Empty(t, h.told[1].Clients)
}

func TestARejectedBatchIsToldWhenNoWindowWatchesAndOnlyTheFirstTime(t *testing.T) {
	h := newTicks(t)
	require.False(t, h.p.tick(h.at(1)))

	// Nothing else moves and no window looks: a batch the recorder refused is the one fact that changed, and the bar draws it as a warning.
	require.Error(t, h.r.Service().Record([]ClientEvent{{Stage: "not a stage"}}))
	require.True(t, h.p.tick(h.at(2)))
	require.EqualValues(t, 1, h.told[0].Trace.Rejected)

	require.Error(t, h.r.Service().Record([]ClientEvent{{Stage: "not a stage"}}))
	require.False(t, h.p.tick(h.at(3)), "a second refusal is a number of the detail and not a change of the bar")
}

func TestTheNumberOfConnectionsOfAProgramIsNotWhatTheBarDraws(t *testing.T) {
	r, ready := startListening(t)
	p := &publisher{recorder: r, lastKey: r.key(), emit: func(string, any) {}}
	tool := newClient(t, ready, "wkperf-wails/0.3")
	require.Equal(t, http.StatusOK, tool.get("/debug/wkperf/clock", nil))
	require.True(t, p.tick(r.zero.Add(time.Second)))

	// Another connection of the same program changes the detail, not the bar.
	second := newClient(t, ready, "wkperf-wails/0.3")
	require.Equal(t, http.StatusOK, second.get("/debug/wkperf/clock", nil))
	require.False(t, p.tick(r.zero.Add(2*time.Second)))
}

func TestWatchingKeepsTheDetailComingEachTickForTheLeaseAndNoLonger(t *testing.T) {
	h := newTicks(t)
	h.r.watch("window-1", h.at(10))

	var told []int
	for second := 10; second <= 40; second++ {
		if h.p.tick(h.at(second)) {
			told = append(told, second)
		}
	}
	require.Equal(t, []int{10, 11, 12, 13, 14, 15, 16, 17}, told, "once a tick for the eight seconds of the lease, and none after it")
}

func TestAWatchThatIsAskedAgainOutlivesItsLease(t *testing.T) {
	h := newTicks(t)
	h.r.watch("window-1", h.at(0))
	require.True(t, h.p.tick(h.at(1)))
	h.r.watch("window-1", h.at(5))
	require.True(t, h.p.tick(h.at(9)), "the lease of the second ask runs to 13")
	require.True(t, h.p.tick(h.at(12)))
	require.False(t, h.p.tick(h.at(14)), "and then no page asked")
}

func TestAPageThatStopsShowingTheDetailEndsItAtOnceAndNotWhenItsLeaseRunsOut(t *testing.T) {
	h := newTicks(t)
	h.r.watch("lease-1", h.at(0))
	require.True(t, h.p.tick(h.at(1)))

	h.r.unwatch("lease-1")

	require.False(t, h.p.tick(h.at(2)), "one second into a lease of eight, the page said it stopped looking")
	require.False(t, h.p.tick(h.at(3)))
}

func TestEachLeaseIsItsOwnSoOneEndingDoesNotEndTheOthers(t *testing.T) {
	h := newTicks(t)
	h.r.watch("lease-1", h.at(0))
	h.r.watch("lease-2", h.at(0))

	h.r.unwatch("lease-1")
	require.True(t, h.p.tick(h.at(1)), "the second lease is still held")
	h.r.unwatch("lease-2")
	require.False(t, h.p.tick(h.at(2)), "and now none is")

	// A lease that is ended without having been held, or twice, changes nothing.
	h.r.unwatch("lease-3")
	h.r.unwatch("lease-2")
	require.False(t, h.p.tick(h.at(3)))
}

func TestTheEndOfALeaseThatRunsLateDoesNotEndTheLeaseOfTheOpenThatFollowedIt(t *testing.T) {
	h := newTicks(t)
	// The panel opened, closed, and opened again at once: the calls of each run on their own in the host, so the Unwatch of the first open can run after the Watch of the second.
	h.r.watch("lease-1", h.at(0))
	h.r.watch("lease-2", h.at(1))
	h.r.unwatch("lease-1")

	require.True(t, h.p.tick(h.at(2)), "the open that is on screen keeps its detail coming")
	h.r.unwatch("lease-2")
	require.False(t, h.p.tick(h.at(3)))
}

func TestTheLeasesAreBoundedWhateverThePagesCallThem(t *testing.T) {
	r := startRecorder(t)
	for lease := range 5 * maxLeases {
		r.watch(string(rune('A'+lease)), r.zero.Add(time.Duration(lease)*time.Millisecond))
	}
	require.LessOrEqual(t, len(r.live.leases), maxLeases)
	require.Contains(t, r.live.leases, string(rune('A'+5*maxLeases-1)), "the newest lease is held: the one that was to end first made room")

	// A lease with no name, or one too long to be a name, is given none.
	r.watch("", r.zero)
	r.watch(strings.Repeat("w", maxLeaseID+1), r.zero)
	require.LessOrEqual(t, len(r.live.leases), maxLeases)
	require.NotContains(t, r.live.leases, "")
}

func TestStatusesAreNumberedInTheOrderTheyWereHandedOut(t *testing.T) {
	h := newTicks(t)
	h.r.watch("window-1", h.at(0))
	require.True(t, h.p.tick(h.at(1)))
	handed := h.r.Service().Status()
	require.True(t, h.p.tick(h.at(3)))

	require.Less(t, h.told[0].Seq, handed.Seq)
	require.Less(t, handed.Seq, h.told[1].Seq)
}

func TestWatchingStartsTheLeaseOfTheWindowAndReadingOnceDoesNot(t *testing.T) {
	r := startRecorder(t)
	svc := r.Service()

	svc.Status()
	require.False(t, r.watching(time.Now()))
	svc.Watch("window-1")
	require.True(t, r.watching(time.Now()))
	svc.Unwatch("window-1")
	require.False(t, r.watching(time.Now()))
	svc.Watch("window-1")
	require.False(t, r.watching(time.Now().Add(watchLease+time.Second)))
}

func TestThePublisherStopsWhenTheRecorderCloses(t *testing.T) {
	r, err := Start(filepath.Join(t.TempDir(), "trace.ndjson"), "")
	require.NoError(t, err)
	r.watch("window-1", time.Now())
	tickSource := make(chan time.Time)
	var mu sync.Mutex
	var count int
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.publish(func(string, any) {
			mu.Lock()
			count++
			mu.Unlock()
		}, tickSource)
	}()

	tickSource <- r.zero.Add(time.Second)
	r.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the publisher still runs after the recorder closed")
	}
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, count)
}

func TestAStatusNeverCarriesTheCapability(t *testing.T) {
	r, ready := startListening(t)
	tool := newClient(t, ready, "wkperf-wails/0.3")
	require.Equal(t, http.StatusOK, tool.get("/debug/wkperf/clock", nil))
	data, err := json.Marshal(r.Service().Watch("window-1"))
	require.NoError(t, err)
	require.NotContains(t, string(data), ready.Token)
	require.NotContains(t, string(data), "Authorization")
}

func TestTheTraceIsRevealedByTheHostAndNeverByAPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace.ndjson")
	r, err := Start(path, "")
	require.NoError(t, err)
	t.Cleanup(r.Close)

	var started []reveal.Command
	r.revealer = reveal.NewWith(func(command reveal.Command) error {
		started = append(started, command)
		return nil
	}, nil)
	require.NoError(t, r.Service().RevealTrace())
	require.Len(t, started, 1)
	require.Contains(t, strings.Join(append([]string{started[0].CmdLine}, started[0].Args...), " "), filepath.Dir(path))

	r.revealer = reveal.NewServerWith(func(reveal.Command) error { return nil }, nil)
	require.ErrorContains(t, r.Service().RevealTrace(), "server-mode")
}

// benchPublisher is a publisher over a recorder with six processes that hold a minute of history each, an attached Inspector (a client and a capture), and `emit` for what it tells.
func benchPublisher(b *testing.B, emit func(data any)) (*Recorder, *publisher) {
	b.Helper()
	r, err := Start(filepath.Join(b.TempDir(), "trace.ndjson"), "")
	require.NoError(b, err)
	b.Cleanup(r.Close)
	b.Cleanup(r.AttachInspector())
	for second := range historyLen {
		samples := make([]ProcessSample, 0, 6)
		for _, key := range []string{"host", "plugin:kube", "plugin:aws", "plugin:containers", "webcontent", "gpu"} {
			samples = append(samples, ProcessSample{Key: key, Role: "plugin", PID: len(key), CPUNS: uint64(second) * 1e8, RSS: 300 << 20, At: r.zero.Add(time.Duration(second) * time.Second)})
		}
		r.ObserveProcesses(samples)
	}
	return r, &publisher{recorder: r, lastKey: r.key(), emit: func(_ string, data any) { emit(data) }}
}

// BenchmarkPublisherTick is the host's whole cost of one second of a watched status: the tick (the trace's series, the status, the key) and the JSON of the event as Wails sends it.
func BenchmarkPublisherTick(b *testing.B) {
	var bytes int
	r, p := benchPublisher(b, func(data any) {
		encoded, err := json.Marshal(data)
		if err != nil {
			b.Fatal(err)
		}
		bytes = len(encoded)
	})
	// The lease outlasts every iteration: the clock of the benchmark runs a second for each of them, and a lease of an hour would end after the first few thousand, after which the tick would tell nobody.
	r.watch("bench", r.zero.Add(50*365*24*time.Hour))

	b.ReportAllocs()
	second := 0
	for b.Loop() {
		second++
		p.tick(r.zero.Add(time.Duration(second) * time.Second))
	}
	b.ReportMetric(float64(bytes), "payload-bytes")
}

// BenchmarkPublisherTickWhenNobodyLooks is the host's whole cost of one second in which no window watches and nothing the bar draws changes, which is nearly every second of a capture: the trace's series and the key, and no status.
func BenchmarkPublisherTickWhenNobodyLooks(b *testing.B) {
	r, p := benchPublisher(b, func(any) { b.Fatal("a tick that tells nobody told") })

	b.ReportAllocs()
	second := 0
	for b.Loop() {
		second++
		p.tick(r.zero.Add(time.Duration(second) * time.Second))
	}
}
