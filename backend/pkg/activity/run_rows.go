package activity

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// RunState is how a run stands that is kept in a file of its own.
type RunState string

const (
	RunGoesOn    = RunState(stateRunning)
	RunSucceeded = RunState(stateSucceeded)
	RunFailed    = RunState(stateFailed)
	RunUnknown   = RunState(stateUnknown)
)

// RunRow is a run as its file says it now. The words are the host's.
type RunRow struct {
	RunID, Plugin, Connection string
	Title, Words              string
	State                     RunState
	Began, Ended              time.Time
	// Kept says that the run is of an earlier host, and not news: its end stays away where a person cleared the history since.
	Kept bool
}

// RunRowID is the ID of the row of a run: always the same one, so that a row that was lost is made again.
func RunRowID(runID string) string {
	sum := sha256.Sum256([]byte(runID))
	return hex.EncodeToString(sum[:recordIDBytes])
}

// WithFollowedRuns names the rows, by [RunRowID], of runs that go on in files of their own: an end of the host says nothing of them.
func WithFollowedRuns(followed func(id string) bool) ServiceOption {
	return func(s *Service) { s.followed = followed }
}

func (s *Service) isFollowed(id string) bool { return s.followed != nil && s.followed(id) }

// PutRun makes or changes the row of a run so that it says what the file of the run says, whatever it said before: a run that ended as not known can be found
// again. What a person did with the row stays, but for the mark of an end that they did not see.
func (s *Service) PutRun(run RunRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return errActivityStopping
	}
	id, owner := RunRowID(run.RunID), "native:"+run.Plugin
	v, known := s.state.Records[id]
	if known && v.Owner != owner {
		return errors.New("the row is of another run")
	}
	presentation := resourcev2.ActivityPresentation{Title: cutText(run.Title, maxTitleBytes), Message: cutText(run.Words, maxMessageBytes), Details: "", Progress: nil, Metrics: nil, Actions: nil, Run: nil}
	if err := validateTaskPresentation(presentation, owner); err != nil {
		return err
	}
	if !known && run.Kept && run.State != RunGoesOn && !run.Ended.After(s.runsClearedLocked()) {
		return nil
	}
	if known {
		if sameRunRow(v.Record, storedPresentation(presentation), string(run.State)) {
			return nil
		}
		v = detach(v)
	} else {
		if err := s.admitRecordsLocked(owner, kindTask, 1); err != nil {
			return err
		}
		record, err := s.taskLocked(owner, sdk.Spec{
			Presentation: presentation, ParentID: "", Severity: "",
			Source: &sdk.Source{PluginID: run.Plugin, ConnectionID: run.Connection, Resource: nil},
		}, run.Began.UTC().Format(time.RFC3339Nano), false)
		if err != nil {
			return err
		}
		record.ID = id
		v = storedRecord{Record: record, Owner: owner, Actor: &storedActor{Kind: actorYou, SessionID: ""}, Origin: nil, PreImage: nil, NativeAction: nil}
	}
	v.Record.Presentation = storedPresentation(presentation)
	v.Record.Task.State, v.Record.Task.UnknownReason, v.Record.FinishedAt = string(run.State), "", ""
	at := time.Now().UTC()
	if run.State != RunGoesOn {
		if !known && run.Ended.After(run.Began) {
			at = run.Ended.UTC() // A row that was lost says when the run ended, and not when it was made again.
		}
		v.Record.FinishedAt = at.Format(time.RFC3339Nano)
		// Nobody has seen this end yet.
		v.Record.Visibility.Read, v.Record.Visibility.ToastDismissed = false, false
	}
	_, err := s.persistAndPublishAtLocked(v, at)
	return err
}

// cutText is a text within a limit of bytes, with a mark where it was cut.
func cutText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit-len("…")], "") + "…"
}

func sameRunRow(r sdk.Record, presentation resourcev2.ActivityPresentation, state string) bool {
	return r.Task != nil && r.Task.State == state && r.Presentation.Title == presentation.Title && r.Presentation.Message == presentation.Message
}

// clearedFile is beside the history and not in it, as [movesFile] is. It holds when a person last cleared the history: the runs have files of their own, by
// which their rows would come back.
const (
	clearedFile         = "activity-cleared.json"
	maxClearedFileBytes = 1 << 10
)

type savedClear struct {
	At time.Time `json:"at"`
}

func (s *Service) keepClearedLocked(at time.Time) {
	s.cleared = &at
	data, err := json.Marshal(savedClear{At: at})
	if err == nil {
		err = replaceFile(s.root, clearedFile, data)
	}
	if err != nil {
		slog.Warn("That the history was cleared could not be kept", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
	}
}

// runsClearedLocked is the zero time where nobody cleared the history, or where that cannot be read: a row too many says nothing wrong.
func (s *Service) runsClearedLocked() time.Time {
	if s.cleared != nil {
		return *s.cleared
	}
	var saved savedClear
	file, err := s.root.OpenFile(clearedFile, os.O_RDONLY, 0)
	if err == nil {
		defer file.Close()
		err = json.NewDecoder(io.LimitReader(file, maxClearedFileBytes)).Decode(&saved)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("When the history was cleared could not be read", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
	}
	s.cleared = &saved.At
	return saved.At
}
