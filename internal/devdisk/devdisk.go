// Package devdisk finds, explains and reclaims the disk space that Omniview
// development writes. Clients use it through the --json output of the CLI.
//
// Two rules hold everywhere:
//   - Sizes are bytes that deletion returns, not apparent bytes. pnpm clones its
//     store on APFS, so a 1 GB node_modules can hold no bytes of its own.
//   - A scan is advice. A provider proves an item again immediately before it
//     removes anything, and reports ErrChanged when the proof no longer holds.
package devdisk

import (
	"context"
	"errors"
	"time"
)

// SchemaVersion identifies the JSON shape of Report, PruneResult, Policy and Event.
const SchemaVersion = 1

// ErrChanged reports that an item no longer satisfies the evidence it was listed with.
var ErrChanged = errors.New("the item changed since the scan")

// Tier says who may remove an item.
type Tier string

const (
	// TierSafe items lose nothing: they are rebuildable, or merged, released and clean.
	TierSafe Tier = "safe"
	// TierReview items need a person to choose them by ID.
	TierReview Tier = "review"
	// TierKeep items are shown for their size and are never removed.
	TierKeep Tier = "keep"
)

// Action is what pruning an item does.
type Action string

const (
	ActionNone            Action = "none"
	ActionTrim            Action = "trim"
	ActionDelete          Action = "delete"
	ActionRemoveWorktree  Action = "remove-worktree"
	ActionRemoveWorkspace Action = "remove-workspace"
)

// Reason is one piece of evidence for the tier of an item.
type Reason struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// OK is false for evidence that keeps the item out of TierSafe.
	OK bool `json:"ok"`
}

// Item is one thing that can be measured and, usually, removed.
type Item struct {
	// ID is stable across scans: the area ID, a colon, then the absolute path.
	ID     string `json:"id"`
	Area   string `json:"area"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Path   string `json:"path"`
	Tier   Tier   `json:"tier"`
	Action Action `json:"action"`
	// Bytes is what the item holds on its own. Reclaimable is what Action returns.
	Bytes       int64     `json:"bytes"`
	Reclaimable int64     `json:"reclaimable"`
	Files       int64     `json:"files"`
	LastUsed    time.Time `json:"lastUsed"`
	Reasons     []Reason  `json:"reasons"`
	// Hint is a command a person can run for an item this package never removes.
	Hint string `json:"hint,omitempty"`
}

// Area is a kind of place that Omniview development writes to.
type Area struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Symbol is an SF Symbols name for a graphical client.
	Symbol string `json:"symbol"`
}

// AreaReport is one area with its items, largest reclaimable first.
type AreaReport struct {
	Area

	Bytes  int64 `json:"bytes"`
	Safe   int64 `json:"safe"`   // reclaimable bytes in TierSafe
	Review int64 `json:"review"` // reclaimable bytes in TierReview
	// ScannedAt is when these items were found; a partial scan keeps older areas.
	ScannedAt time.Time `json:"scannedAt"`
	Items     []Item    `json:"items"`
	Error     string    `json:"error,omitempty"`
}

// Volume is the disk that holds the home directory.
type Volume struct {
	Total int64 `json:"total"`
	Free  int64 `json:"free"`
}

// Report is the result of a scan.
type Report struct {
	SchemaVersion int          `json:"schemaVersion"`
	GeneratedAt   time.Time    `json:"generatedAt"`
	DurationMS    int64        `json:"durationMS"`
	Volume        Volume       `json:"volume"`
	Bytes         int64        `json:"bytes"`
	Safe          int64        `json:"safe"`
	Review        int64        `json:"review"`
	Areas         []AreaReport `json:"areas"`
}

// Outcome is what happened to one item in a prune.
type Outcome struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Action Action `json:"action"`
	// Status is planned, removed, skipped or failed.
	Status string `json:"status"`
	Freed  int64  `json:"freed"`
	Error  string `json:"error,omitempty"`
}

// PruneResult is the result of a prune, or of its plan when Applied is false.
type PruneResult struct {
	SchemaVersion int       `json:"schemaVersion"`
	Applied       bool      `json:"applied"`
	StartedAt     time.Time `json:"startedAt"`
	DurationMS    int64     `json:"durationMS"`
	Freed         int64     `json:"freed"`
	Volume        Volume    `json:"volume"`
	Outcomes      []Outcome `json:"outcomes"`
}

// Event is one line of --progress output.
type Event struct {
	// Phase is scan or prune.
	Phase string `json:"phase"`
	Area  string `json:"area"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
	// Bytes is a running total: bytes found while scanning, bytes freed while pruning.
	Bytes   int64  `json:"bytes"`
	Message string `json:"message,omitempty"`
}

// Env is what a provider may know about the machine. Tests replace every field.
type Env struct {
	Home   string
	Now    time.Time
	Policy Policy
	// Offline stops providers from asking GitHub.
	Offline bool
	// StateDir holds the snapshot, the policy, the size cache and the PR cache.
	StateDir string
	// Busy reports whether a live process has its working directory or its
	// executable at or below path.
	Busy func(path string) bool
	// Progress may be nil. Providers call it from any goroutine.
	Progress func(Event)
	Sizes    *SizeCache
}

// Provider finds the items of one area and removes them.
type Provider interface {
	Area() Area
	Scan(ctx context.Context, env *Env) ([]Item, error)
	// Prune proves item again, removes it and returns the bytes it freed.
	Prune(ctx context.Context, env *Env, item Item) (int64, error)
}
