package hostcli

import (
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	"github.com/omniviewdev/omniview/internal/version"
)

// telemetrySentCommand makes the host print the sent ledger (plan 01 §2.9): every payload the upload endpoint accepted, one JSON
// object per line, oldest first. It reads the files on disk and ends before anything starts, so it works with the app not running.
const telemetrySentCommand = "telemetry"

// Exit codes of the command besides 0.
const (
	telemetrySentFailed = 1
	telemetrySentUsage  = 2
)

const telemetrySentUsageText = "usage: omniview telemetry sent [--since 7d|RFC3339] [--signal traces|metrics|logs|crash]"

// TelemetrySent answers `omniview telemetry sent`: whether the arguments asked for it, and the exit code. stateRoot names the
// profile's state directory; the ledger is <stateRoot>/telemetry/sent.
func TelemetrySent(args []string, out, errOut io.Writer, stateRoot func() (string, error)) (bool, int) {
	if len(args) == 0 || args[0] != telemetrySentCommand {
		return false, 0
	}
	if len(args) < 2 || args[1] != "sent" {
		_, _ = fmt.Fprintln(errOut, telemetrySentUsageText)
		return true, telemetrySentUsage
	}
	fs := flag.NewFlagSet("omniview telemetry sent", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sinceFlag := fs.String("since", "", "")
	signalFlag := fs.String("signal", "", "")
	if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(errOut, telemetrySentUsageText)
		return true, telemetrySentUsage
	}
	q := sent.Query{Signal: *signalFlag, Since: time.Time{}}
	if q.Signal != "" && !sent.ValidSignal(q.Signal) {
		_, _ = fmt.Fprintln(errOut, telemetrySentUsageText)
		return true, telemetrySentUsage
	}
	if *sinceFlag != "" {
		since, err := sent.ParseSince(*sinceFlag, time.Now())
		if err != nil {
			_, _ = fmt.Fprintf(errOut, "omniview: %v\n", err)
			return true, telemetrySentUsage
		}
		q.Since = since
	}
	root, err := stateRoot()
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "omniview: cannot find the state directory: %v\n", err)
		return true, telemetrySentFailed
	}
	if err = sent.WriteJSONL(out, filepath.Join(root, "telemetry", "sent"), q); err != nil {
		_, _ = fmt.Fprintf(errOut, "omniview: cannot print the sent ledger: %v\n", err)
		return true, telemetrySentFailed
	}
	return true, 0
}

// ProfileStateRoot is the state directory of the profile this run would start with.
func ProfileStateRoot() (string, error) {
	profile, err := instance.ResolveEnvironment(version.Version, version.GitCommit)
	if err != nil {
		return "", err
	}
	return profile.Descriptor.StateRoot, nil
}
