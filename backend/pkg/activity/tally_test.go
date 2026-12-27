package activity

import (
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// counted is a service that has the state of another and counts it anew.
func counted(s *Service) *Service {
	return &Service{state: diskState{Version: s.state.Version, Revision: s.state.Revision, Records: maps.Clone(s.state.Records)}}
}

// unitsInFull and withinInFull are what the shares counted before there was a tally: every record, for every question.
func unitsInFull(s *Service, limit int, records ...*storedRecord) error {
	next, units := make(map[string]bool, len(records)), map[string]int{}
	for _, v := range records {
		next[v.Record.ID] = true
		units[rootOf(v)] += weightOf(v)
	}
	for id, v := range s.state.Records {
		if _, ok := units[rootOf(&v)]; ok && !next[id] {
			units[rootOf(&v)] += weightOf(&v)
		}
	}
	for _, weight := range units {
		if weight > limit {
			return errOverShare
		}
	}
	return nil
}

func withinInFull(s *Service, share int, owner string, records ...*storedRecord) error {
	if err := unitsInFull(s, openUnitWeight, records...); err != nil {
		return err
	}
	var mine, all amount
	next := make(map[string]int, len(records))
	grows := 0
	for _, v := range records {
		next[v.Record.ID] = weightOf(v)
		grows += weightOf(v)
	}
	for id, v := range s.state.Records {
		if first := s.state.Records[s.batchOf(&v)]; eligible(v.Record) && eligible(first.Record) {
			continue
		}
		weight := weightOf(&v)
		if changed, ok := next[id]; ok {
			grows -= weight
			weight = changed
			delete(next, id)
		}
		all.weight += weight
		if source(v.Owner) == source(owner) {
			mine.weight += weight
		}
	}
	for _, weight := range next {
		mine.weight += weight
		all.weight += weight
	}
	switch {
	case grows <= 0:
		return nil
	case mine.weight > share:
		return errOverShare
	case all.weight > openLimit(owner, mine).weight:
		return errOverAll
	default:
		return nil
	}
}

// requireTallied says that the tally of a service is what a count in full comes to.
func requireTallied(t *testing.T, s *Service) {
	t.Helper()
	kept, full := s.tallyLocked(), newTally(s.state.Records)
	require.Equal(t, full.records, kept.records)
	require.Equal(t, []any{full.open, full.allOpen, full.seen, full.unseen, full.messages}, []any{kept.open, kept.allOpen, kept.seen, kept.unseen, kept.messages})
	require.Len(t, kept.members, len(full.members))
	for id, m := range full.members {
		require.Equal(t, m.weight, kept.members[id].weight)
		require.ElementsMatch(t, m.ids, kept.members[id].ids)
	}
	if !full.oldest.IsZero() {
		require.False(t, kept.oldest.IsZero() || kept.oldest.After(full.oldest), "it may be earlier, which costs a count, and never later")
	}
}

// requireNothingGoes says that where the tally fits, the count in full forgets nothing, and that it forgets something where it does not.
func requireNothingGoes(t *testing.T, s *Service) bool {
	t.Helper()
	full := counted(s)
	fits := s.tallyLocked().fits(time.Now())
	goes := len(full.boundedLocked("", "").forgotten)
	if fits {
		require.Zero(t, goes)
	}
	return fits
}

// aRandomState is records of all kinds, in batches or not, near the limits.
func aRandomState(r *rand.Rand) map[string]storedRecord {
	records := map[string]storedRecord{}
	most := []int{20, 300, 1100, 2600}[r.IntN(4)]
	size := []int{0, 500, 3000, 12_000}[r.IntN(4)]
	unseen := r.IntN(100)
	var batches []string
	for i := range r.IntN(most) + 1 {
		v := storedRecord{Record: aRandomRecord(r, i, size, unseen), Owner: fmt.Sprint([]string{"native:p", "plugin:p"}[r.IntN(2)], r.IntN(1+r.IntN(20)))}
		if v.Record.Task != nil && r.IntN(4) == 0 {
			v.NativeAction = &storedNativeAction{BatchSize: 3}
			batches = append(batches, v.Record.ID)
		} else if v.Record.Task != nil && len(batches) > 0 && r.IntN(2) == 0 {
			v.NativeAction = &storedNativeAction{BatchChild: true}
			v.Record.ParentID = batches[r.IntN(len(batches))]
		}
		records[v.Record.ID] = v
	}
	if len(records) > 1 && len(batches) > 0 && r.IntN(3) == 0 {
		delete(records, batches[0]) // Its members are there without it.
	}
	return records
}

func aRandomRecord(r *rand.Rand, i, size, unseen int) sdk.Record {
	at := time.Now().Add(-time.Duration(r.IntN(200)) * time.Hour).UTC().Format(time.RFC3339Nano)
	if r.IntN(3) > 0 {
		at = time.Now().UTC().Format(time.RFC3339Nano)
	}
	v := sdk.Record{
		ID: fmt.Sprintf("%032x", i), Revision: uint64(i + 1), Severity: []string{"info", "warning", "error"}[r.IntN(3)], CreatedAt: at, UpdatedAt: at,
		Presentation: resourcev2.ActivityPresentation{Title: "Work", Details: fmt.Sprintf("%0*d", r.IntN(size+1), 1)},
		Visibility:   sdk.Visibility{Read: r.IntN(100) >= unseen, ToastDismissed: r.IntN(10) == 0},
	}
	switch r.IntN(8) {
	case 0, 1:
		v.Kind = kindMessage
	case 2:
		v.Kind, v.Alert = kindAlert, &sdk.Alert{Key: "k", State: []string{stateFiring, stateResolved}[r.IntN(2)]}
	default:
		v.Kind, v.Task = "task", &sdk.Task{State: []string{stateRunning, stateFailed, stateFailed, stateSucceeded, stateUnknown}[r.IntN(5)]}
	}
	return v
}

// The suite has a short run. A long one is run by hand, with other numbers here.
const tallyStates, tallySteps = 30, 12

func TestTheTallyIsWhatACountInFullComesTo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(30 * 365 * 24 * time.Hour)
		r := rand.New(rand.NewPCG(1, 2))
		fit, not := 0, 0
		for range tallyStates {
			s := &Service{state: diskState{Version: activityDiskVersion, Revision: 1 << 20, Records: map[string]storedRecord{}}}
			from := aRandomState(r)
			ids := slices.Sorted(maps.Keys(from))                                   // From here on the seed alone decides, so that a red run can be run again.
			r.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] }) // A member may come before its batch.
			for _, id := range ids {
				v := from[id]
				s.putLocked(&v, weightOf(&v))
			}
			requireTallied(t, s)
			if requireNothingGoes(t, s) {
				fit++
			} else {
				not++
			}
			for range tallySteps {
				id := ids[r.IntN(len(ids))]
				if r.IntN(3) == 0 {
					s.dropLocked(id)
					continue
				}
				v := from[id]
				changed := aRandomRecord(r, 0, 4000, 50)
				changed.ID, changed.ParentID, changed.Revision = id, v.Record.ParentID, 1<<20
				if v.NativeAction != nil {
					changed.Kind, changed.Alert, changed.Task = "task", nil, &sdk.Task{State: []string{stateRunning, stateFailed}[r.IntN(2)]}
				}
				v.Record = changed
				share := []int{openShareWeight, 40_000}[r.IntN(2)]
				require.Equal(t, withinInFull(s, share, v.Owner, &v), s.fitWithinLocked(share, v.Owner, &v))
				require.Equal(t, unitsInFull(s, 9000, &v), s.fitUnitsLocked(9000, &v))
				s.putLocked(&v, weightOf(&v))
			}
			requireTallied(t, s)
			requireNothingGoes(t, s)
			// What the shares take out of it is out of the tally too, and then it fits.
			s.forgetLocked(s.boundedLocked("", ""))
			requireTallied(t, s)
			require.True(t, s.tally.fits(time.Now()))
		}
		require.Greater(t, fit, tallyStates/8)
		require.Greater(t, not, tallyStates/8)
	})
}

var errReadOnly = errors.New("read only")

// readOnly takes no write.
type readOnly struct{ *appstate.ScopedRoot }

func (readOnly) OpenFile(string, int, os.FileMode) (*os.File, error) { return nil, errReadOnly }

// A write that the disk refuses leaves the state and the tally as they were.
func TestARefusedWriteLeavesTheTally(t *testing.T) {
	s, root := newActionBaselineService(t)
	fillHistory(s, "native:alpha", historyLimit+unseenShare, stateSucceeded, "")
	before := maps.Clone(s.state.Records)
	revision := s.state.Revision
	s.root = readOnly{root}
	_, err := s.BeginOwnedTask("native:alpha", taskSpec("work"), nil)
	require.ErrorIs(t, err, errReadOnly)
	require.Equal(t, before, s.state.Records)
	require.Equal(t, revision, s.state.Revision)
	requireTallied(t, s)
}
