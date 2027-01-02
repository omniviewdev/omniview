package desktop_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The benchmarks of this file and of e2e_bench_test.go are the host's rows of docs/logengine/budgets.md. SIGNALS_TRANSPORT=fetch has a session hold its large payloads,
// as a window that asks for that transport does; without it every payload is in its event.

func benchFetch() bool { return os.Getenv("SIGNALS_TRANSPORT") == "fetch" }

// BenchmarkCachedQuery is the host's side of a window's round trip for a query that the hub answers from what it kept:
// decode, admit, read and encode. It leaves out the transport of Wails.
func BenchmarkCachedQuery(b *testing.B) {
	provider := hubtest.NewFake()
	provider.SetCatalog(fixtureCatalog())
	provider.OnQuery(answerQuery)
	service := newBenchService(b, provider).service
	ctx := context.WithValue(b.Context(), windowKey{}, invocation.NewScope(invocation.KindWindow))
	request := queryOf(subjectOne, `"load"`, currentWindow)
	if _, err := service.Query(ctx, request); err != nil {
		b.Fatal(err)
	}
	var took []int64
	b.ReportAllocs()
	for b.Loop() {
		begun := time.Now()
		answer, queryErr := service.Query(ctx, request)
		took = append(took, time.Since(begun).Microseconds())
		if queryErr != nil || len(answer.Frames) != 1 {
			b.Fatal("no answer")
		}
	}
	slices.Sort(took)
	b.ReportMetric(percentile(took, 0.95), "p95-ms")
}

// percentile is the nearest-rank percentile of sorted values, in milliseconds when they are microseconds.
func percentile(sorted []int64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := max(int(float64(len(sorted))*p+0.9999999)-1, 0)
	return float64(sorted[min(rank, len(sorted)-1)]) / 1000
}

// benchShape is a kind of line, and how many of them a frame carries.
type benchShape struct {
	name    string
	lines   int
	content func(i int) []byte
}

func benchPadded(head string, size int, filler string) []byte {
	var b bytes.Buffer
	b.Grow(size)
	b.WriteString(head)
	for b.Len() < size {
		b.WriteString(filler)
	}
	return b.Bytes()[:size]
}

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

// frame is the first frame of a session for the shape: it brings the source and the subject that its lines are of.
func (s benchShape) frame(b testing.TB, origin signals.QuerySubject, at signals.Stream) signals.Frame {
	b.Helper()
	builder := signals.NewLogs(signals.LogsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: &at, Rows: s.lines, Bytes: 0})
	subject, err := builder.AddSubject(origin.PluginID, origin.Subject)
	require.NoError(b, err)
	source, err := builder.AddSource("main", subject, true)
	require.NoError(b, err)
	for i := range s.lines {
		builder.Line(signals.Line{Source: source, Time: 1_767_225_600_123_456 + int64(i), Body: s.content(i), Severity: "", Origin: "", Replay: false})
	}
	frame, err := builder.Frame()
	require.NoError(b, err)
	return frame
}

// queueSink gives a queue what a live session of the hub delivers, as the service of the windows does.
type queueSink struct{ queue *desktop.Queue }

func (s queueSink) Frame(frame signals.Frame)         { s.queue.Frame(frame) }
func (s queueSink) Report(event signals.SessionEvent) { s.queue.Report(event) }
func (s queueSink) End(cause hub.EndCause)            { s.queue.End(string(cause)) }

// benchHost is a hub with a streaming provider of the tests, and the service whose sessions are what its windows read.
type benchHost struct {
	b        testing.TB
	hub      *hub.Hub
	provider *hubtest.StreamFake
	service  *desktop.Service
	windows  *realm

	mu sync.Mutex
	// emits is what takes the payloads of each topic.
	emits map[string]func(string)
}

const benchEvents = "app.events"

func newBenchHost(b testing.TB) *benchHost {
	b.Helper()
	provider := hubtest.NewStreamFake()
	applies := signals.Applies{Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}}
	provider.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{
		{ID: "lines", Kind: signals.KindLogs, Source: hubtest.Source(hubtest.Alpha), Stream: true, Applies: applies},
		{ID: benchEvents, Kind: signals.KindEvents, Source: hubtest.Source(hubtest.Alpha), Stream: true, Applies: applies},
	}})
	h := newBenchService(b, provider)
	h.provider = provider
	return h
}

// newBenchService is the service of a hub with the provider.
func newBenchService(b testing.TB, provider signals.Provider) *benchHost {
	b.Helper()
	made, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: provider}, Policy: hubtest.Policy(nil)})
	require.NoError(b, err)
	b.Cleanup(made.Close)
	h := &benchHost{b: b, hub: made, provider: nil, service: nil, windows: newRealm(), mu: sync.Mutex{}, emits: map[string]func(string){}}
	h.service, err = desktop.New(desktop.Config{
		Hub: made, Windows: h.windows, Retired: h.windows.onRetire,
		Admit: func(
			ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference,
		) (context.Context, error) {
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit: func(topic, payload string) {
			h.mu.Lock()
			emit := h.emits[topic]
			h.mu.Unlock()
			emit(payload)
		},
	})
	require.NoError(b, err)
	b.Cleanup(func() { assert.NoError(b, h.service.ServiceShutdown()) })
	return h
}

// benchLog is a log that is open in a window of its own, as one window holds no more than its share of them.
type benchLog struct {
	host    *benchHost
	window  context.Context //nolint:containedctx // The window of the log.
	session string
}

func (l *benchLog) ack(seq uint64) {
	if err := l.host.service.Ack(l.window, l.session, seq); err != nil {
		l.host.b.Error(err)
	}
}

// read is the payload itself, which the page memory holds when it was fetched, and how many bytes of it were.
func (l *benchLog) read(payload string, page *[]byte) (string, int) {
	held, isHeld := desktop.Held(l.host.service, l.session, seqOf(payload))
	if !isHeld {
		return payload, 0
	}
	*page = append((*page)[:0], held...)
	return view(*page), len(held)
}

// openLog opens the n'th log, whose payloads go to emit.
func (h *benchHost) openLog(n int, emit func(*benchLog, string)) *benchLog {
	h.b.Helper()
	log := &benchLog{
		host: h, window: context.WithValue(h.b.Context(), windowKey{}, invocation.NewScope(invocation.KindWindow)), session: sessionNamed(n),
	}
	h.mu.Lock()
	h.emits["signals/"+log.session] = func(payload string) { emit(log, payload) }
	h.mu.Unlock()
	request := linesOpen(log.session)
	if benchFetch() {
		request = fetching(request)
	}
	_, err := h.service.OpenLog(log.window, request)
	require.NoError(h.b, err)
	return log
}

// last is the provider's side of the session that was opened last.
func (h *benchHost) last() *hubtest.Session {
	sessions := h.provider.Sessions()
	return sessions[len(sessions)-1]
}

// openEvents opens a session of events whose frames go into a new queue of the config.
func (h *benchHost) openEvents(config desktop.QueueConfig) *desktop.Queue {
	h.b.Helper()
	queue, err := desktop.NewQueue(config)
	require.NoError(h.b, err)
	h.b.Cleanup(func() {
		queue.Close()
		queue.Wait()
	})
	_, err = h.hub.Open(h.b.Context(), invocation.NewScope(invocation.KindWindow).Principal(), hub.LiveRequest{
		Origin: hubtest.Subject(hubtest.Alpha, "a", "things", "a"), Signal: benchEvents, Kind: signals.KindEvents, Selection: signals.DefaultSelection(), Follow: true,
	}, queueSink{queue})
	require.NoError(h.b, err)
	return queue
}

// deliver has the provider send the frame at the session's next numbers.
func deliver(b testing.TB, provided *hubtest.Session, frame signals.Frame) {
	seq := provided.Sink.Next().Seq
	frame.Meta.Seq = &seq
	if err := provided.Sink.Send(provided.Context, frame); err != nil {
		b.Fatal(err)
	}
}

// begin sends the first frame of the shape, which brings its tables, and returns the frame that is sent from then on.
func begin(b testing.TB, provided *hubtest.Session, shape benchShape) signals.Frame {
	b.Helper()
	first := shape.frame(b, provided.Request.Origin, provided.Sink.Next())
	require.NoError(b, provided.Sink.Send(provided.Context, first))
	next := first
	next.Meta.Subjects, next.Meta.Sources = nil, nil
	return next
}

// seqOf is the number of a payload, which its JSON opens with.
func seqOf(payload string) uint64 {
	rest := strings.TrimPrefix(payload, `{"seq":`)
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	seq, _ := strconv.ParseUint(rest[:end], 10, 64)
	return seq
}

// linesIn is how many lines a payload of a log holds: each has a digit for its level.
func linesIn(payload string) int {
	const levels = `"levels":"`
	at := strings.Index(payload, levels)
	if at < 0 {
		return 0
	}
	return strings.IndexByte(payload[at+len(levels):], '"')
}

// BenchmarkHostToWindow is what the host does for a frame of the plugin, from the provider's send to what each open window is given: the hub admits it, the log holds and
// reads its lines, the reader writes its payload, and for each window Wails encodes the event and holds a copy for the page. A payload that the session holds is, for each
// window, the notice in the event and a copy of the payload, which is what the request of the page is answered with.
func BenchmarkHostToWindow(b *testing.B) {
	for _, windows := range []int{1, 3} {
		b.Run(fmt.Sprintf("windows=%d", windows), func(b *testing.B) {
			for _, shape := range benchShapes() {
				b.Run(shape.name, func(b *testing.B) { benchHostToWindow(b, windows, shape) })
			}
		})
	}
}

func benchHostToWindow(b *testing.B, windows int, shape benchShape) {
	h := newBenchHost(b)
	sent := make(chan string, throughputAhead)
	log := h.openLog(1, func(_ *benchLog, payload string) { sent <- payload })
	provided := h.last()
	next := begin(b, provided, shape)
	var hostBytes, windowBytes int
	// parked keeps what the loop makes of an event alive until the loop is done. page is the memory of the one page that reads a held payload: it is used again for every
	// payload, so that what the page holds is not counted as the host's.
	var parked, page []byte
	var fetchedBytes int
	// take gives the windows what the reader sent of a frame, and acknowledges it.
	take := func() {
		hostBytes, windowBytes, fetchedBytes = 0, 0, 0
		for lines := 0; lines < shape.lines; {
			payload := <-sent
			// Every window is sent the event. Only the one that opened the session has its key, and reads a held payload, which the host writes as it holds it.
			read, held := log.read(payload, &page)
			lines += linesIn(read)
			hostBytes += len(payload) + held
			for range windows {
				event := &application.CustomEvent{Name: "signals/bench", Data: payload}
				wire := event.ToJSON()
				parked = []byte(wire)
				windowBytes += len(wire)
			}
			fetchedBytes += held
			log.ack(seqOf(payload))
		}
	}
	take()
	b.ReportAllocs()
	for b.Loop() {
		deliver(b, provided, next)
		take()
	}
	runtime.KeepAlive(parked)
	runtime.KeepAlive(page)
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*shape.lines), "ns/line")
	b.ReportMetric(float64(hostBytes)/float64(shape.lines), "host-json-B/line")
	b.ReportMetric(float64(windowBytes)/float64(windows*shape.lines), "window-json-B/line")
	b.ReportMetric(float64(fetchedBytes)/float64(shape.lines), "fetched-B/line")
}

// BenchmarkThroughput lets the plugin run ahead of the window by at most throughputAhead frames and throughputBytes.
const (
	throughputAhead = 128
	throughputBytes = 4 << 20
)

// view is the bytes as a string, without a copy of them. They are not changed while it is used.
func view(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }

// takingWindow counts the lines that it is sent and acknowledges every payload at once, as the quickest runtime would.
type takingWindow struct {
	lines    atomic.Int64
	progress chan struct{}
	// page is the memory of the page that reads a held payload, used again for each. A reader sends one payload at a time.
	page []byte
}

func (w *takingWindow) emit(log *benchLog, payload string) {
	seq := seqOf(payload)
	payload, _ = log.read(payload, &w.page)
	w.lines.Add(int64(linesIn(payload)))
	log.ack(seq)
	select {
	case w.progress <- struct{}{}:
	default:
	}
}

// await returns once the window has taken in n lines.
func (w *takingWindow) await(b testing.TB, n int64) {
	for w.lines.Load() < n {
		select {
		case <-w.progress:
		case <-time.After(30 * time.Second):
			b.Fatalf("the window took %d of %d lines", w.lines.Load(), n)
		}
	}
}

// BenchmarkThroughput is the host as a whole for the frames of one session, as fast as it takes them: the hub admits each, the log holds its lines, the reader writes and
// sends them, and the window acknowledges the payload. The plugin runs ahead of the window by a bounded number of frames.
func BenchmarkThroughput(b *testing.B) {
	for _, shape := range benchShapes() {
		b.Run(shape.name, func(b *testing.B) {
			h := newBenchHost(b)
			window := &takingWindow{progress: make(chan struct{}, 1), page: nil}
			h.openLog(1, window.emit)
			provided := h.last()
			next := begin(b, provided, shape)
			per := int64(shape.lines)
			window.await(b, per)
			lead := int64(min(throughputAhead, max(1, throughputBytes/(shape.lines*len(shape.content(0))))))
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				deliver(b, provided, next)
				if ahead := int64(i) + 2 - lead; ahead > 0 {
					window.await(b, ahead*per)
				}
			}
			window.await(b, (int64(b.N)+1)*per)
			b.StopTimer()
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*shape.lines), "ns/line")
			b.ReportMetric(float64(shape.lines)*float64(b.N)/b.Elapsed().Seconds(), "lines/s")
		})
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

// BenchmarkStalledWindow is 3,000 frames of 100 lines of 120 bytes, which is 30 seconds at 10,000 lines a second, for a window that takes what it is sent and acknowledges
// none. It reports the heap of the host at the end, the lines that wait in the log, the payloads that the window has not acknowledged, and the longest that the plugin waited
// for the host to take a frame.
func BenchmarkStalledWindow(b *testing.B) {
	const frames = 3000
	shape := benchShapes()[0]
	var heap uint64
	var taken, payloads atomic.Int64
	var longest time.Duration
	for b.Loop() {
		taken.Store(0)
		payloads.Store(0)
		h := newBenchHost(b)
		var page []byte
		h.openLog(1, func(log *benchLog, payload string) {
			payloads.Add(1)
			payload, _ = log.read(payload, &page)
			taken.Add(int64(linesIn(payload)))
		})
		provided := h.last()
		next := begin(b, provided, shape)
		before := benchSettled()
		for range frames {
			begun := time.Now()
			deliver(b, provided, next)
			longest = max(longest, time.Since(begun))
		}
		after := benchSettled()
		heap = after.HeapInuse - min(after.HeapInuse, before.HeapInuse)
		runtime.KeepAlive(h)
	}
	b.ReportMetric(float64(heap)/(1<<20), "heap-MiB")
	b.ReportMetric(float64((frames+1)*shape.lines)-float64(taken.Load()), "waiting-lines")
	b.ReportMetric(float64(payloads.Load()), "unacknowledged-payloads")
	b.ReportMetric(float64(longest.Microseconds()), "longest-send-us")
}

// BenchmarkStalledWindowEvents is the same window for events that come one to a frame, 30,000 of them, each new: what waits of such a frame is its row and what the queue
// keeps to know it again. The queue sends what it may between two frames, so the counts are the same in every run.
func BenchmarkStalledWindowEvents(b *testing.B) {
	const frames = 30_000
	var heap uint64
	var waiting, unacknowledged int
	var longest time.Duration
	for b.Loop() {
		h := newBenchHost(b)
		queue := h.openEvents(desktop.QueueConfig{Emit: func(string) {}, Fetch: benchFetch()})
		provided := h.last()
		origin := provided.Request.Origin
		require.NoError(b, provided.Sink.Send(provided.Context,
			hubtest.EventsFrame(hubtest.Source(hubtest.Alpha), provided.Sink.Next(), origin, 1_767_225_600_000_000)))
		before := benchSettled()
		for i := range frames {
			at := provided.Sink.Next()
			builder := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: &at, Rows: 1})
			builder.Event(signals.Event{
				Time: 1_767_225_600_000_001 + int64(i), Last: 0, Severity: "warning", Reason: "Restarted", Message: "the process ended and was started again",
				Subject: 0, Count: 0, ID: "event-" + strconv.Itoa(i), Origin: "",
			})
			frame, err := builder.Frame()
			require.NoError(b, err)
			begun := time.Now()
			deliver(b, provided, frame)
			longest = max(longest, time.Since(begun))
			queue.Wait()
		}
		after := benchSettled()
		heap = after.HeapInuse - min(after.HeapInuse, before.HeapInuse)
		waiting, unacknowledged = queue.HeldRows(), queue.Unacknowledged()
		runtime.KeepAlive(queue)
	}
	b.ReportMetric(float64(heap)/(1<<20), "heap-MiB")
	b.ReportMetric(float64(waiting), "waiting-rows")
	b.ReportMetric(float64(unacknowledged), "unacknowledged-payloads")
	b.ReportMetric(float64(longest.Microseconds()), "longest-send-us")
}

// BenchmarkIdleSessions opens 100 logs that no one writes to and reports what the host holds for each: the goroutines and the heap.
func BenchmarkIdleSessions(b *testing.B) {
	const sessions = 100
	var goroutines int
	var heap uint64
	for b.Loop() {
		h := newBenchHost(b)
		before, base := benchSettled(), runtime.NumGoroutine()
		for n := range sessions {
			h.openLog(n+1, func(*benchLog, string) {})
		}
		after := benchSettled()
		goroutines, heap = runtime.NumGoroutine()-base, after.HeapInuse-min(after.HeapInuse, before.HeapInuse)
	}
	b.ReportMetric(float64(goroutines)/sessions, "goroutines/session")
	b.ReportMetric(float64(heap)/sessions, "heap-B/session")
}
