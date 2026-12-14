package logsv2

import (
	"bytes"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// The benchmarks of this file are the host's rows of the logs comparison suite (docs/signals/budgets.md): what the
// host does with a batch of the plugin before the window has it, one row for each of the shapes of line the suite
// names, and what a session costs the host when nothing happens or the window does not answer. The rows that
// take time are in the nightly benchmark run; the ones that report what is held (BenchmarkStalledWindow,
// BenchmarkIdleSessions, BenchmarkWindowTable) are scenarios that run once:
//
//	go test ./backend/pkg/plugin/logsv2 -run '^$' -bench '^Benchmark(HostToWindow|WindowAppend|Throughput|HeadlessRead)$' -benchtime 500ms -count 5
//	go test ./backend/pkg/plugin/logsv2 -run '^$' -bench '^Benchmark(StalledWindow|IdleSessions|WindowTable)' -benchtime 1x

// benchShape is a kind of line of the comparison suite, and how many of them a batch of the plugin carries: a hundred,
// or one for a line that alone reaches the bytes of a batch.
type benchShape struct {
	name    string
	lines   int
	content func(i int) []byte
}

// benchPadded repeats filler after head until the content is size bytes long.
func benchPadded(head string, size int, filler string) []byte {
	var b bytes.Buffer
	b.Grow(size)
	b.WriteString(head)
	for b.Len() < size {
		b.WriteString(filler)
	}
	return b.Bytes()[:size]
}

// benchShapes are the shapes of the suite: a plain line, a structured one, one of the characters that JSON escapes
// (they cost the host's encoder six bytes each), a line of 4 KB and one of 1 MiB.
func benchShapes() []benchShape {
	return []benchShape{
		{name: "plain-120B", lines: 100, content: func(i int) []byte {
			return benchPadded(fmt.Sprintf("GET /api/v1/orders/%06d 200 ", i), 120, "served from the cache for the caller ")
		}},
		{name: "json-167B", lines: 100, content: func(i int) []byte {
			head := fmt.Sprintf(`{"level":"info","ts":"2026-01-01T00:00:00Z","n":%06d,"msg":"`, i)
			tail := `","status":200}`
			return append(benchPadded(head, 167-len(tail), "processed batch of orders "), tail...)
		}},
		{name: "escapes-120B", lines: 100, content: func(i int) []byte {
			return benchPadded(fmt.Sprintf(`<a href="/o/%06d">x</a> & `, i), 120, `<b>1 < 2 && 3 > 2</b> & `)
		}},
		{name: "4KB", lines: 100, content: func(i int) []byte {
			return benchPadded(fmt.Sprintf("payload %06d ", i), 4<<10, "lorem ipsum dolor sit amet ")
		}},
		{name: "1MiB", lines: 1, content: func(i int) []byte {
			return benchPadded(fmt.Sprintf("payload %06d ", i), 1<<20, "lorem ipsum dolor sit amet ")
		}},
	}
}

// batch is a batch of the shape as the plugin sends it for source n: its lines have no level, as the lines of a source do, and the
// first batch of a source carries its entry.
func (s benchShape) batch(n uint32, withEntry bool) *sdklogs.LogLineBatch {
	b := &sdklogs.LogLineBatch{Lines: make([]sdklogs.LogLine, s.lines)}
	if withEntry {
		b.Sources = []sdklogs.SourceEntry{{
			N: n, Ref: sdklogs.SourceRef{ID: "pod-1"}, Label: "pod-1/main",
			Labels: map[string]string{"pod": "pod-1", "container": "main", "node": "node-1"},
		}}
	}
	for i := range b.Lines {
		b.Lines[i] = sdklogs.LogLine{
			N: n, TimestampMicros: 1_767_225_600_123_456 + int64(i), Content: s.content(i), Origin: sdklogs.LogLineOriginCurrent,
		}
	}
	return b
}

// benchWindow is the window of a benchmark: it counts what it is sent, and, once it has the sink of the session, acknowledges
// every payload of lines at once, as the quickest runtime would.
type benchWindow struct {
	payloads atomic.Int64
	bytes    atomic.Int64
	progress chan struct{}
	sink     atomic.Pointer[windowSink]
}

func newBenchWindow() *benchWindow { return &benchWindow{progress: make(chan struct{}, 1)} }

func (w *benchWindow) Emit(topic string, data ...any) {
	payload, _ := data[0].(string)
	w.payloads.Add(1)
	w.bytes.Add(int64(len(payload)))
	if sink := w.sink.Load(); sink != nil && strings.HasPrefix(topic, linesTopicPrefix) {
		sink.ack(seqOf(payload))
	}
	select {
	case w.progress <- struct{}{}:
	default:
	}
}

// seqOf is the number of a payload of lines, which the JSON of the payload opens with.
func seqOf(payload string) uint64 {
	const prefix = `{"seq":`
	var seq uint64
	for _, c := range []byte(strings.TrimPrefix(payload, prefix)) {
		if c < '0' || c > '9' {
			break
		}
		seq = seq*10 + uint64(c-'0')
	}
	return seq
}

// await returns once the window has been sent n payloads, which the host does without its help.
func (w *benchWindow) await(b testing.TB, n int64) {
	b.Helper()
	deadline := time.NewTimer(awaitLimit)
	defer deadline.Stop()
	for w.payloads.Load() < n {
		select {
		case <-w.progress:
		case <-deadline.C:
			b.Fatalf("the window was sent %d payloads, not %d", w.payloads.Load(), n)
		}
	}
}

// benchHost is a controller that serves one plugin, the fake provider of the tests, with a window that counts.
type benchHost struct {
	b        testing.TB
	ctrl     *controller
	window   *benchWindow
	provider *fakeProvider
	front    *frontWindow
}

func newBenchHost(b testing.TB, options ...func(*controller)) *benchHost {
	b.Helper()
	h := &benchHost{b: b, window: newBenchWindow(), provider: newFakeProvider(b), front: newFrontWindow(1)}
	ctrl, ok := NewController(logging.NewNop(), &fakeConnections{}).(*controller)
	require.True(b, ok, "NewController returns the controller")
	ctrl.emitter = h.window
	ctrl.ctx = b.Context()
	for _, option := range options {
		option(ctrl)
	}
	h.ctrl = ctrl
	b.Cleanup(func() { _ = ctrl.ServiceShutdown() })
	return h
}

func (h *benchHost) startPlugin() {
	h.b.Helper()
	require.NoError(h.b, h.ctrl.OnPluginStart(testPlugin, config.PluginMeta{ID: testPlugin}, backendOf(h.provider)))
}

// create opens a session for the front window, and lets the window acknowledge its payloads unless ack is false.
func (h *benchHost) create(ack bool) string {
	h.b.Helper()
	id := uuid.NewString()
	_, err := h.ctrl.CreateSession(h.front.calling(h.b.Context()), testPlugin, testConnection, sdklogs.CreateSessionOptions{
		SessionID: id,
		Origins:   []sdklogs.SourceOrigin{{ResourceKey: "workload", ResourceID: "w1"}},
		Selection: sdklogs.DefaultSelection(),
		Options:   sdklogs.LogSessionOptions{Follow: true},
	})
	require.NoError(h.b, err)
	if ack {
		h.window.sink.Store(h.sink(id))
	}
	return id
}

// sink is the sink of a session of the host.
func (h *benchHost) sink(id string) *windowSink {
	h.ctrl.mu.RLock()
	defer h.ctrl.mu.RUnlock()
	sink, ok := h.ctrl.sessions[id].sink.(*windowSink)
	require.True(h.b, ok, "the session has a window")
	return sink
}

// bareSink is the sink of a window with no goroutine that sends: what it seals stays in its queue until a benchmark takes it,
// as the goroutine that sends would.
func bareSink(b testing.TB) *windowSink {
	b.Helper()
	ctrl, ok := NewController(logging.NewNop(), &fakeConnections{}).(*controller)
	require.True(b, ok, "NewController returns the controller")
	return &windowSink{ctrl: ctrl, pluginID: testPlugin, id: "bench", wake: make(chan struct{}, 1), table: make(map[uint32]entryJSON)}
}

// benchTake takes the payload the sink sealed, and leaves it with nothing queued.
func (w *windowSink) benchTake() *linesPayload {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.queue) == 0 {
		return nil
	}
	payload := w.queue[0].lines
	w.queue[0] = queued{}
	w.queue, w.queuedLines, w.queuedSize = w.queue[:0], 0, 0
	return payload
}

// BenchmarkWindowAppend measures what the host does with a batch of the plugin to make it a payload for the window: it
// turns each line into the line the window is sent (a copy of its text) and seals the payload that holds them. Nothing of what is
// sealed is encoded or sent.
func BenchmarkWindowAppend(b *testing.B) {
	for _, shape := range benchShapes() {
		b.Run(shape.name, func(b *testing.B) {
			w := bareSink(b)
			w.batch(shape.batch(1, true))
			w.benchTake()
			next := shape.batch(1, false)
			b.ReportAllocs()
			for b.Loop() {
				w.batch(next)
				w.benchTake()
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*shape.lines), "ns/line")
		})
	}
}

// BenchmarkHostToWindow measures what the host does for a batch of the plugin, from the batch to what each open window
// is given: the payload is built (as BenchmarkWindowAppend measures), encoded to JSON and made a string, as the
// goroutine that sends does, and then, for each window that is open, Wails v3.1.0 encodes the event again, with the
// payload as a string inside it, and holds a copy for the page to fetch. It reports the bytes of the host's JSON
// for a line and the bytes of what the window is given, and as every benchmark does, the time, bytes and
// allocations of the batch. What the webview does with the event is not in it: no window is open.
func BenchmarkHostToWindow(b *testing.B) {
	for _, windows := range []int{1, 3} {
		b.Run(fmt.Sprintf("windows=%d", windows), func(b *testing.B) {
			for _, shape := range benchShapes() {
				b.Run(shape.name, func(b *testing.B) { benchHostToWindow(b, windows, shape) })
			}
		})
	}
}

// benchHostToWindow is one cell of BenchmarkHostToWindow: the batches of one shape, given to `windows` windows.
func benchHostToWindow(b *testing.B, windows int, shape benchShape) {
	w := bareSink(b)
	w.batch(shape.batch(1, true))
	w.benchTake()
	next := shape.batch(1, false)
	var hostBytes, windowBytes int
	// text and parked keep what the loop makes of a payload alive until the loop is done.
	var text string
	var parked []byte
	b.ReportAllocs()
	for b.Loop() {
		w.batch(next)
		data, err := json.Marshal(w.benchTake())
		if err != nil {
			b.Fatal(err)
		}
		text = string(data)
		hostBytes = len(text)
		for range windows {
			event := &application.CustomEvent{Name: topicLines("bench"), Data: text}
			wire := event.ToJSON()
			windowBytes = len(wire)
			parked = []byte(wire)
		}
	}
	runtime.KeepAlive(text)
	runtime.KeepAlive(parked)
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*shape.lines), "ns/line")
	b.ReportMetric(float64(hostBytes)/float64(shape.lines), "host-json-B/line")
	b.ReportMetric(float64(windowBytes)/float64(shape.lines), "window-json-B/line")
}

// BenchmarkThroughput lets the plugin run ahead of the window by at most throughputAhead payloads and throughputBytes.
const (
	throughputAhead = 128
	throughputBytes = 4 << 20
)

// BenchmarkThroughput measures the host as a whole for the batches of one plugin's stream: a frame of a hundred lines
// (or one line of a mebibyte) goes from the plugin's stream through the controller to its session's sink, is encoded
// by the goroutine of the session and reaches the window, which acknowledges what it takes in. The batches come as
// fast as the host takes them: the plugin runs ahead of the window by a bounded number of payloads, under the host's
// bounds on the payloads that wait (256, and 8 MiB), because the host drops the lines of a payload that does not fit.
func BenchmarkThroughput(b *testing.B) {
	for _, shape := range benchShapes() {
		b.Run(shape.name, func(b *testing.B) {
			h := newBenchHost(b)
			h.startPlugin()
			session := h.create(true)
			h.provider.send(batchOf(session, []sdklogs.SourceEntry{entry(1, "pod-1", false)}))
			frame := sdklogs.StreamOutput{SessionID: session, Batch: shape.batch(1, false)}
			h.provider.send(frame)
			h.window.await(b, 1)
			lead := int64(min(throughputAhead, max(1, throughputBytes/(shape.lines*len(shape.content(0))))))
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				h.provider.send(frame)
				if ahead := int64(i) + 2 - lead; ahead > 0 {
					h.window.await(b, ahead)
				}
			}
			h.window.await(b, int64(b.N)+1)
			b.StopTimer()
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*shape.lines), "ns/line")
			b.ReportMetric(float64(shape.lines)*float64(b.N)/b.Elapsed().Seconds(), "lines/s")
		})
	}
}

// BenchmarkHeadlessRead measures a read of the logs of one resource for the host's own consumers (the MCP relay's logs
// tool): a session that does not follow, on the plugin's stream, which sends `lines` lines of 120 bytes in
// batches of a hundred and ends, and the read keeps the last `tail`, in the shape of contract v1's headless
// read, within the bound on its bytes. Besides the time and allocations of a read it reports the bytes of
// the result as the tool encodes it.
func BenchmarkHeadlessRead(b *testing.B) {
	for _, c := range []struct{ tail, lines int }{{200, 1000}, {5000, 20000}} {
		b.Run(fmt.Sprintf("tail=%d", c.tail), func(b *testing.B) { benchHeadlessRead(b, c.tail, c.lines) })
	}
}

// benchHeadlessRead is one cell of BenchmarkHeadlessRead: a read that keeps the last `tail` of `lines` lines.
func benchHeadlessRead(b *testing.B, tail, lines int) {
	h := newBenchHost(b)
	h.startPlugin()
	h.ctrl.SetReferenceAdmitter((&nativeAdmission{}).admit)
	h.provider.create = headlessCreate(h, benchHeadlessLines(lines))
	request := aHeadlessRequest()
	request.TailLines = int64(tail)
	var kept, resultBytes int
	b.ReportAllocs()
	for b.Loop() {
		result, err := h.ctrl.ReadResourceLogs(b.Context(), testPlugin, request)
		if err != nil {
			b.Fatal(err)
		}
		kept = len(result.Lines)
		encoded, err := json.Marshal(result)
		if err != nil {
			b.Fatal(err)
		}
		resultBytes = len(encoded)
	}
	b.ReportMetric(float64(kept), "lines-kept")
	b.ReportMetric(float64(resultBytes), "result-B")
}

// benchHeadlessLines are the `count` lines of 120 bytes that the plugin's stream sends for a headless read.
func benchHeadlessLines(count int) []sdklogs.LogLine {
	content := benchShapes()[0].content
	lines := make([]sdklogs.LogLine, count)
	for i := range lines {
		lines[i] = sdklogs.LogLine{
			N:               1,
			TimestampMicros: 1_767_225_600_000_000 + int64(i)*1000,
			Content:         content(i),
			Origin:          sdklogs.LogLineOriginCurrent,
		}
	}
	return lines
}

// headlessCreate is the plugin's session creation for a headless read: it sends the lines in batches of a hundred,
// and ends the session.
func headlessCreate(
	h *benchHost, lines []sdklogs.LogLine,
) func(*sdktypes.PluginContext, sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
	return func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		for start := 0; start < len(lines); start += 100 {
			var entries []sdklogs.SourceEntry
			if start == 0 {
				entries = []sdklogs.SourceEntry{entry(1, "pod-1", false)}
			}
			h.provider.send(batchOf(opts.SessionID, entries, lines[start:min(start+100, len(lines))]...))
		}
		h.provider.send(completed(opts.SessionID))
		h.provider.settle()
		return &sdklogs.Session{ID: opts.SessionID, Options: opts.Options, Status: sdklogs.SessionActive}, nil
	}
}

// benchSettled is the memory of the process once the garbage is gone.
func benchSettled() runtime.MemStats {
	var stats runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&stats)
	return stats
}

// BenchmarkStalledWindow has a plugin send 10,000 lines a second, in batches of a hundred, for 30 seconds of the
// controller's clock to a window that takes the payloads it is sent and acknowledges none, and reports what the host holds
// at the end: its heap, the payloads waiting and the payloads the window has not acknowledged, the lines it dropped
// and the longest the plugin waited for the host to take a frame (it is not asked to wait for the window).
func BenchmarkStalledWindow(b *testing.B) {
	const payloads = 30 * 100
	var heap uint64
	var waiting, unacknowledged, dropped int
	var longest time.Duration
	for b.Loop() {
		clock := newFakeClock()
		h := newBenchHost(b, func(c *controller) { c.clock = clock })
		h.startPlugin()
		session := h.create(false)
		h.provider.send(batchOf(session, []sdklogs.SourceEntry{entry(1, "pod-1", false)}))
		frame := sdklogs.StreamOutput{SessionID: session, Batch: benchShapes()[0].batch(1, false)}
		before := benchSettled()
		for range payloads {
			begun := time.Now()
			h.provider.send(frame)
			longest = max(longest, time.Since(begun))
			clock.Advance(10 * time.Millisecond)
		}
		// Let the goroutine that sends take what it may, and wait until it has nothing more to give.
		for last, steady := int64(-1), 0; steady < 4; {
			time.Sleep(25 * time.Millisecond)
			if now := h.window.payloads.Load(); now == last {
				steady++
			} else {
				last, steady = now, 0
			}
		}
		after := benchSettled()
		heap = after.HeapInuse - before.HeapInuse
		sink := h.sink(session)
		sink.mu.Lock()
		held := sink.queuedLines
		for _, taken := range sink.inflight {
			if taken.size > 0 {
				held++
			}
		}
		waiting, unacknowledged = len(sink.queue), len(sink.inflight)
		dropped = payloads*100 - held*100
		sink.mu.Unlock()
	}
	b.ReportMetric(float64(heap)/(1<<20), "heap-MiB")
	b.ReportMetric(float64(waiting), "waiting-payloads")
	b.ReportMetric(float64(unacknowledged), "unacknowledged-payloads")
	b.ReportMetric(float64(dropped), "dropped-lines")
	b.ReportMetric(float64(longest.Microseconds()), "longest-send-us")
}

// BenchmarkIdleSessions opens 100 sessions that no one writes to and reports what the host holds for them: the goroutines
// and the heap of a session, and the timers that wait on the clock.
func BenchmarkIdleSessions(b *testing.B) {
	const sessions = 100
	var goroutines, timers int
	var heap uint64
	for b.Loop() {
		clock := newFakeClock()
		h := newBenchHost(b, func(c *controller) { c.clock = clock })
		h.startPlugin()
		before, base := benchSettled(), runtime.NumGoroutine()
		for range sessions {
			h.create(false)
		}
		after := benchSettled()
		goroutines, timers, heap = runtime.NumGoroutine()-base, clock.pending(), after.HeapInuse-before.HeapInuse
	}
	b.ReportMetric(float64(goroutines)/sessions, "goroutines/session")
	b.ReportMetric(float64(timers), "timers")
	b.ReportMetric(float64(heap)/sessions, "heap-B/session")
}

// BenchmarkWindowTable has the plugin describe one new source for every line of a session, as a long follow does when
// its pods come and go, and reports what the session's table of sources keeps for each row: the sink keeps a row
// for the life of the session, and none of it is dropped when lines are.
func BenchmarkWindowTable(b *testing.B) {
	for _, rows := range []int{2000, 20000} {
		b.Run(fmt.Sprintf("rows=%d", rows), func(b *testing.B) {
			var heap uint64
			var kept int
			for b.Loop() {
				w := bareSink(b)
				before := benchSettled()
				for n := 1; n <= rows; n++ {
					id := fmt.Sprintf("api-7d9c8b5f5-x%05d", n)
					w.batch(&sdklogs.LogLineBatch{
						Sources: []sdklogs.SourceEntry{{
							N: uint32(n), Ref: sdklogs.SourceRef{ID: id}, Label: id + "/main",
							Labels: map[string]string{"pod": id, "container": "main", "node": "node-1"},
						}},
						Lines: []sdklogs.LogLine{{N: uint32(n), TimestampMicros: int64(n), Content: []byte("started"), Origin: sdklogs.LogLineOriginCurrent}},
					})
					w.benchTake()
				}
				after := benchSettled()
				heap, kept = after.HeapInuse-before.HeapInuse, len(w.table)
				runtime.KeepAlive(w)
			}
			b.ReportMetric(float64(kept), "table-rows")
			b.ReportMetric(float64(heap)/float64(max(kept, 1)), "heap-B/row")
		})
	}
}
