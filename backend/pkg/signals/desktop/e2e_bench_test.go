//go:build unix

package desktop_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/signals/logs"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/utils"
)

// The end-to-end rows of the comparison suite for signals, as far as Go goes, in the shape of the rows of logs v2: a source that writes lines at a set rate with the
// time it wrote each at its start, read by the SDK's logs provider in a plugin, carried over gRPC on a unix socket (as go-plugin carries it), admitted by the hub and
// written by the queue for a window that acknowledges as the runtime does. What the window does with a payload after the host emitted it (Wails, the page) is not in it.
//
//	go test ./backend/pkg/signals/desktop -run '^$' -bench '^Benchmark(EndToEnd|LowRate)' -benchtime 1x

// endToEndSize is the bytes of the content of a line of the end-to-end rows, after the time that starts it.
const endToEndSize = 120

// rateStream is the stream of a source that writes a line every `period`, the first when it opened, as the rows of logs v2 have it: a read gives the lines that are
// due, and waits for the next one when none is.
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
			// The largest of every source: the sources read at once, so a larger value is not written over.
			lag := int64(now.Sub(s.start.Add(time.Duration(s.next) * s.period)))
			for largest := s.late.Load(); lag > largest; largest = s.late.Load() {
				if s.late.CompareAndSwap(largest, lag) {
					break
				}
			}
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

// endToEndProvider is the SDK's logs as a provider of one signal.
type endToEndProvider struct {
	*sdklogs.Service

	catalog signals.Catalog
}

func (p endToEndProvider) Describe(context.Context, signals.DescribeRequest) (signals.Catalog, error) {
	return p.catalog, nil
}

// endToEndWindow is a window that measures: for every line of a payload it takes the microseconds from the line's time to now, and it acknowledges the payloads as the
// runtime does, the first at once and then at most every 250 ms.
type endToEndWindow struct {
	measuring atomic.Bool
	lines     atomic.Int64
	dropped   atomic.Int64
	queue     atomic.Pointer[desktop.Queue]

	mu        sync.Mutex
	latencies []int64
	lastAck   time.Time
}

func (w *endToEndWindow) emit(payload string) {
	now := time.Now()
	queue := w.queue.Load()
	seq := seqOf(payload)
	if w.measuring.Load() {
		if held, isHeld := queue.Held(seq); isHeld {
			w.measure(string(held), now)
		} else {
			w.measure(payload, now)
		}
	}
	if w.ackDue(now) {
		queue.Ack(seq)
	}
}

// times is the start of the column of a frame's times, which are the first as it is and then the steps between them.
const times = `{"n":"time","t":"time","d":[`

func (w *endToEndWindow) measure(payload string, now time.Time) {
	var latencies []int64
	for rest := payload; ; {
		i := strings.Index(rest, times)
		if i < 0 {
			break
		}
		rest = rest[i+len(times):]
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			break
		}
		var at int64
		for column := rest[:end]; column != ""; {
			var step string
			step, column, _ = strings.Cut(column, ",")
			if micros, err := strconv.ParseInt(step, 10, 64); err == nil {
				at += micros
				if at > 0 {
					latencies = append(latencies, now.UnixMicro()-at)
				}
			}
		}
		rest = rest[end:]
	}
	w.lines.Add(int64(len(latencies)))
	if strings.Contains(payload, `"dropped":`) {
		w.dropped.Add(1)
	}
	w.mu.Lock()
	w.latencies = append(w.latencies, latencies...)
	w.mu.Unlock()
}

func (w *endToEndWindow) ackDue(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	due := now.Sub(w.lastAck) >= 250*time.Millisecond
	if due {
		w.lastAck = now
	}
	return due
}

// processCPU is the CPU time the process has used so far, user and system together.
func processCPU() time.Duration {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return 0
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

// runEndToEnd runs one cell: `sources` sources that write `rate` lines a second between them, for `warm` and then for `measure`, and reports what the window took in
// during the second part.
func runEndToEnd(b *testing.B, rate float64, sources int, warm, measure time.Duration) {
	b.Helper()
	var produced, late atomic.Int64
	period := time.Duration(float64(time.Second) * float64(sources) / rate)
	filler := []byte(strings.Repeat("served from the cache for the caller ", 8))
	listed := make([]sdklogs.LogSource, sources)
	for i := range listed {
		id := fmt.Sprintf("s%02d", i+1)
		listed[i] = sdklogs.LogSource{
			ID: id, Kind: "process", Label: id, Labels: map[string]string{"unit": id, "part": "c", "host": "n1"},
			Rank: []int64{int64(i + 1)}, Default: true, Instance: "i-" + id,
		}
	}
	logs, err := sdklogs.NewService(sdklogs.ProviderOptions{
		Resources: map[string]sdklogs.Resource{"things": {
			Resolve: func(context.Context, sdklogs.ResolveRequest) (*sdklogs.ResolveResult, error) {
				return &sdklogs.ResolveResult{Sources: listed, Events: nil}, nil
			},
			Dimensions: []sdklogs.Dimension{{Key: "unit", Label: "Unit"}, {Key: "part", Label: "Part"}, {Key: "host", Label: "Host"}},
		}},
		Kinds: map[string]sdklogs.Kind{"process": {
			Open: func(context.Context, sdklogs.OpenRequest) (io.ReadCloser, error) {
				return &rateStream{start: time.Now(), period: period, filler: filler, produced: &produced, late: &late, closed: make(chan struct{})}, nil
			},
		}},
	})
	require.NoError(b, err)
	provider := endToEndProvider{Service: logs, catalog: signals.Catalog{Descriptors: []signals.Descriptor{{
		// The source that the SDK's logs says in its frames, which the hub holds a frame to.
		ID: "app.logs", Kind: signals.KindLogs, Source: signals.Source{PluginID: hubtest.Alpha, ConnectionID: "a", Native: true}, Stream: true,
		Applies: signals.Applies{Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
	}}}}

	// The path of a unix socket is short, and that of a benchmark's own directory holds its name.
	directory, err := os.MkdirTemp("", "s") //nolint:usetesting // b.TempDir is too long for the path of a socket.
	require.NoError(b, err)
	defer func() { _ = os.RemoveAll(directory) }()
	socket := filepath.Join(directory, "s.sock")
	listener, err := net.Listen("unix", socket)
	require.NoError(b, err)
	server := grpc.NewServer(utils.RegisterServerOpts(nil, logging.NewNop())...)
	signalsplugin.RegisterServer(server, provider)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	conn, err := grpc.NewClient("unix://"+socket, append(sdk.GRPCDialOptionsWithLogger(logging.NewNop()), grpc.WithTransportCredentials(insecure.NewCredentials()))...)
	require.NoError(b, err)
	defer func() { _ = conn.Close() }()

	h, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: signalsplugin.NewClient(conn)}, Policy: hubtest.Policy(nil)})
	require.NoError(b, err)
	defer h.Close()
	window := &endToEndWindow{}
	queue, err := desktop.NewQueue(desktop.QueueConfig{Emit: window.emit, AfterFunc: realTimers, Fetch: benchFetch()})
	require.NoError(b, err)
	defer func() {
		queue.Close()
		queue.Wait()
	}()
	window.queue.Store(queue)
	session, err := h.Open(b.Context(), accesstest.NewWindows().Principal(), hub.LiveRequest{
		Origin: hubtest.Subject(hubtest.Alpha, "a", "things", "a"), Signal: "app.logs", Selection: signals.DefaultSelection(), Follow: true,
	}, queueSink{queue})
	require.NoError(b, err)
	defer session.Close()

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
	b.ReportMetric(float64(cpu)/float64(elapsed)*100, "cpu-%-of-one-core")
	b.ReportMetric(float64(len(latencies)), "lines-timed")
}

// BenchmarkEndToEnd runs the cells of the suite's end-to-end row: 1,000, 10,000 and 50,000 lines a second between 1 and 20 sources, 120 bytes each. A cell holds when
// the window takes in as many lines as the sources wrote and no payload says that rows were dropped.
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

// BenchmarkLowRate is the same pipe with one source that writes a line every 500 ms, for 40 seconds.
func BenchmarkLowRate(b *testing.B) {
	for b.Loop() {
		runEndToEnd(b, 2, 1, time.Second, 40*time.Second)
	}
}
