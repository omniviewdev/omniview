// Package janitor keeps the telemetry directories within their disk budgets.
//
// A Janitor manages a fixed list of directories (logs, store, spool, crashes,
// bundles, flight, sent), each with optional byte, file-count and age caps.
// Sweep makes one pass: it enforces each directory's caps, oldest files first
// by modification time, and then a global ceiling across all of them,
// trimming the directories with a ceiling priority (bundles, then flight,
// then store) until the total fits.
//
// It also derives a disk mode from the free space of the volume holding the
// telemetry root: below LowFreeBytes every cap is halved, below
// CriticalFreeBytes the hub should stop writing the store and the flight
// recorder (crash files and logs continue). Subscribers learn of mode changes
// through OnModeChange.
//
// The janitor never follows symbolic links, never removes a directory, and
// skips in-progress files (a ".tmp-" prefix, or a ".lock", ".open" or ".tmp"
// suffix). Files in one directory that share a name up to their last extension
// (a spool segment and its ".retry" sidecar, a crash file and its ".json"
// sidecar) are kept or removed together and count as one file.
package janitor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Size units.
const (
	KiB int64 = 1 << 10
	MiB int64 = 1 << 20
	GiB int64 = 1 << 30
)

// Reasons a file was removed, as counted in Report.Reasons. They match the
// values of omniview.telemetry.dropped{reason}.
const (
	ReasonMaxAge        = "max_age"
	ReasonMaxFiles      = "max_files"
	ReasonMaxBytes      = "max_bytes"
	ReasonGlobalCeiling = "global_ceiling"
	// ReasonLowDisk marks a removal that only the halved low-disk caps required.
	ReasonLowDisk = "low_disk"
)

// Dir is one managed directory and its caps. A zero cap means no cap.
type Dir struct {
	// Name identifies the directory in reports ("logs", "spool", ...).
	Name string
	// Path is relative to Config.Root, or absolute for a directory that lives
	// elsewhere (the host's logs/ sits beside telemetry/, not under it).
	Path     string
	MaxBytes int64
	MaxFiles int
	MaxAge   time.Duration
	// CeilingPriority orders eviction under the global ceiling: 1 first, then
	// 2, and so on. Zero means the ceiling never trims this directory, though
	// its files still count toward the total.
	CeilingPriority int
	// Protect lists filepath.Match patterns of base names never removed, such
	// as the active log files a rotating writer holds open.
	Protect []string
}

// FreeSpaceFunc reports the bytes available to this user on the volume
// holding path. It returns an error (ErrFreeSpaceUnknown where the platform
// has no lookup) when the free space cannot be determined.
type FreeSpaceFunc func(path string) (uint64, error)

// ErrFreeSpaceUnknown is returned by FreeSpace on platforms without a lookup.
var ErrFreeSpaceUnknown = errors.New("janitor: free space unknown on this platform")

// Config configures a Janitor.
type Config struct {
	// Root is the telemetry root (<state>/telemetry). Relative Dir paths are
	// resolved against it and must stay inside it.
	Root string
	Dirs []Dir
	// GlobalMaxBytes caps the total of all managed directories. Zero: no cap.
	GlobalMaxBytes int64
	// LowFreeBytes and CriticalFreeBytes are the free-space thresholds of the
	// low-disk modes.
	LowFreeBytes      uint64
	CriticalFreeBytes uint64
	// FreeSpace defaults to the platform lookup.
	FreeSpace FreeSpaceFunc
	// Now defaults to time.Now.
	Now func() time.Time
}

// Default thresholds of the low-disk modes, and the factor they divide caps by.
const (
	DefaultLowFreeBytes      = uint64(2 * GiB)
	DefaultCriticalFreeBytes = uint64(500 * MiB)
	lowDiskDivisor           = 2
)

// DefaultConfig returns the budgets of plan 02 §2.8 for a telemetry root and
// the host log directory.
//
//nolint:exhaustruct,mnd // Unset caps mean no cap; the numbers are the plan's budgets.
func DefaultConfig(root, logDir string) Config {
	return Config{
		Root: root,
		Dirs: []Dir{
			{Name: "logs", Path: logDir, MaxBytes: 500 * MiB, MaxAge: 14 * 24 * time.Hour,
				Protect: []string{"omniview.log", "ui.log", "plugin.*.log"}},
			// The store enforces its own retention; only the ceiling trims it, and never the
			// open segments the store is writing (closed segments are .jsonl.gz).
			{Name: "store", Path: "store", CeilingPriority: 3, Protect: []string{"*.jsonl"}},
			{Name: "spool", Path: "spool", MaxBytes: 50 * MiB, MaxFiles: 2000, MaxAge: 7 * 24 * time.Hour},
			{Name: "crashes", Path: "crashes", MaxBytes: 20 * MiB, MaxFiles: 20, MaxAge: 30 * 24 * time.Hour},
			{Name: "bundles", Path: "bundles", MaxBytes: 200 * MiB, MaxFiles: 5, MaxAge: 7 * 24 * time.Hour, CeilingPriority: 1},
			{Name: "flight", Path: "flight", MaxBytes: 100 * MiB, MaxFiles: 10, MaxAge: 7 * 24 * time.Hour, CeilingPriority: 2},
			{Name: "profiles", Path: "profiles", MaxBytes: 50 * MiB, MaxFiles: 200, MaxAge: 7 * 24 * time.Hour, CeilingPriority: 1},
			{Name: "sent", Path: "sent", MaxBytes: 20 * MiB, MaxAge: 30 * 24 * time.Hour},
		},
		GlobalMaxBytes:    GiB,
		LowFreeBytes:      DefaultLowFreeBytes,
		CriticalFreeBytes: DefaultCriticalFreeBytes,
	}
}

// Level is the disk pressure level.
type Level int

// Disk pressure levels.
const (
	LevelNormal   Level = iota
	LevelLow            // caps halved
	LevelCritical       // caps halved; stop store and flight writes
)

func (l Level) String() string {
	switch l {
	case LevelNormal:
		return "normal"
	case LevelLow:
		return "low"
	case LevelCritical:
		return "critical"
	}
	return "unknown"
}

// Mode is the janitor's view of disk pressure after its last sweep.
type Mode struct {
	Level Level
	// FreeBytes is valid only when FreeKnown. An unknown free space is
	// treated as LevelNormal.
	FreeBytes uint64
	FreeKnown bool
	// StopStoreWrites and StopFlight tell the hub to stop writing the local
	// store and the flight recorder.
	StopStoreWrites bool
	StopFlight      bool
}

// DirReport is one directory's part of a Report.
type DirReport struct {
	BytesFreed   int64
	FilesRemoved int
	// BytesLeft and FilesLeft are what remains after the sweep.
	BytesLeft int64
	FilesLeft int
}

// Report is the result of one Sweep. A removed group counts as one file.
type Report struct {
	Mode         Mode
	BytesFreed   int64
	FilesRemoved int
	ByDir        map[string]DirReport
	// Reasons counts removed files by reason (Reason* constants).
	Reasons map[string]int
}

// Janitor enforces the disk budgets. Its methods are safe for concurrent use;
// sweeps are serialized.
type Janitor struct {
	cfg Config

	sweepMu sync.Mutex

	mu     sync.Mutex
	mode   Mode
	subs   map[int]func(Mode)
	nextID int
}

// New validates cfg and returns a Janitor.
func New(cfg Config) (*Janitor, error) {
	if cfg.Root == "" {
		return nil, errors.New("janitor: empty root")
	}
	seen := map[string]bool{}
	for _, d := range cfg.Dirs {
		if d.Name == "" || d.Path == "" {
			return nil, fmt.Errorf("janitor: dir %q needs a name and a path", d.Name)
		}
		if seen[d.Name] {
			return nil, fmt.Errorf("janitor: duplicate dir %q", d.Name)
		}
		seen[d.Name] = true
		if !filepath.IsAbs(d.Path) && !filepath.IsLocal(d.Path) {
			return nil, fmt.Errorf("janitor: dir %q path %q leaves the root", d.Name, d.Path)
		}
		for _, p := range d.Protect {
			if _, err := filepath.Match(p, ""); err != nil {
				return nil, fmt.Errorf("janitor: dir %q protect pattern %q: %w", d.Name, p, err)
			}
		}
	}
	if cfg.FreeSpace == nil {
		cfg.FreeSpace = FreeSpace
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Janitor{
		cfg:     cfg,
		sweepMu: sync.Mutex{},
		mu:      sync.Mutex{},
		mode:    Mode{Level: LevelNormal, FreeBytes: 0, FreeKnown: false, StopStoreWrites: false, StopFlight: false},
		subs:    map[int]func(Mode){},
		nextID:  0,
	}, nil
}

// Mode returns the disk mode found by the last sweep.
func (j *Janitor) Mode() Mode {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.mode
}

// OnModeChange registers fn to be called, from the sweeping goroutine, each
// time a sweep finds a different mode. It returns a function that unregisters fn.
func (j *Janitor) OnModeChange(fn func(Mode)) func() {
	j.mu.Lock()
	defer j.mu.Unlock()
	id := j.nextID
	j.nextID++
	j.subs[id] = fn
	return func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		delete(j.subs, id)
	}
}

// Run sweeps now and then every interval until ctx is done. report, if not
// nil, receives each sweep's result and error.
func (j *Janitor) Run(ctx context.Context, interval time.Duration, report func(Report, error)) error {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		r, err := j.Sweep(ctx)
		if report != nil {
			report(r, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Sweep makes one pass over the managed directories. Errors removing or
// reading single files do not stop the pass; they are joined into the
// returned error.
func (j *Janitor) Sweep(ctx context.Context) (Report, error) {
	j.sweepMu.Lock()
	defer j.sweepMu.Unlock()

	mode := j.computeMode()
	j.setMode(mode)
	halve := mode.Level != LevelNormal
	now := j.cfg.Now()

	rep := Report{Mode: mode, BytesFreed: 0, FilesRemoved: 0, ByDir: map[string]DirReport{}, Reasons: map[string]int{}}
	var errs []error
	remove := func(d *dirState, g *group, reason string) {
		if err := g.remove(); err != nil {
			errs = append(errs, err)
			return
		}
		g.removed = true
		d.bytes -= g.size
		d.count--
		dr := rep.ByDir[d.Name]
		dr.BytesFreed += g.size
		dr.FilesRemoved++
		rep.ByDir[d.Name] = dr
		rep.BytesFreed += g.size
		rep.FilesRemoved++
		rep.Reasons[reason]++
	}

	states := make([]*dirState, 0, len(j.cfg.Dirs))
	for _, d := range j.cfg.Dirs {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		st, err := j.scan(d)
		if err != nil {
			errs = append(errs, err)
		}
		if st == nil { // missing or refused: nothing to manage
			continue
		}
		states = append(states, st)
		j.enforceDir(st, now, halve, remove)
	}

	if j.cfg.GlobalMaxBytes > 0 {
		j.enforceCeiling(states, halve, remove)
	}

	for _, st := range states {
		dr := rep.ByDir[st.Name]
		dr.BytesLeft, dr.FilesLeft = st.bytes, st.count
		rep.ByDir[st.Name] = dr
	}
	return rep, errors.Join(errs...)
}

func (j *Janitor) computeMode() Mode {
	m := Mode{Level: LevelNormal, FreeBytes: 0, FreeKnown: false, StopStoreWrites: false, StopFlight: false}
	free, err := j.cfg.FreeSpace(j.cfg.Root)
	if err != nil {
		return m
	}
	m.FreeBytes, m.FreeKnown = free, true
	switch {
	case j.cfg.CriticalFreeBytes > 0 && free < j.cfg.CriticalFreeBytes:
		m.Level, m.StopStoreWrites, m.StopFlight = LevelCritical, true, true
	case j.cfg.LowFreeBytes > 0 && free < j.cfg.LowFreeBytes:
		m.Level = LevelLow
	}
	return m
}

func (j *Janitor) setMode(m Mode) {
	j.mu.Lock()
	changed := j.mode.Level != m.Level
	j.mode = m
	var fns []func(Mode)
	if changed {
		for _, fn := range j.subs {
			fns = append(fns, fn)
		}
	}
	j.mu.Unlock()
	for _, fn := range fns {
		fn(m)
	}
}

// enforceDir applies one directory's age, count and byte caps, oldest first.
func (j *Janitor) enforceDir(st *dirState, now time.Time, halve bool, remove func(*dirState, *group, string)) {
	maxFiles, maxBytes := st.MaxFiles, st.MaxBytes
	if halve {
		maxFiles, maxBytes = halfInt(maxFiles), halfInt64(maxBytes)
	}
	for _, g := range st.groups {
		if g.protected {
			continue
		}
		switch {
		case st.MaxAge > 0 && now.Sub(g.mtime) > st.MaxAge:
			remove(st, g, ReasonMaxAge)
		case maxFiles > 0 && st.count > maxFiles:
			remove(st, g, pick(st.count > st.MaxFiles, ReasonMaxFiles))
		case maxBytes > 0 && st.bytes > maxBytes:
			remove(st, g, pick(st.bytes > st.MaxBytes, ReasonMaxBytes))
		}
	}
}

// enforceCeiling trims directories in CeilingPriority order until the total
// of all managed directories fits the global ceiling.
func (j *Janitor) enforceCeiling(states []*dirState, halve bool, remove func(*dirState, *group, string)) {
	limit := j.cfg.GlobalMaxBytes
	if halve {
		limit = halfInt64(limit)
	}
	var total int64
	var order []*dirState
	for _, st := range states {
		total += st.bytes
		if st.CeilingPriority > 0 {
			order = append(order, st)
		}
	}
	sort.SliceStable(order, func(a, b int) bool { return order[a].CeilingPriority < order[b].CeilingPriority })
	for _, st := range order {
		for _, g := range st.groups {
			if total <= limit {
				return
			}
			if g.removed || g.protected {
				continue
			}
			before := st.bytes
			remove(st, g, pick(total > j.cfg.GlobalMaxBytes, ReasonGlobalCeiling))
			total -= before - st.bytes
		}
	}
}

// pick returns normal when the unhalved cap is also exceeded, else low_disk.
func pick(overNormalCap bool, normal string) string {
	if overNormalCap {
		return normal
	}
	return ReasonLowDisk
}

func halfInt(n int) int {
	if n <= 0 {
		return n
	}
	return max(n/lowDiskDivisor, 1)
}

func halfInt64(n int64) int64 {
	if n <= 0 {
		return n
	}
	return max(n/lowDiskDivisor, 1)
}

// --- scanning ---

type file struct {
	path string
	size int64
}

// group is the files of one directory that share a name up to the last
// extension. Its mtime is the oldest of its files (the creation of the item;
// sidecars are rewritten later).
type group struct {
	files     []file
	size      int64
	mtime     time.Time
	protected bool
	removed   bool
}

func (g *group) remove() error {
	var errs []error
	for _, f := range g.files {
		// Re-check right before removal: never remove what became a link or a directory.
		fi, err := os.Lstat(f.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}
		if rmErr := os.Remove(f.path); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			errs = append(errs, rmErr)
		}
	}
	return errors.Join(errs...)
}

type dirState struct {
	Dir
	groups []*group // oldest first
	bytes  int64
	count  int
}

// resolve returns the directory's path, or "" when it does not exist. It
// refuses a managed directory that is a symlink, and a relative one that
// resolves outside the root.
func (j *Janitor) resolve(d Dir) (string, error) {
	p := d.Path
	if !filepath.IsAbs(p) {
		p = filepath.Join(j.cfg.Root, p)
	}
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("janitor: %s (%s) is not a directory", d.Name, p)
	}
	if filepath.IsAbs(d.Path) {
		return p, nil
	}
	realRoot, err := filepath.EvalSymlinks(j.cfg.Root)
	if err != nil {
		return "", err
	}
	realDir, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	if rel, relErr := filepath.Rel(realRoot, realDir); relErr != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("janitor: %s (%s) resolves outside the root", d.Name, p)
	}
	return p, nil
}

func (j *Janitor) scan(d Dir) (*dirState, error) {
	base, err := j.resolve(d)
	if err != nil || base == "" {
		return nil, err
	}
	byKey := map[string]*group{}
	var errs []error
	// WalkDir does not follow symbolic links, to files or to directories.
	walkErr := filepath.WalkDir(base, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, err)
			if e != nil && e.IsDir() && path != base {
				return fs.SkipDir
			}
			return nil
		}
		if !e.Type().IsRegular() || inProgress(e.Name()) {
			return nil
		}
		if addErr := addFile(byKey, path, e, d.Protect); addErr != nil {
			errs = append(errs, addErr)
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, walkErr)
	}
	st := &dirState{Dir: d, groups: make([]*group, 0, len(byKey)), bytes: 0, count: 0}
	for _, g := range byKey {
		st.groups = append(st.groups, g)
		st.bytes += g.size
		st.count++
	}
	sort.Slice(st.groups, func(a, b int) bool {
		ga, gb := st.groups[a], st.groups[b]
		if !ga.mtime.Equal(gb.mtime) {
			return ga.mtime.Before(gb.mtime)
		}
		return ga.files[0].path < gb.files[0].path
	})
	return st, errors.Join(errs...)
}

// addFile adds a regular file to its group: the files of one directory that
// share a name up to the last extension.
func addFile(byKey map[string]*group, path string, e fs.DirEntry, protect []string) error {
	info, err := e.Info()
	if err != nil {
		return err
	}
	name := e.Name()
	key := filepath.Join(filepath.Dir(path), strings.TrimSuffix(name, filepath.Ext(name)))
	g := byKey[key]
	if g == nil {
		g = &group{files: nil, size: 0, mtime: info.ModTime(), protected: false, removed: false}
		byKey[key] = g
	}
	g.files = append(g.files, file{path: path, size: info.Size()})
	g.size += info.Size()
	if info.ModTime().Before(g.mtime) {
		g.mtime = info.ModTime()
	}
	if matchAny(protect, name) {
		g.protected = true
	}
	return nil
}

// inProgress reports names that writers use for files still being written or
// held: the spool's ".tmp-" temp files and ".lock"/".open"/".tmp" suffixes.
func inProgress(name string) bool {
	return strings.HasPrefix(name, ".tmp-") ||
		strings.HasSuffix(name, ".lock") ||
		strings.HasSuffix(name, ".open") ||
		strings.HasSuffix(name, ".tmp")
}

func matchAny(patterns []string, name string) bool {
	for _, p := range patterns {
		if ok, _ := filepath.Match(p, name); ok {
			return true
		}
	}
	return false
}
