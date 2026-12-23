package problems

import (
	"errors"
	"maps"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// A publication first settles what is due: a record whose cooldown ends at that moment has ended, every time.
func TestAtTheEndOfTheCooldownARecordIsNew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		defer r.Close()
		for i := range 50 {
			key := "k" + strconv.Itoa(i)
			r.Publish(checks, []Record{record(key)}, nil)
			r.Publish(checks, nil, nil)
			time.Sleep(cooldown)
			r.Publish(checks, []Record{record(key)}, nil)
			require.Equal(t, 1, only(t, r).Count, "run %d", i)
			r.Publish(checks, nil, []string{key})
		}
	})
}

func TestFlappingEndsWithTheQuietMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		for range 3 {
			r.Publish(checks, []Record{record("a")}, nil)
			r.Publish(checks, nil, nil)
		}
		r.Publish(checks, []Record{record("a")}, nil)
		require.True(t, only(t, r).Flapping)
		before := r.Snapshot().Revision
		time.Sleep(flapWindow)
		synctest.Wait()
		assert.False(t, only(t, r).Flapping)
		assert.Greater(t, r.Snapshot().Revision, before)
		assert.False(t, r.waits())
	})
}

func TestASnoozeDoesNotMoveWhenARecordWasLastSeen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.Publish(checks, []Record{record("a")}, nil)
		seen := only(t, r).LastSeen
		time.Sleep(time.Hour)
		require.NoError(t, r.Snooze(checks, "a", time.Time{}))
		assert.Equal(t, seen, only(t, r).LastSeen)
		require.NoError(t, r.Unsnooze(checks, "a"))
		assert.Equal(t, seen, only(t, r).LastSeen)
	})
}

func TestTheCountNeverFalls(t *testing.T) {
	r := registry(t, nil)
	said := record("a")
	said.Count = 15
	r.Publish(checks, []Record{said}, nil)
	said.Count = 5
	said.Title = "Again."
	r.Publish(checks, []Record{said}, nil)
	assert.Equal(t, 15, only(t, r).Count)
	r.Publish(checks, nil, nil)
	r.Publish(checks, []Record{said}, nil)
	assert.Equal(t, 16, only(t, r).Count)
}

func TestASnoozeUntilItChangesEndsAlsoWhereTheChangeWasNotShown(t *testing.T) {
	long := strings.Repeat("s", 2000)
	for name, one := range map[string]struct {
		state   State
		cooling bool
		change  func(*Record)
	}{
		"while suppressed":          {StateSuppressed, false, func(r *Record) { r.EvidenceDigest = "2" }},
		"past what a record holds":  {StateOpen, false, func(r *Record) { r.Title = long + "!" }},
		"a severity":                {StateOpen, false, func(r *Record) { r.Severity = severity.Fatal }},
		"reopening with other data": {StateOpen, true, func(r *Record) { r.EvidenceDigest = "2" }},
	} {
		t.Run(name, func(t *testing.T) {
			r := registry(t, &database{})
			said := record("a")
			said.Title, said.EvidenceDigest = long, "1"
			r.Publish(checks, []Record{said}, nil)
			require.NoError(t, r.Snooze(checks, "a", time.Time{}))
			changed := said
			changed.State = one.state
			one.change(&changed)
			if one.cooling {
				r.Publish(checks, nil, nil)
			}
			r.Publish(checks, []Record{changed}, nil)
			r.Publish(checks, []Record{said}, nil)
			assert.Equal(t, StateOpen, only(t, r).State)
		})
	}
}

func TestASnoozeWhoseEndHasPassedIsNoSnooze(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		r := registry(t, db)
		r.Publish(checks, []Record{record("a")}, nil)
		require.NoError(t, r.Snooze(checks, "a", time.Now().Add(-time.Second)))
		synctest.Wait()
		assert.Equal(t, StateOpen, only(t, r).State)
		assert.False(t, r.waits())
		assert.Empty(t, db.stored)
	})
}

func TestLossIsToldWhenItChanges(t *testing.T) {
	r := registry(t, nil)
	var told []uint64
	r.Subscribe(func(revision uint64) { told = append(told, revision) })
	r.Publish(checks, []Record{record("a"), record("")}, nil)
	require.Len(t, told, 1)
	r.Publish(checks, []Record{record("a")}, nil)
	assert.Len(t, told, 2, "a change of the losses alone is a change")

	records := make([]Record, maxRecords+1)
	for i := range records {
		records[i] = record("e" + strconv.Itoa(1_000_000+i))
	}
	r.Publish(checks, records, nil)
	require.Len(t, told, 3)
	r.Publish(checks, records, nil)
	assert.Len(t, told, 3, "the same over the bound is no change")
}

func TestTheClearsAreBounded(t *testing.T) {
	r := registry(t, nil)
	records := make([]Record, maxRecords)
	for round := range 3 {
		for i := range records {
			records[i] = record(strconv.Itoa(round) + "-" + strconv.Itoa(i))
		}
		r.Publish(checks, records, nil)
		r.Publish(checks, nil, nil)
	}
	assert.LessOrEqual(t, r.histories(), maxRecords)
}

func TestASubscriberMayChangeTheList(t *testing.T) {
	r := registry(t, &database{})
	r.Publish(checks, []Record{record("a")}, nil)
	require.NoError(t, r.Snooze(checks, "a", time.Time{}))
	var told []uint64
	again := true
	r.Subscribe(func(revision uint64) {
		told = append(told, revision)
		if again {
			again = false
			require.NoError(t, r.Snooze(checks, "a", time.Time{}))
			r.Publish(checks, []Record{record("a"), record("b")}, nil)
		}
	})
	var others []uint64
	var stop func()
	r.Subscribe(func(uint64) { stop() })
	stop = r.Subscribe(func(revision uint64) { others = append(others, revision) })

	require.NoError(t, r.Unsnooze(checks, "a"))
	require.Len(t, told, 2)
	assert.Less(t, told[0], told[1], "one at a time and in order")
	assert.Equal(t, r.Snapshot().Revision, told[1], "the latest")
	assert.Empty(t, others, "one that was ended is not called")
}

func TestWhatIsResolvingGoesBeforeWhatIsOpen(t *testing.T) {
	r := registry(t, nil)
	flapping := make([]Record, maxRecords)
	for i := range flapping {
		flapping[i] = record("f" + strconv.Itoa(i))
		flapping[i].Severity = severity.Fatal
	}
	r.Publish(checks, flapping, nil)
	r.Publish(checks, nil, nil)
	other := Source{Name: "connections", Plugin: "other-plugin"}
	r.Publish(other, []Record{record("down")}, nil)
	snapshot := r.Snapshot()
	require.Len(t, snapshot.Records, maxRecords)
	assert.Contains(t, keys(snapshot.Records), "down")
	assert.Empty(t, snapshot.Lost, "what had ended is no loss")
}

func TestNoPluginPushesAnotherOut(t *testing.T) {
	r := registry(t, nil)
	loud := make([]Record, maxRecords)
	for i := range loud {
		loud[i] = record("l" + strconv.Itoa(i))
		loud[i].Severity = severity.Fatal
	}
	quiet := Source{Name: "checks", Plugin: "other-plugin", Connection: "c9"}
	r.Publish(quiet, []Record{record("q")}, nil)
	r.Publish(checks, loud[:maxRecords/2], nil)
	second := checks
	second.Connection = "c2"
	r.Publish(second, loud[maxRecords/2:], nil)
	snapshot := r.Snapshot()
	require.Len(t, snapshot.Records, maxRecords)
	assert.Contains(t, keys(snapshot.Records), "q")
	assert.Zero(t, snapshot.Lost[quiet])
}

func TestForgettingAConnectionTakesWhatItsSourceSnoozed(t *testing.T) {
	db := &database{}
	r := registry(t, db)
	r.Publish(checks, []Record{record("unread")}, nil)
	require.NoError(t, r.Snooze(checks, "unread", time.Time{}))
	require.NoError(t, r.Forget(checks.Plugin, checks.Connection))
	assert.Empty(t, db.stored)
}

func TestTheOldestSnoozeGoesAlsoAfterARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		r := New(db)
		records := make([]Record, maxSnoozes+1)
		for i := range records {
			// The first one taken sorts last by name.
			records[i] = record("a" + strconv.Itoa(200_000-i))
		}
		r.Publish(checks, records, nil)
		for i := range maxSnoozes {
			time.Sleep(time.Second)
			require.NoError(t, r.Snooze(checks, records[i].Key, time.Time{}))
		}
		r.Close()

		r = registry(t, db)
		r.Publish(checks, records, nil)
		time.Sleep(time.Second)
		require.NoError(t, r.Snooze(checks, records[maxSnoozes].Key, time.Time{}))
		for _, held := range r.Snapshot().Records {
			want := StateSnoozed
			if held.Key == records[0].Key {
				want = StateOpen
			}
			require.Equal(t, want, held.State, held.Key)
		}
	})
}

func TestARecordHasOneBudget(t *testing.T) {
	r := registry(t, nil)
	said := record("a")
	check, typ := strings.Repeat("c", 128), "k8s:admissionregistration.k8s.io/"+strings.Repeat("v", 479)
	said.Labels = map[string]string{"check": check, "type": typ}
	said.Subject = Subject{
		Kind: SubjectResource, Plugin: "fixture-plugin", Connection: "c1", AddressKey: "w/1",
		Reference: &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{ID: strings.Repeat("i", 1<<20)}},
	}
	r.Publish(checks, []Record{said}, nil)
	held := only(t, r)
	assert.Equal(t, check, held.Labels["check"])
	assert.Equal(t, typ, held.Labels["type"])
	assert.Nil(t, held.Subject.Reference)
	assert.Equal(t, "w/1", held.Subject.AddressKey)

	said.Subject.AddressKey = strings.Repeat("k", 1<<20)
	r.Publish(checks, []Record{said}, []string{"a"})
	r.Publish(checks, []Record{record("b"), said}, nil)
	for _, record := range r.Snapshot().Records {
		assert.Less(t, len(record.Subject.AddressKey), 2048)
	}

	said = record("c")
	said.Labels = map[string]string{}
	for i := range 40 {
		said.Labels["k"+strconv.Itoa(100+i)] = strings.Repeat("v", 512)
	}
	r.Publish(checks, []Record{said}, nil)
	for _, record := range r.Snapshot().Records {
		if record.Key == "c" {
			held = record
		}
	}
	size := 0
	for name, value := range held.Labels {
		size += len(name) + len(value)
	}
	assert.Less(t, size, maxRecordBytes)
	assert.Contains(t, held.Labels, "k100", "the first by name are the ones kept")
}

type unreadable struct{ database }

func (u *unreadable) LoadCategory(string) (map[string]any, error) { return nil, errors.New("disk") }

func TestADatabaseThatCannotBeReadIsNeverWritten(t *testing.T) {
	db := &unreadable{database{stored: map[string]any{"kept": "as it is"}}}
	r := registry(t, db)
	r.Publish(checks, []Record{record("a")}, nil)
	require.ErrorIs(t, r.Snooze(checks, "a", time.Time{}), ErrNotSaved)
	require.ErrorIs(t, r.Unsnooze(checks, "a"), ErrNotSaved)
	require.ErrorIs(t, r.Forget(checks.Plugin, checks.Connection), ErrNotSaved)
	assert.True(t, maps.Equal(map[string]any{"kept": "as it is"}, db.stored))
}

func TestNothingIsTakenAfterClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		r := New(db)
		r.Publish(checks, []Record{record("a")}, nil)
		told := 0
		r.Subscribe(func(uint64) { told++ })
		r.Close()
		r.Publish(checks, []Record{record("b")}, nil)
		r.Publish(checks, nil, nil)
		require.ErrorIs(t, r.Snooze(checks, "a", time.Time{}), ErrNoRecord)
		assert.Equal(t, []string{"a"}, list(r))
		assert.Zero(t, told)
		assert.False(t, r.waits())
		assert.Empty(t, db.stored)
	})
}
