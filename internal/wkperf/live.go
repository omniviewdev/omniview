//go:build wkperf

package wkperf

import (
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/reveal"
)

// This file holds what the window's profiling indicator shows live (ui-next/perf): the trace the recorder writes, the clients of its listener and of the native Inspector, the captures in progress and the
// host's processes. The page reads nothing on a timer. The recorder samples and keeps the last minute of each series itself, and tells the page by an event (StatusEvent) when what the status bar draws
// changes, and once a second while a window says it is looking at the detail (Service.Watch).

const (
	// StatusEvent is the Wails event the status is published on.
	StatusEvent = "wkperf/status"
	// publishInterval is the one tick of the publisher, and an event is never sent but on a tick: the slowest the page learns of a change, and the fastest it is told anything. At most one event a second.
	publishInterval = time.Second
	// watchLease is how long one watching call keeps the detail coming for the lease it names. A page that shows the detail asks again before it ends and ends the lease when it stops showing the detail; a page that is gone does not, and its lease runs out.
	watchLease = 8 * time.Second
	// maxLeases is the most leases the recorder holds, so that no page can grow them: a lease that is new takes the place of the one that ends first.
	maxLeases = 16
	// maxLeaseID is the longest name of a lease the recorder takes.
	maxLeaseID = 64
	// historyLen is the samples one series keeps, one a second: the last minute.
	historyLen = 60
)

// The kinds of client, as the page words them.
const (
	// ClientWKPerf is the recorder of the profiling tool (wkperf-wails).
	ClientWKPerf = "wkperf"
	// ClientPprof is go tool pprof, or whatever else reads the Go profiles.
	ClientPprof = "pprof"
	// ClientInspector is the native WebKit Inspector's socket.
	ClientInspector = "inspector"
	// ClientOther is a client that is none of those.
	ClientOther = "other"
)

// captureWebKit is the capture of the native Inspector's socket; the listener's are in capture.go.
const captureWebKit = "webkit"

// overflowStage is the mark the page writes when its queue dropped events (boot.js).
const overflowStage = "js.queue.overflow"

// Status is the recorder as the indicator draws it. Times are milliseconds on the recorder's own clock, which starts with it, so that a duration is the difference of two of them and no wall clock is read.
type Status struct {
	// Seq numbers the statuses that were handed out, so that a page keeps the newest of two that arrive out of order.
	Seq uint64 `json:"seq"`
	// UptimeMS is the age of the recorder: the time since the trace was opened.
	UptimeMS  int64        `json:"uptimeMs"`
	Trace     TraceStatus  `json:"trace"`
	Clients   []Client     `json:"clients"`
	Captures  []Capture    `json:"captures"`
	Processes []ProcessRow `json:"processes"`
}

// TraceStatus is the trace file: how much was written, and whether the recorder lost anything.
type TraceStatus struct {
	Bytes  int64 `json:"bytes"`
	Events int64 `json:"events"`
	Marks  int64 `json:"marks"`
	// Dropped counts the events the page's queue overflowed (the `js.queue.overflow` marks): the page produced more than it could send.
	Dropped int64 `json:"dropped"`
	// Rejected counts the batches the host refused as invalid.
	Rejected int64 `json:"rejected"`
	// Failed says a write to the trace failed: nothing is recorded after it.
	Failed bool `json:"failed"`
	// Rate is the events written each second over the last minute, the newest last.
	Rate []float64 `json:"rate"`
}

// Client is one tool that is attached: the connections of one program to the listener, or the Inspector's socket.
type Client struct {
	Kind string `json:"kind"`
	// Agent is the program's name as its User-Agent gives it.
	Agent string `json:"agent,omitempty"`
	// Conns is how many connections it holds open.
	Conns   int   `json:"conns"`
	SinceMS int64 `json:"sinceMs"`
}

// Capture is a capture in progress.
type Capture struct {
	Kind    string `json:"kind"`
	StartMS int64  `json:"startMs"`
	// DurationMS is the length that was asked for, or zero when the capture runs until its client stops it.
	DurationMS int64 `json:"durationMs"`
}

// ProcessSample is one reading of one process, as the host's sampler takes it.
type ProcessSample struct {
	// Key names the process in every reading: host, webcontent, gpu or plugin:<id>.
	Key  string
	Role string
	// Name is the plugin's id; the other roles have none.
	Name string
	PID  int
	// CPUNS is the user and system time the process has used since it started, in nanoseconds.
	CPUNS uint64
	// RSS is the resident memory, in bytes.
	RSS uint64
	At  time.Time
}

// ProcessRow is a process in the status: its last minute of CPU (percent of one core) and resident memory (MiB), the newest last.
type ProcessRow struct {
	Key  string    `json:"key"`
	Role string    `json:"role"`
	Name string    `json:"name,omitempty"`
	PID  int       `json:"pid"`
	CPU  []float64 `json:"cpu"`
	RSS  []float64 `json:"rss"`
}

// processesEvidence is what GET /debug/wkperf/processes answers: the host's own identity, as it has always been, and the processes the host has sampled, with the last minute of each.
type processesEvidence struct {
	processEvidence
	Processes []ProcessRow `json:"processes"`
}

// series is a window of the last historyLen samples of one quantity.
type series struct {
	values [historyLen]float64
	count  int
	next   int
}

func (s *series) add(value float64) {
	s.values[s.next] = value
	s.next = (s.next + 1) % historyLen
	s.count = min(s.count+1, historyLen)
}

// read is the samples, oldest first, in a slice of its own.
func (s *series) read() []float64 {
	out := make([]float64, s.count)
	start := (s.next - s.count + historyLen) % historyLen
	for i := range out {
		out[i] = s.values[(start+i)%historyLen]
	}
	return out
}

// tenth rounds to one decimal: a status is read, and a longer number is noise on the wire.
func tenth(value float64) float64 { return math.Round(value*10) / 10 }

// processSeries is what the recorder keeps of one process between readings.
type processSeries struct {
	last ProcessSample
	cpu  series
	rss  series
}

// connection is one open connection of the listener that sent the capability.
type connection struct {
	agent string
	kind  string
	since time.Time
}

// liveState is what a status holds beyond the trace's counters.
type liveState struct {
	mu sync.Mutex
	// The last tick of the trace's series.
	lastTick   time.Time
	lastEvents int64
	rate       series
	processes  map[string]*processSeries
	order      []string
	conns      map[string]*connection
	inspectors map[uint64]time.Time
	nextID     uint64
	// leases holds the end of the lease of each window that shows the detail, in nanoseconds on the recorder's clock.
	leases map[string]int64
	seq    atomic.Uint64
}

// traceStats counts what was written. It is guarded by the recorder's lock, which every write holds.
type traceStats struct {
	bytes, events, marks, dropped, rejected int64
}

// account counts one row that was written.
func (s *traceStats) account(record any) {
	s.events++
	switch row := record.(type) {
	case hostEvent:
		if row.Phase == "mark" {
			s.marks++
		}
	case clientRecord:
		if row.Phase == "mark" {
			s.marks++
		}
		if row.Stage == overflowStage {
			if dropped, ok := row.Detail["dropped"].(float64); ok && dropped > 0 {
				s.dropped += int64(dropped)
			}
		}
	}
}

// countingWriter counts the bytes that reach the trace. Only a write of the recorder uses it, with its lock held.
type countingWriter struct {
	w io.Writer
	n *int64
}

func (c countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	*c.n += int64(n)
	return n, err
}

// reject counts a batch the host refused.
func (r *Recorder) reject() {
	r.mu.Lock()
	r.stats.rejected++
	r.mu.Unlock()
}

// kindRank orders what a program's requests were taken for: the more specific wins, so a program that is known is not taken for another.
func kindRank(kind string) int {
	switch kind {
	case ClientWKPerf:
		return 3
	case ClientPprof:
		return 2
	case ClientOther:
		return 1
	default:
		return 0
	}
}

// classify says what a request of the listener comes from. The recorder of the profiling tool is known by a User-Agent that names it or, as the tool is today, by the capture ID it sends and the routes only it reads; the Go
// profiles are read by pprof; anything else is another client.
func classify(req *http.Request) (kind, agent string) {
	agent = agentOf(req.UserAgent())
	switch {
	case strings.HasPrefix(strings.ToLower(agent), "wkperf"),
		req.Header.Get(captureIDHeader) != "",
		strings.HasPrefix(req.URL.Path, "/debug/wkperf/"):
		return ClientWKPerf, agent
	case strings.HasPrefix(req.URL.Path, "/debug/pprof/"):
		return ClientPprof, agent
	default:
		return ClientOther, agent
	}
}

// agentOf is the name of the program in a User-Agent, without its version and its comments.
func agentOf(userAgent string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(userAgent), " ")
	name, _, _ = strings.Cut(name, "/")
	return name
}

// connState follows the listener's connections: one that closes is no longer a client. A connection becomes one when it sends the capability (seen), not when it opens.
func (r *Recorder) connState(conn net.Conn, state http.ConnState) {
	switch state {
	case http.StateClosed, http.StateHijacked:
		r.live.mu.Lock()
		delete(r.live.conns, conn.RemoteAddr().String())
		r.live.mu.Unlock()
	case http.StateNew, http.StateActive, http.StateIdle:
	}
}

// seen records a request that carried the capability: its connection is a client until it closes.
func (r *Recorder) seen(req *http.Request, now time.Time) {
	kind, agent := classify(req)
	r.live.mu.Lock()
	defer r.live.mu.Unlock()
	if r.live.conns == nil {
		r.live.conns = make(map[string]*connection)
	}
	conn := r.live.conns[req.RemoteAddr]
	if conn == nil {
		conn = &connection{agent: agent, since: now}
		r.live.conns[req.RemoteAddr] = conn
	}
	if kindRank(kind) > kindRank(conn.kind) {
		conn.kind = kind
	}
}

// AttachInspector records the native Inspector's socket: a client, and the WebKit capture it carries while it is connected. The function it returns detaches it. A nil recorder is disabled.
func (r *Recorder) AttachInspector() (detach func()) {
	if r == nil {
		return func() {}
	}
	now := time.Now()
	r.live.mu.Lock()
	if r.live.inspectors == nil {
		r.live.inspectors = make(map[uint64]time.Time)
	}
	r.live.nextID++
	id := r.live.nextID
	r.live.inspectors[id] = now
	r.live.mu.Unlock()
	return sync.OnceFunc(func() {
		r.live.mu.Lock()
		delete(r.live.inspectors, id)
		r.live.mu.Unlock()
	})
}

// ObserveProcesses takes the host's readings of its processes: the host itself, its plugins and the window's WebKit workers. The recorder makes CPU of the cumulative times, over the time between two readings of the same
// process, and keeps the last minute of both.
func (r *Recorder) ObserveProcesses(samples []ProcessSample) {
	if r == nil {
		return
	}
	now := time.Now()
	l := &r.live
	l.mu.Lock()
	defer l.mu.Unlock()
	next := make(map[string]*processSeries, len(samples))
	order := make([]string, 0, len(samples))
	for _, sample := range samples {
		if sample.At.IsZero() {
			sample.At = now
		}
		held := l.processes[sample.Key]
		if held == nil || held.last.PID != sample.PID {
			// A process that is new, or that has another PID than the one of this key: its history starts over.
			held = &processSeries{}
		} else if wall := sample.At.Sub(held.last.At); wall > 0 && sample.CPUNS >= held.last.CPUNS {
			held.cpu.add(tenth(float64(sample.CPUNS-held.last.CPUNS) / float64(wall.Nanoseconds()) * 100))
		}
		held.rss.add(tenth(float64(sample.RSS) / (1 << 20)))
		held.last = sample
		next[sample.Key] = held
		order = append(order, sample.Key)
	}
	l.processes, l.order = next, order
}

// sample takes the trace's counters for its series: the publisher's tick.
func (r *Recorder) sample(now time.Time) {
	r.mu.Lock()
	events := r.stats.events
	r.mu.Unlock()
	l := &r.live
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.lastTick.IsZero() {
		if wall := now.Sub(l.lastTick).Seconds(); wall > 0 {
			l.rate.add(tenth(float64(events-l.lastEvents) / wall))
		}
	}
	l.lastTick, l.lastEvents = now, events
}

// status makes the status as of now. Its Seq is the caller's to number.
func (r *Recorder) status(now time.Time) Status {
	status := Status{UptimeMS: now.Sub(r.zero).Milliseconds(), Processes: []ProcessRow{}}
	r.mu.Lock()
	status.Trace = TraceStatus{Bytes: r.stats.bytes, Events: r.stats.events, Marks: r.stats.marks, Dropped: r.stats.dropped, Rejected: r.stats.rejected, Failed: r.writeErr != nil}
	r.mu.Unlock()
	status.Clients, status.Captures = r.attached()

	l := &r.live
	l.mu.Lock()
	defer l.mu.Unlock()
	status.Trace.Rate = l.rate.read()
	status.Processes = r.processRowsLocked()
	return status
}

// attached is who is attached and what is being captured, each in the order a status lists them: all that the bar draws of either.
func (r *Recorder) attached() ([]Client, []Capture) {
	clients, captures := []Client{}, []Capture{}
	cpu, execTrace := r.captureStates()
	for _, state := range []captureState{cpu, execTrace} {
		if state.Active && state.Start != nil {
			captures = append(captures, Capture{Kind: state.Kind, StartMS: state.Start.TS / int64(time.Millisecond), DurationMS: state.duration.Milliseconds()})
		}
	}

	l := &r.live
	l.mu.Lock()
	defer l.mu.Unlock()
	groups := make(map[string]*Client)
	var inspector *Client
	for _, conn := range l.conns {
		client := groups[conn.agent]
		if client == nil {
			client = &Client{Agent: conn.agent, SinceMS: conn.since.Sub(r.zero).Milliseconds()}
			groups[conn.agent] = client
		}
		if kindRank(conn.kind) > kindRank(client.Kind) {
			client.Kind = conn.kind
		}
		client.Conns++
		client.SinceMS = min(client.SinceMS, conn.since.Sub(r.zero).Milliseconds())
	}
	for _, since := range l.inspectors {
		if inspector == nil {
			inspector = &Client{Kind: ClientInspector, SinceMS: since.Sub(r.zero).Milliseconds()}
		}
		inspector.Conns++
		inspector.SinceMS = min(inspector.SinceMS, since.Sub(r.zero).Milliseconds())
		captures = append(captures, Capture{Kind: captureWebKit, StartMS: since.Sub(r.zero).Milliseconds(), DurationMS: 0})
	}
	for _, client := range groups {
		clients = append(clients, *client)
	}
	if inspector != nil {
		clients = append(clients, *inspector)
	}
	sort.Slice(clients, func(i, j int) bool {
		a, b := clients[i], clients[j]
		if a.SinceMS != b.SinceMS {
			return a.SinceMS < b.SinceMS
		}
		return a.Kind+a.Agent < b.Kind+b.Agent
	})
	sort.SliceStable(captures, func(i, j int) bool { return captures[i].StartMS < captures[j].StartMS })
	return clients, captures
}

// processRowsLocked is the sampled processes, in the order they were read. The caller holds the live lock.
func (r *Recorder) processRowsLocked() []ProcessRow {
	rows := make([]ProcessRow, 0, len(r.live.order))
	for _, key := range r.live.order {
		held := r.live.processes[key]
		rows = append(rows, ProcessRow{Key: key, Role: held.last.Role, Name: held.last.Name, PID: held.last.PID, CPU: held.cpu.read(), RSS: held.rss.read()})
	}
	return rows
}

// processRows is the sampled processes.
func (r *Recorder) processRows() []ProcessRow {
	r.live.mu.Lock()
	defer r.live.mu.Unlock()
	return r.processRowsLocked()
}

// number numbers a status that is handed out.
func (r *Recorder) number(status Status) Status {
	status.Seq = r.live.seq.Add(1)
	return status
}

// watch gives the lease named a lease on the detail from now, or renews it. A page names each open of its detail with a lease of its own, so that the end of one cannot end the next. A lease with no usable name is given none.
func (r *Recorder) watch(lease string, now time.Time) {
	if lease == "" || len(lease) > maxLeaseID {
		return
	}
	at := int64(now.Sub(r.zero))
	l := &r.live
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.leases == nil {
		l.leases = make(map[string]int64)
	}
	if _, held := l.leases[lease]; !held && len(l.leases) >= maxLeases {
		l.makeRoom(at)
	}
	l.leases[lease] = at + int64(watchLease)
}

// makeRoom frees one lease: the leases that ended go, and when every one still runs, the one that ends first. The caller holds the live lock.
func (l *liveState) makeRoom(at int64) {
	oldest := ""
	for lease, until := range l.leases {
		if until <= at {
			delete(l.leases, lease)
		} else if oldest == "" || until < l.leases[oldest] {
			oldest = lease
		}
	}
	if len(l.leases) >= maxLeases {
		delete(l.leases, oldest)
	}
}

// unwatch ends the lease named, for a page that stopped showing the detail: the detail stops with the next tick, unless another lease is held.
func (r *Recorder) unwatch(lease string) {
	l := &r.live
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.leases, lease)
}

// watching says whether a lease on the detail is held now. The leases that ended are dropped as they are found.
func (r *Recorder) watching(now time.Time) bool {
	at := int64(now.Sub(r.zero))
	l := &r.live
	l.mu.Lock()
	defer l.mu.Unlock()
	for lease, until := range l.leases {
		if at < until {
			return true
		}
		delete(l.leases, lease)
	}
	return false
}

// barKey is what the status bar draws: which clients and captures there are, and whether the trace lost events (the page's queue overflowed, or batches were refused as invalid) or failed. The rest of a status is detail, which
// the bar does not draw.
func barKey(clients []Client, captures []Capture, dropped, rejected, failed bool) string {
	var key strings.Builder
	for _, client := range clients {
		key.WriteString(client.Kind + ":" + client.Agent + ",")
	}
	key.WriteByte('|')
	for _, capture := range captures {
		key.WriteString(capture.Kind + ",")
	}
	key.WriteString("|" + strconv.FormatBool(dropped) + strconv.FormatBool(rejected) + strconv.FormatBool(failed))
	return key.String()
}

// statusKey is the bar's key of a status that was made.
func statusKey(status Status) string {
	return barKey(status.Clients, status.Captures, status.Trace.Dropped > 0, status.Trace.Rejected > 0, status.Trace.Failed)
}

// key is the bar's key of the recorder now, read without making a status: the series and the processes of one are not needed to know whether the bar changed, which is all that a tick that tells nobody asks.
func (r *Recorder) key() string {
	clients, captures := r.attached()
	r.mu.Lock()
	dropped, rejected, failed := r.stats.dropped > 0, r.stats.rejected > 0, r.writeErr != nil
	r.mu.Unlock()
	return barKey(clients, captures, dropped, rejected, failed)
}

// publisher decides what the page is told, once a tick.
type publisher struct {
	recorder *Recorder
	emit     func(name string, data any)
	lastKey  string
}

// tick is one tick of the publisher: it takes the trace's series, and tells the page when what the bar draws changed or a window watches the detail. It says whether it told. A tick that tells nobody makes no status.
func (p *publisher) tick(now time.Time) bool {
	r := p.recorder
	r.sample(now)
	if r.key() == p.lastKey && !r.watching(now) {
		return false
	}
	status := r.status(now)
	p.emit(StatusEvent, r.number(status))
	p.lastKey = statusKey(status)
	return true
}

// Publish tells emit the recorder's status on StatusEvent: when what the status bar draws changes, and once a second while a window watches the detail (Service.Watch). Nothing is sent otherwise, so a window that
// shows only the bar is told nothing while a capture runs. It stops when the recorder closes. A nil recorder is disabled.
func (r *Recorder) Publish(emit func(name string, data any)) {
	if r == nil {
		return
	}
	ticker := time.NewTicker(publishInterval)
	go func() {
		defer ticker.Stop()
		r.publish(emit, ticker.C)
	}()
}

// publish runs the publisher over a source of ticks, until the recorder closes.
func (r *Recorder) publish(emit func(name string, data any), ticks <-chan time.Time) {
	p := &publisher{recorder: r, emit: emit, lastKey: r.key()}
	for {
		select {
		case <-r.closed:
			return
		case now := <-ticks:
			p.tick(now)
		}
	}
}

// Status is the recorder's status now, for a page that has just loaded: an event that came before it was there is not told again. It keeps nothing coming.
func (s *Service) Status() Status {
	return s.Recorder.number(s.Recorder.status(time.Now()))
}

// Watch is the recorder's status now, and a lease on the detail by the name given: StatusEvent comes once a second for the next few seconds, however little changes. A page names each open of its detail with a lease of its own (its
// window's name and a count of its opens), asks again before the lease ends, and calls Unwatch for it when it stops showing the detail, after the last Watch of the lease has answered: the host runs each call on its own, and an Unwatch
// that ran before a Watch would leave the lease of that Watch standing.
func (s *Service) Watch(lease string) Status {
	now := time.Now()
	s.Recorder.watch(lease, now)
	return s.Recorder.number(s.Recorder.status(now))
}

// Unwatch ends the lease named, for a page that stopped showing the detail.
func (s *Service) Unwatch(lease string) {
	s.Recorder.unwatch(lease)
}

// RevealTrace shows the trace file in the file manager. It takes no path: the file is the recorder's own, so no page can use it to show another.
func (s *Service) RevealTrace() error {
	revealer := s.Recorder.revealer
	if revealer == nil {
		revealer = reveal.New()
	}
	if result := revealer.Reveal(s.Recorder.tracePath); !result.Revealed {
		return fmt.Errorf("the trace was not shown: %s", result.Reason)
	}
	return nil
}
