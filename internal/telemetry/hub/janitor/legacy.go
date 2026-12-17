package janitor

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// Legacy log files in the host log directory (plan 09, item 3.12):
//
//   - app.log and its rotated backups, written by the deleted
//     backend/clients/logger.go (1 GiB x 30 x 90 d). Nothing writes them now.
//   - rotated backups of ui.log (backend/diagnostics/logger.go, still 1 GiB x
//     30 x 90 d until plan 09 item 3.2 caps it at 20 MiB x 3).
//
// Rotated names are lumberjack's: <name>-<2006-01-02T15-04-05.000>.log[.gz].
var (
	legacyAppLog = regexp.MustCompile(`^app(-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.\d{3})?\.log(\.gz)?$`)
	legacyUIBak  = regexp.MustCompile(`^ui-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.\d{3}\.log(\.gz)?$`)
)

// LegacyOptions bounds the ui.log backups that CleanupLegacyLogs keeps.
type LegacyOptions struct {
	// UIKeepBackups is how many of the newest ui.log backups to keep.
	UIKeepBackups int
	// UIMaxBackupBytes removes any ui.log backup larger than this. Zero: no limit.
	UIMaxBackupBytes int64
}

// The ui.log cap of plan 09 item 3.2: 20 MiB x 3.
const (
	legacyUIKeepBackups    = 3
	legacyUIMaxBackupBytes = 20 * MiB
)

// DefaultLegacyOptions matches the ui.log cap of plan 09 item 3.2 (20 MiB x 3).
func DefaultLegacyOptions() LegacyOptions {
	return LegacyOptions{UIKeepBackups: legacyUIKeepBackups, UIMaxBackupBytes: legacyUIMaxBackupBytes}
}

// LegacyReport lists what CleanupLegacyLogs removed, by base name.
type LegacyReport struct {
	Removed    []string
	BytesFreed int64
}

// CleanupLegacyLogs removes legacy log files from the top level of logDir:
// every app.log file, and ui.log backups beyond the newest UIKeepBackups or
// over UIMaxBackupBytes. It never touches ui.log itself, omniview.log, plugin
// logs, subdirectories or symbolic links. The hub calls it once at startup;
// a missing logDir is not an error.
func CleanupLegacyLogs(logDir string, opts LegacyOptions) (LegacyReport, error) {
	var rep LegacyReport
	entries, err := os.ReadDir(logDir)
	if errors.Is(err, fs.ErrNotExist) {
		return rep, nil
	}
	if err != nil {
		return rep, err
	}

	type cand struct {
		name string
		size int64
	}
	var victims, uiBackups []cand
	var errs []error
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		isApp, isUI := legacyAppLog.MatchString(name), legacyUIBak.MatchString(name)
		if !isApp && !isUI {
			continue
		}
		info, infoErr := e.Info()
		if infoErr != nil {
			errs = append(errs, infoErr)
			continue
		}
		c := cand{name: name, size: info.Size()}
		if isApp || (opts.UIMaxBackupBytes > 0 && c.size > opts.UIMaxBackupBytes) {
			victims = append(victims, c)
		} else {
			uiBackups = append(uiBackups, c)
		}
	}
	// The timestamp in the name sorts lexically; newest first.
	sort.Slice(uiBackups, func(a, b int) bool { return uiBackups[a].name > uiBackups[b].name })
	if keep := max(opts.UIKeepBackups, 0); len(uiBackups) > keep {
		victims = append(victims, uiBackups[keep:]...)
	}

	for _, c := range victims {
		if rmErr := os.Remove(filepath.Join(logDir, c.name)); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			errs = append(errs, rmErr)
			continue
		}
		rep.Removed = append(rep.Removed, c.name)
		rep.BytesFreed += c.size
	}
	sort.Strings(rep.Removed)
	return rep, errors.Join(errs...)
}
