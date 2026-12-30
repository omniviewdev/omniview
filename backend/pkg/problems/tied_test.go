package problems

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestATiedSnoozeEndsAtItsTimeToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, &database{})
		r.Publish(checks, []Record{record("a")}, nil)
		seen, ok := r.Seen(checks, "a")
		require.True(t, ok)
		require.NoError(t, r.SnoozeSeen(seen, time.Now().Add(time.Hour), true))

		time.Sleep(2 * time.Hour)
		synctest.Wait()

		assert.Equal(t, StateOpen, r.Snapshot().Records[0].State)
	})
}

func TestASnoozeTiedToWhatWasSaidStaysTiedAfterARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		first := registry(t, db)
		first.Publish(checks, []Record{record("a")}, nil)
		seen, ok := first.Seen(checks, "a")
		require.True(t, ok)
		require.NoError(t, first.SnoozeSeen(seen, time.Now().Add(time.Hour), true))
		first.Close()

		second := registry(t, db)
		second.Publish(checks, []Record{record("a")}, nil)
		assert.Equal(t, StateSnoozed, second.Snapshot().Records[0].State)
		changed := record("a")
		changed.Title = "another sentence"
		second.Publish(checks, []Record{changed}, nil)

		assert.Equal(t, StateOpen, second.Snapshot().Records[0].State)
	})
}
