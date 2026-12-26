package problems

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

//nolint:gochecknoglobals // A source of records of one connection that is not the checks.
var alerting = Source{Name: "alerts", Plugin: "fixture-plugin", Connection: "c1"}

func found(r *Registry, missing Why) { r.Watching("fixture-plugin", "c1", missing, time.Now()) }

func gaps(r *Registry) []Gap { return r.Gaps(time.Time{})[Connection{"fixture-plugin", "c1"}] }

// night puts the machine to sleep for eight hours and wakes it.
func night(r *Registry) {
	r.Slept()
	time.Sleep(8 * time.Hour)
	r.Woke()
}

func TestGapsSayWhenAndWhyAConnectionWasNotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		started := time.Now()
		found(r, Watched)
		require.Equal(t, []Gap{{To: started, Why: NotStarted}}, gaps(r))
		time.Sleep(time.Hour)
		lost := time.Now()
		revision := r.Snapshot().Revision
		found(r, NotConnected)
		assert.Greater(t, r.Snapshot().Revision, revision)
		assert.Equal(t, Gap{From: lost, Why: NotConnected}, gaps(r)[1])
		time.Sleep(time.Hour)
		back := time.Now()
		found(r, Watched)
		assert.Equal(t, Gap{From: lost, To: back, Why: NotConnected}, gaps(r)[1])

		// One that follows at once is the same gap.
		time.Sleep(time.Second)
		found(r, NotReadable)
		require.Len(t, gaps(r), 2)
		assert.True(t, gaps(r)[1].To.IsZero())
		found(r, Watched)

		later := r.Gaps(time.Now().Add(time.Second))
		assert.Empty(t, later)
		require.NoError(t, r.Forget("fixture-plugin", "c1"))
		assert.Empty(t, gaps(r))
		found(r, NotConnected)
		assert.Empty(t, gaps(r), "a removed connection does not come back as one that was not read")
	})
}

func TestGapsAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		found(r, Watched)
		for range maxGaps + 5 {
			time.Sleep(time.Hour / 2)
			found(r, NotConnected)
			time.Sleep(time.Hour / 2)
			found(r, Watched)
		}
		assert.Len(t, gaps(r), maxGaps)
		time.Sleep(resolvedKept)
		assert.Empty(t, gaps(r))
	})
}

func TestASleepLastsUntilTheConnectionIsReadAnew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		found(r, Watched)
		before := time.Now()
		r.Slept()
		// A read that ends as the machine goes to sleep reads nothing of the night.
		found(r, Watched)
		time.Sleep(time.Hour)
		asked := before
		r.Woke()
		r.Watching("fixture-plugin", "c1", Watched, asked)
		require.Len(t, gaps(r), 2)
		assert.Equal(t, Gap{From: before, Why: Asleep}, gaps(r)[1])
		found(r, Watched)
		assert.Equal(t, Gap{From: before, To: time.Now(), Why: Asleep}, gaps(r)[1])
	})
}

func TestAClearSaidInAGapProvesNothing(t *testing.T) {
	for name, gap := range map[string]func(*Registry){
		"not connected":          func(r *Registry) { found(r, NotConnected) },
		"asleep":                 func(r *Registry) { r.Slept() },
		"woken and not read yet": night,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := registry(t, nil)
				found(r, Watched)
				r.Publish(alerting, []Record{record("a")}, nil)
				gap(r)
				r.Publish(alerting, nil, nil)
				cool()
				assert.Empty(t, resolved(r), "nothing was read")
				r.Woke()
				read := time.Now()
				found(r, Watched)
				got := resolved(r)
				require.Len(t, got, 1, "the read does not find it")
				assert.True(t, got[0].At.Equal(read))
				assert.False(t, got[0].After.IsZero())
			})
		})
	}
}

func TestOneThatResolvedAcrossASleepHasNoKnownTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		found(r, Watched)
		r.Publish(alerting, []Record{record("a")}, nil)
		time.Sleep(time.Hour)
		slept := time.Now()
		night(r)
		found(r, Watched)
		read := time.Now()
		r.Publish(alerting, nil, nil)
		cool()
		got := resolved(r)
		require.Len(t, got, 1)
		assert.True(t, got[0].After.Equal(slept), got[0].After)
		assert.True(t, got[0].At.Equal(read))
		assert.True(t, got[0].OpenUnknown)
		assert.Zero(t, got[0].Open)
	})
}

func TestOneSaidAgainAfterASleepHasAKnownTimeAndNoKnownTotal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		found(r, Watched)
		r.Publish(alerting, []Record{record("a")}, nil)
		night(r)
		found(r, Watched)
		r.Publish(alerting, []Record{record("a")}, nil)
		time.Sleep(time.Hour)
		r.Publish(alerting, nil, nil)
		cool()
		got := resolved(r)
		require.Len(t, got, 1)
		assert.True(t, got[0].After.IsZero())
		assert.True(t, got[0].OpenUnknown)
		assert.Zero(t, got[0].Open)
	})
}

// A check that judges by the clock can clear what the watch has not read since the machine slept, also after the states
// of the connection were read. Nothing says that the objects were listed again.
func TestACheckThatClearsAfterASleepWhatWasOpenBeforeItIsNotResolved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		found(r, Watched)
		r.Publish(checks, []Record{record("stale")}, nil)
		night(r)
		found(r, Watched)
		r.Publish(checks, []Record{record("stale"), record("new")}, nil)
		time.Sleep(time.Minute)
		r.Publish(checks, nil, nil)
		r.Proofs(checks, map[string]Proof{"stale": {}, "new": {Fresh: true, ClearReadAt: time.Now(), ReadAt: time.Now()}})
		cool()
		assert.Equal(t, []string{"new"}, resolvedKeys(r))
	})
}

func TestSinceIsOfWhenAnEntryWasListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.Publish(checks, []Record{record("a")}, nil)
		r.Publish(checks, nil, nil)
		time.Sleep(cooldown / 2)
		looked := time.Now()
		cool()
		entries, _ := r.Resolved(looked)
		require.Len(t, entries, 1)
		assert.True(t, entries[0].At.Before(looked))
		assert.True(t, entries[0].ListedAt.Equal(looked.Add(cooldown/2)))
	})
}

func TestAHeldClearIsDroppedWithTheProblemBackTheConnectionOrTime(t *testing.T) {
	for name, drop := range map[string]func(*Registry){
		"back":    func(r *Registry) { r.Publish(alerting, []Record{record("a")}, nil) },
		"removed": func(r *Registry) { _ = r.Forget("fixture-plugin", "c1") },
		"old":     func(*Registry) { time.Sleep(resolvedKept) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := registry(t, nil)
				found(r, Watched)
				r.Publish(alerting, []Record{record("a")}, nil)
				found(r, NotReadable)
				r.Publish(alerting, nil, nil)
				cool()
				drop(r)
				found(r, Watched)
				assert.Empty(t, resolved(r))
			})
		})
	}
}

func TestASleepThatNothingToldOfIsSeenByTheClocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		var slept time.Duration
		r.now = func() time.Time { return time.Now().Add(slept) }
		found(r, Watched)
		r.Publish(alerting, []Record{record("a")}, nil)
		last := r.now()
		slept = 8 * time.Hour
		r.Publish(alerting, nil, nil)
		cool()
		assert.Empty(t, resolved(r), "nothing was read since")
		require.Len(t, gaps(r), 2)
		assert.Equal(t, Gap{From: last, Why: Asleep}, gaps(r)[1])
		r.Watching("fixture-plugin", "c1", Watched, r.now())
		got := resolved(r)
		require.Len(t, got, 1)
		assert.True(t, got[0].After.Equal(last))
	})
}
