package problems

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func everyRecord(*Record) bool { return true }

// lost is a node with the pods p0 to p<pods-1> on it.
func lost(pods int) ([]Record, []Link) {
	node := record("node")
	node.Title = "The node is not ready."
	records, links := []Record{node}, []Link{}
	for i := range pods {
		pod := record("p" + strconv.Itoa(i))
		pod.EvidenceDigest = "1"
		records = append(records, pod)
		links = append(links, onIt("node", pod.Key))
	}
	return records, links
}

func onIt(cause, symptom string) Link {
	return Link{To: Ref{Source: checks, Key: symptom}, From: Ref{Source: checks, Key: cause}, Kind: LinkCauses}
}

// read is the answer of a source that read all but the types partly.
func read(partly ...string) func(typ, check string) bool {
	return func(typ, _ string) bool {
		if typ == "" {
			return len(partly) == 0
		}
		return !slices.Contains(partly, typ)
	}
}

// mute snoozes the record of key with what is under it, as a person who was asked about it does.
func mute(t *testing.T, r *Registry, key string, until time.Time) int {
	t.Helper()
	snapshot := r.Snapshot()
	seen, ok := r.Seen(checks, key)
	require.True(t, ok)
	under := Below(snapshot, everyRecord, seen.Record)
	require.NoError(t, r.SnoozeSeen(seen, until, false, under...))
	return len(under)
}

// shownKeys are the keys that nobody put away.
func shownKeys(r *Registry) []string {
	out := []string{}
	for _, one := range r.Snapshot().Records {
		if !putAway(one) {
			out = append(out, one.Key)
		}
	}
	return out
}

func stateOfKey(r *Registry, key string) State {
	for _, one := range r.Snapshot().Records {
		if one.Key == key {
			return one.State
		}
	}
	return ""
}

func TestMutingACauseHidesWhatIsUnderItAndNothingNew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(&database{})
		t.Cleanup(r.Close)
		records, links := lost(100)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)

		until := time.Now().Add(time.Hour)
		require.Equal(t, 100, mute(t, r, "node", until))
		assert.Empty(t, shownKeys(r), "none of them comes back as a row of its own")
		ends, held := r.SnoozeOf(checks, "p7")
		assert.True(t, held)
		assert.True(t, ends.Equal(until), "what is muted says until when")
		assert.Equal(t, 100, r.MutedWith(checks, "node"))

		// A 101st is new.
		late, more := lost(101)
		r.Publish(checks, late, nil)
		r.Link(checks, more, nil)
		assert.Equal(t, []string{"p100"}, shownKeys(r))

		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Len(t, shownKeys(r), 102, "when the cause's snooze ends, all end")
		assert.Zero(t, r.MutedWith(checks, "node"))
	})
}

func TestWhatIsMutedShowsAgainWhenItSaysAnotherThingOrIsWorse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records, links := lost(3)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		mute(t, r, "node", time.Now().Add(time.Hour))

		// Evidence that moves, as a count of restarts does, is no other word.
		records[1].EvidenceDigest = "2"
		r.Publish(checks, records, nil)
		assert.Empty(t, shownKeys(r))

		records[1].Title = "It fails in another way."
		records[2].Severity = severity.Fatal
		r.Publish(checks, records, nil)
		assert.ElementsMatch(t, []string{"p0", "p1"}, shownKeys(r))

		records[1].Title, records[2].Severity = "It stopped.", severity.Error
		r.Publish(checks, records, nil)
		assert.ElementsMatch(t, []string{"p0", "p1"}, shownKeys(r), "it has ended, also where what it was taken on comes back")
	})
}

func TestASnoozeEndsWhereTheProblemGetsWorse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records, links := lost(2)
		records[0].Severity = severity.Warning
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		mute(t, r, "node", time.Now().Add(time.Hour))

		records[0].Title = "Other words for it."
		r.Publish(checks, records, nil)
		assert.Empty(t, shownKeys(r), "a time holds over other words")

		records[0].Severity = severity.Error
		r.Publish(checks, records, nil)
		assert.Len(t, shownKeys(r), 3)
	})
}

func TestAMutedProblemThatGetsAnotherCauseShows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records, links := lost(3)
		secret := record("secret")
		records = append(records, secret)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		mute(t, r, "node", time.Now().Add(time.Hour))

		// Said again, nothing is new.
		r.Link(checks, nil, map[string]int{"denied": 3})
		r.Link(checks, links, nil)
		assert.Equal(t, []string{"secret"}, shownKeys(r))

		missing := &Thing{Key: "shop/pw", TypeName: "Setting", Name: "pw", State: "missing", Plugin: "fixture-plugin", Connection: "c1"}
		r.Link(checks, append(links,
			onIt("secret", "p0"),
			Link{To: Ref{Source: checks, Key: "p1"}, Thing: missing, Kind: LinkCauses},
			Link{To: Ref{Source: checks, Key: "p2"}, From: Ref{Source: checks, Key: "secret"}, Kind: LinkPartOf},
		), nil)
		assert.ElementsMatch(t, []string{"secret", "p0", "p1"}, shownKeys(r), "an owner is no new cause")
	})
}

func TestShowingTheCauseAgainBringsTheGroupBackWhole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(&database{})
		t.Cleanup(r.Close)
		records, links := lost(100)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		onScreen := r.Snapshot().Revision
		mute(t, r, "node", time.Time{})
		require.Empty(t, shownKeys(r))

		require.NoError(t, r.Unsnooze(checks, "node"))
		require.Len(t, shownKeys(r), 101)
		arranged := Arrange(r.Snapshot(), everyRecord, onScreen)
		require.Len(t, arranged.Groups, 1, "none of them comes back as a row of its own")
		assert.Len(t, arranged.Groups[0].Members, 100)
	})
}

func TestShowingOneMutedProblemAgainShowsItAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		r := New(db)
		t.Cleanup(r.Close)
		records, links := lost(3)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		mute(t, r, "node", time.Now().Add(time.Hour))

		seen, ok := r.Seen(checks, "p1")
		require.True(t, ok)
		require.NoError(t, r.UnsnoozeSeen(seen))
		assert.Equal(t, []string{"p1"}, shownKeys(r))

		r.Close()
		r = New(db)
		t.Cleanup(r.Close)
		r.Publish(checks, records, nil)
		assert.Equal(t, []string{"p1"}, shownKeys(r), "it is written")
	})
}

func TestAMutedGroupIsTheSameAfterARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		r := New(db)
		records, links := lost(100)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		mute(t, r, "node", time.Now().Add(time.Hour))
		r.Close()

		// As the settings database gives it back.
		written, err := json.Marshal(db.stored)
		require.NoError(t, err)
		assert.Less(t, len(written), 40<<10/10, "100 take a tenth of what 1,000 may")
		db.stored = nil
		require.NoError(t, json.Unmarshal(written, &db.stored))

		r = New(db)
		t.Cleanup(r.Close)
		more, again := lost(101)
		r.Publish(checks, more, nil)
		r.Link(checks, again, nil)
		assert.Equal(t, []string{"p100"}, shownKeys(r))
		assert.Equal(t, 100, r.MutedWith(checks, "node"))
		require.NoError(t, r.Unsnooze(checks, "node"))
		assert.Len(t, shownKeys(r), 102)
	})
}

func TestAThousandUnderACauseTakeLittleRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		r := New(db)
		t.Cleanup(r.Close)
		records, links := lost(1000)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		mute(t, r, "node", time.Time{})

		written, err := json.Marshal(db.stored)
		require.NoError(t, err)
		assert.Less(t, len(written), 40<<10)
	})
}

// One that clears while it is muted does not come back to say that it is clearing.
func TestWhatIsMutedStaysMutedWhileItClears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records, links := lost(3)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		mute(t, r, "node", time.Now().Add(time.Hour))

		r.Publish(checks, nil, nil)
		assert.Empty(t, shownKeys(r))
		assert.Equal(t, StateSnoozed, stateOfKey(r, "p0"))
	})
}

// A cause that was seen to be well takes its mute of what was under it along: what is still open is a row.
func TestACauseThatClearsFreesWhatItCovered(t *testing.T) {
	for name, until := range map[string]time.Duration{"until it changes": 0, "for a day": 24 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				db := &database{}
				r := New(db)
				t.Cleanup(r.Close)
				records, links := lost(5)
				r.Publish(checks, records, nil)
				r.Link(checks, links, nil)
				end := time.Time{}
				if until != 0 {
					end = time.Now().Add(until)
				}
				mute(t, r, "node", end)

				r.Publish(checks, records[1:], nil)
				assert.Empty(t, shownKeys(r), "while it cools down it may still be back")
				time.Sleep(cooldown)
				synctest.Wait()
				assert.Len(t, shownKeys(r), 5)

				// The node fails again: it is muted still, and what was under it is not.
				r.Publish(checks, records, nil)
				assert.Len(t, shownKeys(r), 5)
				assert.Equal(t, StateSnoozed, stateOfKey(r, "node"))
				written, err := json.Marshal(db.stored)
				require.NoError(t, err)
				assert.NotContains(t, string(written), `"under"`, "it is written")
			})
		})
	}
}

// A connection that stops, or that nobody reads, is not a cause that is well.
func TestAConnectionThatIsNotReadFreesNothing(t *testing.T) {
	for name, stop := range map[string]func(r *Registry, records []Record){
		"stopped": func(r *Registry, records []Record) {
			r.Publish(checks, nil, keysOf(records))
		},
		"not read": func(r *Registry, records []Record) {
			r.Watching("fixture-plugin", "c1", NotReadable, time.Now())
			r.Publish(checks, records[1:], nil)
		},
		"nobody saw it well": func(r *Registry, records []Record) {
			r.Publish(checks, records[1:], nil)
			r.Unproven(checks, []string{"node"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := New(nil)
				t.Cleanup(r.Close)
				r.Watching("fixture-plugin", "c1", Watched, time.Now())
				records, links := lost(5)
				r.Publish(checks, records, nil)
				r.Link(checks, links, nil)
				mute(t, r, "node", time.Time{})

				stop(r, records)
				time.Sleep(time.Hour)
				synctest.Wait()
				assert.Empty(t, shownKeys(r))

				r.Watching("fixture-plugin", "c1", Watched, time.Now())
				r.Publish(checks, records, nil)
				assert.Empty(t, shownKeys(r))
			})
		})
	}
}

func keysOf(records []Record) []string {
	out := []string{}
	for _, one := range records {
		out = append(out, one.Key)
	}
	return out
}

// A source whose connection is live and read in full says all there is of it: a cause that it does not say is gone,
// deleted or of a check that was turned off, and what was under it is open for a reason of its own.
func TestACauseThatAFullAnswerDoesNotHoldFreesWhatItCovered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records, links := lost(5)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		r.Answered(checks, read())
		mute(t, r, "node", time.Time{})

		r.Publish(checks, records[1:], []string{"node"})
		r.Answered(checks, read())
		assert.Empty(t, shownKeys(r), "while it heads them it may still be back")
		time.Sleep(cooldown)
		synctest.Wait()
		assert.Len(t, shownKeys(r), 5)
		r.Publish(checks, records, nil)
		r.Answered(checks, read())
		assert.Len(t, shownKeys(r), 5, "it covers them no more")
	})
}

// One that is back before it has left was never gone.
func TestACauseThatIsBackWithinItsCooldownKeepsWhatItCovered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records, links := lost(5)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		r.Answered(checks, read())
		mute(t, r, "node", time.Time{})

		r.Publish(checks, records[1:], nil)
		r.Unproven(checks, []string{"node"})
		r.Answered(checks, read())
		time.Sleep(cooldown / 2)
		r.Publish(checks, records, nil)
		r.Answered(checks, read())
		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Empty(t, shownKeys(r))
	})
}

// A stop says every key is gone, and a partial read may lack the cause: neither is a full answer.
func TestAnAnswerThatIsNotFullFreesNothing(t *testing.T) {
	for name, gone := range map[string]func(r *Registry, records []Record){
		"stopped": func(r *Registry, records []Record) { r.Publish(checks, nil, keysOf(records)) },
		"read in part": func(r *Registry, records []Record) {
			r.Publish(checks, records[1:], []string{"node"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := New(nil)
				t.Cleanup(r.Close)
				records, links := lost(5)
				r.Publish(checks, records, nil)
				r.Link(checks, links, nil)
				r.Answered(checks, read())
				mute(t, r, "node", time.Time{})

				r.Answered(checks, nil)
				gone(r, records)
				time.Sleep(time.Hour)
				synctest.Wait()
				assert.Empty(t, shownKeys(r))
				r.Publish(checks, records, nil)
				r.Answered(checks, read())
				assert.Empty(t, shownKeys(r))
			})
		})
	}
}

// Only what was read of the cause's own type tells whether it is there.
func TestACauseIsGoneWhereItsOwnTypeWasReadInFull(t *testing.T) {
	for name, at := range map[string]struct {
		partly []string
		freed  bool
		// closed has the cause go while the application is closed.
		closed bool
	}{
		"another type was refused":               {partly: []string{"Secret"}, freed: true, closed: false},
		"its type was refused":                   {partly: []string{"Node"}, freed: false, closed: false},
		"another type, and it went while closed": {partly: []string{"Secret"}, freed: true, closed: true},
		"its type, and it went while closed":     {partly: []string{"Node"}, freed: false, closed: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				db := &database{}
				r := New(db)
				records, links := lost(5)
				records[0].Labels = map[string]string{typeLabel: "Node"}
				r.Publish(checks, records, nil)
				r.Link(checks, links, nil)
				r.Answered(checks, read())
				mute(t, r, "node", time.Time{})
				gone := []string{"node"}
				if at.closed {
					r.Close()
					r, gone = New(db), nil
				}
				t.Cleanup(r.Close)

				r.Publish(checks, records[1:], gone)
				r.Answered(checks, read(at.partly...))
				time.Sleep(time.Hour)
				synctest.Wait()
				if at.freed {
					assert.Len(t, shownKeys(r), 5)
				} else {
					r.Publish(checks, records, nil)
					r.Answered(checks, read())
					assert.Empty(t, shownKeys(r), "it is still with its cause")
				}
			})
		})
	}
}

// A list that cut some of what its source says does not know what is not there.
func TestAListThatWasCutFreesNothingByWhatItDoesNotHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records, links := lost(5)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		r.Answered(checks, read())
		mute(t, r, "node", time.Time{})

		// The node is too big to be read, so it is left out of a list that is otherwise all there is.
		big := records[0]
		big.Key = strings.Repeat("k", maxKeyBytes+1)
		r.Publish(checks, append(records[1:], big), []string{"node"})
		r.Answered(checks, read())
		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Empty(t, shownKeys(r))
	})
}

// A cause that went while the application was closed is in no publication: the first full answer says so.
func TestACauseThatWentWhileTheApplicationWasClosedFreesWhatItCovered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		r := New(db)
		records, links := lost(5)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		mute(t, r, "node", time.Time{})
		r.Close()

		r = New(db)
		t.Cleanup(r.Close)
		r.Publish(checks, records[1:], nil)
		r.Answered(checks, read())
		written, err := json.Marshal(db.stored)
		require.NoError(t, err)
		assert.NotContains(t, string(written), `"under"`)
		r.Publish(checks, records, nil)
		assert.Len(t, shownKeys(r), 5, "days later the node takes none of them back")
	})
}

// After a restart nobody has seen whether the cause is still there: what it covers is hidden from when it is listed.
func TestAfterARestartNothingIsHiddenUnderACauseThatIsNotListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		r := New(db)
		records, links := lost(5)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		mute(t, r, "node", time.Time{})
		r.Close()

		r = New(db)
		t.Cleanup(r.Close)
		r.Publish(checks, records[1:], nil)
		assert.Len(t, shownKeys(r), 5, "the node is not there")
		r.Publish(checks, records, nil)
		assert.Empty(t, shownKeys(r), "and is muted with them where it is")
	})
}

// What gets another cause while the question stands open was not asked about with it.
func TestWhatChangedWhileTheQuestionStoodIsNotHidden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records, links := lost(4)
		records = append(records, record("secret"))
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)
		snapshot := r.Snapshot()
		seen, ok := r.Seen(checks, "node")
		require.True(t, ok)
		under := Below(snapshot, everyRecord, seen.Record)
		require.Len(t, under, 4)

		r.Link(checks, append(links, onIt("secret", "p0")), nil)
		records[2].Title = "It fails in another way."
		records[3].Severity = severity.Fatal
		r.Publish(checks, records, nil)
		require.NoError(t, r.SnoozeSeen(seen, time.Time{}, false, under...))

		assert.ElementsMatch(t, []string{"p0", "p1", "p2", "secret"}, shownKeys(r))
	})
}

// resolvedLines are what Problems and Home draw of what resolved.
func resolvedLines(r *Registry) []ResolvedGroup {
	entries, _ := r.Resolved(time.Time{})
	return Grouped(entries, everyRecord)
}

func TestAResolvedGroupIsOneLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records, links := lost(100)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)

		// The pods are well a little before and after their node is.
		r.Publish(checks, records[:51], nil)
		time.Sleep(2 * time.Second)
		r.Publish(checks, records[1:51], nil)
		time.Sleep(30 * time.Second)
		r.Publish(checks, nil, nil)
		time.Sleep(10 * time.Minute)
		synctest.Wait()

		lines := resolvedLines(r)
		require.Len(t, lines, 1)
		assert.Equal(t, "node", lines[0].Record.Key)
		assert.Equal(t, 100, lines[0].Under)
		assert.Nil(t, lines[0].Thing)
	})
}

func TestOneThatResolvedLongBeforeItsCauseIsItsOwnLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records, links := lost(2)
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)

		r.Publish(checks, []Record{records[0], records[2]}, nil)
		time.Sleep(time.Hour)
		synctest.Wait()
		r.Publish(checks, nil, nil)
		time.Sleep(time.Hour)
		synctest.Wait()

		lines := resolvedLines(r)
		require.Len(t, lines, 2)
		assert.Equal(t, "node", lines[0].Record.Key)
		assert.Equal(t, 1, lines[0].Under)
		assert.Equal(t, "p0", lines[1].Record.Key)
		assert.Zero(t, lines[1].Under)
	})
}

func TestWhatOneMissingThingHeldUpResolvesAsOneLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		t.Cleanup(r.Close)
		records := []Record{record("a"), record("b"), record("c")}
		missing := &Thing{Key: "shop/pw", TypeName: "Setting", Name: "pw", State: "missing", Plugin: "fixture-plugin", Connection: "c1"}
		links := []Link{}
		for _, one := range records {
			links = append(links, Link{To: Ref{Source: checks, Key: one.Key}, Thing: missing, Kind: LinkCauses})
		}
		r.Publish(checks, records, nil)
		r.Link(checks, links, nil)

		r.Publish(checks, nil, nil)
		time.Sleep(time.Hour)
		synctest.Wait()

		lines := resolvedLines(r)
		require.Len(t, lines, 1)
		assert.Equal(t, 3, lines[0].Under)
		assert.Equal(t, "pw", lines[0].Record.TargetName)
		assert.Equal(t, missing, lines[0].Thing)

		entries, _ := r.Resolved(time.Time{})
		unseen := Grouped(entries, func(of *Record) bool { return of.TargetName != "pw" })
		assert.Len(t, unseen, 3, "a thing that is not seen is not named, and what was under it is")
	})
}
