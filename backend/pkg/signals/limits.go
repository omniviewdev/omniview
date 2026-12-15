package signals

import "time"

// The limits of the hub. They are fixed and the hub has no way to change them, so that a test runs at the size that the host does. Each is the limit of the finite metric
// coordinator that the hub replaces, or the number of the telemetry plan, and is said so beside it. A limit that is passed is answered with a [ClassTooLarge] error and never
// with a cut that nobody is told of.
const (
	// MaxInterests is how many interests (reads that a poller repeats, and reads that wait) the hub holds at once.
	MaxInterests = 512
	// MaxJobs is how many calls to providers run at once.
	MaxJobs = 4
	// MaxRequestedPairs is how many pairs of a subject and a signal the interests of the hub ask for together.
	MaxRequestedPairs = 32_768

	// CoalesceDelay is how long a read waits for others that a call to one provider can answer together.
	CoalesceDelay = 25 * time.Millisecond
	// DispatchInterval is the time between the starts of two calls to providers: one call starts at each, and a wait is never made up for with a burst.
	DispatchInterval = 250 * time.Millisecond
	// PendingTTL is how long a read that has not started may wait for a place before it is answered as failed.
	PendingTTL = 30 * time.Second

	// CacheTTL is how long a completed pair stays in the cache.
	CacheTTL = 30 * time.Second
	// CacheEntries is the most pairs the cache holds.
	CacheEntries = 64
	// CacheBytes is the most bytes the cache holds, as the frames' sizes count them.
	CacheBytes = 8 << 20

	// CatalogTTL is how long a provider's catalog of a connection stays held.
	CatalogTTL = 30 * time.Second
	// CatalogEntries is the most catalogs the hub holds, one for each provider and connection.
	CatalogEntries = 64
	// CatalogEntryBytes is the most bytes one held catalog has.
	CatalogEntryBytes = 64 << 10

	// MetricDeadline is how long a provider has for a read of numbers, from the moment the hub calls it.
	MetricDeadline = 5 * time.Second
	// RowsDeadline is how long a provider has for a read of rows (logs and events).
	RowsDeadline = 30 * time.Second

	// PollFloor is the shortest interval at which a poller reads again, whatever the caller asked and the descriptors allow.
	PollFloor = 15 * time.Second

	// ReadBytes is what a read of the Reader holds at most, and what it holds when its request names no limit.
	ReadBytes = 4 << 20
	// ReadRows is how many of the newest rows a read of logs or events keeps when its request names no limit.
	ReadRows = 5_000
)
