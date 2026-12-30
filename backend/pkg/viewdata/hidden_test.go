package viewdata

import (
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// timerLedger is a clock that a test drives by hand: it keeps each timer that is armed until it is stopped or fired, so that a test can fire one that a later pause replaced.
type timerLedger struct {
	mu    sync.Mutex
	next  int
	live  map[int]func()
	armed int
}

func newTimerLedger() *timerLedger {
	return &timerLedger{mu: sync.Mutex{}, next: 0, live: make(map[int]func()), armed: 0}
}

func (l *timerLedger) after(_ time.Duration, call func()) func() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.next++
	id := l.next
	l.armed++
	l.live[id] = call
	return func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		_, pending := l.live[id]
		delete(l.live, id)
		return pending
	}
}

func (l *timerLedger) held() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.live)
}

// fireAll calls every timer that is held, as a clock does when their time has come, and keeps none of them.
func (l *timerLedger) fireAll() {
	l.mu.Lock()
	calls := make([]func(), 0, len(l.live))
	for id, call := range l.live {
		calls = append(calls, call)
		delete(l.live, id)
	}
	l.mu.Unlock()
	for _, call := range calls {
		call()
	}
}

func TestAPanelThatStaysHiddenForThePauseTellsItsViewToCloseOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var h Hidden
		var due atomic.Int32
		h.Hide(AfterFunc, func() { due.Add(1) })
		require.True(t, h.Armed())

		time.Sleep(HiddenPause - time.Nanosecond)
		synctest.Wait()
		require.Zero(t, due.Load(), "a panel that is hidden for less than the pause loses nothing")
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		require.Equal(t, int32(1), due.Load())
		require.False(t, h.Armed(), "a pause that ended holds no timer")

		time.Sleep(10 * HiddenPause)
		synctest.Wait()
		require.Equal(t, int32(1), due.Load(), "and the view is told once")
	})
}

func TestAPanelThatIsShownAgainInTimeIsNeverTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var h Hidden
		var due atomic.Int32
		h.Hide(AfterFunc, func() { due.Add(1) })
		time.Sleep(HiddenPause - time.Nanosecond)
		require.True(t, h.Show())
		require.False(t, h.Armed(), "the timer goes with the pause")

		time.Sleep(10 * HiddenPause)
		synctest.Wait()
		require.Zero(t, due.Load())
	})
}

func TestAPanelThatIsShownAfterThePauseEndedFindsItsViewClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var h Hidden
		var due atomic.Int32
		h.Hide(AfterFunc, func() { due.Add(1) })
		time.Sleep(HiddenPause)
		synctest.Wait()
		require.Equal(t, int32(1), due.Load())

		require.False(t, h.Show(), "the pause had ended: the reader is told that the view is gone, and never that its panel is shown on a view that closed")
		h.Hide(AfterFunc, func() { due.Add(1) })
		require.False(t, h.Armed(), "and a view that is closed arms no new pause")
		time.Sleep(10 * HiddenPause)
		synctest.Wait()
		require.Equal(t, int32(1), due.Load())
	})
}

func TestAPanelThatSaysItIsHiddenAgainDoesNotMoveThePauseOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var h Hidden
		var due atomic.Int32
		h.Hide(AfterFunc, func() { due.Add(1) })
		time.Sleep(3 * time.Second)
		h.Hide(AfterFunc, func() { due.Add(100) })
		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Equal(t, int32(1), due.Load(), "the pause runs from the first time the panel was hidden, and the first reader's call is the one made")
	})
}

func TestAPauseThatAPanelShownAndHiddenAgainReplacedIsNotTheOneThatRuns(t *testing.T) {
	ledger := newTimerLedger()
	var h Hidden
	var due atomic.Int32
	h.Hide(ledger.after, func() { due.Add(1) })
	stale := func() func() {
		ledger.mu.Lock()
		defer ledger.mu.Unlock()
		for _, call := range ledger.live {
			return call
		}
		return nil
	}()
	require.NotNil(t, stale)
	h.Show()
	h.Hide(ledger.after, func() { due.Add(10) })

	stale()
	require.Zero(t, due.Load(), "a timer that ended after its pause was cancelled finds the panel hidden again, and is still not the pause that runs")
	ledger.fireAll()
	require.Equal(t, int32(10), due.Load())
	require.False(t, h.Show(), "the pause that ran has ended")
}

func TestAViewThatIsOverHoldsNoTimerAndArmsNoneAgain(t *testing.T) {
	ledger := newTimerLedger()
	var h Hidden
	var due atomic.Int32
	h.Hide(ledger.after, func() { due.Add(1) })
	require.Equal(t, 1, ledger.held())

	h.Stop()
	require.Zero(t, ledger.held(), "the timer stops with its view")
	h.Hide(ledger.after, func() { due.Add(1) })
	require.Zero(t, ledger.held(), "and a view that is over arms none")
	require.Zero(t, due.Load())
}

func TestAPanelThatIsShownHoldsNoTimerHoweverManyThereAre(t *testing.T) {
	ledger := newTimerLedger()
	panels := make([]*Hidden, 1000)
	for i := range panels {
		panels[i] = new(Hidden)
	}
	for _, panel := range panels {
		panel.Show()
	}
	require.Zero(t, ledger.armed, "a panel that says it is shown arms nothing")
	require.Zero(t, ledger.held())

	panels[7].Hide(ledger.after, func() {})
	require.Equal(t, 1, ledger.held(), "only the panel that is hidden holds one")
	require.True(t, panels[7].Show())
	require.Zero(t, ledger.held())
}
