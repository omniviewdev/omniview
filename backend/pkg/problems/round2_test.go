package problems

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Ids are what tells things apart: a long one is kept whole, and one that no record holds is left out and counted.
func TestIDsAreNeverCut(t *testing.T) {
	r := registry(t, nil)
	long := strings.Repeat("c", 1000)
	for _, connection := range []string{long + "1", long + "2"} {
		said := record("a")
		said.Subject = Subject{Kind: SubjectResource, Plugin: "fixture-plugin", Connection: connection, AddressKey: "w/1"}
		r.Publish(Source{Name: "checks", Plugin: "fixture-plugin", Connection: connection}, []Record{said}, nil)
	}
	require.Len(t, r.Snapshot().Records, 2)
	for _, connection := range []string{long + "1", long + "2"} {
		assert.Len(t, r.ForSubject("fixture-plugin", connection, "w/1"), 1)
	}

	for name, one := range map[string]Source{
		"a connection past what the SDK allows": {Name: "checks", Plugin: "fixture-plugin", Connection: strings.Repeat("c", 4097)},
		"a plugin id past what the SDK allows":  {Name: "checks", Plugin: strings.Repeat("p", 64), Connection: "c1"},
	} {
		before := len(r.Snapshot().Records)
		r.Publish(one, []Record{record("b"), record("c")}, nil)
		assert.Len(t, r.Snapshot().Records, before, name)
		lost := 0
		for _, n := range r.Snapshot().Lost {
			lost += n
		}
		assert.Equal(t, 2, lost, name)
		r.Publish(one, nil, nil)
	}
	for _, part := range []Subject{
		{Kind: SubjectPage, Page: strings.Repeat("g", 300)},
		{Kind: SubjectResource, Part: &resourcev2.Part{Kind: "k", Name: strings.Repeat("n", 300)}},
		{Kind: SubjectConnection, Connection: strings.Repeat("c", 4097)},
	} {
		said := record("d")
		said.Subject = part
		r.Publish(Source{Name: "alerts"}, []Record{said}, nil)
		assert.Equal(t, 1, r.Snapshot().Lost[Source{Name: "alerts"}], "%s", part.Kind)
	}
}

func TestTheWholeRecordIsWithinItsBudget(t *testing.T) {
	r := registry(t, nil)
	long := strings.Repeat("x", 2000)
	said := record(long[:maxKeyBytes])
	said.Title, said.Label, said.SourceName, said.TargetName, said.ConnectionName = long, long, long, long, long
	said.Category, said.Class, said.Reason, said.EvidenceDigest = long, long, long, long
	said.Labels = map[string]string{"type": long}
	said.Subject = Subject{
		Kind: SubjectResource, Plugin: "fixture-plugin", Connection: long[:256], AddressKey: long[:maxKeyBytes],
		Reference: &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{ID: long[:1000]}},
	}
	r.Publish(checks, []Record{said}, nil)
	held := only(t, r)
	total := held.size()
	for name, value := range held.Labels {
		total += len(name) + len(value)
	}
	assert.LessOrEqual(t, total, maxRecordBytes)

	said.Subject.Connection = long + long
	r.Publish(checks, []Record{said}, []string{said.Key})
	assert.Equal(t, 1, r.Snapshot().Lost[checks])
}

// Removals that run beside each other leave none of them in what is written.
func TestRemovalsDoNotWriteEachOtherBack(t *testing.T) {
	const many = 100
	for range 5 {
		db := &database{}
		r := small(db)
		records := make([]Record, many)
		for i := range records {
			records[i] = record("a" + strconv.Itoa(i))
		}
		r.Publish(checks, records, nil)
		for i := range records {
			require.NoError(t, r.Snooze(checks, records[i].Key, time.Time{}))
		}
		var wait sync.WaitGroup
		for i := range records {
			wait.Go(func() { assert.NoError(t, r.Unsnooze(checks, records[i].Key)) })
		}
		wait.Wait()
		r.Close()
		require.Empty(t, db.stored)
	}
}

// A sleep of the machine moves the wall clock and fires no timer: what has come due is settled when the list is read,
// and at a wake.
func TestWhatCameDueInASleepIsSettled(t *testing.T) {
	for name, read := range map[string]func(*Registry){"a read": func(*Registry) {}, "a wake": func(r *Registry) { r.Wake() }} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := registry(t, nil)
				var slept time.Duration
				r.now = func() time.Time { return time.Now().Add(slept) }
				r.Publish(checks, []Record{record("a"), record("b")}, nil)
				require.NoError(t, r.Snooze(checks, "a", time.Now().Add(time.Hour)))
				r.Publish(checks, []Record{record("a")}, nil)
				told := 0
				r.Subscribe(func(uint64) { told++ })
				slept = 2 * time.Hour
				read(r)
				records := r.Snapshot().Records
				require.Equal(t, []string{"a"}, keys(records))
				assert.Equal(t, StateOpen, records[0].State)
				assert.Equal(t, 1, told)
				assert.Empty(t, r.ForSubject("p", "c", "k"))
			})
		})
	}
}

// A wake waits for what is left until the next end, by the wall clock, and not for what was left before the sleep.
func TestAWakeWaitsForWhatIsLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		var slept time.Duration
		r.now = func() time.Time { return time.Now().Add(slept) }
		r.Publish(checks, []Record{record("a")}, nil)
		require.NoError(t, r.Snooze(checks, "a", r.now().Add(2*time.Hour)))
		told := 0
		r.Subscribe(func(uint64) { told++ })

		slept = 90 * time.Minute
		r.Wake()
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 1, told, "the snooze ends two hours after it was taken, on the wall clock")
	})
}

func TestAPluginNamedLikeAProducerTakesNothingOfIts(t *testing.T) {
	r := registry(t, nil)
	alerts := Source{Name: "alerts"}
	own := make([]Record, 60)
	for i := range own {
		own[i] = record("h" + strconv.Itoa(i))
	}
	r.Publish(alerts, own, nil)
	loud := make([]Record, 80)
	for i := range loud {
		loud[i] = record("p" + strconv.Itoa(i))
		loud[i].Severity = severity.Fatal
	}
	r.Publish(Source{Name: "checks", Plugin: "alerts", Connection: "c1"}, loud, nil)
	assert.Equal(t, 10, r.Snapshot().Lost[alerts], "each has half")
}

// The room is shared among what is open; what is resolving has what that leaves.
func TestOpenRecordsHaveTheRoomFirst(t *testing.T) {
	r := registry(t, nil)
	open, cooling := make([]Record, 60), make([]Record, 60)
	for i := range open {
		open[i], cooling[i] = record("o"+strconv.Itoa(i)), record("r"+strconv.Itoa(i))
	}
	quiet := Source{Name: "checks", Plugin: "other-plugin", Connection: "c1"}
	r.Publish(quiet, cooling, nil)
	r.Publish(quiet, nil, nil)
	r.Publish(checks, open, nil)
	snapshot := r.Snapshot()
	assert.Empty(t, snapshot.Lost)
	require.Len(t, snapshot.Records, testRoom)
	held := 0
	for _, record := range snapshot.Records {
		if record.State == StateOpen {
			held++
		}
	}
	assert.Equal(t, 60, held)
}

func TestAPluginsShareIsDividedAmongItsConnections(t *testing.T) {
	r := registry(t, nil)
	small := Source{Name: "checks", Plugin: "fixture-plugin", Connection: "c2"}
	last := make([]Record, 10)
	for i := range last {
		last[i] = record("s" + strconv.Itoa(i))
		last[i].Severity = severity.Info
	}
	r.Publish(small, last, nil)
	loud := make([]Record, testRoom)
	for i := range loud {
		loud[i] = record("l" + strconv.Itoa(i))
	}
	r.Publish(checks, loud, nil)
	assert.Zero(t, r.Snapshot().Lost[small])
	assert.Equal(t, 10, r.Snapshot().Lost[checks])
}

func TestCloseInASubscriberEndsTheCalls(t *testing.T) {
	r := small(nil)
	r.Subscribe(func(uint64) { r.Close() })
	later := 0
	r.Subscribe(func(uint64) { later++ })
	r.Publish(checks, []Record{record("a")}, nil)
	assert.Zero(t, later)
}

// A snooze that has ended makes no room for another by pushing a live one out.
func TestAnEndedSnoozeTakesNoPlaceUnderTheBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		r := small(db)
		records := make([]Record, testKept+1)
		for i := range records {
			records[i] = record("a" + strconv.Itoa(i))
		}
		r.Publish(checks, records, nil)
		for i := range testKept {
			require.NoError(t, r.Snooze(checks, records[i].Key, time.Time{}))
		}
		require.NoError(t, r.Snooze(checks, records[testKept].Key, time.Now().Add(-time.Second)))
		assert.Len(t, db.stored, testKept)
		r.Close()
		assert.Contains(t, db.stored, identity{checks, records[0].Key}.name())
	})
}

func TestTheTimerForgetsOldClears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.Publish(checks, []Record{record("a")}, nil)
		r.Publish(checks, nil, nil)
		time.Sleep(flapWindow)
		synctest.Wait()
		assert.Zero(t, r.histories())
		time.Sleep(resolvedKept)
		synctest.Wait()
		assert.False(t, r.waits())
	})
}
