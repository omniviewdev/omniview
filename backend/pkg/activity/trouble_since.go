package activity

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

const (
	// troubleFile is beside the history and not in it, so that an earlier build reads its history as before.
	troubleFile         = "activity-problems.json"
	troubleFileVersion  = 1
	maxTroubleFileBytes = 1 << 10
)

type savedTrouble struct {
	Version uint32 `json:"version"`
	Since   string `json:"since"`
}

// troubleSinceLocked is when troubled runs were first listed on this machine: a run that had ended before is history and
// no problem. It is written then and read at every later start. Where it cannot be read, or written, it is now: what had
// ended before is not listed.
func (s *Service) troubleSinceLocked() string {
	if s.troubleSince != "" {
		return s.troubleSince
	}
	since, err := readTroubleFile(s.root)
	if err == nil && since != "" {
		s.troubleSince = since
		return since
	}
	s.troubleSince = now()
	data, marshalErr := json.Marshal(savedTrouble{Version: troubleFileVersion, Since: s.troubleSince})
	if err = errors.Join(err, marshalErr); marshalErr == nil {
		err = errors.Join(err, replaceFile(s.root, troubleFile, data))
	}
	if err != nil {
		slog.Warn("Since when failed runs are listed could not be kept", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
	}
	return s.troubleSince
}

// readTroubleFile is "" where nothing was written.
func readTroubleFile(root activityStore) (string, error) {
	file, err := root.OpenFile(troubleFile, os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxTroubleFileBytes))
	if err != nil {
		return "", err
	}
	var saved savedTrouble
	if err = json.Unmarshal(data, &saved); err != nil {
		return "", err
	}
	// A time to come was written by a wrong clock: it would hide every failure until then.
	at, err := time.Parse(time.RFC3339Nano, saved.Since)
	if err != nil || at.After(time.Now()) || saved.Version != troubleFileVersion {
		return "", errors.New("unsupported record of since when failed runs are listed")
	}
	return saved.Since, nil
}
