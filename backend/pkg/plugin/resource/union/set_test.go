package union

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// rig is a host whose connections say what a test has them say.
type rig struct {
	*Set
	mu     sync.Mutex
	stands map[string]Standing
	// opens is what an open of a connection does, once it has a place. The one of a connection that has none gives one row.
	opens   map[string]func(context.Context, Watch) error
	opened  map[string]int
	open    map[string]Watch
	now, at int // connections that are being opened, and the most at once
}

type rigReader struct {
	*rig
	connection string
}

func (r rigReader) Opened() viewdata.Opened { return viewdata.Opened{ViewID: "view-" + r.connection} }
func (r rigReader) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.open, r.connection)
}

func (r *rig) Standing(connection string) Standing {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stands[connection]
}

var errDenied = errors.New("denied")

func (r *rig) Failure(err error) Progress {
	if errors.Is(err, errDenied) {
		return Progress{State: viewdata.UnionDenied}
	}
	return Progress{State: viewdata.UnionFailed, Code: "PROVIDER_ERROR"}
}

func gives(rows int) func(context.Context, Watch) error {
	return func(_ context.Context, w Watch) error {
		w.Tell(Progress{State: viewdata.UnionReading, Answered: true})
		if w.Admit(rows) {
			w.Tell(Progress{State: viewdata.UnionReady, Answered: true, Rows: rows, Complete: true})
		}
		return nil
	}
}

func hangs(ctx context.Context, _ Watch) error {
	<-ctx.Done()
	return ctx.Err()
}

func (r *rig) Open(ctx context.Context, connection string, w Watch) (Reader, error) {
	r.mu.Lock()
	r.opened[connection]++
	r.now++
	r.at = max(r.at, r.now)
	does := r.opens[connection]
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.now--
	}()
	if does == nil {
		does = gives(1)
	}
	r.mu.Lock()
	r.open[connection] = w
	r.mu.Unlock()
	if err := does(ctx, w); err != nil {
		rigReader{r, connection}.Close()
		return nil, err
	}
	return rigReader{r, connection}, nil
}

func newRig(t *testing.T, maxRows int) *rig {
	t.Helper()
	r := &rig{stands: map[string]Standing{}, opens: map[string]func(context.Context, Watch) error{}, opened: map[string]int{}, open: map[string]Watch{}}
	r.Set = New(r, NewOpens(), maxRows, func() {})
	t.Cleanup(r.Close)
	return r
}

func (r *rig) reads(connections ...string) {
	members := make([]Member, len(connections))
	for i, connection := range connections {
		members[i] = Member{connection, connection}
	}
	r.Read(members, nil, false)
	synctest.Wait()
}

func (r *rig) set(connection string, stand Standing) {
	r.mu.Lock()
	r.stands[connection] = stand
	r.mu.Unlock()
	r.Look()
	synctest.Wait()
}

func (r *rig) does(connection string, does func(context.Context, Watch) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opens[connection] = does
}

func (r *rig) watch(connection string) Watch {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.open[connection]
}

func (r *rig) held() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Sorted(maps.Keys(r.open))
}

func (r *rig) count(connection string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.opened[connection]
}

// says is how the connections stand, in one line. A view that is named is "+".
func (r *rig) says() string {
	var out []string
	for _, m := range r.Members() {
		text := m.Connection + ":" + string(m.State)
		if m.View != nil {
			text += "+" + strconv.Itoa(m.Rows)
		}
		out = append(out, text)
	}
	return strings.Join(out, " ")
}

func TestAMemberThatJoinsOrLeavesDoesNotTouchTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		r.reads("a", "b")
		assert.Equal(t, "a:ready+1 b:ready+1", r.says())
		r.reads("a", "b", "c")
		assert.Equal(t, "a:ready+1 b:ready+1 c:ready+1", r.says())
		r.reads("c", "a")
		assert.Equal(t, "c:ready+1 a:ready+1", r.says())
		assert.Equal(t, []string{"a", "c"}, r.held(), "the reader of the one that left is closed")
		assert.Equal(t, map[string]int{"a": 1, "b": 1, "c": 1}, r.opened)
		r.Close()
		assert.Empty(t, r.held(), "and the others with the list")
	})
}

func TestNothingIsConnectedAndEachReasonIsSaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		r.stands["off"] = Standing{State: viewdata.UnionNotConnected}
		r.stands["sso"] = Standing{State: viewdata.UnionNeedsSignIn}
		r.does("no", func(context.Context, Watch) error { return errDenied })
		r.reads("a", "off", "sso", "no")
		assert.Equal(t, "a:ready+1 off:notConnected sso:needsSignIn no:denied", r.says())
		r.Read([]Member{{"a", ""}, {"off", ""}, {"sso", ""}, {"no", ""}}, nil, true)
		synctest.Wait()
		assert.Zero(t, r.count("off")+r.count("sso"), "also when a person asks again")
		assert.Equal(t, 2, r.count("no"))
		assert.Equal(t, 1, r.count("a"), "one that gives rows is left alone")
		r.set("off", Standing{})
		assert.Contains(t, r.says(), "off:ready+1", "somebody connected it")
	})
}

func TestOneThatStopsAnsweringKeepsItsRowsAndOneThatIsLostDoesNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		r.reads("a", "b")
		since := time.Now()
		r.set("a", Standing{State: viewdata.UnionStale, Since: since})
		assert.Equal(t, "a:stale+1 b:ready+1", r.says())
		assert.Equal(t, since, r.Members()[0].Since)
		r.set("a", Standing{})
		assert.Equal(t, 1, r.count("a"))
		for _, state := range []viewdata.UnionState{viewdata.UnionNotConnected, viewdata.UnionMoved, viewdata.UnionRemoved, viewdata.UnionAccessLost, viewdata.UnionPluginOff} {
			r.set("a", Standing{State: state})
			assert.Equal(t, "a:"+string(state)+" b:ready+1", r.says())
			assert.Equal(t, []string{"b"}, r.held())
			r.set("a", Standing{})
			assert.Equal(t, "a:ready+1 b:ready+1", r.says())
		}
		r.watch("a").Tell(Progress{State: viewdata.UnionDenied, Code: "FORBIDDEN"})
		synctest.Wait()
		assert.Equal(t, "a:accessLost b:ready+1", r.says())
		assert.Equal(t, 1, r.count("b"))
	})
}

func TestEightAreOpenedAtATimeAndOneThatHangsGivesItsPlaceBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		var all []string
		for i := range 12 {
			name := fmt.Sprintf("h%02d", i)
			all = append(all, name)
			r.does(name, hangs)
		}
		r.reads(append(all, "z")...)
		assert.Equal(t, MaxOpens, r.at)
		assert.Equal(t, "h00:reading h01:reading h02:reading h03:reading h04:reading h05:reading h06:reading h07:reading h08:waiting h09:waiting h10:waiting h11:waiting z:waiting", strings.ReplaceAll(r.says(), "+0", ""), "in the order of the list")
		time.Sleep(AnswerLimit)
		synctest.Wait()
		assert.Contains(t, r.says(), "h00:noAnswer")
		assert.Contains(t, r.says(), "z:ready+1")
		assert.Equal(t, MaxOpens, r.at)
		r.does("h00", nil)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		assert.Contains(t, r.says(), "h00:ready+1", "it is tried again by itself")
	})
}

// An open that does not end with its context is not made a second time beside the first.
func TestAPluginThatIgnoresTheEndOfAnOpenIsAskedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		release := make(chan struct{})
		r.does("a", func(_ context.Context, w Watch) error {
			<-release
			return gives(1)(t.Context(), w)
		})
		r.reads("a")
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		assert.Equal(t, "a:noAnswer", r.says())
		assert.Equal(t, 1, r.count("a"))
		close(release)
		synctest.Wait()
		assert.Equal(t, "a:ready+1", r.says())
		assert.Equal(t, 2, r.count("a"), "what the first one brought at last is nobody's")
	})
}

func TestALargeListThatGoesOnAnsweringHasMoreTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		r.does("a", func(_ context.Context, w Watch) error {
			w.Tell(Progress{State: viewdata.UnionReading, Answered: true})
			return nil
		})
		r.reads("a")
		time.Sleep(AnswerLimit + time.Second)
		synctest.Wait()
		assert.Equal(t, "a:reading+0", r.says())
		time.Sleep(ListLimit - AnswerLimit)
		synctest.Wait()
		assert.Equal(t, "a:noAnswer", r.says())
	})
}

// A cluster that starts again refuses each read until it has read its own rules.
func TestARefusalRightAfterASilenceIsTriedAgain(t *testing.T) {
	denied := Progress{State: viewdata.UnionDenied, Code: "FORBIDDEN"}
	for name, silence := range map[string]func(r *rig){
		"by its checks":    func(r *rig) { r.set("a", Standing{State: viewdata.UnionStale, Since: time.Now()}) },
		"by what it reads": func(r *rig) { r.watch("a").Tell(Progress{State: viewdata.UnionReady, Rows: 1, Since: time.Now()}) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t, 100)
				r.reads("a")
				silence(r)
				time.Sleep(time.Hour)
				r.does("a", func(context.Context, Watch) error { return errDenied })
				r.watch("a").Tell(denied)
				synctest.Wait()
				r.set("a", Standing{})
				assert.Empty(t, r.held(), "its rows go all the same")
				time.Sleep(2 * retryFirst)
				r.does("a", nil)
				time.Sleep(4 * retryFirst)
				synctest.Wait()
				assert.Equal(t, "a:ready+1", r.says())

				r.does("a", func(context.Context, Watch) error { return errDenied })
				time.Sleep(time.Hour)
				r.watch("a").Tell(denied)
				synctest.Wait()
				opened := r.count("a")
				time.Sleep(time.Hour)
				synctest.Wait()
				assert.Equal(t, "a:accessLost", r.says())
				assert.Equal(t, opened, r.count("a"), "any other refusal stands")
			})
		})
	}
}

func TestARefusalThatLastsAfterASilenceStands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		r.reads("a")
		r.set("a", Standing{State: viewdata.UnionStale, Since: time.Now()})
		r.does("a", func(context.Context, Watch) error { return errDenied })
		r.set("a", Standing{})
		r.watch("a").Tell(Progress{State: viewdata.UnionDenied, Code: "FORBIDDEN"})
		time.Sleep(time.Hour)
		synctest.Wait()
		opened := r.count("a")
		assert.Less(t, opened, 8)
		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Equal(t, "a:denied", r.says())
		assert.Equal(t, opened, r.count("a"))
	})
}

func TestTheLastOnesThatWereChosenGiveWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		r.does("a", gives(40))
		r.does("b", gives(40))
		r.does("c", gives(10))
		r.does("huge", gives(101))
		r.reads("huge", "a", "b", "c")
		assert.Equal(t, "huge:tooLarge a:ready+40 b:ready+40 c:ready+10", r.says(), "one that has no room alone takes nobody's")
		r.watch("a").Tell(Progress{State: viewdata.UnionReady, Rows: 55, Complete: true})
		synctest.Wait()
		assert.Equal(t, "huge:tooLarge a:ready+55 b:ready+40 c:tooLarge", r.says())
		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Equal(t, 1, r.count("c"), "it is not tried in a circle")
		r.watch("a").Tell(Progress{State: viewdata.UnionReady, Rows: 20, Complete: true})
		synctest.Wait()
		assert.Equal(t, "huge:tooLarge a:ready+20 b:ready+40 c:ready+10", r.says(), "it comes back once there is room")
		r.reads("a", "c")
		assert.Equal(t, "a:ready+20 c:ready+10", r.says())
	})
}

func TestAListThatIsTooLargeForCertainIsNotReadToItsEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		loads := func(rows int) func(context.Context, Watch) error {
			return func(ctx context.Context, w Watch) error {
				w.Tell(Progress{State: viewdata.UnionReading, Answered: true, Rows: rows})
				<-ctx.Done()
				return ctx.Err()
			}
		}
		r.does("a", gives(60))
		r.does("b", loads(41))
		r.does("alone", loads(101))
		r.does("few", loads(1))
		r.reads("a", "b", "alone")
		assert.Equal(t, "a:ready+60 b:tooLarge alone:tooLarge", r.says())
		r.reads("a", "few")
		assert.Equal(t, "a:ready+60 few:reading", r.says())
	})
}

func TestWhatAnEarlierAttemptSaysIsNotHeard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		r.reads("a")
		old := r.watch("a")
		r.set("a", Standing{State: viewdata.UnionNotConnected})
		old.Tell(Progress{State: viewdata.UnionReady, Rows: 9})
		assert.False(t, old.Admit(3))
		require.Equal(t, "a:notConnected", r.says())
		r.set("a", Standing{})
		old.Ended()
		synctest.Wait()
		assert.Equal(t, "a:ready+1", r.says())
		assert.Equal(t, 2, r.count("a"))
	})
}

func TestOneThatWasOneTooManyIsTriedWhenThereIsRoom(t *testing.T) {
	for name, fails := range map[string]error{"refused": errDenied, "waits for the next try": errors.New("no")} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t, 100)
				r.does("b", func(context.Context, Watch) error { return fails })
				r.reads("a", "b")
				require.Equal(t, 1, r.count("b"))
				a, b := Member{Connection: "a"}, Member{Connection: "b"}
				r.Read([]Member{a}, []Member{b}, false)
				synctest.Wait()
				assert.Equal(t, "a:ready+1 b:overCount", r.says())
				time.Sleep(time.Hour)
				synctest.Wait()
				assert.Equal(t, 1, r.count("b"), "one that is too many is not tried")
				r.does("b", gives(2))
				r.Read([]Member{a, b}, nil, false)
				synctest.Wait()
				assert.Equal(t, "a:ready+1 b:ready+2", r.says())
			})
		})
	}
}

// The race detector is what this test asks.
func TestANameThatChangesWhileTheConnectionsAreAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 100)
		r.does("a", func(context.Context, Watch) error { return errDenied })
		for i := range 50 {
			r.Read([]Member{{Connection: "a", Name: strconv.Itoa(i)}}, nil, true)
		}
		synctest.Wait()
		assert.Equal(t, "49", r.Members()[0].Name)
	})
}
