package store

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

// Drop reasons counted in [Stats.Dropped]. The hub reports them as
// omniview.telemetry.dropped{reason}.
const (
	DropQueueFull = "store_queue"     // the queue was full; the oldest record went
	DropClosed    = "store_closed"    // written after Close
	DropShutdown  = "store_shutdown"  // still queued when Close's deadline passed
	DropEncode    = "store_encode"    // could not be encoded as OTLP/JSON
	DropTooLarge  = "store_too_large" // encoded line over MaxLineBytes
	DropWrite     = "store_write"     // the segment could not be created or written
)

// Stats is a snapshot of the store's counters.
type Stats struct {
	Queued        int
	QueueCapacity int
	DroppedPoints map[string]uint64
	Written       uint64 // records written
	WrittenBytes  uint64 // raw bytes written
	Dropped       map[string]uint64
	Rotations     uint64 // segments closed
	Compressed    uint64 // segments gzip'd
	Evicted       uint64 // segments removed by retention or the byte cap
	Errors        uint64
}

// Store is the local telemetry store. Its Write methods never block on disk.
type Store struct {
	opts   Options
	reader *Reader
	recent *recentIndex
	q      queue

	// Owned by the writer goroutine.
	segs          map[Signal]*openSegment
	lastRetention time.Time
	retentionDue  bool

	comp compressor
	// fsMu orders segment removal against the compressor's final rename.
	fsMu sync.Mutex

	stop       chan struct{}
	writerDone chan struct{}
	abort      atomic.Bool
	closeOnce  sync.Once

	statsMu sync.Mutex
	stats   Stats
}

// Open opens (creating if needed) the store in opts.Dir and starts its
// writer. Segments left open by an earlier run are gzip'd in the background.
func Open(opts Options) (*Store, error) {
	opts, optsErr := opts.withDefaults()
	if optsErr != nil {
		return nil, optsErr
	}
	for _, sig := range allSignals() {
		if err := os.MkdirAll(filepath.Join(opts.Dir, string(sig)), dirMode); err != nil {
			return nil, err
		}
	}
	s := new(Store)
	s.opts = opts
	s.reader = NewReader(opts.Dir)
	s.recent = newRecentIndex(opts.RecentWindow, opts.RecentMaxSpans, opts.Now())
	s.segs = make(map[Signal]*openSegment)
	s.stop = make(chan struct{})
	s.writerDone = make(chan struct{})
	s.stats.Dropped = make(map[string]uint64)
	s.stats.QueueCapacity = opts.QueueSize
	s.stats.DroppedPoints = make(map[string]uint64)
	s.q.init(opts.QueueSize)
	s.comp.init(s)
	if err := s.recover(); err != nil {
		s.comp.stop()
		return nil, err
	}
	s.enforceRetention(opts.Now())
	go s.comp.run()
	go s.run()
	return s, nil
}

// Reader returns a reader over the store's files.
func (s *Store) Reader() *Reader { return s.reader }

// WriteTraces queues one trace export request.
func (s *Store) WriteTraces(req *coltracepb.ExportTraceServiceRequest) {
	s.enqueue(SignalTraces, req)
}

// WriteMetrics queues one metrics export request.
func (s *Store) WriteMetrics(req *colmetricpb.ExportMetricsServiceRequest) {
	s.enqueue(SignalMetrics, req)
}

// WriteLogs queues one logs export request.
func (s *Store) WriteLogs(req *collogpb.ExportLogsServiceRequest) {
	s.enqueue(SignalLogs, req)
}

func (s *Store) enqueue(sig Signal, msg proto.Message) {
	if msg == nil {
		return
	}
	result, discarded := s.q.push(record{signal: sig, msg: msg})
	switch result {
	case pushOK:
	case pushDropped:
		s.countDrop(DropQueueFull, discarded)
	case pushClosed:
		s.countDrop(DropClosed, discarded)
	}
}

// Flush waits until every record queued before the call is written or
// dropped.
func (s *Store) Flush(ctx context.Context) error {
	return s.q.waitProcessed(ctx, s.q.enqueuedCount())
}

// Close stops the writer and closes the open segments without compressing
// them (the next Open compresses them). Records still queued are written
// until ctx is done; then they are dropped and counted, and Close returns
// ctx's error without waiting further.
func (s *Store) Close(ctx context.Context) error {
	var err error
	s.closeOnce.Do(func() {
		s.q.close()
		s.comp.stop()
		close(s.stop)
		select {
		case <-s.writerDone:
		case <-ctx.Done():
			s.abort.Store(true)
			err = ctx.Err()
			return
		}
		select {
		case <-s.comp.done:
		case <-ctx.Done():
			err = ctx.Err()
		}
	})
	return err
}

// Stats returns a snapshot of the counters.
func (s *Store) Stats() Stats {
	s.statsMu.Lock()
	defer s.statsMu.Unlock()
	out := s.stats
	out.Dropped = maps.Clone(s.stats.Dropped)
	out.DroppedPoints = maps.Clone(s.stats.DroppedPoints)
	out.Queued = s.q.len()
	return out
}

func (s *Store) countDrop(reason string, r record) {
	var points int
	if req, ok := r.msg.(*colmetricpb.ExportMetricsServiceRequest); ok {
		for _, rm := range req.GetResourceMetrics() {
			points += MetricPoints(rm)
		}
	}
	s.statsMu.Lock()
	s.stats.Dropped[reason]++
	if points > 0 {
		s.stats.DroppedPoints[reason] += uint64(points)
	}
	s.statsMu.Unlock()
}

func (s *Store) count(f func(*Stats)) {
	s.statsMu.Lock()
	f(&s.stats)
	s.statsMu.Unlock()
}

func (s *Store) fail(err error) {
	s.count(func(st *Stats) { st.Errors++ })
	if s.opts.OnError != nil {
		s.opts.OnError(err)
	}
}

// recover removes temporary files and queues every open segment for
// compression; at Open no segment belongs to this process yet.
func (s *Store) recover() error {
	for _, sig := range allSignals() {
		dir := filepath.Join(s.opts.Dir, string(sig))
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), extTmp) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
		segs, err := listSegments(s.opts.Dir, sig)
		if err != nil {
			return err
		}
		for _, seg := range segs {
			if !seg.gz {
				s.comp.add(seg.path)
			}
		}
	}
	return nil
}

func (s *Store) run() {
	defer close(s.writerDone)
	ticker := time.NewTicker(s.opts.CheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.q.notify:
			s.drain()
		case <-ticker.C:
			s.maintain(s.opts.Now())
		case <-s.stop:
			s.drain()
			s.closeSegments(false)
			return
		}
	}
}

func (s *Store) drain() {
	for {
		batch := s.q.popAll()
		if len(batch) == 0 {
			return
		}
		for i, r := range batch {
			if s.abort.Load() {
				for _, pending := range batch[i:] {
					s.countDrop(DropShutdown, pending)
				}
				s.q.markProcessed(len(batch) - i)
				for _, pending := range s.q.popAllProcessed() {
					s.countDrop(DropShutdown, pending)
				}
				return
			}
			s.write(r)
			s.q.markProcessed(1)
		}
		if s.retentionDue {
			s.enforceRetention(s.opts.Now())
		}
	}
}

func (s *Store) write(r record) {
	now := s.opts.Now()
	line, err := marshalOTLP(r.msg)
	if err != nil {
		s.countDrop(DropEncode, r)
		s.fail(err)
		return
	}
	if len(line) >= MaxLineBytes {
		s.countDrop(DropTooLarge, r)
		return
	}
	line = append(line, '\n')
	seg := s.segs[r.signal]
	if seg != nil && s.dueForRotation(seg, now, int64(len(line))) {
		s.rotate(r.signal, true)
		s.retentionDue = true
		seg = nil
	}
	if seg == nil {
		if seg, err = createSegment(s.opts.Dir, r.signal, now); err != nil {
			s.countDrop(DropWrite, r)
			s.fail(err)
			return
		}
		s.segs[r.signal] = seg
	}
	n, err := seg.f.Write(line)
	seg.size += int64(n)
	if err != nil {
		s.countDrop(DropWrite, r)
		s.fail(err)
		return
	}
	s.count(func(st *Stats) {
		st.Written++
		st.WrittenBytes += uint64(n) //nolint:gosec // n is a byte count from Write.
	})
	if req, ok := r.msg.(*coltracepb.ExportTraceServiceRequest); ok {
		s.recent.add(now, summarizeTraces(req))
	}
}

func (s *Store) dueForRotation(seg *openSegment, now time.Time, next int64) bool {
	switch {
	case seg.size > 0 && seg.size+next > s.opts.SegmentMaxBytes:
		return true
	case now.Sub(seg.opened) >= s.opts.SegmentMaxAge:
		return true
	default:
		return !now.UTC().Truncate(day).Equal(seg.day)
	}
}

// maintain closes segments that are too old or from an earlier day and
// applies retention at most once a minute.
func (s *Store) maintain(now time.Time) {
	rotated := false
	for sig, seg := range s.segs {
		if s.dueForRotation(seg, now, 0) {
			s.rotate(sig, true)
			rotated = true
		}
	}
	if rotated || now.Sub(s.lastRetention) >= time.Minute {
		s.enforceRetention(now)
	}
	s.recent.prune(now)
}

func (s *Store) rotate(sig Signal, compress bool) {
	seg := s.segs[sig]
	if seg == nil {
		return
	}
	delete(s.segs, sig)
	if err := seg.f.Close(); err != nil {
		s.fail(err)
	}
	s.count(func(st *Stats) { st.Rotations++ })
	if seg.size == 0 {
		_ = os.Remove(seg.path)
		return
	}
	if compress {
		s.comp.add(seg.path)
	}
}

func (s *Store) closeSegments(compress bool) {
	for sig := range s.segs {
		s.rotate(sig, compress)
	}
}

// enforceRetention removes segments past their age, then the oldest trace
// and log segments, then the oldest metric segments, until the store fits
// MaxBytes. Open segments are never removed.
func (s *Store) enforceRetention(now time.Time) {
	s.lastRetention = now
	s.retentionDue = false
	open := make(map[string]bool, len(s.segs))
	for _, seg := range s.segs {
		open[seg.path] = true
	}
	var raw, metrics []segmentFile
	var total int64
	for _, sig := range allSignals() {
		keep := s.opts.RawRetention
		if sig == SignalMetrics {
			keep = s.opts.MetricsRetention
		}
		kept, size := s.expire(sig, now.Add(-keep), open)
		total += size
		if sig == SignalMetrics {
			metrics = kept
		} else {
			raw = append(raw, kept...)
		}
	}
	sortSegments(raw)
	for _, seg := range append(raw, metrics...) {
		if total <= s.opts.MaxBytes {
			return
		}
		total -= s.evict(seg)
	}
}

// expire evicts the closed segments of sig whose day ended before cutoff. It
// returns the remaining closed segments and the bytes of every remaining
// segment, open ones included.
func (s *Store) expire(sig Signal, cutoff time.Time, open map[string]bool) ([]segmentFile, int64) {
	segs, err := listSegments(s.opts.Dir, sig)
	if err != nil {
		s.fail(err)
		return nil, 0
	}
	var kept []segmentFile
	var total int64
	for _, seg := range segs {
		switch {
		case open[seg.path]:
			total += seg.size
		case seg.day.Add(day).Before(cutoff):
			if s.evict(seg) == 0 {
				total += seg.size
			}
		default:
			total += seg.size
			kept = append(kept, seg)
		}
	}
	return kept, total
}

// evict removes a segment and returns its bytes. The compressor may have
// replaced it with its gzip'd form since it was listed: that goes then.
func (s *Store) evict(seg segmentFile) int64 {
	s.fsMu.Lock()
	err := os.Remove(seg.path)
	if !seg.gz && errors.Is(err, fs.ErrNotExist) {
		err = os.Remove(seg.path + ".gz")
	}
	s.fsMu.Unlock()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.fail(err)
		return 0
	}
	s.count(func(st *Stats) { st.Evicted++ })
	return seg.size
}

// Spans returns the spans matching q, newest first. Recent summary queries
// are answered from memory.
func (s *Store) Spans(ctx context.Context, q SpanQuery) ([]SpanResult, error) {
	if out, ok := s.recent.query(q, s.opts.Now()); ok {
		return out, nil
	}
	return s.reader.Spans(ctx, q)
}

// Trace returns every stored span of a trace, oldest first.
func (s *Store) Trace(ctx context.Context, traceID string) ([]SpanResult, error) {
	return s.reader.Trace(ctx, traceID)
}

// Logs returns the log records matching q, newest first.
func (s *Store) Logs(ctx context.Context, q LogQuery) ([]LogResult, error) {
	return s.reader.Logs(ctx, q)
}

// Metrics returns the metrics matching q, newest first.
func (s *Store) Metrics(ctx context.Context, q MetricQuery) ([]MetricResult, error) {
	return s.reader.Metrics(ctx, q)
}
