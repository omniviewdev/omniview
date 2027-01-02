package logengine_test

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/logengine"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The rules are those of the log view of packages/kit (orderStage.test.ts, openingHold.test.ts), seen through the log.

const ms = time.Millisecond

// several is the session of a log that knows the sources, whose lines are ordered from the first on.
func several(t testing.TB, ids ...string) *session {
	s := open(t)
	s.know(ids...)
	return s
}

func untimed(source, text string) ln { return ln{source: source, text: text, noTime: true} }

func named(source string, ms int64, text string) ln { return ln{source: source, ms: ms, text: text} }

func TestTheLinesOfOneSourceWaitForNothing(t *testing.T) {
	s := open(t)
	s.send(at("a", 200), at("a", 100))
	assert.Equal(t, []string{"a@200", "a@100"}, s.shown(), "the lines of a source are not reordered")
	assert.Zero(t, s.clock.armed())
}

func TestALineOfSeveralSourcesIsHeldFor150msAndNoMore(t *testing.T) {
	s := several(t, "a", "b")
	s.send(at("a", 100))
	s.clock.advance(logengine.HoldTime - 1)
	assert.Empty(t, s.shown())
	s.clock.advance(1)
	assert.Equal(t, []string{"a@100"}, s.shown())
}

func TestOneTimerAtMostIsArmedAndNoneWhenNothingWaits(t *testing.T) {
	s := several(t, "a", "b")
	assert.Zero(t, s.clock.armed())
	for range 20 {
		s.send(at("a", 100), at("b", 90))
		s.clock.advance(40 * ms)
	}
	assert.Equal(t, 1, s.clock.most)
	s.clock.advance(logengine.HoldTime)
	assert.Len(t, s.shown(), 40)
	assert.Zero(t, s.clock.armed())
	fired := s.clock.fired
	s.clock.advance(time.Hour)
	assert.Equal(t, fired, s.clock.fired)
}

func TestATimerThatFiresThoughItWasStoppedChangesNothing(t *testing.T) {
	s := joining(t)
	s.send(replayed("b", 100))
	stopped := s.clock.timers[0].run // It is for the end of the replay, and the next line is due before that.
	s.send(at("a", 1100))
	stopped()
	s.send(at("a", 1200))
	assert.Equal(t, 1, s.clock.most)
	assert.Equal(t, []string{"a@1000"}, s.shown())
}

func TestLinesGoInTheOrderOfTheirClocks(t *testing.T) {
	for name, test := range map[string]struct {
		lines []ln
		want  []string
	}{
		"any number of sources": {
			[]ln{at("a", 10), at("a", 40), at("a", 70), at("b", 20), at("b", 30), at("b", 90), at("c", 5), at("c", 60), at("d", 50)},
			[]string{"c@5", "a@10", "b@20", "b@30", "a@40", "d@50", "c@60", "a@70", "b@90"},
		},
		"a line older than the one before it in its source takes its place": {
			[]ln{named("a", 100, "first"), named("a", 50, "older"), named("b", 75, "other"), named("a", 200, "last")},
			[]string{"other", "first", "older", "last"},
		},
		"a line without a time stays behind the one before it, and the first of a source behind the last of all": {
			[]ln{named("a", 100, "a1"), untimed("a", "a2"), named("b", 150, "b1"), untimed("c", "c1"), named("a", 200, "a3")},
			[]string{"a1", "a2", "b1", "c1", "a3"},
		},
		"what a source wrote in one moment stays together": {
			[]ln{named("a", 100, "a1"), named("b", 100, "b1"), named("a", 100, "a2"), named("b", 100, "b2")},
			[]string{"a1", "a2", "b1", "b2"},
		},
		"lines without a time go as they came": {
			[]ln{untimed("a", "a1"), untimed("b", "b1"), untimed("a", "a2"), untimed("b", "b2"), untimed("a", "a3")},
			[]string{"a1", "b1", "a2", "b2", "a3"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := several(t, "a", "b", "c", "d")
			s.send(test.lines...)
			s.clock.advance(logengine.HoldTime)
			assert.Equal(t, test.want, s.shown())
		})
	}
}

func TestADueLineTakesTheEarlierOnesWithItAndNotTheLaterOnes(t *testing.T) {
	s := several(t, "a", "b", "c")
	s.send(at("a", 200))
	s.clock.advance(100 * ms)
	s.send(at("b", 100), at("c", 300))
	s.clock.advance(50 * ms)
	assert.Equal(t, []string{"b@100", "a@200"}, s.shown())
	s.clock.advance(100 * ms)
	assert.Equal(t, []string{"b@100", "a@200", "c@300"}, s.shown())
}

func TestALineThatComesTooLateGoesBehindWhatIsShownInItsOwnTime(t *testing.T) {
	s := several(t, "a", "b")
	s.send(at("a", 1000))
	s.clock.advance(160 * ms)
	s.send(at("b", 500))
	s.clock.advance(logengine.HoldTime - 1)
	assert.Equal(t, []string{"a@1000"}, s.shown())
	s.clock.advance(1)
	assert.Equal(t, []string{"a@1000", "b@500"}, s.shown())
}

func TestTheTieIsWonByTheSourceThatWentLastOverTheTwoBeforeIt(t *testing.T) {
	s := several(t, "x", "q", "c", "y", "z")
	s.send(named("x", 50, "x_old"), named("q", 100, "q_old"))
	s.clock.advance(100 * ms)
	s.send(at("y", 320), at("c", 300), at("z", 340), at("q", 300), at("x", 250))
	s.clock.advance(50 * ms)
	assert.Equal(t, []string{"x_old", "q_old"}, s.shown())
	s.clock.advance(100 * ms)
	assert.Equal(t, []string{"x_old", "q_old", "x@250", "c@300", "q@300", "y@320", "z@340"}, s.shown())
}

func TestASourceWhoseClockRunsAheadDoesNotHurryTheOthers(t *testing.T) {
	s := several(t, "a", "b", "z")
	s.send(at("a", 1000), at("b", 1010), at("z", 900), at("z", 6000))
	s.clock.advance(100 * ms)
	s.send(at("a", 1100), at("b", 1120), at("z", 7000))
	s.clock.advance(50 * ms)
	assert.Equal(t, []string{"z@900", "a@1000", "b@1010", "z@6000"}, s.shown(), "its own lines go when they are due, behind those of the others")
	s.clock.advance(100 * ms)
	assert.Equal(t, []string{"z@900", "a@1000", "b@1010", "z@6000", "a@1100", "b@1120", "z@7000"}, s.shown())
}

func TestASourceThatLagsHoldsNobodyBack(t *testing.T) {
	s := several(t, "a", "b", "w")
	s.send(at("a", 5000), at("b", 5010), at("w", 3000))
	s.clock.advance(200 * ms)
	s.send(at("a", 5100))
	s.clock.advance(10 * ms)
	s.send(at("w", 3100))
	s.clock.advance(140 * ms)
	assert.Equal(t, []string{"w@3000", "a@5000", "b@5010", "w@3100", "a@5100"}, s.shown())
}

func TestPastTheMostThatMayWaitTheOldestGo(t *testing.T) {
	s := several(t, "a", "b")
	lines := make([]ln, 0, logengine.MaxHeld+2)
	for i := range cap(lines) {
		lines = append(lines, at([]string{"a", "b"}[i%2], int64(i)))
	}
	s.send(lines[:5000]...)
	s.send(lines[5000:logengine.MaxHeld]...)
	assert.Empty(t, s.shown())
	s.send(lines[logengine.MaxHeld:]...)
	assert.Equal(t, []string{"a@0", "b@1"}, s.shown())
}

func TestPastTheMostTextThatMayWaitTheOldestGo(t *testing.T) {
	s := several(t, "a", "b")
	long := strings.Repeat("x", logengine.MaxHeldText/16)
	for i := range int64(16) {
		s.send(named("a", i, long))
	}
	assert.Empty(t, s.shown())
	s.send(named("b", 100, "one more"))
	assert.Len(t, s.shown(), 1)
}

func TestTheEndLetsGoOfAllThatWaits(t *testing.T) {
	s := several(t, "a", "b")
	s.send(at("a", 300), at("b", 100), at("a", 400))
	s.log.End("completed")
	assert.Equal(t, []string{"b@100", "a@300", "a@400"}, s.shown())
	assert.Zero(t, s.clock.armed())
}

// A source that joins late.

// joining is a log that shows a line of a, to which b comes.
func joining(t *testing.T) *session {
	s := open(t)
	s.send(at("a", 1000))
	return s
}

func TestTheReplayOfASourceThatJoinsLateIsOneBlockBehindAMarker(t *testing.T) {
	s := joining(t)
	s.send(replayed("b", 100), replayed("b", 200))
	s.clock.advance(200 * ms)
	s.send(at("a", 1100))
	assert.Equal(t, []string{"a@1000"}, s.shown(), "it is collected while it comes")
	s.caughtUp("b")
	assert.Equal(t, []string{"a@1000", "[b joined, 2]", "b@100", "b@200"}, s.shown(), "it waits for no line that is held")
	s.clock.advance(logengine.HoldTime)
	assert.Equal(t, []string{"a@1000", "[b joined, 2]", "b@100", "b@200", "a@1100"}, s.shown())

	page, err := s.log.Read(1, 10, 1000)
	require.NoError(t, err)
	assert.Equal(t, []uint64{1, 2, 3, 4, 5}, numbers(page), "a marker has a number as a line does")
	assert.Zero(t, page.Lines[1].Time)
}

func TestTheReplayOfALateSourceEnds(t *testing.T) {
	for name, test := range map[string]struct {
		end  func(*session)
		want []string
	}{
		"with a line that is live": {func(s *session) { s.send(at("b", 1050)) }, nil},
		"with its stream":          {func(s *session) { s.report("b", signals.StateEnded) }, nil},
		"with the session":         {func(s *session) { s.log.End("closed") }, nil},
		"after 3 s":                {func(s *session) { s.clock.advance(logengine.LongestWait) }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := joining(t)
			s.send(replayed("b", 100))
			s.clock.advance(logengine.LongestWait - 1)
			require.Equal(t, []string{"a@1000"}, s.shown())
			test.end(s)
			assert.Equal(t, []string{"a@1000", "[b joined, 1]", "b@100"}, s.shown())
		})
	}
}

func TestALateSourceHasOneBlock(t *testing.T) {
	s := joining(t)
	s.send(replayed("b", 100))
	s.caughtUp("b")
	s.send(replayed("b", 1200))
	s.clock.advance(logengine.HoldTime)
	assert.Equal(t, []string{"a@1000", "[b joined, 1]", "b@100", "b@1200"}, s.shown())
}

func TestWhatALateSourceSaysBeforeItsReplayGoesAheadOfTheMarker(t *testing.T) {
	s := joining(t)
	s.send(named("b", 90, "its own word"), replayed("b", 100), replayed("b", 110))
	s.caughtUp("b")
	assert.Equal(t, []string{"a@1000", "its own word", "[b joined, 2]", "b@100", "b@110"}, s.shown())
}

func TestASourceThatWasThereFromTheStartHasNoMarker(t *testing.T) {
	s := several(t, "a", "b")
	s.send(replayed("a", 200), replayed("b", 100))
	s.caughtUp("a")
	s.caughtUp("b")
	assert.Equal(t, []string{"b@100", "a@200"}, s.shown())
}

// The first lines.

func TestTheFirstLinesWaitForEverySourceThatReplays(t *testing.T) {
	s := open(t)
	for _, id := range []string{"a", "b", "c"} {
		s.report(id, signals.StateConnecting)
	}
	s.report("d", signals.StateWaiting)
	s.send(replayed("a", 300))
	s.caughtUp("a")
	s.clock.advance(time.Second)
	s.send(replayed("b", 200))
	s.caughtUp("b")
	assert.Empty(t, s.shown(), "c has not said what it holds")
	s.send(at("b", 400))
	s.report("c", signals.StateFailed)
	assert.Equal(t, []string{"b@200", "a@300", "b@400"}, s.shown(), "all of it goes at once, due or not")
	s.send(at("a", 500))
	assert.Len(t, s.shown(), 3, "what comes later waits for its place as usual")
}

func TestTheStateSaysHowManyOfTheSourcesThatTheFirstLinesWaitForAreReady(t *testing.T) {
	s := open(t)
	s.report("a", signals.StateStreaming)
	assert.Zero(t, s.log.State().Opening, "the lines of one source wait for nothing")
	s.report("b", signals.StateStreaming)
	s.report("c", signals.StateConnecting)
	assert.Equal(t, logengine.Opening{Ready: 0, Of: 3}, s.log.State().Opening)
	s.caughtUp("a")
	s.report("c", signals.StateFailed)
	assert.Equal(t, logengine.Opening{Ready: 2, Of: 3}, s.log.State().Opening)
	s.caughtUp("b")
	assert.Zero(t, s.log.State().Opening)
}

func TestASourceThatIsOnlyKnownDelaysNoLine(t *testing.T) {
	s := open(t)
	s.report("a", signals.StateStreaming)
	s.report("b", signals.StateAvailable)
	s.send(at("a", 100))
	assert.Equal(t, []string{"a@100"}, s.shown())
	s.report("b", signals.StateStreaming)
	s.caughtUp("b")
	s.send(at("a", 200))
	assert.Equal(t, []string{"a@100"}, s.shown(), "a second source is followed from now on")
	s.clock.advance(logengine.HoldTime)
	assert.Equal(t, []string{"a@100", "a@200"}, s.shown())
}

func TestTheFirstLinesWaitNoLongerThan3s(t *testing.T) {
	s := open(t)
	s.report("a", signals.StateStreaming)
	s.report("b", signals.StateConnecting)
	s.clock.advance(time.Second)
	assert.Zero(t, s.clock.armed(), "nothing waits yet")
	s.send(replayed("a", 300))
	s.clock.advance(logengine.LongestWait - time.Second - 1)
	assert.Empty(t, s.shown())
	s.clock.advance(1)
	assert.Equal(t, []string{"a@300"}, s.shown())
	assert.Zero(t, s.clock.armed())
}

func TestTheFirstLinesWaitNoLongerThanThereIsRoom(t *testing.T) {
	s := open(t)
	s.report("a", signals.StateStreaming)
	s.report("b", signals.StateConnecting)
	lines := make([]ln, logengine.MaxHeld)
	for i := range lines {
		lines[i] = replayed("a", int64(i))
	}
	s.send(lines...)
	assert.Empty(t, s.shown())
	s.send(replayed("a", logengine.MaxHeld))
	assert.Len(t, s.shown(), logengine.MaxHeld+1)
}

func TestTheFirstLinesDoNotWaitForASourceWhoseFirstLineIsNew(t *testing.T) {
	s := open(t)
	s.report("a", signals.StateStreaming)
	s.report("b", signals.StateStreaming)
	s.send(at("a", 100), at("b", 90))
	s.clock.advance(logengine.HoldTime)
	assert.Equal(t, []string{"b@90", "a@100"}, s.shown())
}

// model says what goes at a time from the rules alone: a line goes when it is due, or when a line that is due has a key that is not before its own and is of a source whose
// clock does not run ahead. What goes, goes by key, and of one key the source that went last goes on.
type model struct {
	waits   []modelLine
	newest  map[string]int64
	lastKey int64
	last    string
	out     []string
}

type modelLine struct {
	ln

	key int64
	due time.Time
}

func (m *model) add(l ln, now time.Time) {
	before, known := m.newest[l.source]
	key := base + l.ms*1000
	switch {
	case l.noTime && known:
		key = before
	case l.noTime:
		key = m.lastKey
	case known:
		key = max(key, before)
	}
	m.newest[l.source], m.lastKey = key, key
	m.waits = append(m.waits, modelLine{ln: l, key: key, due: now.Add(logengine.HoldTime)})
}

func (m *model) release(now time.Time) {
	newest := map[string]int64{}
	for _, l := range m.waits {
		newest[l.source] = m.newest[l.source]
	}
	var all []int64
	for _, key := range newest {
		all = append(all, key)
	}
	slices.Sort(all)
	bound := int64(math.MinInt64)
	for _, l := range m.waits {
		if !l.due.After(now) && m.newest[l.source] <= all[len(all)/2]+150_000 {
			bound = max(bound, l.key)
		}
	}
	goes := func(l modelLine) bool { return l.key <= bound || !l.due.After(now) }
	going := slices.DeleteFunc(slices.Clone(m.waits), func(l modelLine) bool { return !goes(l) })
	m.waits = slices.DeleteFunc(m.waits, goes)
	slices.SortStableFunc(going, func(a, b modelLine) int { return int(a.key - b.key) })
	for len(going) > 0 {
		next := 0
		tie := slices.IndexFunc(going, func(l modelLine) bool { return l.key == going[0].key && l.source == m.last })
		if tie > 0 && !going[tie].noTime {
			next = tie
		}
		m.last = going[next].source
		m.out = append(m.out, going[next].text)
		going = slices.Delete(going, next, next+1)
	}
}

func TestTheOrderIsThatOfTheRulesWhateverTheSourcesWrite(t *testing.T) {
	for seed := range uint64(40) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			random := rand.New(rand.NewPCG(seed, 1))
			ids := make([]string, 2+random.IntN(6))
			offsets := make([]int64, len(ids))
			for i := range ids {
				ids[i] = fmt.Sprintf("s%d", i)
				// One clock in three is far off.
				offsets[i] = []int64{random.Int64N(200) - 100, random.Int64N(200) - 100, []int64{600_000, -3000}[random.IntN(2)]}[random.IntN(3)]
			}
			s := several(t, ids...)
			m := &model{newest: map[string]int64{}, out: []string{}}
			for frame := range 100 {
				lines := make([]ln, random.IntN(12))
				for i := range lines {
					from := random.IntN(len(ids))
					lines[i] = ln{
						source: ids[from], text: fmt.Sprintf("%s:%d.%d", ids[from], frame, i), noTime: random.IntN(10) == 0,
						ms: 10_000 + int64(frame)*16 + offsets[from] + random.Int64N(6)*8,
					}
					m.add(lines[i], s.clock.time())
				}
				m.release(s.clock.time())
				s.send(lines...)
				// The model is asked at each time at which the log can wake.
				for range 16 {
					s.clock.advance(ms)
					m.release(s.clock.time())
				}
				page, err := s.log.Read(0, 0, 0)
				require.NoError(t, err)
				require.Equal(t, len(m.out), int(page.Next)-1, "frame %d", frame)
			}
			assert.Equal(t, m.out, s.shown())
		})
	}
}
