package crashcapture

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

// Limits of a Peek: the same ones the bundle builder keeps for the crash files it copies.
const (
	peekMaxFileBytes  = 8 << 20
	peekMaxCopyBytes  = 48 << 20
	peekTempDirPrefix = "ovpeek-crashes-"
)

// Peek returns the reports of the host's crash directory (dir, the Root) and of the plugins' (dir/plugins/<id>), newest first,
// and changes nothing on disk. Collect cleans up sessions that ended cleanly and enforces the SDK's caps by deleting files,
// and a read must not claim a report or remove one, so Peek collects from a copy of the crash files in a temporary directory,
// with each file's modification time kept. The current session and the sessions of live processes are skipped, as in Collect.
func Peek(dir, currentSession string) ([]*crash.Report, error) {
	tmp, err := os.MkdirTemp("", peekTempDirPrefix)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	var (
		total int64
		out   []*crash.Report
		errs  []error
	)
	dirs := []string{dir}
	if entries, readErr := os.ReadDir(filepath.Join(dir, pluginsDir)); readErr == nil {
		for _, e := range entries {
			if e.IsDir() {
				dirs = append(dirs, filepath.Join(dir, pluginsDir, e.Name()))
			}
		}
	}
	for i, src := range dirs {
		dst := filepath.Join(tmp, "d"+strconv.Itoa(i))
		if mkErr := os.Mkdir(dst, 0o700); mkErr != nil {
			return out, mkErr
		}
		if copyErr := copyCrashFiles(src, dst, &total); copyErr != nil {
			errs = append(errs, copyErr)
			continue
		}
		reports, collectErr := crash.Collect(dst, crash.CollectOptions{ //nolint:exhaustruct // the other options take the kit's defaults, caps included
			CurrentSession: currentSession,
			InApp:          inApp,
		})
		errs = append(errs, collectErr)
		for _, r := range reports {
			if r != nil {
				r.RawPath = "" // the path points into the copy, which is gone after this call
				out = append(out, r)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b *crash.Report) int { return b.EndTime.Compare(a.EndTime) })
	return out, errors.Join(errs...)
}

// copyCrashFiles copies the regular crash files of src into dst, keeping their times. A missing src holds no reports.
func copyCrashFiles(src, dst string, total *int64) error {
	entries, err := os.ReadDir(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		switch filepath.Ext(e.Name()) {
		case ".crash", ".json", ".running":
		default:
			continue
		}
		info, infoErr := e.Info()
		if infoErr != nil || !info.Mode().IsRegular() || info.Size() > peekMaxFileBytes || *total+info.Size() > peekMaxCopyBytes {
			continue
		}
		*total += info.Size()
		if cpErr := CopyKeepingTime(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), info.ModTime()); cpErr != nil {
			return cpErr
		}
	}
	return nil
}

// CopyKeepingTime copies a file into one that does not exist yet, of mode 0600, and gives it the time mtime. Nothing is synced.
func CopyKeepingTime(from, to string, mtime time.Time) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	return os.Chtimes(to, mtime, mtime)
}
