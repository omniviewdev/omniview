package activity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

const (
	// movesFile is beside the history and not in it: an earlier build refuses a history with a member that it does not know.
	movesFile         = "activity-moves.json"
	movesFileVersion  = 1
	maxMovesFileBytes = 1 << 20
)

// savedMoves are the times at which a person answered that a connection now reaches another system, by plugin and connection. Since is from
// when on they are known: of what ran before, only the authority says whether two runs were on one system.
type savedMoves struct {
	Version uint32                         `json:"version"`
	Since   string                         `json:"since"`
	Moves   map[string]map[string][]string `json:"moves,omitempty"`
}

// ConnectionMoved notes that a connection reaches another system from now on: no run on it from now on repairs what failed on the one before.
// It is called before any run on the new system can begin, with the connections held: nothing here may ask for them.
func (s *Service) ConnectionMoved(pluginID, connectionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.movesLocked()
	next := savedMoves{Version: movesFileVersion, Since: held.Since, Moves: maps.Clone(held.Moves)}
	if next.Moves == nil {
		next.Moves = map[string]map[string][]string{}
	}
	connections := maps.Clone(next.Moves[pluginID])
	if connections == nil {
		connections = map[string][]string{}
	}
	connections[connectionID] = append(slices.Clone(connections[connectionID]), now())
	next.Moves[pluginID] = connections
	if err := s.writeMovesLocked(&next); err != nil {
		return fmt.Errorf("keep that the connection moved: %w", err)
	}
	s.moves = &next
	return nil
}

// movesLocked are the moves that are known. Where none were ever kept, or cannot be read, they are known from now on.
func (s *Service) movesLocked() *savedMoves {
	if s.moves != nil {
		return s.moves
	}
	saved, err := readMoves(s.root)
	if err != nil || saved == nil {
		saved = &savedMoves{Version: movesFileVersion, Since: now(), Moves: nil}
		err = errors.Join(err, s.writeMovesLocked(saved))
	}
	if err != nil {
		slog.Warn("Which connections moved could not be read or kept", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
	}
	s.moves = saved
	return saved
}

func (s *Service) writeMovesLocked(moves *savedMoves) error {
	data, err := json.Marshal(moves)
	if err != nil {
		return err
	}
	if len(data) > maxMovesFileBytes {
		return errors.New("too many moves of connections")
	}
	return replaceFile(s.root, movesFile, data)
}

// readMoves is nil where nothing was written.
func readMoves(root activityStore) (*savedMoves, error) {
	file, err := root.OpenFile(movesFile, os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil //nolint:nilnil // Nothing was written, which is no failure.
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxMovesFileBytes))
	if err != nil {
		return nil, err
	}
	var saved savedMoves
	if err = json.Unmarshal(data, &saved); err != nil {
		return nil, err
	}
	if saved.Version != movesFileVersion {
		return nil, errors.New("unsupported record of the connections that moved")
	}
	times := []string{saved.Since}
	for _, connections := range saved.Moves {
		for _, moved := range connections {
			times = append(times, moved...)
		}
	}
	for _, text := range times {
		at, parseErr := time.Parse(time.RFC3339Nano, text)
		if parseErr != nil {
			return nil, parseErr
		}
		// Written by a wrong clock: until then no run would begin after it.
		if at.After(time.Now()) {
			return nil, errors.New("a connection moved at a time to come")
		}
	}
	return &saved, nil
}

// eraOf is how many moves of its connection a run began after, and the authority of its object where it began before they were known.
func (m *savedMoves) eraOf(r *sdk.Record) (int, string) {
	if !newer(r.CreatedAt, m.Since) {
		return 0, r.Source.Resource.Reference.Address.Authority
	}
	era := 0
	for _, at := range m.Moves[r.Source.PluginID][r.Source.ConnectionID] {
		if newer(r.CreatedAt, at) {
			era++
		}
	}
	return era, ""
}
