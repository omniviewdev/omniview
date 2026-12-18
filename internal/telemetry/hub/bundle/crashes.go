package bundle

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

// Limits of the crash and sent-ledger items.
const (
	maxCrashFileBytes  = 8 << 20
	maxCrashCopyBytes  = 48 << 20
	maxCrashReports    = 5
	maxSentFiles       = 20
	maxSentFileBytes   = 1 << 20
	crashDirName       = "crashes"
	sentDirName        = "sent"
	crashTempDirPrefix = "ovbundle-crashes-"
	// scanInitBytes is the initial line buffer of the line scanners.
	scanInitBytes = 64 << 10
)

// crashes collects the recent crash reports.
//
// crash.Collect cleans up sessions that ended cleanly and enforces the caps by deleting files,
// and a bundle must not change the state directory, or take a report the app has not shown the
// person yet. So the collector runs it on a copy of the crash files in a temporary directory,
// with each file's modification time kept (a report's end time is its file's time). Nothing in
// the real directory is removed, moved or claimed.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) crashes() (*Item, error) {
	it := &Item{Title: "Recent crash reports", Since: c.since(WindowCrashes)}
	if c.opts.Since > WindowCrashes {
		it.Since = c.since(c.opts.Since)
	}
	src := filepath.Join(c.telemetryDir(), crashDirName)
	entries, err := os.ReadDir(src)
	if errors.Is(err, fs.ErrNotExist) {
		it.Note = "no crash reports"
		return it, nil
	}
	if err != nil {
		return it, err
	}
	tmp, err := os.MkdirTemp("", crashTempDirPrefix)
	if err != nil {
		return it, err
	}
	defer os.RemoveAll(tmp)
	var total int64
	for _, e := range entries {
		switch filepath.Ext(e.Name()) {
		case ".crash", ".json", ".running":
		default:
			continue
		}
		info, infoErr := e.Info()
		if infoErr != nil || !info.Mode().IsRegular() || info.Size() > maxCrashFileBytes || total+info.Size() > maxCrashCopyBytes {
			continue
		}
		total += info.Size()
		if cpErr := copyWithTime(filepath.Join(src, e.Name()), filepath.Join(tmp, e.Name()), info.ModTime()); cpErr != nil {
			return it, cpErr
		}
	}
	reports, err := crash.Collect(tmp, crash.CollectOptions{
		CurrentSession: c.opts.CurrentCrashSession,
		Scrubber:       c.redact.crash,
		Now:            func() time.Time { return c.now },
	})
	reports = slices.DeleteFunc(reports, func(r *crash.Report) bool { return r.EndTime.Before(it.Since) })
	if len(reports) > maxCrashReports {
		reports = reports[len(reports)-maxCrashReports:] // oldest first: keep the newest
	}
	long := c.redact.longer()
	for _, r := range reports {
		data, jsonErr := long.JSON(r)
		if jsonErr != nil {
			err = errors.Join(err, jsonErr)
			continue
		}
		it.Files = append(it.Files, File{Name: "crashes/" + safeName(r.SessionID) + ".json", Data: data, Records: 1})
	}
	if len(it.Files) == 0 && err == nil {
		it.Note = "no crash reports in the window"
	}
	return it, err
}

func copyWithTime(from, to string, mtime time.Time) error {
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

// sent includes the ledger of what was uploaded, when the app keeps one: every file in
// <state>/telemetry/sent, redacted line by line. It is optional and off by default.
//
//nolint:exhaustruct,gocognit // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) sent() (*Item, error) {
	it := &Item{Title: "Sent ledger"}
	dir := filepath.Join(c.telemetryDir(), sentDirName)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		it.Note = "this build keeps no sent ledger"
		return it, nil
	}
	if err != nil {
		return it, err
	}
	type named struct {
		name string
		mod  time.Time
	}
	var files []named
	for _, e := range entries {
		if info, infoErr := e.Info(); infoErr == nil && !strings.HasSuffix(e.Name(), ".gz") && info.Mode().IsRegular() && info.Size() <= maxSentFileBytes {
			files = append(files, named{e.Name(), info.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	if len(files) > maxSentFiles {
		files = files[:maxSentFiles]
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	var errs []error
	for _, f := range files {
		raw, readErr := os.ReadFile(filepath.Join(dir, f.name))
		if readErr != nil {
			errs = append(errs, readErr)
			continue
		}
		var out bytes.Buffer
		n := 0
		sc := bufio.NewScanner(bytes.NewReader(raw))
		sc.Buffer(make([]byte, 0, scanInitBytes), maxSentFileBytes)
		for sc.Scan() {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			if scrubbed, ok := c.redact.Line(line); ok {
				out.Write(scrubbed)
			} else {
				out.WriteString(c.redact.String(string(line)))
			}
			out.WriteByte('\n')
			n++
		}
		it.Files = append(it.Files, File{Name: "sent/" + safeName(f.name), Data: out.Bytes(), Records: n})
	}
	if len(it.Files) == 0 && len(errs) == 0 {
		it.Note = "the sent ledger is empty"
	}
	return it, errors.Join(errs...)
}
