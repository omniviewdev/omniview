package resource

import (
	"time"
)

// The loop tries a clearing whose last look failed again on its own, after graphHistoryClearRetryFirst and then after twice as long each time it fails
// again, never after more than graphHistoryClearRetryMost: 15 s, 30 s, 1 min, 2 min, 4 min, then every 5 min. A lock or a slow disk goes away without a
// person pressing Retry, and a history that stays unusable is asked about only every few minutes. Retry is a look now and counts as one in a row all the
// same, so a clearing is one a person may stop after the same number of failed looks (graphHistoryClearStopAfter), whoever made the looks.
const (
	graphHistoryClearRetryFirst = 15 * time.Second
	graphHistoryClearRetryMost  = 5 * time.Minute
)

// clearRetryDelay is how long the loop waits before it tries a clearing again that has failed the given number of looks in a row.
func clearRetryDelay(failed int) time.Duration {
	delay := graphHistoryClearRetryFirst
	for range max(failed, 1) - 1 {
		delay *= 2
		if delay >= graphHistoryClearRetryMost {
			return graphHistoryClearRetryMost
		}
	}
	return delay
}

// clearRetryIn is how long the loop waits at most before it looks at the clearings again: the shortest wait of the clearings that are under way and whose
// last look failed, and zero when there is none.
func (d *GraphHistoryDetailsRecord) clearRetryIn() time.Duration {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.unlock()
	var least time.Duration
	for _, held := range d.clears {
		if held.State != GraphHistoryClearing || held.Failed == 0 {
			continue
		}
		if delay := clearRetryDelay(held.Failed); least == 0 || delay < least {
			least = delay
		}
	}
	return least
}
