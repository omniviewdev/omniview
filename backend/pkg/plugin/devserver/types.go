package devserver

import (
	"sort"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/devsession"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func init() {
	application.RegisterEvent[DevServerState](EventDevServerStatus)
	application.RegisterEvent[[]LogEntry](EventDevServerLog)
	application.RegisterEvent[DevServerProblemsPayload](EventDevServerProblems)
}

// ============================================================================
// Event constants
// ============================================================================

const (
	// EventDevServerStatus is emitted whenever any field in DevServerState changes.
	// Payload: DevServerState.
	EventDevServerStatus = "plugin/devserver/status"

	// EventDevServerLog is emitted for batched log lines from Vite or Go build.
	// Payload: []LogEntry (each entry contains pluginID and its sequence number).
	EventDevServerLog = "plugin/devserver/log"

	// EventDevServerProblems is emitted when the problems of a plugin's source
	// change: a build or a transform failed, or the file it named was fixed.
	// Payload: DevServerProblemsPayload, the plugin's whole current list.
	EventDevServerProblems = "plugin/devserver/problems"
)

// ============================================================================
// Enums
// ============================================================================

// DevServerMode describes how the dev server for a plugin is managed.
type DevServerMode string

const (
	// DevServerModeIdle means no dev server is running for this plugin.
	DevServerModeIdle DevServerMode = "idle"

	// DevServerModeManaged means the IDE spawned and manages the Vite + Go watcher processes.
	DevServerModeManaged DevServerMode = "managed"
)

// DevProcessStatus describes the current status of either the Vite process or the Go watcher.
type DevProcessStatus string

const (
	DevProcessStatusIdle          DevProcessStatus = "idle"
	DevProcessStatusStarting      DevProcessStatus = "starting"
	DevProcessStatusBuilding      DevProcessStatus = "building"
	DevProcessStatusRunning       DevProcessStatus = "running"
	DevProcessStatusReady         DevProcessStatus = "ready"
	DevProcessStatusError         DevProcessStatus = "error"
	DevProcessStatusStopped       DevProcessStatus = "stopped"
	DevProcessStatusNotApplicable DevProcessStatus = "n/a"
)

// ============================================================================
// State types (JSON-serializable for frontend)
// ============================================================================

// DevServerState is the JSON-serializable state of a single plugin's dev server.
// This is sent to the frontend via Wails events and returned from query methods.
type DevServerState struct {
	PluginID          string           `json:"pluginID"`
	Mode              DevServerMode    `json:"mode"`
	DevPath           string           `json:"devPath"`
	VitePort          int              `json:"vitePort"`
	ViteURL           string           `json:"viteURL"`
	ViteStatus        DevProcessStatus `json:"viteStatus"`
	GoStatus          DevProcessStatus `json:"goStatus"`
	LastBuildDuration time.Duration    `json:"lastBuildDuration"`
	LastBuildTime     string           `json:"lastBuildTime"`
	LastError         string           `json:"lastError"`
	GRPCConnected     bool             `json:"grpcConnected"`
	Generation        string           `json:"generation"`
	HMRURL            string           `json:"hmrURL"`
	BuildStatus       LifecycleStage   `json:"buildStatus"`
	RPCStatus         LifecycleStage   `json:"rpcStatus"`
	ControllerStatus  LifecycleStage   `json:"controllerStatus"`
	Ready             bool             `json:"ready"`
}

// LifecycleStage distinguishes successful compilation from a live plugin.
type LifecycleStage string

const (
	StagePending       LifecycleStage = "pending"
	StageBuilding      LifecycleStage = "building"
	StageReady         LifecycleStage = "ready"
	StageError         LifecycleStage = "error"
	StageStopped       LifecycleStage = "stopped"
	StageNotApplicable LifecycleStage = "n/a"
)

// LogEntry is a single log line from either the Vite process or the Go build.
type LogEntry struct {
	// Seq numbers the instance's lines from 1 in the order they were written. It
	// is a stable cursor while the instance lives: a reader asks for the lines
	// after the last one it has, and the lines it missed while the ring rolled
	// over are the gap between two numbers.
	Seq       uint64 `json:"seq"`
	Timestamp string `json:"timestamp"`
	Source    string `json:"source"` // "vite" | "go-build" | "go-watch" | "manager"
	Level     string `json:"level"`  // "info" | "warn" | "error" | "debug"
	Message   string `json:"message"`
	PluginID  string `json:"pluginID"`
}

// LogEntry sources and levels.
const (
	logSourceVite    = "vite"
	logSourceGoBuild = "go-build"
	logSourceGoWatch = "go-watch"
	logLevelInfo     = "info"
	logLevelError    = "error"
)

// newLogEntry builds a LogEntry. Seq, Timestamp and PluginID are left empty;
// the instance fills them in when the entry is appended.
func newLogEntry(source, level, message string) LogEntry {
	return LogEntry{
		Seq:       0,
		Timestamp: "",
		Source:    source,
		Level:     level,
		Message:   message,
		PluginID:  "",
	}
}

// DevServerProblemsPayload is a plugin's whole current list of problems.
//
//nolint:revive // Named like the package's other DevServer types, under which the bindings publish them to the windows.
type DevServerProblemsPayload struct {
	PluginID string    `json:"pluginID"`
	Problems []Problem `json:"problems"`
}

// Problem severities.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Problem is one fact wrong with a plugin's source, parsed from the output of
// the tool that found it: the Go compiler, or Vite's transform of the UI. A
// problem lasts until the tool says it no longer holds: the next build for
// Go, a hot update of the file it names for Vite.
type Problem struct {
	// Source is the tool that reported it: "go-build" or "vite".
	Source   string `json:"source"`
	Severity string `json:"severity"`
	// File is the absolute path of the file it is about; empty when it names
	// none (a module that cannot be resolved, a failed transfer).
	File string `json:"file"`
	// Location is File relative to the plugin's source, with its line and
	// column (pkg/plugin/main.go:12:3): what a person reads. Empty with File.
	Location string `json:"location"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Message  string `json:"message"`
}

// BuildOpts holds resolved paths to build tools.
type BuildOpts struct {
	GoPath                    string
	PnpmPath                  string
	PnpmArgs                  []string
	NodePath                  string
	Environment               []string
	StateRoot                 string
	ViteStarted               func(devcontract.ProcessIdentity) error
	ViteOwner                 devsession.ProcessOwner
	ProcessSupervisor         *devsession.ProcessBridgeClient
	ExplicitPnpmPath          string
	ExplicitNodePath          string
	Generation                string
	DisableDependencyWatching bool
	Workspace                 *devcontract.ResolvedWorkspace
	// SDKPolicy admits the SDK identities managed builds may use. The zero policy
	// admits source identities only; production passes devsdk.ReleasePolicy()
	// from resolveBuildOpts. Nothing reads it from the environment.
	SDKPolicy devsdk.Policy
}

// StartupError retains diagnostics after a failed instance has been cleaned up.
type StartupError struct {
	Err  error
	Logs []LogEntry
}

func (e *StartupError) Error() string { return e.Err.Error() }
func (e *StartupError) Unwrap() error { return e.Err }

// ============================================================================
// Ring buffer for log storage
// ============================================================================

const DefaultLogBufferSize = 5000

// LogRingBuffer is a fixed-size circular buffer for log entries.
// It is NOT thread-safe on its own; callers must hold the instance mutex.
type LogRingBuffer struct {
	entries []LogEntry
	head    int
	count   int
	cap     int
}

// NewLogRingBuffer creates a ring buffer with the given capacity.
func NewLogRingBuffer(capacity int) *LogRingBuffer {
	return &LogRingBuffer{
		entries: make([]LogEntry, capacity),
		head:    0,
		count:   0,
		cap:     capacity,
	}
}

// Push adds an entry to the ring buffer, overwriting the oldest if full.
func (rb *LogRingBuffer) Push(entry LogEntry) {
	idx := (rb.head + rb.count) % rb.cap
	rb.entries[idx] = entry
	if rb.count == rb.cap {
		rb.head = (rb.head + 1) % rb.cap
	} else {
		rb.count++
	}
}

// Entries returns all entries in chronological order (oldest first).
func (rb *LogRingBuffer) Entries() []LogEntry {
	result := make([]LogEntry, rb.count)
	for i := 0; i < rb.count; i++ {
		result[i] = rb.entries[(rb.head+i)%rb.cap]
	}
	return result
}

// Last returns the most recent n entries in chronological order.
func (rb *LogRingBuffer) Last(n int) []LogEntry {
	if n > rb.count {
		n = rb.count
	}
	result := make([]LogEntry, n)
	start := rb.count - n
	for i := 0; i < n; i++ {
		result[i] = rb.entries[(rb.head+start+i)%rb.cap]
	}
	return result
}

// After returns at most limit entries whose Seq is greater than seq, oldest
// first, and whether more such entries remain. Sequence numbers rise through
// the ring, so the first entry after seq is found by bisection.
func (rb *LogRingBuffer) After(seq uint64, limit int) ([]LogEntry, bool) {
	if rb.count == 0 || limit <= 0 {
		return nil, false
	}
	skip := sort.Search(rb.count, func(i int) bool { return rb.entries[(rb.head+i)%rb.cap].Seq > seq })
	if skip == rb.count {
		return nil, false
	}
	n := min(rb.count-skip, limit)
	result := make([]LogEntry, n)
	for i := range n {
		result[i] = rb.entries[(rb.head+skip+i)%rb.cap]
	}
	return result, skip+n < rb.count
}

// Clear resets the buffer.
func (rb *LogRingBuffer) Clear() {
	rb.head = 0
	rb.count = 0
}
