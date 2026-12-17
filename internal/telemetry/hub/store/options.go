package store

import (
	"errors"
	"time"
)

// Default caps (collection architecture §2.7 and §2.8).
const (
	DefaultQueueSize        = 4096
	DefaultSegmentMaxBytes  = 4 << 20
	DefaultSegmentMaxAge    = 15 * time.Minute
	DefaultRawRetention     = 14 * 24 * time.Hour
	DefaultMetricsRetention = 30 * 24 * time.Hour
	DefaultMaxBytes         = 200 << 20
	DefaultRecentWindow     = 15 * time.Minute
	DefaultRecentMaxSpans   = 20_000 // about 5 MiB; 15 min at the planned ~8 stored spans/s is ~7,200
	DefaultCheckInterval    = 10 * time.Second
)

// Options configures a [Store]. Zero fields take the defaults above.
type Options struct {
	// Dir is the store directory, normally <state>/telemetry/store. Required.
	Dir string
	// QueueSize bounds the records waiting for the writer; when full the
	// oldest record is dropped and counted.
	QueueSize int
	// SegmentMaxBytes closes a segment once it holds this many raw bytes.
	SegmentMaxBytes int64
	// SegmentMaxAge closes a segment this long after it was opened.
	SegmentMaxAge time.Duration
	// RawRetention keeps trace and log segments this long.
	RawRetention time.Duration
	// MetricsRetention keeps metric segments this long.
	MetricsRetention time.Duration
	// MaxBytes caps the bytes of all segments together.
	MaxBytes int64
	// RecentWindow is how far back the in-memory span index reaches.
	RecentWindow time.Duration
	// RecentMaxSpans bounds the in-memory span index.
	RecentMaxSpans int
	// CheckInterval is how often an idle writer checks segment age and
	// retention.
	CheckInterval time.Duration
	// Now is the clock; tests inject one to simulate days. Defaults to time.Now.
	Now func() time.Time
	// OnError, if set, receives write, rotation and compression errors. The
	// store keeps running after an error.
	OnError func(error)
}

// DefaultOptions returns the default options for dir.
func DefaultOptions(dir string) Options {
	return Options{
		Dir:              dir,
		QueueSize:        DefaultQueueSize,
		SegmentMaxBytes:  DefaultSegmentMaxBytes,
		SegmentMaxAge:    DefaultSegmentMaxAge,
		RawRetention:     DefaultRawRetention,
		MetricsRetention: DefaultMetricsRetention,
		MaxBytes:         DefaultMaxBytes,
		RecentWindow:     DefaultRecentWindow,
		RecentMaxSpans:   DefaultRecentMaxSpans,
		CheckInterval:    DefaultCheckInterval,
		Now:              time.Now,
		OnError:          nil,
	}
}

func (o Options) withDefaults() (Options, error) {
	if o.Dir == "" {
		return o, errors.New("store: Options.Dir is required")
	}
	d := DefaultOptions(o.Dir)
	if o.QueueSize > 0 {
		d.QueueSize = o.QueueSize
	}
	if o.SegmentMaxBytes > 0 {
		d.SegmentMaxBytes = o.SegmentMaxBytes
	}
	if o.SegmentMaxAge > 0 {
		d.SegmentMaxAge = o.SegmentMaxAge
	}
	if o.RawRetention > 0 {
		d.RawRetention = o.RawRetention
	}
	if o.MetricsRetention > 0 {
		d.MetricsRetention = o.MetricsRetention
	}
	if o.MaxBytes > 0 {
		d.MaxBytes = o.MaxBytes
	}
	if o.RecentWindow > 0 {
		d.RecentWindow = o.RecentWindow
	}
	if o.RecentMaxSpans > 0 {
		d.RecentMaxSpans = o.RecentMaxSpans
	}
	if o.CheckInterval > 0 {
		d.CheckInterval = o.CheckInterval
	}
	if o.Now != nil {
		d.Now = o.Now
	}
	d.OnError = o.OnError
	return d, nil
}
