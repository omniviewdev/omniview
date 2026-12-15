package links

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestAConnectionIsAskedOnceInAnIntervalWhoeverAsksAndTheRefusalSaysWhenToComeBack(t *testing.T) {
	throttle := NewThrottle(RefreshInterval)

	_, taken := throttle.Take("acme", "east", epoch())
	assert.True(t, taken, "the first request is taken")

	retry, taken := throttle.Take("acme", "east", epoch().Add(RefreshInterval-time.Nanosecond))
	assert.False(t, taken, "a request before the interval is over is refused")
	assert.Equal(t, epoch().Add(RefreshInterval), retry, "and told when it may come")
	retry, taken = throttle.Take("acme", "east", epoch().Add(time.Second))
	assert.False(t, taken)
	assert.Equal(t, epoch().Add(RefreshInterval), retry, "a request that is refused does not move the interval")

	_, taken = throttle.Take("acme", "west", epoch().Add(time.Second))
	assert.True(t, taken, "another connection has its own interval")
	_, taken = throttle.Take("other", "east", epoch().Add(time.Second))
	assert.True(t, taken, "and so has the same name of another plugin")

	_, taken = throttle.Take("acme", "east", epoch().Add(RefreshInterval))
	assert.True(t, taken, "the interval is over when its time has come")
	_, taken = throttle.Take("acme", "east", epoch().Add(RefreshInterval+time.Second))
	assert.False(t, taken, "and the request that was taken began another")
}

func TestAConnectionThatIsGoneIsAskedAsOneThatWasNeverAsked(t *testing.T) {
	throttle := NewThrottle(RefreshInterval)
	_, _ = throttle.Take("acme", "east", epoch())

	throttle.Forget("acme", "east")
	throttle.Forget("acme", "never")

	_, taken := throttle.Take("acme", "east", epoch().Add(time.Second))
	assert.True(t, taken)
}

func TestATypeIsStaleOnlyWhenItIsPolledAndNoListIsUnderWayAndTheLastEndedBeforeTheBound(t *testing.T) {
	listed := epoch()
	cases := []struct {
		name  string
		state TypeState
		now   time.Time
		stale bool
	}{
		{"fresh", TypeState{Polled: true, Phase: Indexed, ListedAt: listed}, listed.Add(MaxAge), false},
		{"past the bound", TypeState{Polled: true, Phase: Indexed, ListedAt: listed}, listed.Add(MaxAge + time.Nanosecond), true},
		{"never listed", TypeState{Polled: true, Phase: Cold}, listed, true},
		{"failed after a list", TypeState{Polled: true, Phase: Failed, ListedAt: listed}, listed.Add(time.Hour), true},
		{"listing", TypeState{Polled: true, Phase: Listing, ListedAt: listed}, listed.Add(time.Hour), false},
		{"listing for the first time", TypeState{Polled: true, Phase: Listing}, listed.Add(time.Hour), false},
		{"kept current by updates", TypeState{Polled: false, Phase: Indexed, ListedAt: listed}, listed.Add(24 * time.Hour), false},
		{"updates that never listed", TypeState{Polled: false, Phase: Cold}, listed, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.stale, Stale(c.state, c.now))
		})
	}
}

func TestThePhasesHaveNames(t *testing.T) {
	assert.Equal(t, "cold", Cold.String())
	assert.Equal(t, "listing", Listing.String())
	assert.Equal(t, "indexed", Indexed.String())
	assert.Equal(t, "failed", Failed.String())
	assert.Equal(t, "unknown", Phase(99).String())
}
