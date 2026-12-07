package graphhistory

import (
	"context"
	"time"
)

// Backend is a graph history: what the host reads from, records into and maintains. One implementation is open for the
// life of the host.
//
// The host builds a Backend once, from a [Config], and calls its three parts from different goroutines: the reads
// from the calls of its windows, the sink from its ingest, and the maintenance from a loop of its own. The parts are
// safe for concurrent use. Close, which belongs to the sink, ends the whole backend.
type Backend interface {
	Reader
	Sink
	Maintenance
}

// Config is what the host gives an implementation to open with.
type Config struct {
	// Directory returns the absolute path of a private directory the implementation keeps its files in, and creates
	// it, readable by the current user alone, when it does not exist. The implementation calls it when it first needs a
	// file, and never when it is opened or asked for Info, so that a host that records nothing leaves nothing on disk.
	// The path is a string because the files a database opens beside its own file escape a rooted file system.
	Directory func() (string, error)
	// Options tunes what the host may want to tune.
	Options Options
	// Logger is the host's logger, already named for this subsystem.
	Logger Logger
}

// Options tune an implementation.
type Options struct {
	// Now returns the current time. Nil means time.Now. A test sets it to control the clock the sink stamps frames with.
	Now func() time.Time
}

// Logger is the part of the host's logger an implementation uses. The host's logger satisfies it as it is. An
// implementation logs the class of an error and never its text: the text of a file error names a path.
type Logger interface {
	Debugw(ctx context.Context, msg string, keysAndValues ...any)
	Infow(ctx context.Context, msg string, keysAndValues ...any)
	Warnw(ctx context.Context, msg string, keysAndValues ...any)
	Errorw(ctx context.Context, msg string, keysAndValues ...any)
}
