// Package bundle builds the diagnostics bundle of plan 05 section 2.8: a zip in the
// `omniview-bundle/v1` layout that a person previews and then saves, attaches to an issue or
// sends. The same builder serves the report window and the headless CLI
// (`omniview diagnostics bundle`), and reads only files under the state directory, so it works
// while the app is not running. It never touches the network and never changes a file in the
// state directory.
//
// Every item is collected in memory and redacted before anything is kept:
//
//   - text (logs, settings, plugin names, the report form, crash text) goes through the SDK
//     privacy scrubber with the local identity (user name, home directory, host name) and the
//     caller's extra literals ("Hide more text");
//   - OTLP records from the local store (events, traces, metrics) go through the SDK policy
//     exporters with the DestBundle destination, which drop local-class attributes and scrub
//     technical strings, using the same scrubber.
//
// An item can be removed from a built [Bundle] before it is written, and a bundle can be built
// again with more literals. The install id never enters a bundle built here: it belongs to the
// upload path.
package bundle

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/log"

	"github.com/omniviewdev/omniview/internal/knownnames"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	hostregistry "github.com/omniviewdev/omniview/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
	"github.com/omniviewdev/plugin-sdk/settings"
)

// Format names the bundle layout in manifest.json.
const Format = "omniview-bundle/v1"

// SchemaVersion is the version of manifest.json, report.json and system.json this build writes.
const SchemaVersion = 1

// Category is what the person is reporting (plan 05 section 2.8). It sets which items start on.
type Category string

// Report categories.
const (
	CategoryBug    Category = "bug"
	CategorySlow   Category = "slow"
	CategoryCrash  Category = "crash"
	CategoryPlugin Category = "plugin"
)

// ParseCategory returns the category named s ("" is a bug report).
func ParseCategory(s string) (Category, error) {
	switch c := Category(strings.ToLower(strings.TrimSpace(s))); c {
	case "":
		return CategoryBug, nil
	case CategoryBug, CategorySlow, CategoryCrash, CategoryPlugin:
		return c, nil
	default:
		return "", fmt.Errorf("unknown report category %q (use bug, slow, crash or plugin)", s)
	}
}

// ItemID names one removable part of a bundle.
type ItemID string

// Items, in the order the bundle lists them.
const (
	ItemSystem   ItemID = "system"
	ItemPlugins  ItemID = "plugins"
	ItemSettings ItemID = "settings"
	ItemEvents   ItemID = "events"
	ItemLogs     ItemID = "logs"
	ItemTraces   ItemID = "traces"
	ItemMetrics  ItemID = "metrics"
	ItemCrashes  ItemID = "crashes"
	// ItemPerf, ItemProfiles and ItemFlight are the slowness capture (capture.go).
	ItemPerf     ItemID = "perf"
	ItemProfiles ItemID = "profiles"
	ItemFlight   ItemID = "flight"
	ItemSent     ItemID = "sent"
)

// AllItems lists every item in bundle order.
func AllItems() []ItemID {
	return []ItemID{ItemSystem, ItemPlugins, ItemSettings, ItemEvents, ItemLogs, ItemTraces, ItemMetrics, ItemCrashes, ItemPerf, ItemProfiles, ItemFlight, ItemSent}
}

// ParseItemID returns the item named s.
func ParseItemID(s string) (ItemID, error) {
	id := ItemID(strings.ToLower(strings.TrimSpace(s)))
	if !slices.Contains(AllItems(), id) {
		names := make([]string, 0, len(AllItems()))
		for _, i := range AllItems() {
			names = append(names, string(i))
		}
		return "", fmt.Errorf("unknown bundle item %q (use %s)", s, strings.Join(names, ", "))
	}
	return id, nil
}

// DefaultOn says whether an item starts on for a category: the include table of plan 05
// section 2.8. Logs start on for bug, crash and plugin reports; the sent ledger, which is not
// in the plan's table, always starts off. The slowness capture (perf series, profiles and flight
// snapshots) starts on for slow reports only.
func DefaultOn(id ItemID, c Category) bool {
	switch id {
	case ItemLogs:
		return c != CategorySlow
	case ItemSent:
		return false
	case ItemPerf, ItemProfiles, ItemFlight:
		return c == CategorySlow
	case ItemSystem, ItemPlugins, ItemSettings, ItemEvents, ItemTraces, ItemMetrics, ItemCrashes:
		return true
	}
	return true
}

// Default collection windows (plan 05 section 2.8). [Options.Since] replaces all of them.
const (
	WindowRecent  = 30 * time.Minute
	WindowMetrics = time.Hour
	// WindowPerf is how far back the perf series of a slowness capture reach. Plan 05 asks for 5
	// minutes and plan 06 for 15; the bundle takes 15 because it is the longer one (so it holds
	// plan 05's window), it is the window of the plan 06 aggregates and slow traces that the
	// same bundle holds, and a person who opens the report window after the slowness needs the
	// minutes that took. The series are 10 to 50 KB either way.
	WindowPerf = 15 * time.Minute
	// WindowCrashes is how far back crash reports count as recent.
	WindowCrashes = 7 * 24 * time.Hour
)

// Report is the form the person filled in. Its text is redacted like every other item.
type Report struct {
	Title       string
	Description string
	Steps       string
	// Plugin is the plugin the report is about; it also selects the plugin whose log is included.
	Plugin string
}

// AppInfo is what the caller knows about the running build. Level is read from the telemetry
// state file when empty.
type AppInfo struct {
	Version     string
	Commit      string
	Channel     string
	WebView     string
	Level       privacy.Level
	LevelSource string
}

// SettingsSource gives the settings summary its declarations and stored values. Values returns
// the stored values of one category, keyed by setting id, and an empty map when none are stored.
type SettingsSource struct {
	Categories []settings.Category
	Values     func(categoryID string) (map[string]any, error)
}

// Options configures [Build].
type Options struct {
	// StateDir is the app's state root: it holds logs/, plugins/ and telemetry/.
	StateDir string
	// Category sets the default items. Empty is a bug report.
	Category Category
	Report   Report
	// Include names the items to collect; nil collects the category's default items.
	Include []ItemID
	// Since replaces every default window when positive.
	Since time.Duration
	// ExtraLiterals are the texts the person asked to hide ("Hide more text").
	ExtraLiterals []string
	// LiteralSource supplies more texts to hide, such as the context names and server addresses
	// running plugins have seen. They go to the scrubber like ExtraLiterals but the person never
	// sees them. Build calls it once; nil adds none (the command line has no plugins).
	LiteralSource func(ctx context.Context) []string
	App           AppInfo
	// Settings supplies the settings summary; without it the item says so and holds nothing.
	Settings *SettingsSource
	// SessionID is the session the report belongs to. Empty uses this process's session.
	SessionID string
	// CurrentCrashSession is the live host's own crash session, which is never reported.
	CurrentCrashSession string
	// Capture is the slowness capture taken before the build (package capture); nil when none was
	// taken. Its profiles and flight snapshots are the profiles and flight items.
	Capture *Capture
	// SlowThreshold marks a span slow when choosing traces. Default one second.
	SlowThreshold time.Duration
	// Identity overrides the local identity literals; nil detects them.
	Identity *LocalIdentity
	// Policy overrides the registry policy of the host build.
	Policy *registry.Policy
	// Now is the clock. Default time.Now.
	Now func() time.Time
}

// File is one file of the bundle: a name inside the zip and its bytes.
type File struct {
	Name string
	Data []byte
	// Records counts the records in a JSON-lines file; 0 for other files.
	Records int
}

// Item is one removable part of a bundle with the files it writes.
type Item struct {
	ID    ItemID
	Title string
	// Default is whether the item starts on for the report's category.
	Default bool
	Files   []File
	// Since is the start of the window the item covers; zero when the item has none.
	Since time.Time
	// Scrubbed counts the replacement markers (<user>, <host>, <redacted> and so on) in the files.
	Scrubbed int
	// Dropped counts the records and attributes the DestBundle policy removed, by reason.
	Dropped map[string]int
	// Note says why an item is empty or incomplete. It holds no collected data.
	Note string
}

// Size is the byte size of the item's files.
func (it *Item) Size() int64 {
	var n int64
	for i := range it.Files {
		n += int64(len(it.Files[i].Data))
	}
	return n
}

// Records is the number of records in the item's files.
func (it *Item) Records() int {
	n := 0
	for i := range it.Files {
		n += it.Files[i].Records
	}
	return n
}

// Bundle is a built, redacted bundle that has not been written yet.
type Bundle struct {
	ReportID  string
	SessionID string
	Category  Category
	CreatedAt time.Time
	Report    Report
	// Items are the collected items, in bundle order.
	Items []*Item
	// TraceIDs are the ids of the traces in the bundle that hold a slow or failed span, slowest
	// first, at most [MaxTraceIDs]. They are empty without the traces item. They open the same
	// traces in the local store, and the manifest lists them.
	TraceIDs []string
	// Capture is the slowness capture the bundle was built with, or nil.
	Capture *Capture
	// NamesMayBeLeft says that what the host's connections are known by could not all be had, so that names of them may
	// stand in the bundle.
	NamesMayBeLeft bool

	reportFile File
	// extra is support.json and the screenshots (SetExtra).
	extra  []File
	redact *redactor
}

// Remove drops an item from the bundle and reports whether it was there.
func (b *Bundle) Remove(id ItemID) bool {
	n := len(b.Items)
	b.Items = slices.DeleteFunc(b.Items, func(it *Item) bool { return it.ID == id })
	return len(b.Items) != n
}

// SetReport replaces the form in the bundle: report.json is encoded again, redacted with the
// redactor the bundle was built with. Items are not collected again.
func (b *Bundle) SetReport(r Report) {
	b.Report, b.reportFile = encodeReport(b.redact, b.Category, b.ReportID, b.CreatedAt, r)
}

// ReportFile is the redacted report.json the bundle writes.
func (b *Bundle) ReportFile() File { return b.reportFile }

// Subset returns a bundle that holds the items keep accepts. It shares the files of the items
// with b, and changes nothing in b.
func (b *Bundle) Subset(keep func(ItemID) bool) *Bundle {
	cp := *b
	cp.Items = nil
	for _, it := range b.Items {
		if keep(it.ID) {
			cp.Items = append(cp.Items, it)
		}
	}
	return &cp
}

// Item returns the item with the given id, or nil.
func (b *Bundle) Item(id ItemID) *Item {
	for _, it := range b.Items {
		if it.ID == id {
			return it
		}
	}
	return nil
}

// Size is the total byte size of the files the bundle writes, before compression and without
// the manifest.
func (b *Bundle) Size() int64 {
	n := int64(len(b.reportFile.Data))
	for _, f := range b.extra {
		n += int64(len(f.Data))
	}
	for _, it := range b.Items {
		n += it.Size()
	}
	return n
}

// collector is the state shared by the item collectors of one build.
type collector struct {
	opts   Options
	now    time.Time
	redact *redactor
	policy *registry.Policy
	// root is the state directory.
	root string
	// slowTraces are the ids that the traces item chose to list in the bundle.
	slowTraces []string
}

// since returns the start of a collection window whose default length is def.
func (c *collector) since(def time.Duration) time.Time {
	if c.opts.Since > 0 {
		return c.now.Add(-c.opts.Since)
	}
	return c.now.Add(-def)
}

func (c *collector) telemetryDir() string { return filepath.Join(c.opts.StateDir, "telemetry") }

// Build collects and redacts the items of a bundle. A collector that fails does not fail the
// build: its item stays in the bundle, empty, with a note. Build fails only when the options are
// unusable or ctx ends.
//
//nolint:exhaustruct,gocognit // OTLP and SDK structs are built field by field; unset fields keep their zero value
func Build(ctx context.Context, opts Options) (*Bundle, error) {
	if opts.StateDir == "" {
		return nil, errors.New("bundle: no state directory")
	}
	cat, err := ParseCategory(string(opts.Category))
	if err != nil {
		return nil, err
	}
	opts.Category = cat
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.SessionID == "" {
		opts.SessionID = identity.SessionID()
	}
	if opts.SlowThreshold <= 0 {
		opts.SlowThreshold = time.Second
	}
	policy := opts.Policy
	if policy == nil {
		if policy, err = hostregistry.Policy(); err != nil {
			return nil, fmt.Errorf("bundle: telemetry registry: %w", err)
		}
	}
	ident := DetectIdentity()
	if opts.Identity != nil {
		ident = *opts.Identity
	}
	// What the host keeps of its connections is hidden also where no plugin runs to say it.
	known, allKnown := knownnames.Read(opts.StateDir)
	c := &collector{opts: opts, now: opts.Now().UTC(), redact: newRedactor(ident, hiddenLiterals(ctx, opts), known), policy: policy, root: opts.StateDir}

	want := opts.Include
	if want == nil {
		for _, id := range AllItems() {
			if DefaultOn(id, cat) {
				want = append(want, id)
			}
		}
	}
	b := &Bundle{
		ReportID:  "ovb_" + uuid.NewString(),
		SessionID: opts.SessionID,
		Category:  cat,
		CreatedAt: c.now,
		redact:    c.redact,
		Capture:   opts.Capture,

		NamesMayBeLeft: !allKnown,
	}
	b.Report, b.reportFile = c.reportForm(cat, b.ReportID)
	for _, id := range AllItems() {
		if !slices.Contains(want, id) {
			continue
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		it := c.collect(ctx, id)
		it.ID, it.Default = id, DefaultOn(id, cat)
		for i := range it.Files {
			it.Scrubbed += countMarkers(it.Files[i].Data)
		}
		b.Items = append(b.Items, it)
	}
	b.TraceIDs = c.slowTraces
	return b, ctx.Err()
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) collect(ctx context.Context, id ItemID) *Item {
	var (
		it  *Item
		err error
	)
	switch id {
	case ItemSystem:
		it, err = c.system()
	case ItemPlugins:
		it, err = c.plugins()
	case ItemSettings:
		it, err = c.settings()
	case ItemEvents:
		it, err = c.events(ctx)
	case ItemLogs:
		it, err = c.logs(ctx)
	case ItemTraces:
		it, err = c.traces(ctx)
	case ItemMetrics:
		it, err = c.metrics(ctx)
	case ItemCrashes:
		it, err = c.crashes()
	case ItemPerf:
		it, err = c.perf(ctx)
	case ItemProfiles:
		it = c.profiles()
	case ItemFlight:
		it = c.flight()
	case ItemSent:
		it, err = c.sent()
	}
	if it == nil {
		it = &Item{}
	}
	if err != nil {
		it.Note = c.redact.String("collection failed: " + err.Error())
	}
	return it
}

var safeNameRE = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// safeName makes s fit in a zip entry name.
func safeName(s string) string { return safeNameRE.ReplaceAllString(s, "_") }

// Ranks of log levels, lowest first.
const (
	rankUnknown = iota - 1
	rankDebug
	rankInfo
	rankWarn
	rankError
)

// levelOf is a log level's rank; a text that is no level has rankUnknown.
func levelOf(s string) int {
	switch strings.ToLower(s) {
	case "trace", "debug":
		return rankDebug
	case "info":
		return rankInfo
	case "warn", "warning":
		return rankWarn
	case "error", "dpanic", "panic", "fatal":
		return rankError
	}
	return rankUnknown
}

// severityKeep is the lowest OTLP severity an events and errors item keeps for records that are
// not declared events.
const severityKeep = log.SeverityError

// hiddenLiterals joins the texts the person asked to hide with those of the literal source. The
// result goes to the scrubber only.
func hiddenLiterals(ctx context.Context, opts Options) []string {
	if opts.LiteralSource == nil {
		return opts.ExtraLiterals
	}
	return append(slices.Clone(opts.ExtraLiterals), opts.LiteralSource(ctx)...)
}
