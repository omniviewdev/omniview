package signals

import "time"

// These limits apply to the host and its tests alike. The coordinator below is the finite metric reader in backend/pkg/plugin/metric.
// Exceeding a size limit yields [ClassTooLarge], never a silent cut.
const (
	// MaxInterests keeps the coordinator's finiteMaxInterests bound on waiting and polling reads.
	MaxInterests = 512
	// MaxJobs keeps the coordinator's finiteMaxJobs bound on concurrent provider calls.
	MaxJobs = 4
	// MaxSourceJobs is how many of them the metrics reads of one source may hold, so that a source that is slow to answer leaves places for the others. A source is a provider's connection and a datasource of it.
	MaxSourceJobs = 2
	// MaxRequestedPairs keeps the coordinator's readFiniteLane bound on all outstanding subject and signal pairs.
	MaxRequestedPairs = 32_768

	// MaxPrincipalInterests and MaxPrincipalPairs leave at least half the queue for other principals.
	// Agents and automations together also stay within this half, so new sessions cannot crowd out windows.
	MaxPrincipalInterests = MaxInterests / 2
	MaxPrincipalPairs     = MaxRequestedPairs / 2
	// MaxBackgroundInterests and MaxBackgroundPairs apply to one agent session or automation grant.
	// A full SDK query still fits, but a single background principal cannot consume the shared half.
	MaxBackgroundInterests = MaxInterests / 8
	MaxBackgroundPairs     = MaxRequestedPairs / 4

	// CoalesceDelay keeps finiteCoalesceDelay so one call can serve reads that arrive together.
	CoalesceDelay = 25 * time.Millisecond
	// DispatchInterval keeps finiteDispatchInterval between provider starts, with no catch-up burst.
	DispatchInterval = 250 * time.Millisecond
	// PendingTTL keeps finitePendingTTL so a queued read cannot wait indefinitely for a slot.
	PendingTTL = 30 * time.Second

	// CacheTTL keeps finiteCacheTTL for completed reads.
	CacheTTL = 30 * time.Second
	// CacheEntries counts pairs, not the coordinator's 64 whole job maps. Its ceiling is one
	// ordinary principal's share, but the byte limit now binds first: at most 2,730 pairs.
	CacheEntries = MaxPrincipalPairs
	// CacheBytes charges each key's text, frame data and 3 KiB per retained frame for the pair,
	// indexes, headers and small columns. With up to three heap bytes per variable byte the
	// worst-case estimate is 24 MiB, not an allocator guarantee. The short and wide ID runs
	// each released 3.25 MiB of heap with compact numeric rows. See docs/signals/budgets.md.
	CacheBytes      = 8 << 20
	cacheFrameBytes = 3 << 10

	// All agent sessions, automation grants and background reads of the host together may use at most half of either limit.
	backgroundCacheEntries = CacheEntries / 2
	backgroundCacheBytes   = CacheBytes / 2

	// CatalogTTL keeps the lifetime in finite_catalog.go for a provider's catalog of one connection.
	CatalogTTL = 30 * time.Second
	// CatalogEntries keeps the catalog key limit in finite_catalog.go.
	CatalogEntries = 64
	// MaxAlternatives is the most claims that a catalog lists beside the selected one of a signal. The choice of the claim
	// that serves a read is made over all of them.
	MaxAlternatives = 32
	// CatalogEntryBytes keeps the per-catalog limit in finite_catalog.go, also the SDK's MaxCatalogBytes.
	CatalogEntryBytes = 64 << 10

	// MetricDeadline is how long a metrics read is waited for. A source may be slow to answer one; [MaxSourceJobs] keeps it from the places of the others.
	MetricDeadline = 15 * time.Second
	// DescribeDeadline is how long a source is waited for to say what it serves.
	DescribeDeadline = 5 * time.Second
	// RowsDeadline is new for logs and events: the plan gives larger reads the coordinator's full 30-second timeout.
	RowsDeadline = 30 * time.Second
	// DeadlineGrace is how much longer the hub waits for a call than the deadline that it hands the provider, which
	// runs from when the provider got the request: an answer of what it had at its deadline still arrives.
	DeadlineGrace = 500 * time.Millisecond

	// PollFloor raises the coordinator's one-second minimum to the plan's 15 seconds to bound repeated provider work.
	PollFloor = 15 * time.Second

	// CurrentStep is the grid of the instant of a current read that names none: the reads of one step ask for one instant,
	// so that they share an answer of the cache.
	CurrentStep = PollFloor

	// ReadBytes uses the coordinator's finiteMaxBytes as the reader's default and ceiling, matching the SDK response cap.
	ReadBytes = 4 << 20
	// ReadRows is the plan's new default for logs and events: keep the newest rows without filling the SDK's 10,000-row cap.
	ReadRows = 5_000

	// MaxLiveSessions bounds the live sessions of the hub, as the SDK bounds those of one plugin's client. A session counts until
	// its provider has let go of it, also one that was given up while the provider was asked or that has not closed within
	// CloseDeadline: a provider that never lets go runs out of places, and holds no more. The places are all plugins': such a
	// provider can use them up, which takes [MaxLiveSessions] / [MaxPrincipalLiveSessions] callers at their share.
	MaxLiveSessions = 256
	// MaxPrincipalLiveSessions is the share of one caller, the cap on the sessions of one window.
	MaxPrincipalLiveSessions = 64
	// OpenDeadline bounds the wait for a provider to open a live session. It is logs v2's.
	OpenDeadline = 90 * time.Second
	// CloseDeadline bounds the close of a provider's session. It is longer than the ten seconds that a plugin waits for the
	// goroutines of a session, as logs v2's is.
	CloseDeadline = 15 * time.Second

	// MaxSourceRecords bounds the sources whose health is kept. One more takes the place of the one that was written longest ago, which then reads as not read yet.
	MaxSourceRecords = 1024
	// MaxStoppedConnections bounds the connections that a record names as those whose reads failed.
	MaxStoppedConnections = 16
	// HealthEventInterval is the least time between two tellings that the health of sources changed.
	HealthEventInterval = time.Second
)
