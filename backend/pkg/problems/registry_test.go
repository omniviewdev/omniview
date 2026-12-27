package problems

import (
	"errors"
	"maps"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

//nolint:gochecknoglobals // The one source that most tests publish as.
var checks = Source{Name: "checks", Plugin: "fixture-plugin", Connection: "c1"}

func record(key string) Record {
	return Record{Key: key, Severity: severity.Error, Label: "Stopped", Title: "It stopped.", SourceName: "alpha", TargetName: "north"}
}

func keys(records []*Record) []string {
	out := []string{}
	for _, r := range records {
		out = append(out, r.Key)
	}
	return out
}

func list(r *Registry) []string { return keys(r.Snapshot().Records) }

func only(t *testing.T, r *Registry) *Record {
	t.Helper()
	records := r.Snapshot().Records
	require.Len(t, records, 1)
	return records[0]
}

// The bounds that the tests run at: what they hold at 100 and 10 holds at the real ones.
const (
	testRoom = 100
	testKept = 10
)

// small is a registry with the bounds of the tests.
func small(db Database) *Registry {
	r := New(db)
	r.room, r.kept = testRoom, testKept
	return r
}

func registry(t *testing.T, db Database) *Registry {
	t.Helper()
	r := small(db)
	t.Cleanup(r.Close)
	return r
}

func TestPublishReplacesWhatOneSourceSays(t *testing.T) {
	r := registry(t, nil)
	r.Publish(checks, []Record{record("a"), record("b")}, nil)
	other := Source{Name: "alerts"}
	r.Publish(other, []Record{record("c")}, nil)
	assert.Equal(t, []string{"c", "a", "b"}, list(r), "of equal names, alerts sort before checks")

	r.Publish(checks, []Record{record("a")}, []string{"b"})
	assert.Equal(t, []string{"c", "a"}, list(r), "another source is not touched")
}

func TestWhatIsGoneLeavesAtOnceAndWhatIsMissingCools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.Publish(checks, []Record{record("a"), record("b")}, nil)
		r.Publish(checks, nil, []string{"b"})
		cooling := only(t, r)
		assert.Equal(t, "a", cooling.Key)
		assert.Equal(t, StateResolving, cooling.State)

		time.Sleep(cooldown - time.Second)
		synctest.Wait()
		assert.Equal(t, []string{"a"}, list(r))
		time.Sleep(time.Second)
		synctest.Wait()
		assert.Empty(t, list(r))

		// One that is already cooling can be proved gone.
		r.Publish(checks, []Record{record("a")}, nil)
		r.Publish(checks, nil, nil)
		r.Publish(checks, nil, []string{"a"})
		assert.Empty(t, list(r))
	})
}

func TestFiringAgainInTheCooldownReopens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.Publish(checks, []Record{record("a")}, nil)
		first := only(t, r)
		assert.Equal(t, 1, first.Count)
		assert.False(t, first.FirstSeen.IsZero())

		time.Sleep(time.Minute / 2)
		r.Publish(checks, nil, nil)
		time.Sleep(time.Second)
		r.Publish(checks, []Record{record("a")}, nil)
		again := only(t, r)
		assert.Equal(t, StateOpen, again.State)
		assert.Equal(t, first.FirstSeen, again.FirstSeen)
		assert.Equal(t, 2, again.Count)
		assert.False(t, again.Flapping)

		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Equal(t, []string{"a"}, list(r), "a reopened record does not cool out")
	})
}

func TestARecordThatFlapsCoolsLonger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		cycle := func() {
			r.Publish(checks, []Record{record("a")}, nil)
			r.Publish(checks, nil, nil)
		}
		lasts := func(want time.Duration) {
			t.Helper()
			time.Sleep(want - time.Second)
			synctest.Wait()
			require.Equal(t, []string{"a"}, list(r), "gone before %s", want)
			time.Sleep(time.Second)
			synctest.Wait()
			require.Empty(t, list(r), "held past %s", want)
		}
		cycle()
		cycle()
		assert.False(t, only(t, r).Flapping)
		cycle()
		assert.True(t, only(t, r).Flapping)
		lasts(2 * cooldown)

		for range 8 {
			cycle()
		}
		lasts(maxCooldown)

		time.Sleep(flapWindow)
		cycle()
		assert.False(t, only(t, r).Flapping, "ten quiet minutes end it")
		lasts(cooldown)
	})
}

func TestSubscribersAreToldOfAChangeAndOnlyOfOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		var mu sync.Mutex
		var told []uint64
		stop := r.Subscribe(func(revision uint64) {
			// The list can be read from the call: no lock is held.
			assert.GreaterOrEqual(t, r.Snapshot().Revision, revision)
			mu.Lock()
			defer mu.Unlock()
			told = append(told, revision)
		})
		count := func() int {
			synctest.Wait()
			mu.Lock()
			defer mu.Unlock()
			return len(told)
		}
		r.Publish(checks, []Record{record("a")}, nil)
		assert.Equal(t, 1, count())
		before := r.Snapshot()
		r.Publish(checks, []Record{record("a")}, []string{"nothing"})
		assert.Equal(t, 1, count(), "the same said again is no change")
		assert.Same(t, before.Records[0], r.Snapshot().Records[0])

		r.Publish(checks, nil, nil)
		assert.Equal(t, 2, count())
		time.Sleep(cooldown)
		assert.Equal(t, 3, count(), "the end of a cooldown is a change")
		stop()
		r.Publish(checks, []Record{record("a")}, nil)
		assert.Equal(t, 3, count())
	})
}

// The order is that of the window's model, on its own fixtures.
func TestTheOrderIsThatOfTheWindow(t *testing.T) {
	at := func(key string, s severity.Severity, source, target string) Record {
		return Record{Key: key, Severity: s, SourceName: source, TargetName: target}
	}
	for name, one := range map[string]struct {
		records []Record
		want    []string
	}{
		"severity": {[]Record{
			at("t", severity.Trace, "a", ""), at("i", severity.Info, "a", ""), at("w", severity.Warning, "b", ""),
			at("e", severity.Error, "z", ""), at("f", severity.Fatal, "z", ""), at("d", severity.Debug, "a", ""),
		}, []string{"f", "e", "w", "i", "d", "t"}},
		"what is inside no scope first, among those as severe": {[]Record{
			{Key: "within", Severity: severity.Error, SourceName: "a", TargetName: "alpha", Labels: map[string]string{"check": "c", "scope.shelf": "one"}},
			{Key: "outside", Severity: severity.Error, SourceName: "a", TargetName: "west", Labels: map[string]string{"check": "d"}},
			{Key: "warned", Severity: severity.Warning, SourceName: "a", TargetName: "west", Labels: map[string]string{"check": "d"}},
		}, []string{"outside", "within", "warned"}},
		"sources by name": {[]Record{
			at("k-beta", severity.Error, "beta", ""), at("k-ten", severity.Error, "Alpha 10", ""),
			at("k-two", severity.Error, "alpha 2", ""), at("k-plain", severity.Error, "Alpha", ""),
		}, []string{"k-plain", "k-two", "k-ten", "k-beta"}},
		"targets, none last": {[]Record{
			at("none", severity.Error, "a", ""), at("ten", severity.Error, "a", "node 10"), at("two", severity.Error, "a", "Node 2"),
			at("none-2", severity.Error, "a", ""),
		}, []string{"two", "ten", "none", "none-2"}},
		"case is no difference": {[]Record{
			at("a", severity.Error, "alpha", "north"), at("b", severity.Error, "Alpha", "north"),
			at("c", severity.Warning, "alpha", ""), at("d", severity.Error, "alpha", "North"), at("e", severity.Info, "alpha", "north"),
		}, []string{"a", "b", "d", "c", "e"}},
	} {
		r := registry(t, nil)
		r.Publish(checks, one.records, nil)
		assert.Equal(t, one.want, list(r), name)
	}
}

func TestOneKeyOfTwoConnectionsIsTwoRecords(t *testing.T) {
	r := registry(t, nil)
	second := Source{Name: "checks", Plugin: "fixture-plugin", Connection: "c2"}
	for _, source := range []Source{second, checks} {
		one := record("finding")
		one.Subject = Subject{Kind: SubjectResource, Plugin: source.Plugin, Connection: source.Connection, AddressKey: "widgets/1"}
		r.Publish(source, []Record{one}, nil)
	}
	records := r.Snapshot().Records
	require.Len(t, records, 2)
	assert.Equal(t, []Source{checks, second}, []Source{records[0].Source, records[1].Source})

	for _, source := range []Source{checks, second} {
		found := r.ForSubject("fixture-plugin", source.Connection, "widgets/1")
		require.Len(t, found, 1)
		assert.Equal(t, source, found[0].Source)
	}
	assert.Empty(t, r.ForSubject("fixture-plugin", "c3", "widgets/1"))
	assert.Empty(t, r.ForSubject("other-plugin", "c1", "widgets/1"))
	assert.Empty(t, r.ForSubject("fixture-plugin", "c1", "widgets/2"))
}

func TestTheLeastSevereGoWhereThereIsNoRoom(t *testing.T) {
	r := registry(t, nil)
	records := make([]Record, testRoom)
	for i := range records {
		records[i] = record("e" + strconv.Itoa(i))
	}
	r.Publish(checks, records, nil)
	assert.Empty(t, r.Snapshot().Lost)

	alerts := Source{Name: "alerts"}
	warning := record("w")
	warning.Severity = severity.Warning
	fatal := record("f")
	fatal.Severity = severity.Fatal
	r.Publish(alerts, []Record{warning, fatal}, nil)
	snapshot := r.Snapshot()
	require.Len(t, snapshot.Records, testRoom)
	assert.Equal(t, "f", snapshot.Records[0].Key)
	// Each producer keeps its share: the one that filled the list loses, and of it the last in the order.
	assert.Equal(t, map[Source]int{checks: 2}, snapshot.Lost)

	r.Publish(alerts, nil, []string{"f"})
	assert.Equal(t, map[Source]int{checks: 2}, r.Snapshot().Lost, "what a source lost is of what it last published")
}

func TestARecordIsBounded(t *testing.T) {
	r := registry(t, nil)
	long := record("a")
	long.Title = strings.Repeat("\u00e9", 4000)
	long.Labels = map[string]string{}
	for i := range 100 {
		long.Labels["k"+strconv.Itoa(100+i)] = strings.Repeat("v", 1000)
	}
	unnamed, huge := record(""), record(strings.Repeat("k", 5000))
	r.Publish(checks, []Record{long, unnamed, huge}, nil)
	held := only(t, r)
	assert.LessOrEqual(t, len(held.Title), 768)
	assert.True(t, strings.HasSuffix(held.Title, "\u00e9"), "no rune is cut in half")
	assert.LessOrEqual(t, len(held.Labels), 8)
	size := len(held.Key) + len(held.Title) + len(held.Label)
	for name, value := range held.Labels {
		size += len(name) + len(value)
	}
	assert.LessOrEqual(t, size, maxRecordBytes)
	assert.Equal(t, map[Source]int{checks: 2}, r.Snapshot().Lost)

	labels := maps.Clone(held.Labels)
	long.Labels["k100"] = "changed by the source afterwards"
	assert.Equal(t, labels, only(t, r).Labels, "the registry keeps its own")
}

// A class is what a person narrows by: two cut to the same beginning would be counted and found as one.
func TestAClassPastItsBoundIsLeftOut(t *testing.T) {
	r := registry(t, nil)
	long := record("a")
	long.Class = strings.Repeat("c", maxNameBytes+1)
	r.Publish(checks, []Record{long}, nil)
	assert.Empty(t, only(t, r).Class)

	long.Class = long.Class[:maxNameBytes]
	r.Publish(checks, []Record{long}, nil)
	assert.Equal(t, long.Class, only(t, r).Class)
}

// database is a settings database in memory.
type database struct {
	mu      sync.Mutex
	stored  map[string]any
	refuses bool
}

func (d *database) LoadCategory(string) (map[string]any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.stored), nil
}

func (d *database) SaveCategory(category string, values map[string]any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.refuses || category != Category {
		return errors.New("disk")
	}
	d.stored = maps.Clone(values)
	return nil
}

func state(t *testing.T, r *Registry) State {
	t.Helper()
	return only(t, r).State
}

func TestASnoozeEndsAtItsTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		r := registry(t, db)
		r.Publish(checks, []Record{record("a")}, nil)
		require.NoError(t, r.Snooze(checks, "a", time.Now().Add(time.Hour)))
		assert.Equal(t, StateSnoozed, state(t, r))

		// It is kept over a restart, and a change of what the record says does not end it.
		r.Close()
		r = registry(t, db)
		changed := record("a")
		changed.Title = "It stopped again."
		r.Publish(checks, []Record{changed}, nil)
		assert.Equal(t, StateSnoozed, state(t, r))

		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Equal(t, StateOpen, state(t, r))
	})
}

func TestASnoozeUntilItChangesEndsWithTheSentenceOrTheEvidence(t *testing.T) {
	for name, change := range map[string]func(*Record){
		"the sentence": func(r *Record) { r.Title = "Another." },
		"the evidence": func(r *Record) { r.EvidenceDigest = "2" },
	} {
		t.Run(name, func(t *testing.T) {
			r := registry(t, &database{})
			said := record("a")
			said.EvidenceDigest = "1"
			r.Publish(checks, []Record{said}, nil)
			require.NoError(t, r.Snooze(checks, "a", time.Time{}))
			other := said
			other.Count = 7
			r.Publish(checks, []Record{other}, nil)
			assert.Equal(t, StateSnoozed, state(t, r))

			change(&other)
			r.Publish(checks, []Record{other}, nil)
			assert.Equal(t, StateOpen, state(t, r))
			r.Publish(checks, []Record{said}, nil)
			assert.Equal(t, StateOpen, state(t, r), "it has ended, also where what it was taken on comes back")
		})
	}
}

func TestASnoozeHoldsWhereItsWriteFailsAndAnEndDoesNot(t *testing.T) {
	db := &database{}
	r := registry(t, db)
	r.Publish(checks, []Record{record("a")}, nil)
	db.refuses = true
	require.Error(t, r.Snooze(checks, "a", time.Time{}))
	assert.Equal(t, StateSnoozed, state(t, r))
	require.Error(t, r.Unsnooze(checks, "a"))
	assert.Equal(t, StateSnoozed, state(t, r), "what widens is in force once written")
	db.refuses = false
	require.NoError(t, r.Unsnooze(checks, "a"))
	assert.Equal(t, StateOpen, state(t, r))
}

func TestSnoozesAreBoundedAndForgotten(t *testing.T) {
	db := &database{}
	r := registry(t, db)
	records := make([]Record, testKept+5)
	for i := range records {
		records[i] = record("a" + strconv.Itoa(i))
		records[i].Subject = Subject{Kind: SubjectConnection, Plugin: "fixture-plugin", Connection: "c" + strconv.Itoa(i%2)}
	}
	r.Publish(checks, records, nil)
	for i := range records {
		require.NoError(t, r.Snooze(checks, records[i].Key, time.Time{}))
	}
	assert.Len(t, db.stored, testKept)

	require.NoError(t, r.Forget("fixture-plugin", "c0"))
	require.NoError(t, r.Forget("fixture-plugin", "c1"))
	assert.Empty(t, db.stored)
	for _, held := range r.Snapshot().Records {
		require.Equal(t, StateOpen, held.State)
	}
}

func TestNothingWaitsWhereNothingCools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := small(nil)
		r.Publish(checks, []Record{record("a")}, nil)
		r.Publish(checks, nil, nil)
		time.Sleep(cooldown)
		synctest.Wait()
		assert.Empty(t, list(r))
		assert.True(t, r.waits(), "the clear is still to be forgotten")
		time.Sleep(flapWindow)
		synctest.Wait()
		assert.Zero(t, r.histories(), "a history ends after ten quiet minutes")
		assert.True(t, r.waits(), "what resolved is still to be forgotten")
		time.Sleep(resolvedKept)
		synctest.Wait()
		assert.False(t, r.waits(), "no timer is armed with nothing waiting")
		r.Close()
	})
}
