package resource

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// toldHistory notes in the emitter's own record what the history is told, so that a test reads one order.
type toldHistory struct{ emitter EventEmitter }

func (h toldHistory) connectionsListed(pluginID string) { h.emitter.Emit("history", pluginID) }
func (toldHistory) hostChangedFor(string)               {}

// Of two lists that are told at once, the windows get the older one first and the newer one last, and the history records each before the
// next is told.
func TestTheListsOfAPluginAreToldInTheirOrder(t *testing.T) {
	emitter := newRecordingEmitter()
	gate := &gatedEmitter{recordingEmitter: emitter, hold: "/connection/sync", entered: make(chan struct{}), release: make(chan struct{}), once: sync.Once{}}
	letGo := sync.OnceFunc(func() { close(gate.release) })
	t.Cleanup(letGo)
	book := &newJoinedController().connectionBook
	book.emitter = gate
	book.history = func() connectionHistory { return toldHistory{emitter} }
	write := func(connections ...types.Connection) chan struct{} {
		book.connsMu.Lock()
		book.connections["p"] = connections
		book.connsMu.Unlock()
		told := make(chan struct{})
		go func() {
			defer close(told)
			book.emitConnectionSync("p")
		}()
		return told
	}

	first := write(types.Connection{ID: "a", Name: "A"})
	<-gate.entered
	second := write(types.Connection{ID: "a", Name: "A"}, types.Connection{ID: "b", Name: "B"})
	select {
	case <-second:
		t.Error("the newer list was told while the older one was on its way")
	case <-time.After(50 * time.Millisecond):
	}
	letGo()
	<-first
	<-second

	told := emitter.Events()
	keys := make([]string, len(told))
	for i, event := range told {
		keys[i] = event.Key
	}
	require.Equal(t, []string{"p/connection/sync", "history", "p/connection/sync", "history"}, keys)
	older, ok := told[0].Data[0].([]types.Connection)
	require.True(t, ok)
	newer, ok := told[2].Data[0].([]types.Connection)
	require.True(t, ok)
	require.Len(t, older, 1)
	require.Len(t, newer, 2)
}

// standing is what the host knows of the connections beside the one that a test starts or stops: b failed and is paused, c is watched, and so
// is one that the plugin does not list. It shows whether an entry is still there, not whether it changed.
func standing(ctrl *controller) []any {
	ctrl.connsMu.RLock()
	defer ctrl.connsMu.RUnlock()
	return []any{
		ctrl.startFailures[failurePlugin]["b"], ctrl.startPauses[healthKey{failurePlugin, "b"}],
		ctrl.healthEntryOf(failurePlugin, "c"), ctrl.healthEntryOf(failurePlugin, "unlisted"),
	}
}

func newStandingHarness(t *testing.T) *failureHarness {
	t.Helper()
	h := newFailureHarness(t, listedConnection("a", "A", "old"), listedConnection("b", "B", "b"), listedConnection("c", "C", "c"))
	h.ctrl.health.after = func(time.Duration, func()) func() { return func() {} }
	h.ctrl.keepStartFailure(failurePlugin, "b", loginRefusal())
	h.ctrl.healthTrack(failurePlugin, "c")
	h.ctrl.healthTrack(failurePlugin, "unlisted")
	for _, known := range standing(h.ctrl) {
		require.NotZero(t, known)
	}
	return h
}

// A start or a stop that is answered writes the row of its own connection. It takes no row away, so what is known of the others stays, also of
// one that is watched and not listed: a loss of it is still told.
func TestTheAnswerOfAStartOrAStopKeepsWhatIsKnownOfTheOthers(t *testing.T) {
	t.Run("start", func(t *testing.T) {
		h := newStandingHarness(t)
		before := standing(h.ctrl)
		h.setStart(func(context.Context, string) (types.ConnectionStatus, error) {
			answered := listedConnection("a", "A", "new")
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &answered}, nil
		})
		require.NoError(t, h.startErr("a"))
		listed := h.ctrl.getConnections(failurePlugin)
		require.Len(t, listed, 3)
		require.Equal(t, "new", listed[0].Data["endpoint"])
		require.Equal(t, before, standing(h.ctrl))
	})
	t.Run("stop", func(t *testing.T) {
		h := newStandingHarness(t)
		h.ctrl.keepStartFailure(failurePlugin, "a", loginRefusal())
		h.ctrl.healthTrack(failurePlugin, "a")
		before := standing(h.ctrl)
		require.NoError(t, h.stopErr("a"))
		require.Len(t, h.ctrl.getConnections(failurePlugin), 3)
		require.Nil(t, h.ctrl.lastStartFailure(failurePlugin, "a"))
		require.Nil(t, h.ctrl.healthEntryOf(failurePlugin, "a"))
		require.Equal(t, before, standing(h.ctrl))
	})
}

// The row that a stop writes when its plugin has ended meanwhile is dropped by the next read of the states, and said once. The empty list that
// the plugin's init makes stays, and its next start knows no failure of the row.
func TestTheRowOfAStopThatIsAnsweredAfterItsPluginEndedIsDropped(t *testing.T) {
	h := newFailureHarness(t, listedConnection("a", "A", "a"))
	sink, logger := recordingLogger()
	logTo(h.ctrl, logger)
	stopping, answer := make(chan struct{}), make(chan struct{})
	h.base.StopConnectionFunc = func(context.Context, string) (types.Connection, error) {
		close(stopping)
		<-answer
		return h.connection("a"), nil
	}
	stopped := make(chan error, 1)
	go func() { stopped <- h.stopErr("a") }()
	<-stopping
	require.NoError(t, h.ctrl.OnPluginStop(failurePlugin, config.PluginMeta{}))
	close(answer)
	require.NoError(t, <-stopped)
	require.Len(t, h.ctrl.getConnections(failurePlugin), 1, "the answer wrote the row")

	h.states()
	h.states()
	require.Empty(t, h.ctrl.getConnections(failurePlugin))
	said := 0
	for _, record := range sink.Records() {
		if record.Message == "a connection of a plugin that no longer runs was still listed" {
			said++
		}
	}
	require.Equal(t, 1, said)

	h.ctrl.OnPluginInit(failurePlugin, config.PluginMeta{})
	_, err := h.ctrl.collectConnectionStates(testInvocationContext(), failurePlugin, false)
	require.NoError(t, err)
	h.ctrl.connsMu.RLock()
	empty, made := h.ctrl.connections[failurePlugin]
	h.ctrl.connsMu.RUnlock()
	require.True(t, made)
	require.Empty(t, empty)
	h.register()
	h.load()
	requireNoStartFailures(t, h.ctrl, "after the next start")
}

// What the book keeps is written and read under connsMu, also by the methods that no test calls beside a writer.
func TestTheBookWaitsForItsLock(t *testing.T) {
	book := &newJoinedController().connectionBook
	book.beginList("p")
	for name, tried := range map[string]struct {
		lock, unlock func()
		call         func()
	}{
		"keepRefusal waits for a reader": {
			book.connsMu.RLock, book.connsMu.RUnlock, func() { book.keepRefusal("p", "a", loginRefusal()) },
		},
		"connectionListed waits for a writer": {
			book.connsMu.Lock, book.connsMu.Unlock, func() { book.connectionListed("p", "a") },
		},
	} {
		t.Run(name, func(t *testing.T) {
			tried.lock()
			done := make(chan struct{})
			go func() {
				defer close(done)
				tried.call()
			}()
			select {
			case <-done:
				t.Error("it did not wait")
			case <-time.After(50 * time.Millisecond):
			}
			tried.unlock()
			<-done
		})
	}
}

// A list that is replaced, and one that gets rows back, drop what is known of a connection that is no longer listed, and give a connection that
// is listed again the refusal that was kept of it.
func TestAWrittenListAgreesWithWhatIsKnownOfItsRows(t *testing.T) {
	a, back, gone := types.Connection{ID: "a"}, types.Connection{ID: "back"}, healthKey{"p", "gone"}
	for name, write := range map[string]func(book *connectionBook){
		"setList": func(book *connectionBook) { book.setList("p", nil, []types.Connection{a, back}) },
		"putBackRows": func(book *connectionBook) {
			require.True(t, book.putBackRows("p", []types.Connection{a, back, {ID: "gone"}}, []types.Connection{a, back}))
		},
	} {
		t.Run(name, func(t *testing.T) {
			book := &newJoinedController().connectionBook
			book.connections["p"] = []types.Connection{a}
			book.startFailures = map[string]map[string]*apperror.AppError{"p": {"gone": loginRefusal()}}
			book.startPauses = map[healthKey]startPause{gone: {wait: time.Minute, until: time.Now()}}
			book.health.entries = map[healthKey]*healthEntry{gone: {}}
			refusal := loginRefusal()
			book.keepRefusal("p", "back", refusal)

			write(book)

			require.Equal(t, []types.Connection{a, back}, book.getConnections("p"))
			require.Same(t, refusal, book.lastStartFailure("p", "back"))
			require.Nil(t, book.lastStartFailure("p", "gone"))
			require.NotContains(t, book.startPauses, gone)
			require.Nil(t, book.healthEntryOf("p", "gone"))
		})
	}
}

// A method that drops a row keeps why only a person starts the connection, by what is known in that moment. A change of a profile keeps nothing.
func TestARowThatIsDroppedLeavesWhyOnlyAPersonStartsIt(t *testing.T) {
	a := types.Connection{ID: "a"}
	for name, tried := range map[string]struct {
		drop  func(book *connectionBook)
		keeps bool
	}{
		"beginList":           {func(book *connectionBook) { book.beginList("p") }, true},
		"endList":             {func(book *connectionBook) { book.endList("p") }, true},
		"emptyFailedList":     {func(book *connectionBook) { book.emptyFailedList("p") }, true},
		"a list that is read": {func(book *connectionBook) { defer book.readList("p")(); book.setList("p", nil, nil) }, true},
		"a route that is retired as the list is read": {
			func(book *connectionBook) { defer book.readList("p")(); book.removeRetiredConnection("p", "a") }, true,
		},
		"a profile that is changed":    {func(book *connectionBook) { book.readList("p")(); book.setList("p", nil, nil) }, false},
		"a connection that is removed": {func(book *connectionBook) { book.removeRetiredConnection("p", "a") }, false},
	} {
		for found, refuse := range map[string]func(book *connectionBook){
			"by a start": func(book *connectionBook) {
				book.startFailures = map[string]map[string]*apperror.AppError{"p": {"a": loginRefusal()}}
			},
			"by a check": func(book *connectionBook) {
				book.health.entries = map[healthKey]*healthEntry{{"p", "a"}: {refusals: 1}}
			},
		} {
			t.Run(name+", refused "+found, func(t *testing.T) {
				book := &newJoinedController().connectionBook
				book.connections["p"] = []types.Connection{a}
				refuse(book)
				tried.drop(book)
				require.Equal(t, tried.keeps, book.LoginRefused("p", "a") != nil)
			})
		}
	}
}
