package resource

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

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
