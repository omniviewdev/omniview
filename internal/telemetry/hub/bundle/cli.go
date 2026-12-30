package bundle

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const hoursPerDay = 24

// Exit codes of the CLI besides 0.
const (
	ExitFailed = 1
	ExitUsage  = 2
)

// CLIEnv is what the CLI takes from the program that hosts it.
type CLIEnv struct {
	// StateDir resolves the state directory when --state-dir is not given.
	StateDir func() (string, error)
	App      AppInfo
	// Settings builds the settings source for a state directory. Optional. The close function,
	// when not nil, is called after the bundle is built.
	Settings func(stateDir string) (*SettingsSource, func(), error)
	// Now is the clock. Default time.Now.
	Now func() time.Time
}

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// parseSince reads a duration such as 90m, 2h or 3d.
func parseSince(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseFloat(days, 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid --since %q", s)
		}
		return time.Duration(n * float64(hoursPerDay*time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid --since %q (use 30m, 2h or 3d)", s)
	}
	return d, nil
}

// RunCLI answers `omniview diagnostics bundle`: it builds a bundle from the state directory and
// writes it as a zip. args are the arguments after "diagnostics bundle". It needs no running
// app and no network. It returns the exit code.
func RunCLI(args []string, out, errOut io.Writer, env CLIEnv) int {
	fs := flag.NewFlagSet("omniview diagnostics bundle", flag.ContinueOnError)
	fs.SetOutput(errOut)
	var (
		since     = fs.String("since", "", "how far back events, logs, traces and metrics reach, for example 90m, 2h or 3d (default: the plan windows, 30 minutes and 1 hour)")
		include   = fs.String("include", "", "comma-separated items to include; all of: "+itemNames()+" (default: the category's default items)")
		outPath   = fs.String("out", "", "where to write the zip (default: omniview-bundle-<time>.zip in the current directory)")
		category  = fs.String("category", "bug", "what you report: bug, slow, crash or plugin")
		title     = fs.String("title", "", "report title")
		desc      = fs.String("description", "", "report description")
		steps     = fs.String("steps", "", "steps to reproduce")
		plugin    = fs.String("plugin", "", "plugin id the report is about; its log is included")
		stateFlag = fs.String("state-dir", "", "state directory to read (default: the one the app uses)")
		hide      stringList
	)
	fs.Var(&hide, "hide", "text to hide (repeatable); it is replaced by <redacted> everywhere")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(errOut, "usage: omniview diagnostics bundle [--since 2h] [--include logs,traces,crashes] [--out bundle.zip] [flags]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return ExitUsage
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(errOut, "omniview: unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return ExitUsage
	}
	opts, err := cliOptions(env, *since, *include, *category, *stateFlag)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "omniview: %v\n", err)
		return ExitUsage
	}
	opts.Report = Report{Title: *title, Description: *desc, Steps: *steps, Plugin: *plugin}
	opts.ExtraLiterals = hide
	if env.Settings != nil {
		src, closeFn, setErr := env.Settings(opts.StateDir)
		if closeFn != nil {
			defer closeFn()
		}
		if setErr == nil {
			opts.Settings = src
		}
	}
	b, err := Build(context.Background(), opts)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "omniview: cannot build the bundle: %v\n", err)
		return ExitFailed
	}
	path := *outPath
	if path == "" {
		path = "omniview-bundle-" + b.CreatedAt.Format("20060102-150405") + ".zip"
	}
	if err = writeZipFile(b, path); err != nil {
		_, _ = fmt.Fprintf(errOut, "omniview: cannot write the bundle: %v\n", err)
		return ExitFailed
	}
	printSummary(out, b, path)
	return 0
}

func itemNames() string {
	names := make([]string, 0, len(AllItems()))
	for _, id := range AllItems() {
		names = append(names, string(id))
	}
	return strings.Join(names, ",")
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func cliOptions(env CLIEnv, since, include, category, stateFlag string) (Options, error) {
	opts := Options{App: env.App, Now: env.Now}
	var err error
	if opts.Category, err = ParseCategory(category); err != nil {
		return opts, err
	}
	if since != "" {
		if opts.Since, err = parseSince(since); err != nil {
			return opts, err
		}
	}
	for _, name := range strings.Split(include, ",") {
		if strings.TrimSpace(name) == "" {
			continue
		}
		id, parseErr := ParseItemID(name)
		if parseErr != nil {
			return opts, parseErr
		}
		opts.Include = append(opts.Include, id)
	}
	if include != "" && len(opts.Include) == 0 {
		return opts, errors.New("--include names no item")
	}
	opts.StateDir = stateFlag
	if opts.StateDir == "" {
		if env.StateDir == nil {
			return opts, errors.New("no state directory (use --state-dir)")
		}
		if opts.StateDir, err = env.StateDir(); err != nil {
			return opts, fmt.Errorf("cannot find the state directory: %w", err)
		}
	}
	if fi, statErr := os.Stat(opts.StateDir); statErr != nil || !fi.IsDir() {
		return opts, errors.New("the state directory does not exist")
	}
	return opts, nil
}

// writeZipFile writes the zip to a temporary file next to path and renames it, so a failed run
// leaves no half-written bundle.
func writeZipFile(b *Bundle, path string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".omniview-bundle-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if err = b.WriteZip(tmp); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err = tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err = os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Chmod(path, 0o600)
}

// printSummary tells what was written: names, sizes and replacement counts, never content.
func printSummary(out io.Writer, b *Bundle, path string) {
	m := b.Manifest()
	_, _ = fmt.Fprintf(out, "wrote %s (report %s)\n", path, b.ReportID)
	for _, it := range m.Items {
		state := "included"
		if !it.Included {
			state = "empty"
			if it.Note != "" {
				state += ": " + it.Note
			}
		}
		_, _ = fmt.Fprintf(out, "  %-9s %9d bytes  %4d replaced  %s\n", it.ID, it.Bytes, it.Scrubbed, state)
	}
	_, _ = fmt.Fprintf(out, "total %d bytes before compression, %d replaced\n", m.TotalBytes, m.Scrubbed)
	if m.NamesMayBeLeft {
		_, _ = fmt.Fprintln(out, "names of connections may be left")
	}
}

// WriteFile writes the bundle as a zip at path, through a temporary file next to it, so that a
// failed write leaves no half-written bundle. The file is private to the user (0600).
func (b *Bundle) WriteFile(path string) error { return writeZipFile(b, path) }
