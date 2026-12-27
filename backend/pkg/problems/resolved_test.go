package problems

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func resolved(r *Registry) []*Resolved {
	entries, _ := r.Resolved(time.Time{})
	return entries
}

func resolvedKeys(r *Registry) []string {
	out := []string{}
	for _, entry := range resolved(r) {
		out = append(out, entry.Record.Key)
	}
	return out
}

// cool waits until whatever cools down has left.
func cool() {
	time.Sleep(maxCooldown)
	synctest.Wait()
}

func TestWhatCoolsOutIsResolvedAndWhatIsGoneIsNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		started := time.Now()
		r.Publish(checks, []Record{record("healed"), record("withdrawn"), record("deleted")}, nil)
		time.Sleep(time.Hour)
		r.Publish(checks, nil, []string{"withdrawn", "deleted"})
		assert.Empty(t, resolved(r), "one that cools down is still in the list")
		told := []uint64{}
		defer r.Subscribe(func(revision uint64) { told = append(told, revision) })()

		cool()
		entries, revision := r.Resolved(time.Time{})
		require.Len(t, entries, 1)
		got := entries[0]
		assert.Equal(t, "healed", got.Record.Key)
		assert.Equal(t, "It stopped.", got.Record.Title)
		assert.True(t, got.FirstSeen.Equal(started))
		assert.True(t, got.At.Equal(started.Add(time.Hour)), "when it stopped being said")
		assert.Equal(t, 1, got.Times)
		assert.Equal(t, time.Hour, got.Open)
		assert.Equal(t, r.Snapshot().Revision, revision)
		assert.Equal(t, []uint64{revision}, told)

		assert.True(t, got.ListedAt.Equal(got.At.Add(cooldown)))
		later, _ := r.Resolved(got.ListedAt.Add(time.Nanosecond))
		assert.Empty(t, later)
		at, _ := r.Resolved(got.ListedAt)
		assert.Len(t, at, 1)
	})
}

func TestADisconnectDuringTheCooldownResolvesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.Publish(checks, []Record{record("a")}, nil)
		r.Publish(checks, nil, nil)
		time.Sleep(cooldown / 2)
		r.Publish(checks, nil, []string{"a"})
		cool()
		assert.Empty(t, resolved(r))
	})
}

func TestCloseDuringTheCooldownResolvesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := small(nil)
		r.Publish(checks, []Record{record("a")}, nil)
		r.Publish(checks, nil, nil)
		r.Close()
		cool()
		assert.Empty(t, resolved(r))
	})
}

func TestASleepAcrossTheCooldownKeepsWhenTheSourceSaidSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		// The wall clock moves and no timer fires, as when the machine sleeps.
		var slept time.Duration
		r.now = func() time.Time { return time.Now().Add(slept) }
		r.Publish(checks, []Record{record("a")}, nil)
		said := r.now()
		r.Publish(checks, nil, nil)
		slept = 8 * time.Hour
		// The first thing heard after the sleep is that the connection is lost: the clear was observed before it.
		r.Publish(checks, nil, []string{"a"})
		got := resolved(r)
		require.Len(t, got, 1)
		assert.True(t, got[0].At.Equal(said))
		assert.Zero(t, got[0].Open)
	})
}

func TestFlappingIsOneEntryWhenItAtLastStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		for range 4 {
			r.Publish(checks, []Record{record("a")}, nil)
			time.Sleep(10 * time.Second)
			r.Publish(checks, nil, nil)
			time.Sleep(10 * time.Second)
			assert.Empty(t, resolved(r))
		}
		cool()
		got := resolved(r)
		require.Len(t, got, 1)
		assert.Equal(t, 4, got[0].Times)
		assert.Equal(t, 40*time.Second, got[0].Open)
	})
}

func TestOpenAgainIsNotResolvedAndItsCountGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		started := time.Now()
		episode := func() {
			r.Publish(checks, []Record{record("a")}, nil)
			time.Sleep(time.Minute)
			r.Publish(checks, nil, nil)
			cool()
		}
		episode()
		r.Publish(checks, []Record{record("a")}, nil)
		assert.Empty(t, resolved(r))
		assert.Equal(t, 1, only(t, r).Count, "the open list is as it was")
		// It leaves as gone: the last that was seen of it is that it was open.
		r.Publish(checks, nil, []string{"a"})
		assert.Empty(t, resolved(r))

		episode()
		got := resolved(r)
		require.Len(t, got, 1)
		assert.Equal(t, 2, got[0].Times)
		assert.Equal(t, 2*time.Minute, got[0].Open)
		assert.True(t, got[0].FirstSeen.Equal(started))

		// A source that counts for itself is not counted twice.
		counted := record("a")
		counted.Count = 7
		r.Publish(checks, []Record{counted}, nil)
		r.Publish(checks, nil, nil)
		cool()
		assert.Equal(t, 7, resolved(r)[0].Times)
	})
}

func TestResolvedAreNewestFirstAndForSevenDays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.Publish(checks, []Record{record("old"), record("new")}, nil)
		r.Publish(checks, []Record{record("new")}, nil)
		time.Sleep(time.Hour)
		r.Publish(checks, nil, nil)
		cool()
		assert.Equal(t, []string{"new", "old"}, resolvedKeys(r))
		var told atomic.Int32
		defer r.Subscribe(func(uint64) { told.Add(1) })()
		time.Sleep(resolvedKept - time.Hour)
		synctest.Wait()
		assert.Equal(t, []string{"new"}, resolvedKeys(r))
		assert.Equal(t, int32(1), told.Load())
		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Empty(t, resolved(r))
		assert.False(t, r.waits())
	})
}

func TestOverTheBoundTheRoomIsSharedAmongOwners(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.past = 4
		quiet := Source{Name: "checks", Plugin: "quiet", Connection: "c1"}
		r.Publish(quiet, []Record{record("q")}, nil)
		r.Publish(quiet, nil, nil)
		cool()
		for _, key := range []string{"1", "2", "3", "4", "5"} {
			r.Publish(checks, []Record{record(key)}, nil)
			r.Publish(checks, nil, nil)
			time.Sleep(time.Second)
		}
		cool()
		assert.Equal(t, []string{"5", "4", "3", "q"}, resolvedKeys(r), "the oldest of the noisy one go")
	})
}

func TestARemovalDropsWhatHadResolved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		second := Source{Name: "checks", Plugin: "fixture-plugin", Connection: "c2"}
		other := Source{Name: "checks", Plugin: "other", Connection: "c1"}
		for _, source := range []Source{checks, second, other} {
			r.Publish(source, []Record{record(source.Plugin + source.Connection), record("late")}, nil)
			r.Publish(source, []Record{record("late")}, nil)
		}
		cool()
		// One that cools down as its connection is removed does not come back.
		for _, source := range []Source{checks, second, other} {
			r.Publish(source, nil, nil)
		}
		revision := r.Snapshot().Revision
		require.NoError(t, r.Forget("fixture-plugin", "c1"))
		assert.Greater(t, r.Snapshot().Revision, revision)
		cool()
		for _, entry := range resolved(r) {
			assert.NotEqual(t, checks, entry.Record.Source)
		}
		assert.Len(t, resolved(r), 4)
		require.NoError(t, r.ForgetPlugin("fixture-plugin"))
		for _, entry := range resolved(r) {
			assert.Equal(t, other, entry.Record.Source)
		}
		assert.Len(t, resolved(r), 2)
	})
}

func TestWhatCoolsWithoutProofIsNotResolved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.Publish(checks, []Record{record("never"), record("proved")}, nil)
		r.Publish(checks, nil, nil)
		r.Unproven(checks, []string{"never", "proved"})
		assert.Len(t, r.Snapshot().Records, 2, "the list is as it was")
		r.Unproven(checks, []string{"never"})
		// A proof that was had stays.
		r.Unproven(checks, []string{"never", "proved"})
		cool()
		assert.Equal(t, []string{"proved"}, resolvedKeys(r))
	})
}

// A Pod whose image is changed says the old failure of the new image for a moment: the sentence that stood is kept.
func TestWhatResolvedSaysWhatStoodLongest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		said := func(title string) {
			one := record("pod")
			one.Title = title
			r.Publish(checks, []Record{one}, nil)
		}
		said("nginx:nope cannot be pulled")
		time.Sleep(time.Minute)
		said("nginx:alpine cannot be pulled")
		time.Sleep(time.Second)
		r.Publish(checks, nil, nil)
		cool()
		entries, _ := r.Resolved(time.Time{})
		require.Len(t, entries, 1)
		assert.Equal(t, "nginx:nope cannot be pulled", entries[0].Record.Title)

		// What it said before is of the earlier time it was open, and not of this one.
		said("another")
		time.Sleep(time.Second)
		r.Publish(checks, nil, nil)
		cool()
		entries, _ = r.Resolved(time.Time{})
		require.Len(t, entries, 1)
		assert.Equal(t, "another", entries[0].Record.Title)
	})
}

// That a window could not see the activity service is nothing that broke and healed.
func TestThatActivityWasNotAvailableIsNotResolved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		source := Source{Name: "window:activity"}
		r.Publish(source, []Record{record("activity:unavailable")}, nil)
		r.Publish(source, nil, nil)
		cool()
		assert.Empty(t, resolvedKeys(r))
	})
}

func TestWhatResolvedIsListedAsOnePiece(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		full := record("disk")
		full.Title, full.Label, full.Severity = "Disk full", "Full", severity.Error
		r.Publish(checks, []Record{full}, nil)
		time.Sleep(time.Hour)
		unsure := full
		unsure.Title, unsure.Label, unsure.Severity = "Not confirmed: disk full", "Not confirmed", severity.Warning
		r.Publish(checks, []Record{unsure}, nil)
		time.Sleep(time.Minute)
		r.Publish(checks, nil, nil)
		cool()
		entries, _ := r.Resolved(time.Time{})
		require.Len(t, entries, 1)
		got := entries[0].Record
		assert.Equal(t, []any{"Disk full", "Full", severity.Error}, []any{got.Title, got.Label, got.Severity})
	})
}

// A time in which nothing was read is no time a sentence stood.
func TestAGapCountsForNoSentence(t *testing.T) {
	for name, clearInGap := range map[string]bool{"cleared in the gap": true, "cleared after it": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := registry(t, nil)
				said := func(title string) {
					one := record("pod")
					one.Title = title
					r.Publish(alerting, []Record{one}, nil)
				}
				found(r, Watched)
				said("stood an hour")
				time.Sleep(time.Hour)
				said("stood a second")
				time.Sleep(time.Second)
				r.Slept()
				if clearInGap {
					r.Publish(alerting, nil, nil)
				}
				time.Sleep(8 * time.Hour)
				r.Woke()
				found(r, Watched)
				r.Publish(alerting, nil, nil)
				cool()
				entries, _ := r.Resolved(time.Time{})
				require.Len(t, entries, 1)
				assert.Equal(t, "stood an hour", entries[0].Record.Title)
			})
		})
	}
}

func TestAClearedNoteIsNotListedAsResolved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		note := record("note")
		note.Severity = severity.Info
		r.Publish(checks, []Record{note, record("fault")}, nil)
		time.Sleep(time.Hour)
		r.Publish(checks, nil, nil)
		cool()
		assert.Equal(t, []string{"fault"}, resolvedKeys(r))
	})
}
