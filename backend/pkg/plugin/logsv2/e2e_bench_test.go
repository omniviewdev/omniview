package logsv2

import (
	"context"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/utils"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// The end-to-end rows of the logs comparison suite, as far as Go goes: a source that writes lines at a set rate
// with the time it wrote each at its start, read by the SDK's manager in a plugin, carried over gRPC on a unix
// socket (as go-plugin carries it), taken by the host's controller and encoded for a window that acknowledges as
// the runtime does. What the window does with a payload after the host emitted it (Wails, the page) is not in
// it: the page's side of the rows is measured in a browser (docs/signals/budgets.md, "Browser rows").
//
// A cell runs for seconds of the real clock, so these are hand-run rows and not in the nightly run:
//
//	go test ./backend/pkg/plugin/logsv2 -run '^$' -bench '^Benchmark(EndToEnd|LowRate)' -benchtime 1x

// endToEndSize is the bytes of the content of a line of the end-to-end rows, after the time that starts it.
const endToEndSize = 120

// rateStream is the stream of a source that writes a line every `period`, the first when it opened: a read gives
// the lines that are due, waiting for the next one when none is, so a reader that is behind reads what piled up,
// as a pipe gives it. The time at the start of a line is the time the line was due, so what a window finds, when it
// takes the line in, is how long the line was on its way.
//
// The SDK reads the time at the start of the line and sends it as the line's time, which is what the window
// measures against.
type rateStream struct {
	start    time.Time
	period   time.Duration
	next     int64
	pending  []byte
	scratch  []byte
	filler   []byte
	produced *atomic.Int64
	late     *atomic.Int64
	closed   chan struct{}
	once     sync.Once
}

func (s *rateStream) Read(p []byte) (int, error) {
	if len(s.pending) > 0 {
		n := copy(p, s.pending)
		s.pending = s.pending[n:]
		return n, nil
	}
	var due int64
	for {
		select {
		case <-s.closed:
			return 0, io.ErrClosedPipe
		default:
		}
		now := time.Now()
		due = int64(now.Sub(s.start)/s.period) + 1
		if s.next < due {
			s.late.Store(max(s.late.Load(), int64(now.Sub(s.start.Add(time.Duration(s.next)*s.period)))))
			break
		}
		time.Sleep(min(s.start.Add(time.Duration(s.next)*s.period).Sub(now), 5*time.Millisecond))
	}
	n, count := 0, int64(0)
	for s.next < due && n < len(p) {
		at := s.start.Add(time.Duration(s.next) * s.period)
		line := at.UTC().AppendFormat(s.scratch[:0], "2006-01-02T15:04:05.000000Z")
		line = append(line, ' ')
		line = append(line, s.filler[:endToEndSize]...)
		line = append(line, '\n')
		s.scratch = line
		taken := copy(p[n:], line)
		n += taken
		if taken < len(line) {
			s.pending = append(s.pending[:0], line[taken:]...)
		}
		s.next++
		count++
	}
	s.produced.Add(count)
	return n, nil
}

func (s *rateStream) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// endToEndWindow is a window that measures: for every line of a payload it takes the microseconds from the line's time
// to now, and it acknowledges the payloads as the runtime does, the first at once and then at most every 250 ms.
type endToEndWindow struct {
	measuring atomic.Bool
	payloads  atomic.Int64
	lines     atomic.Int64
	dropped   atomic.Int64
	sink      atomic.Pointer[windowSink]

	mu        sync.Mutex
	latencies []int64
	lastAck   time.Time
}

func (w *endToEndWindow) Emit(topic string, data ...any) {
	if !strings.HasPrefix(topic, linesTopicPrefix) {
		return
	}
	now := time.Now()
	payload, _ := data[0].(string)
	if w.measuring.Load() {
		w.measure(payload, now)
	}
	if sink := w.sink.Load(); sink != nil && w.ackDue(now) {
		sink.ack(seqOf(payload))
	}
}

// measure takes the latency of every line of a payload that reached the window at `now`.
func (w *endToEndWindow) measure(payload string, now time.Time) {
	w.payloads.Add(1)
	var latencies []int64
	for rest := payload; ; {
		i := strings.Index(rest, `"ts":`)
		if i < 0 {
			break
		}
		rest = rest[i+len(`"ts":`):]
		end := strings.IndexByte(rest, ',')
		if end < 0 {
			break
		}
		if micros, err := strconv.ParseInt(rest[:end], 10, 64); err == nil && micros > 0 {
			latencies = append(latencies, now.UnixMicro()-micros)
		}
	}
	w.lines.Add(int64(len(latencies)))
	if strings.Contains(payload, `"dropped"`) {
		w.dropped.Add(1)
	}
	w.mu.Lock()
	w.latencies = append(w.latencies, latencies...)
	w.mu.Unlock()
}

// ackDue reports whether the window acknowledges at `now`, the first payload at once and then at most every 250 ms.
func (w *endToEndWindow) ackDue(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	due := now.Sub(w.lastAck) >= 250*time.Millisecond
	if due {
		w.lastAck = now
	}
	return due
}

// benchLease is the connection registry of the plugin in the benchmarks: it leases any connection for the length of a call.
type benchLease struct{}

func (benchLease) WithConnection(
	ctx context.Context, route resourcev2.AccessRoute, fn func(context.Context, sdktypes.Connection) error,
) error {
	return fn(ctx, sdktypes.Connection{ID: route.Connection, Data: map[string]any{"configured": true}})
}

// percentile is the nearest-rank percentile of sorted values, in milliseconds when they are microseconds.
func percentile(sorted []int64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := max(int(float64(len(sorted))*p+0.9999999)-1, 0)
	return float64(sorted[min(rank, len(sorted)-1)]) / 1000
}

// runEndToEnd runs one cell: `sources` sources that write `rate` lines a second between them, for `warm` and then
// for `measure`, and reports what the window took in during the second part.
func runEndToEnd(b *testing.B, rate float64, sources int, warm, measure time.Duration) {
	b.Helper()
	var produced, late atomic.Int64
	period := time.Duration(float64(time.Second) * float64(sources) / rate)
	filler := []byte(strings.Repeat("served from the cache for the caller ", 8))
	srcs := make([]sdklogs.LogSource, sources)
	for i := range srcs {
		id := fmt.Sprintf("s%02d", i+1)
		srcs[i] = sdklogs.LogSource{
			ID: id, Kind: "container", Label: id, Labels: map[string]string{"pod": id, "container": "c", "node": "n1"},
			Rank: []int64{int64(i + 1)}, Default: true, Instance: "i-" + id,
		}
	}
	manager, err := sdklogs.NewManager(sdklogs.ManagerConfig{
		Logger: logging.NewNop(),
		Resources: map[string]sdklogs.LogResource{"workload": {
			Resolve: func(*sdktypes.PluginContext, sdklogs.ResolveRequest) (*sdklogs.ResolveResult, error) {
				return &sdklogs.ResolveResult{Sources: srcs}, nil
			},
			Dimensions: []sdklogs.SourceDimension{{Key: "pod", Label: "Pod"}, {Key: "container", Label: "Container"}, {Key: "node", Label: "Node"}},
		}},
		Kinds: map[string]sdklogs.SourceKind{"container": {
			Open: func(*sdktypes.PluginContext, sdklogs.OpenRequest) (io.ReadCloser, error) {
				return &rateStream{start: time.Now(), period: period, filler: filler, produced: &produced, late: &late, closed: make(chan struct{})}, nil
			},
		}},
	})
	require.NoError(b, err)
	manager.BindConnectionContextProvider(benchLease{})

	socket := filepath.Join(b.TempDir(), "log.sock")
	listener, err := net.Listen("unix", socket)
	require.NoError(b, err)
	server := grpc.NewServer(utils.RegisterServerOpts(nil, logging.NewNop())...)
	require.NoError(b, (&sdklogs.Plugin{Impl: manager}).GRPCServer(nil, server))
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("unix://"+socket, append(sdk.GRPCDialOptionsWithLogger(logging.NewNop()), grpc.WithTransportCredentials(insecure.NewCredentials()))...)
	require.NoError(b, err)
	client, err := (&sdklogs.Plugin{}).GRPCClient(b.Context(), nil, conn)
	require.NoError(b, err)

	window := &endToEndWindow{}
	ctrl, ok := NewController(logging.NewNop(), &fakeConnections{}).(*controller)
	require.True(b, ok)
	ctrl.emitter, ctrl.ctx = window, b.Context()
	front := newFrontWindow(1)
	require.NoError(b, ctrl.OnPluginStart(testPlugin, config.PluginMeta{ID: testPlugin}, backendOf(client)))
	defer func() {
		_ = ctrl.ServiceShutdown()
		server.Stop()
		_ = conn.Close()
		manager.Close()
	}()

	id := uuid.NewString()
	_, err = ctrl.CreateSession(front.calling(b.Context()), testPlugin, testConnection, sdklogs.CreateSessionOptions{
		SessionID: id,
		Origins:   []sdklogs.SourceOrigin{{ResourceKey: "workload", ResourceID: "w1"}},
		Selection: sdklogs.DefaultSelection(),
		Limit:     int32(sources),
		Options:   sdklogs.LogSessionOptions{Follow: true},
	})
	require.NoError(b, err)
	ctrl.mu.RLock()
	sink, ok := ctrl.sessions[id].sink.(*windowSink)
	ctrl.mu.RUnlock()
	require.True(b, ok)
	window.sink.Store(sink)

	time.Sleep(warm)
	window.measuring.Store(true)
	producedBefore, cpuBefore, begun := produced.Load(), processCPU(), time.Now()
	late.Store(0)
	time.Sleep(measure)
	window.measuring.Store(false)
	elapsed, cpu, made := time.Since(begun), processCPU()-cpuBefore, produced.Load()-producedBefore

	window.mu.Lock()
	latencies := slices.Clone(window.latencies)
	window.mu.Unlock()
	slices.Sort(latencies)
	seconds := elapsed.Seconds()
	b.ReportMetric(float64(window.lines.Load())/seconds, "taken-lines/s")
	b.ReportMetric(float64(made)/seconds, "written-lines/s")
	b.ReportMetric(float64(window.dropped.Load()), "payloads-with-drops")
	b.ReportMetric(percentile(latencies, 0.50), "p50-ms")
	b.ReportMetric(percentile(latencies, 0.95), "p95-ms")
	b.ReportMetric(percentile(latencies, 0.99), "p99-ms")
	b.ReportMetric(float64(late.Load())/1e6, "reader-lag-max-ms")
	if cpu > 0 {
		b.ReportMetric(float64(cpu)/float64(elapsed)*100, "cpu-%-of-one-core")
	}
	b.ReportMetric(float64(len(latencies)), "lines-timed")
}

// BenchmarkEndToEnd runs the cells of the suite's end-to-end row: 1,000, 10,000 and 50,000 lines a second between 1
// and 20 sources, 120 bytes each. A cell holds when the window takes in as many lines as the sources wrote, no
// payload says it dropped lines, and the p95 of the time from a line's time to its payload reaching the window
// stays where the first seconds put it. A cell that cannot hold is reported as it ran: what it took in, and how
// far behind its readers were (reader-lag-max-ms).
func BenchmarkEndToEnd(b *testing.B) {
	for _, rate := range []float64{1_000, 10_000, 50_000} {
		for _, sources := range []int{1, 20} {
			b.Run(fmt.Sprintf("rate=%d/sources=%d", int(rate), sources), func(b *testing.B) {
				for b.Loop() {
					runEndToEnd(b, rate, sources, 2*time.Second, 6*time.Second)
				}
			})
		}
	}
}

// BenchmarkLowRate is the same pipe with one source that writes a line every 500 ms, for 40 seconds: the time a
// line waits for the batches of the SDK (20 ms) and of the host (50 ms), and for the pipe between them.
func BenchmarkLowRate(b *testing.B) {
	for b.Loop() {
		runEndToEnd(b, 2, 1, time.Second, 40*time.Second)
	}
}
