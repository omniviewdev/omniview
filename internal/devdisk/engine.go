package devdisk

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
)

const (
	snapshotFile = "snapshot.json"
	// measuredFile keeps the items as the providers measured them, where nested
	// items still include each other. The snapshot is derived from it.
	measuredFile = "measured.json"
	historyFile  = "history.jsonl"
	pruneLock    = "prune.lock"

	// parallelism bounds the providers or removals that run at the same time.
	parallelism = 3

	// unclassifiedArea lists what no other area explains.
	unclassifiedArea = "unclassified"

	phaseScan  = "scan"
	phasePrune = "prune"

	statusPlanned = "planned"
	statusRemoved = "removed"
	statusSkipped = "skipped"
	statusFailed  = "failed"
)

var (
	// ErrNoSnapshot reports that no scan has been saved.
	ErrNoSnapshot = errors.New("there is no saved disk scan")
	// ErrNotSaved reports that a scan finished but its snapshot could not be written.
	ErrNotSaved = errors.New("the disk scan could not be saved")
	// ErrUnknownArea reports an area ID that no provider has.
	ErrUnknownArea = errors.New("unknown disk area")
	// ErrUnknownItem reports an item ID that the report does not list.
	ErrUnknownItem = errors.New("unknown disk item")
	// ErrAutoDisabled reports an automatic prune while the policy does not allow it.
	ErrAutoDisabled = errors.New("automatic pruning is off (policy autoPrune)")
	// ErrPruneRunning reports that another process is pruning.
	ErrPruneRunning = errors.New("another disk prune is running")
)

// Providers returns one provider for each built-in area, in display order.
func Providers() []Provider {
	return []Provider{
		newBuildCaches(), newWorktrees(), newWorkspaces(), newProfiles(), newAppCaches(),
		newSessions(), newToolchains(), newUnclassified(), newCustom(),
	}
}

// NewEnv describes this machine for the user whose home directory is home.
// progress may be nil.
func NewEnv(ctx context.Context, home string, offline bool, progress func(Event)) (*Env, error) {
	stateDir := StateDir(home)
	policy, err := LoadPolicy(stateDir)
	if err != nil {
		return nil, err
	}
	return &Env{
		Home: home, Now: time.Now(), Policy: policy, Offline: offline, StateDir: stateDir,
		Busy: processBusy(ctx), Progress: progress, Sizes: OpenSizeCache(stateDir),
	}, nil
}

// StateDir is where the disk tool keeps its files for the given home directory.
func StateDir(home string) string {
	return filepath.Join(home, ".omniview-dev", "disk")
}

// Scan measures the given areas, or every area when none are given, and saves the
// result. A partial scan keeps the other areas of the saved snapshot. A provider
// that fails is reported in its AreaReport, with any items it could still read.
// When only saving fails, Scan returns the report together with ErrNotSaved.
func Scan(ctx context.Context, env *Env, areas []string) (Report, error) {
	return scan(ctx, env, Providers(), areas)
}

func scan(ctx context.Context, env *Env, providers []Provider, areas []string) (Report, error) {
	started := time.Now()
	if err := checkAreas(providers, areas); err != nil {
		return Report{}, err
	}
	selected := make([]Provider, 0, len(providers))
	for _, provider := range providers {
		if len(areas) == 0 || slices.Contains(areas, provider.Area().ID) {
			selected = append(selected, provider)
		}
	}

	results := make([]AreaReport, len(selected))
	var (
		wait  sync.WaitGroup
		mu    sync.Mutex
		done  int
		found int64
	)
	slots := make(chan struct{}, parallelism)
	for i, provider := range selected {
		wait.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			result := scanArea(ctx, env, provider)
			results[i] = result
			mu.Lock()
			defer mu.Unlock()
			done++
			found += result.Bytes
			env.report(Event{Phase: phaseScan, Area: result.ID, Done: done, Total: len(selected), Bytes: found, Message: ""})
		})
	}
	wait.Wait()
	if err := ctx.Err(); err != nil {
		return Report{}, fmt.Errorf("scan the disk: %w", err)
	}

	if len(areas) != 0 {
		// An unreadable snapshot is replaced; it holds nothing a scan cannot find again.
		if previous, err := loadReport(env.StateDir, measuredFile); err == nil {
			results = mergeAreas(providers, previous.Areas, results)
		}
	}
	measured := Report{
		SchemaVersion: SchemaVersion, GeneratedAt: env.Now, Areas: results,
		DurationMS: 0, Volume: Volume{Total: 0, Free: 0}, Bytes: 0, Safe: 0, Review: 0,
	}
	report := countOnce(measured)
	volume, err := ReadVolume(env.Home)
	if err != nil {
		return Report{}, err
	}
	env.report(Event{
		Phase: phaseScan, Area: "", Done: len(selected), Total: len(selected), Bytes: report.Bytes, Message: "",
	})

	if env.Sizes != nil {
		// The size cache only makes the next scan faster, so losing it is harmless.
		_ = env.Sizes.Save()
	}
	report.Volume, measured.Volume = volume, volume
	report.DurationMS = time.Since(started).Milliseconds()
	measured.DurationMS = report.DurationMS
	if err = saveScan(env.StateDir, measured, report); err != nil {
		return report, fmt.Errorf("%w: %w", ErrNotSaved, err)
	}
	return report, nil
}

func scanArea(ctx context.Context, env *Env, provider Provider) AreaReport {
	result := AreaReport{
		Area: provider.Area(), Items: []Item{},
		Bytes: 0, Safe: 0, Review: 0, ScannedAt: env.Now, Error: "",
	}
	items, err := provider.Scan(ctx, env)
	// A provider that could read only part of its area returns both.
	if err != nil {
		result.Error = err.Error()
	}
	if items != nil {
		result.Items = items
	}
	sumArea(&result)
	return result
}

// countOnce derives the report to show from the measured one, so that no byte
// is counted twice. A path listed twice keeps its strictest tier, and among equal
// tiers the first area, except that the unclassified area always gives way. The
// nearest outer item loses the size of each item inside it, except of a build
// cache, which no other area measures.
func countOnce(measured Report) Report {
	report := measured
	report.Areas = dropRepeatedPaths(measured.Areas)
	var items []*Item
	var raw []Item
	for i := range report.Areas {
		kept := report.Areas[i].Items
		for j := range kept {
			items = append(items, &kept[j])
			raw = append(raw, kept[j])
		}
	}

	paths := make([]string, len(raw))
	for i := range raw {
		paths[i] = raw[i].Path
	}
	for i, outer := range outerPaths(paths) {
		if outer < 0 || raw[i].Area == buildCachesArea {
			continue
		}
		items[outer].Bytes = max(0, items[outer].Bytes-raw[i].Bytes)
		items[outer].Reclaimable = max(0, items[outer].Reclaimable-raw[i].Reclaimable)
	}

	for i := range report.Areas {
		slices.SortFunc(report.Areas[i].Items, func(a, b Item) int {
			return cmp.Or(cmp.Compare(b.Reclaimable, a.Reclaimable), cmp.Compare(b.Bytes, a.Bytes), strings.Compare(a.ID, b.ID))
		})
		sumArea(&report.Areas[i])
	}
	total(&report)
	return report
}

// pathOwners returns, for each path, the item that lists it.
func pathOwners(areas []AreaReport) map[string]Item {
	owner := map[string]Item{}
	strictness := tierStrictness()
	for _, unclassified := range []bool{false, true} {
		for _, area := range areas {
			if (area.ID == unclassifiedArea) != unclassified {
				continue
			}
			for _, item := range area.Items {
				current, taken := owner[item.Path]
				if !taken || !unclassified && strictness[item.Tier] > strictness[current.Tier] {
					owner[item.Path] = item
				}
			}
		}
	}
	return owner
}

// dropRepeatedPaths returns a copy of areas that lists each path once.
func dropRepeatedPaths(areas []AreaReport) []AreaReport {
	owner := pathOwners(areas)
	copied := slices.Clone(areas)
	for i := range copied {
		kept := make([]Item, 0, len(copied[i].Items))
		for _, item := range copied[i].Items {
			if item.Path == "" || owner[item.Path].ID == item.ID {
				delete(owner, item.Path)
				kept = append(kept, item)
			}
		}
		copied[i].Items = kept
	}
	return copied
}

// outerPaths returns, for each path, the index of the nearest other path that
// contains it, or -1.
func outerPaths(paths []string) []int {
	// With the separator sorting first, everything inside a path follows it directly.
	keys := make([]string, len(paths))
	order := make([]int, len(paths))
	for i, path := range paths {
		keys[i] = strings.ReplaceAll(path, string(filepath.Separator), "\x00")
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return strings.Compare(keys[a], keys[b]) })
	outer := make([]int, len(paths))
	var stack []int
	for _, i := range order {
		for len(stack) != 0 && !strings.HasPrefix(keys[i], keys[stack[len(stack)-1]]+"\x00") {
			stack = stack[:len(stack)-1]
		}
		outer[i] = -1
		if len(stack) != 0 {
			outer[i] = stack[len(stack)-1]
		}
		if paths[i] != "" {
			stack = append(stack, i)
		}
	}
	return outer
}

func saveScan(stateDir string, measured, report Report) error {
	if err := writeJSON(filepath.Join(stateDir, measuredFile), measured); err != nil {
		return err
	}
	return writeJSON(filepath.Join(stateDir, snapshotFile), report)
}

// mergeAreas replaces the scanned areas of previous, in provider order.
func mergeAreas(providers []Provider, previous, scanned []AreaReport) []AreaReport {
	byID := make(map[string]AreaReport, len(providers))
	for _, area := range previous {
		byID[area.ID] = area
	}
	for _, area := range scanned {
		byID[area.ID] = area
	}
	merged := make([]AreaReport, 0, len(byID))
	for _, provider := range providers {
		if area, ok := byID[provider.Area().ID]; ok {
			merged = append(merged, area)
		}
	}
	return merged
}

func sumArea(area *AreaReport) {
	area.Bytes, area.Safe, area.Review = 0, 0, 0
	for _, item := range area.Items {
		area.Bytes += item.Bytes
		switch item.Tier {
		case TierSafe:
			area.Safe += item.Reclaimable
		case TierReview:
			area.Review += item.Reclaimable
		case TierKeep:
		}
	}
}

func total(report *Report) {
	report.Bytes, report.Safe, report.Review = 0, 0, 0
	for _, area := range report.Areas {
		report.Bytes += area.Bytes
		report.Safe += area.Safe
		report.Review += area.Review
	}
}

func checkAreas(providers []Provider, areas []string) error {
	for _, id := range areas {
		if !slices.ContainsFunc(providers, func(p Provider) bool { return p.Area().ID == id }) {
			return fmt.Errorf("%w: %s", ErrUnknownArea, id)
		}
	}
	return nil
}

func (env *Env) report(event Event) {
	if env.Progress != nil {
		env.Progress(event)
	}
}

// LoadSnapshot reads the last saved scan, or returns ErrNoSnapshot.
func LoadSnapshot(stateDir string) (Report, error) {
	return loadReport(stateDir, snapshotFile)
}

func loadReport(stateDir, name string) (Report, error) {
	var report Report
	data, err := os.ReadFile(filepath.Join(stateDir, name))
	if errors.Is(err, os.ErrNotExist) {
		return report, ErrNoSnapshot
	}
	if err != nil {
		return report, fmt.Errorf("read the disk snapshot: %w", err)
	}
	if err = json.Unmarshal(data, &report); err != nil {
		return Report{}, fmt.Errorf("read the disk snapshot: %w", err)
	}
	if report.SchemaVersion != SchemaVersion {
		return Report{}, ErrNoSnapshot
	}
	return report, nil
}

// Selection says which items of a report a prune takes.
//
// With no Areas and no IDs, every safe item is selected. Areas selects the safe
// items of those areas, and IDs adds the named items. A named review item also
// needs IncludeReview. Keep items are never removed. Auto limits the selection
// to safe items of the areas in the policy.
type Selection struct {
	Areas         []string
	IDs           []string
	IncludeReview bool
	Auto          bool
	// Apply removes the items. Without it the result is only a plan.
	Apply bool
}

type target struct {
	area string
	item Item
	// inner is true when another item of the report contains this one.
	inner bool
	// refused says why a named item is not removed.
	refused string
}

// Prune plans or applies the removal of the selected items of report. In a plan,
// Freed is the number of bytes that applying is expected to return.
func Prune(ctx context.Context, env *Env, report Report, selection Selection) (PruneResult, error) {
	if selection.Apply {
		// Processes may have started since the scan.
		fresh := *env
		fresh.Busy = processBusy(ctx)
		env = &fresh
	}
	return prune(ctx, env, Providers(), report, selection)
}

func prune(ctx context.Context, env *Env, providers []Provider, report Report, selection Selection) (PruneResult, error) {
	started := time.Now()
	result := PruneResult{
		SchemaVersion: SchemaVersion, Applied: selection.Apply, StartedAt: started, Outcomes: []Outcome{},
		DurationMS: 0, Freed: 0, Volume: Volume{Total: 0, Free: 0},
	}
	if selection.Auto && !env.Policy.AutoPrune {
		return result, ErrAutoDisabled
	}
	targets, err := selectTargets(env.Policy, providers, report, selection)
	if err != nil {
		return result, err
	}

	if selection.Apply {
		unlock, lockErr := lockPrune(env.StateDir)
		if lockErr != nil {
			return result, lockErr
		}
		defer unlock()
		result.Outcomes = applyTargets(ctx, env, providers, targets)
	} else {
		result.Outcomes = planTargets(targets)
	}
	for _, outcome := range result.Outcomes {
		result.Freed += outcome.Freed
	}

	var saveErr error
	if selection.Apply {
		saveErr = errors.Join(updateSnapshot(env, result.Outcomes), appendHistory(env.StateDir, started, result.Outcomes))
	}
	if result.Volume, err = ReadVolume(env.Home); err != nil {
		saveErr = errors.Join(saveErr, err)
	}
	result.DurationMS = time.Since(started).Milliseconds()
	if err = ctx.Err(); err != nil {
		return result, fmt.Errorf("prune the disk: %w", err)
	}
	return result, saveErr
}

// lockPrune lets one process remove items at a time.
func lockPrune(stateDir string) (func(), error) {
	if err := os.MkdirAll(stateDir, privateDirectory); err != nil {
		return nil, fmt.Errorf("prepare the disk state: %w", err)
	}
	lock := flock.New(filepath.Join(stateDir, pruneLock))
	locked, err := lock.TryLock()
	if err != nil {
		return nil, fmt.Errorf("lock the disk prune: %w", err)
	}
	if !locked {
		return nil, ErrPruneRunning
	}
	return func() { _ = lock.Unlock() }, nil
}

func planTargets(targets []target) []Outcome {
	outcomes := make([]Outcome, 0, len(targets))
	for _, t := range targets {
		outcome := t.outcome(statusPlanned)
		if t.refused == "" {
			outcome.Freed = t.item.Reclaimable
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes
}

func selectTargets(policy Policy, providers []Provider, report Report, selection Selection) ([]target, error) {
	if err := checkAreas(providers, selection.Areas); err != nil {
		return nil, err
	}
	named := make(map[string]bool, len(selection.IDs))
	for _, id := range selection.IDs {
		named[id] = false
	}
	everything := len(selection.Areas) == 0 && len(selection.IDs) == 0
	outer, next := outerPaths(itemPaths(report)), 0
	var targets []target
	for _, area := range report.Areas {
		inAreas := everything || slices.Contains(selection.Areas, area.ID)
		autoAllowed := len(policy.AutoAreas) == 0 || slices.Contains(policy.AutoAreas, area.ID)
		for _, item := range area.Items {
			inner := outer[next] >= 0
			next++
			_, byID := named[item.ID]
			if byID {
				named[item.ID] = true
			}
			removable := item.Tier == TierSafe && item.Action != ActionNone
			refused := selection.refusal(item, byID, autoAllowed)
			if byID || inAreas && removable && refused == "" {
				targets = append(targets, target{area: area.ID, item: item, inner: inner, refused: refused})
			}
		}
	}
	for _, id := range selection.IDs {
		if !named[id] {
			return nil, fmt.Errorf("%w: %s", ErrUnknownItem, id)
		}
	}
	return targets, nil
}

// itemPaths lists the path of every item in report order.
func itemPaths(report Report) []string {
	var paths []string
	for _, area := range report.Areas {
		for _, item := range area.Items {
			paths = append(paths, item.Path)
		}
	}
	return paths
}

// refusal returns why the selection may not remove item, or an empty string.
func (selection Selection) refusal(item Item, named, autoAllowed bool) string {
	switch {
	case selection.Auto && !autoAllowed:
		return "the policy does not prune this area automatically"
	case item.Tier == TierSafe && item.Action != ActionNone:
		return ""
	case item.Action == ActionNone || item.Tier == TierKeep:
		return "this item is never removed"
	case item.Tier != TierReview:
		return "this item has an unknown tier"
	case selection.Auto:
		return "an automatic prune takes safe items only"
	case !named:
		return "a review item must be named"
	case !selection.IncludeReview:
		return "a review item also needs include-review"
	default:
		return ""
	}
}

func (t target) outcome(status string) Outcome {
	outcome := Outcome{ID: t.item.ID, Title: t.item.Title, Action: t.item.Action, Status: status, Freed: 0, Error: ""}
	if t.refused != "" {
		outcome.Status, outcome.Error = statusSkipped, t.refused
	}
	return outcome
}

// applyTargets removes several items at once. An item starts only after every
// selected item inside it has finished.
func applyTargets(ctx context.Context, env *Env, providers []Provider, targets []target) []Outcome {
	byArea := make(map[string]Provider, len(providers))
	for _, provider := range providers {
		byArea[provider.Area().ID] = provider
	}
	paths := make([]string, len(targets))
	for i, t := range targets {
		paths[i] = t.item.Path
	}
	inner := make([][]int, len(targets))
	for i, outer := range outerPaths(paths) {
		if outer >= 0 {
			inner[outer] = append(inner[outer], i)
		}
	}

	outcomes := make([]Outcome, len(targets))
	finished := make([]chan struct{}, len(targets))
	var (
		wait  sync.WaitGroup
		mu    sync.Mutex
		done  int
		freed int64
	)
	slots := make(chan struct{}, parallelism)
	var start func(int)
	start = func(i int) {
		if finished[i] != nil {
			return
		}
		finished[i] = make(chan struct{})
		for _, j := range inner[i] {
			start(j)
		}
		for _, j := range inner[i] {
			<-finished[j]
		}
		t := targets[i]
		slots <- struct{}{}
		wait.Go(func() {
			defer close(finished[i])
			defer func() { <-slots }()
			outcome := applyTarget(ctx, env, byArea[t.area], t)
			outcomes[i] = outcome
			mu.Lock()
			defer mu.Unlock()
			done++
			freed += outcome.Freed
			env.report(Event{Phase: phasePrune, Area: t.area, Done: done, Total: len(targets), Bytes: freed, Message: t.item.Title})
		})
	}
	for i := range targets {
		start(i)
	}
	wait.Wait()
	env.report(Event{Phase: phasePrune, Area: "", Done: done, Total: len(targets), Bytes: freed, Message: ""})
	return outcomes
}

func applyTarget(ctx context.Context, env *Env, provider Provider, t target) Outcome {
	outcome := t.outcome(statusRemoved)
	if t.refused != "" {
		return outcome
	}
	if err := ctx.Err(); err != nil {
		outcome.Status, outcome.Error = statusSkipped, "the prune was canceled"
		return outcome
	}
	if provider == nil {
		outcome.Status, outcome.Error = statusSkipped, "no provider handles this area"
		return outcome
	}
	// Removing something around or beside an inner item may have taken it.
	if t.inner {
		if _, err := os.Lstat(t.item.Path); errors.Is(err, os.ErrNotExist) {
			return outcome
		}
	}
	freed, err := provider.Prune(ctx, env, t.item)
	// A removal that failed part way may still have freed space.
	outcome.Freed = freed
	switch {
	case errors.Is(err, ErrChanged):
		outcome.Status, outcome.Error = statusSkipped, err.Error()
	case err != nil:
		outcome.Status, outcome.Error = statusFailed, err.Error()
	}
	return outcome
}

type itemSize struct{ bytes, reclaimable int64 }

// freedByPrune is what a prune took from the measured report.
type freedByPrune struct {
	gone    map[string]bool
	trimmed map[string]itemSize
	// inside is what was freed below each path.
	inside map[string]itemSize
}

func freedSizes(measured Report, outcomes []Outcome) freedByPrune {
	byID := make(map[string]Outcome, len(outcomes))
	for _, outcome := range outcomes {
		byID[outcome.ID] = outcome
	}
	result := freedByPrune{gone: map[string]bool{}, trimmed: map[string]itemSize{}, inside: map[string]itemSize{}}
	for _, area := range measured.Areas {
		for _, item := range area.Items {
			outcome, ok := byID[item.ID]
			if !ok || outcome.Status == statusSkipped {
				continue
			}
			freed := itemSize{outcome.Freed, outcome.Freed}
			if outcome.Status == statusRemoved && item.Action != ActionTrim {
				result.gone[item.Path] = true
				freed = itemSize{item.Bytes, item.Reclaimable}
			} else {
				result.trimmed[item.Path] = freed
			}
			// No item around a build cache counted its bytes.
			if area.ID != buildCachesArea {
				result.addInside(item.Path, freed)
			}
		}
	}
	return result
}

// addInside records what was freed at path for every directory above it.
func (f freedByPrune) addInside(path string, freed itemSize) {
	for parent := filepath.Dir(path); parent != path; path, parent = parent, filepath.Dir(parent) {
		sum := f.inside[parent]
		f.inside[parent] = itemSize{sum.bytes + freed.bytes, sum.reclaimable + freed.reclaimable}
	}
}

// updateSnapshot drops removed items and lowers the sizes of trimmed items and
// of the items around what was freed.
func updateSnapshot(env *Env, outcomes []Outcome) error {
	measured, err := loadReport(env.StateDir, measuredFile)
	if errors.Is(err, ErrNoSnapshot) {
		return nil
	}
	if err != nil {
		return err
	}
	freed := freedSizes(measured, outcomes)
	gone, trimmed, inside := freed.gone, freed.trimmed, freed.inside
	below := func(path string) bool {
		for parent := filepath.Dir(path); parent != path; path, parent = parent, filepath.Dir(parent) {
			if gone[parent] {
				return true
			}
		}
		return false
	}
	for i := range measured.Areas {
		area := &measured.Areas[i]
		area.Items = slices.DeleteFunc(area.Items, func(item Item) bool { return gone[item.Path] || below(item.Path) })
		for j := range area.Items {
			item := &area.Items[j]
			own, under := trimmed[item.Path], inside[item.Path]
			item.Bytes = max(0, item.Bytes-own.bytes-under.bytes)
			item.Reclaimable = max(0, item.Reclaimable-own.reclaimable-under.reclaimable)
		}
	}
	if volume, volumeErr := ReadVolume(env.Home); volumeErr == nil {
		measured.Volume = volume
	}
	if err = saveScan(env.StateDir, measured, countOnce(measured)); err != nil {
		return fmt.Errorf("update the disk snapshot: %w", err)
	}
	return nil
}

func appendHistory(stateDir string, at time.Time, outcomes []Outcome) error {
	if len(outcomes) == 0 {
		return nil
	}
	file, err := os.OpenFile(filepath.Join(stateDir, historyFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("record the disk prune: %w", err)
	}
	encoder := json.NewEncoder(file)
	for _, outcome := range outcomes {
		if err = encoder.Encode(struct {
			At time.Time `json:"at"`
			Outcome
		}{at, outcome}); err != nil {
			break
		}
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("record the disk prune: %w", err)
	}
	return nil
}

// busyMatcher reports whether any of the used paths is at or below a path. The
// used paths come from the kernel, so their symlinks are already resolved.
// foldCase suits a volume that ignores case; it can only make more paths busy.
func busyMatcher(used []string, foldCase bool) func(string) bool {
	fold := func(path string) string {
		if foldCase {
			return strings.ToLower(path)
		}
		return path
	}
	paths := make([]string, len(used))
	for i, path := range used {
		paths[i] = fold(filepath.Clean(path))
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	return func(path string) bool {
		path = fold(resolved(path))
		if _, found := slices.BinarySearch(paths, path); found {
			return true
		}
		below := strings.TrimSuffix(path, string(filepath.Separator)) + string(filepath.Separator)
		i := sort.SearchStrings(paths, below)
		return i < len(paths) && strings.HasPrefix(paths[i], below)
	}
}

// alwaysBusy is the answer when the processes cannot be read.
func alwaysBusy(string) bool { return true }
