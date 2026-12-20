package startup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// kindFile, in the telemetry root, holds the version of the last launch.
const kindFile = "startup.json"

// kindTempPrefix starts the name of a launch record being written.
const kindTempPrefix = ".startup-"

type lastLaunch struct {
	Version string `json:"version"`
}

// Kind classifies this launch from the version the last launch recorded in dir, then records
// version for the next one: normal when the version is the same, after_update when it
// changed. With nothing recorded, the launch is first_run only if the telemetry directory was
// new: earlier is whether it held anything before this launch's telemetry started
// (HasEarlierContent), and an install that ran a release before this record existed has a
// store there, so its first launch with the record counts as after_update. A file that cannot
// be read as a record counts as normal and is replaced. The kind is returned even when
// recording fails.
func Kind(dir, version string, earlier bool) (string, error) {
	path := filepath.Join(dir, kindFile)
	kind := telemetrykeys.StartupKindNormal
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist) && earlier:
		kind = telemetrykeys.StartupKindAfterUpdate
	case errors.Is(err, fs.ErrNotExist):
		kind = telemetrykeys.StartupKindFirstRun
	case err != nil:
		return kind, fmt.Errorf("startup: read last launch: %w", err)
	default:
		var last lastLaunch
		if json.Unmarshal(data, &last) == nil && last.Version != version {
			kind = telemetrykeys.StartupKindAfterUpdate
		}
	}
	return kind, writeLast(dir, path, version)
}

// HasEarlierContent reports whether dir holds anything an earlier launch left: the hub's
// store, its state or a launch record. Call it before the telemetry hub starts, which
// creates its store on the first launch too. A directory that cannot be read counts as
// empty.
func HasEarlierContent(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), kindTempPrefix) {
			return true
		}
	}
	return false
}

func writeLast(dir, path, version string) error {
	const dirMode, fileMode = 0o700, 0o600
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("startup: create telemetry dir: %w", err)
	}
	data, err := json.Marshal(lastLaunch{Version: version})
	if err != nil {
		return fmt.Errorf("startup: encode last launch: %w", err)
	}
	tmp, err := os.CreateTemp(dir, kindTempPrefix+"*.tmp")
	if err != nil {
		return fmt.Errorf("startup: write last launch: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, writeErr := tmp.Write(data)
	chmodErr := tmp.Chmod(fileMode)
	closeErr := tmp.Close()
	if failed := errors.Join(writeErr, chmodErr, closeErr); failed != nil {
		return fmt.Errorf("startup: write last launch: %w", failed)
	}
	if renameErr := os.Rename(tmp.Name(), path); renameErr != nil {
		return fmt.Errorf("startup: write last launch: %w", renameErr)
	}
	return nil
}
