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
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The benchmarks of this file and of e2e_bench_test.go are the host's rows of the logs comparison suite for signals (docs/signals/budgets.md, "Host delivery"). They
// have the names and the shapes of the rows of backend/pkg/plugin/logsv2, so that benchstat pairs them. SIGNALS_TRANSPORT=fetch has a session hold its large payloads,
// as a window that asks for that transport does; without it every payload is in its event.
//
//	scripts/signals/logs-compare.sh host-signals

func benchFetch() bool { return os.Getenv("SIGNALS_TRANSPORT") == "fetch" }

// BenchmarkCachedQuery is the host's side of a window's round trip for a query that the hub answers from what it kept:
// decode, admit, read and encode. It leaves out the transport of Wails.
func BenchmarkCachedQuery(b *testing.B) {
	provider := hubtest.NewFake()
	provider.SetCatalog(fixtureCatalog())
	provider.OnQuery(answerQuery)
	h, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: provider}, Policy: hubtest.Policy(nil)})
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()
	windows := accesstest.NewWindows()
	service, err := desktop.New(desktop.Config{
		Hub: h, Windows: windows,
		Admit: func(
			ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference,
		) (context.Context, error) {
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit:    func(string, string) {},
		Retired: func(func(*invocation.Scope)) {},
	})
	if err != nil {
		b.Fatal(err)
	}
	ctx := windows.Authenticate(b.Context())
	request := queryOf(subjectOne, `"load"`, currentWindow)
	if _, err = service.Query(ctx, request); err != nil {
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

// benchShape is a kind of line of the comparison suite, and how many of them a frame carries: the shapes of the rows of logs v2, byte for byte.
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

// benchHost is a hub with a streaming provider of the tests, whose sessions deliver into queues.
type benchHost struct {
	b        testing.TB
	hub      *hub.Hub
	provider *hubtest.StreamFake
}

const benchEvents = "app.events"

func newBenchHost(b testing.TB) *benchHost {
	b.Helper()
	provider := hubtest.NewStreamFake()
	applies := signals.Applies{Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}}
	provider.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{
		{ID: "app.logs", Kind: signals.KindLogs, Source: hubtest.Source(hubtest.Alpha), Stream: true, Applies: applies},
		{ID: benchEvents, Kind: signals.KindEvents, Source: hubtest.Source(hubtest.Alpha), Stream: true, Applies: applies},
	}})
	h, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: provider}, Policy: hubtest.Policy(nil)})
	require.NoError(b, err)
	b.Cleanup(h.Close)
	return &benchHost{b: b, hub: h, provider: provider}
}

// open opens a session of the signal, for a window of its own as one window holds no more than its share of them, whose frames go into a new queue of the config, and
// returns the queue and the provider's side.
func (h *benchHost) open(signal string, config desktop.QueueConfig) (*desktop.Queue, *hubtest.Session) {
	h.b.Helper()
	queue, err := desktop.NewQueue(config)
	require.NoError(h.b, err)
	h.b.Cleanup(func() {
		queue.Close()
		queue.Wait()
	})
	_, err = h.hub.Open(h.b.Context(), invocation.NewScope(invocation.KindWindow).Principal(), hub.LiveRequest{
		Origin: hubtest.Subject(hubtest.Alpha, "a", "things", "a"), Signal: signal, Selection: signals.DefaultSelection(), Follow: true,
	}, queueSink{queue})
	require.NoError(h.b, err)
	sessions := h.provider.Sessions()
	return queue, sessions[len(sessions)-1]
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

// manualTimers keeps the one flush that a queue arms, for the benchmark to run at once.
type manualTimers struct {
	due   func()
	armed int
}

type stoppedTimer struct{}

func (stoppedTimer) Stop() bool { return true }

func (t *manualTimers) AfterFunc(_ time.Duration, f func()) desktop.Timer {
	t.due, t.armed = f, t.armed+1
	return stoppedTimer{}
}

func (t *manualTimers) fire() {
	if due := t.due; due != nil {
		t.due = nil
		due()
	}
}

func realTimers(d time.Duration, f func()) desktop.Timer { return time.AfterFunc(d, f) }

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

// rowsIn is how many rows the frames of a payload hold.
func rowsIn(payload string) int {
	rows := 0
	for rest := payload; ; {
		frame := strings.Index(rest, `{"k":"`)
		if frame < 0 {
			return rows
		}
		rest = rest[frame:]
		at := strings.Index(rest, `"r":`)
		if at < 0 {
			return rows
		}
		rest = rest[at+len(`"r":`):]
		for len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9' {
			n := 0
			for len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9' {
				n, rest = n*10+int(rest[0]-'0'), rest[1:]
			}
			rows += n
		}
	}
}

// BenchmarkWindowAppend is what the queue does with a frame to make it the payloads that it asks for. Unlike the row of logs v2 it writes the JSON of the lines here.
func BenchmarkWindowAppend(b *testing.B) {
	for _, shape := range benchShapes() {
		b.Run(shape.name, func(b *testing.B) {
			queue, err := desktop.NewQueue(desktop.QueueConfig{Emit: func(string) {}, AfterFunc: realTimers, Fetch: false})
			require.NoError(b, err)
			frame := shape.frame(b, hubtest.Subject(hubtest.Alpha, "a", "things", "a"), signals.Stream{Seq: 1, FirstSubject: 0, FirstSource: 0})
			b.ReportAllocs()
			for b.Loop() {
				if prepareErr := queue.Prepare(&frame); prepareErr != nil {
					b.Fatal(prepareErr)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*shape.lines), "ns/line")
		})
	}
}

// BenchmarkHostToWindow is what the host does for a frame of the plugin, from the provider's send to what each open window is given: the hub admits it, the queue writes
// its payload, and for each window Wails encodes the event and holds a copy for the page. A payload that the session holds is, for each window, the notice in the event
// and a copy of the payload, which is what the request of the page is answered with.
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
	timers := &manualTimers{due: nil, armed: 0}
	var sent []string
	queue, provided := h.open("app.logs", desktop.QueueConfig{
		Emit: func(payload string) { sent = append(sent, payload) }, AfterFunc: timers.AfterFunc, Fetch: benchFetch(),
	})
	next := begin(b, provided, shape)
	var hostBytes, windowBytes int
	// parked keeps what the loop makes of an event alive until the loop is done. page is the memory of the one page that reads a held payload: it is used again for every
	// payload, so that what the page holds is not counted as the host's.
	var parked, page []byte
	var fetchedBytes int
	// take gives the windows what the queue sent, and acknowledges it. The queue's sender has ended, so what it wrote is read here.
	take := func() {
		timers.fire()
		queue.Wait()
		if len(sent) == 0 {
			b.Fatal("nothing was sent")
		}
		hostBytes, windowBytes, fetchedBytes = 0, 0, 0
		var last uint64
		for _, payload := range sent {
			last = seqOf(payload)
			// Every window is sent the event. Only the one that opened the session has its key, and reads a held payload, which the host writes as it holds it.
			held, _ := queue.Held(last)
			hostBytes += len(payload) + len(held)
			for range windows {
				event := &application.CustomEvent{Name: "signals/bench", Data: payload}
				wire := event.ToJSON()
				parked = []byte(wire)
				windowBytes += len(wire)
			}
			page = append(page[:0], held...)
			fetchedBytes += len(held)
		}
		sent = sent[:0]
		queue.Ack(last)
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
	queue    atomic.Pointer[desktop.Queue]
	lines    atomic.Int64
	dropped  atomic.Bool
	progress chan struct{}
	// page is the memory of the page that reads a held payload, used again for each. The queue has one sender.
	page []byte
}

func (w *takingWindow) emit(payload string) {
	queue := w.queue.Load()
	seq := seqOf(payload)
	if held, isHeld := queue.Held(seq); isHeld {
		w.page = append(w.page[:0], held...) // The page reads it from the host.
		payload = view(w.page)
	}
	if strings.Contains(payload, `"dropped":`) {
		w.dropped.Store(true)
	}
	w.lines.Add(int64(rowsIn(payload)))
	queue.Ack(seq)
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
			b.Fatalf("the window took %d of %d lines; dropped: %t", w.lines.Load(), n, w.dropped.Load())
		}
	}
}

// BenchmarkThroughput is the host as a whole for the frames of one session, as fast as it takes them: the hub admits each, the queue writes and sends it, and the window
// acknowledges it. The plugin runs ahead of the window by a bounded number of frames, under the queue's bounds, past which it drops.
func BenchmarkThroughput(b *testing.B) {
	for _, shape := range benchShapes() {
		b.Run(shape.name, func(b *testing.B) {
			h := newBenchHost(b)
			window := &takingWindow{progress: make(chan struct{}, 1), page: nil}
			queue, provided := h.open("app.logs", desktop.QueueConfig{Emit: window.emit, AfterFunc: realTimers, Fetch: benchFetch()})
			window.queue.Store(queue)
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
			require.False(b, window.dropped.Load(), "the window was told of dropped lines")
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

// stalledRows has a plugin send `frames` frames to a window that takes what it is sent and acknowledges none, and reports what the host holds at the end: its heap, the
// rows that wait, the payloads that the window has not acknowledged, the rows that are gone and the longest the plugin waited for the host to take a frame. The queue
// sends what it may between two frames, so the counts are the same in every run.
func stalledRows(b *testing.B, signal string, frames, rows int, first func(*hubtest.Session) func(int) signals.Frame) {
	var heap uint64
	var waiting, unacknowledged, dropped int
	var longest time.Duration
	for b.Loop() {
		h := newBenchHost(b)
		timers := &manualTimers{due: nil, armed: 0}
		var taken, payloads atomic.Int64
		var queue atomic.Pointer[desktop.Queue]
		made, provided := h.open(signal, desktop.QueueConfig{
			Emit: func(payload string) {
				payloads.Add(1)
				if held, isHeld := queue.Load().Held(seqOf(payload)); isHeld {
					taken.Add(int64(rowsIn(view(held))))
					return
				}
				taken.Add(int64(rowsIn(payload)))
			},
			AfterFunc: timers.AfterFunc, Fetch: benchFetch(),
		})
		queue.Store(made)
		next := first(provided)
		before := benchSettled()
		for i := range frames {
			frame := next(i)
			begun := time.Now()
			deliver(b, provided, frame)
			longest = max(longest, time.Since(begun))
			timers.fire()
			// The queue's sender takes what it may before the next frame comes, so that what is held does not depend on the machine.
			made.Wait()
		}
		made.Wait()
		after := benchSettled()
		heap = after.HeapInuse - min(after.HeapInuse, before.HeapInuse)
		waiting, unacknowledged = made.HeldRows(), int(payloads.Load())
		// The frame that brought the tables is a row too.
		dropped = (frames+1)*rows - int(taken.Load()) - waiting
		runtime.KeepAlive(made)
	}
	b.ReportMetric(float64(heap)/(1<<20), "heap-MiB")
	b.ReportMetric(float64(waiting), "waiting-rows")
	b.ReportMetric(float64(unacknowledged), "unacknowledged-payloads")
	b.ReportMetric(float64(dropped), "dropped-rows")
	b.ReportMetric(float64(longest.Microseconds()), "longest-send-us")
}

// BenchmarkStalledWindow is the lines that logs v2's row sends: 3,000 frames of 100 lines of 120 bytes, which is 30 seconds at 10,000 lines a second.
func BenchmarkStalledWindow(b *testing.B) {
	shape := benchShapes()[0]
	stalledRows(b, "app.logs", 3000, shape.lines, func(provided *hubtest.Session) func(int) signals.Frame {
		next := begin(b, provided, shape)
		return func(int) signals.Frame { return next }
	})
}

// BenchmarkStalledWindowEvents is the same window for events that come one to a frame, 30,000 of them, each new: what waits of such a frame is its row and what the queue
// keeps to know it again.
func BenchmarkStalledWindowEvents(b *testing.B) {
	stalledRows(b, benchEvents, 30_000, 1, func(provided *hubtest.Session) func(int) signals.Frame {
		origin := provided.Request.Origin
		require.NoError(b, provided.Sink.Send(provided.Context,
			hubtest.EventsFrame(hubtest.Source(hubtest.Alpha), provided.Sink.Next(), origin, 1_767_225_600_000_000)))
		return func(i int) signals.Frame {
			at := provided.Sink.Next()
			builder := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: &at, Rows: 1})
			builder.Event(signals.Event{
				Time: 1_767_225_600_000_001 + int64(i), Last: 0, Severity: "warning", Reason: "Restarted", Message: "the process ended and was started again",
				Subject: 0, Count: 0, ID: "event-" + strconv.Itoa(i), Origin: "",
			})
			frame, err := builder.Frame()
			if err != nil {
				b.Fatal(err)
			}
			return frame
		}
	})
}

// BenchmarkIdleSessions opens 100 sessions that no one writes to and reports what the host holds for them: the goroutines and the heap of a session, and the timers
// that were armed.
func BenchmarkIdleSessions(b *testing.B) {
	const sessions = 100
	var goroutines, armed int
	var heap uint64
	for b.Loop() {
		h := newBenchHost(b)
		timers := &manualTimers{due: nil, armed: 0}
		before, base := benchSettled(), runtime.NumGoroutine()
		for range sessions {
			h.open("app.logs", desktop.QueueConfig{Emit: func(string) {}, AfterFunc: timers.AfterFunc, Fetch: benchFetch()})
		}
		after := benchSettled()
		goroutines, armed, heap = runtime.NumGoroutine()-base, timers.armed, after.HeapInuse-min(after.HeapInuse, before.HeapInuse)
	}
	b.ReportMetric(float64(goroutines)/sessions, "goroutines/session")
	b.ReportMetric(float64(armed), "timers")
	b.ReportMetric(float64(heap)/sessions, "heap-B/session")
}
