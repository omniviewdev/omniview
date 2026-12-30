package problems

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
)

// The last that was seen of it is that it was open.
func TestAnEntryOfOneThatOpenedAgainDoesNotComeBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.Publish(checks, []Record{record("a")}, nil)
		r.Publish(checks, nil, nil)
		cool()
		r.Publish(checks, []Record{record("a")}, nil)
		r.Publish(checks, nil, []string{"a"})
		assert.Empty(t, resolved(r))
		r.Publish(checks, []Record{record("a")}, nil)
		r.Publish(checks, nil, nil)
		cool()
		assert.Equal(t, 2, resolved(r)[0].Times)
	})
}

func TestASleepThatIsSaidAfterItsWakeEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		found(r, Watched)
		r.Woke()
		r.Slept()
		time.Sleep(2 * time.Minute)
		found(r, Watched)
		r.Publish(alerting, []Record{record("a")}, nil)
		r.Publish(alerting, nil, nil)
		cool()
		assert.Equal(t, []string{"a"}, resolvedKeys(r))
	})
}

func TestTheRoomOfHeldClearsIsSharedAmongOwners(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := registry(t, nil)
		r.past = 4
		r.Slept()
		noisy := Source{Name: "alerts", Plugin: "noisy"}
		for _, key := range []string{"1", "2", "3", "4", "5"} {
			r.Publish(noisy, []Record{record(key)}, nil)
			r.Publish(noisy, nil, nil)
			cool()
		}
		quiet := Source{Name: "alerts", Plugin: "quiet"}
		r.Publish(quiet, []Record{record("q")}, nil)
		r.Publish(quiet, nil, nil)
		cool()
		r.Woke()
		assert.Contains(t, resolvedKeys(r), "q")
		assert.Len(t, resolved(r), 4)
	})
}
