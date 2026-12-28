package sources_test

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devtools"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/sources"
)

// cooled waits until whatever cools down has left.
func cooled() {
	time.Sleep(time.Hour)
	synctest.Wait()
}

func howMany(r *problems.Registry) int {
	entries, _ := r.Resolved(time.Time{})
	return len(entries)
}

func TestAConnectionHasResolvedOnlyOnceItWasSeenConnected(t *testing.T) {
	for name, test := range map[string]struct {
		then     []string
		resolved int
	}{
		"connected":              {[]string{"CONNECTED"}, 1},
		"pending for good":       {[]string{"PENDING"}, 0},
		"pending then connected": {[]string{"PENDING", "CONNECTED"}, 1},
		"connected then pending": {[]string{"CONNECTED", "PENDING"}, 1},
		"stopped":                {[]string{"DISCONNECTED"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := list(t)
				host := hostOf(map[string][]resource.ConnectionState{"p": {connection("c1", "FAILED")}})
				source := connections(t, r, host, nil)
				require.Len(t, r.Snapshot().Records, 1)
				for _, next := range test.then {
					host.set(func() { host.value["p"] = []resource.ConnectionState{connection("c1", next)} })
					source.Changed()
					settle()
				}
				cooled()
				assert.Empty(t, r.Snapshot().Records)
				assert.Equal(t, test.resolved, howMany(r))
			})
		})
	}
}

func TestAProblemOfALinkedPluginHasResolvedOnlyOnceThePluginIsReady(t *testing.T) {
	broken := []devserver.Problem{{Message: "undefined: x", Source: "go-build"}}
	for name, test := range map[string]struct {
		then     []devtools.Phase
		resolved int
	}{
		"ready":                        {[]devtools.Phase{devtools.PhaseReady}, 1},
		"restarting":                   {[]devtools.Phase{devtools.PhaseStarting}, 0},
		"failed to start again":        {[]devtools.Phase{devtools.PhaseFailed}, 0},
		"building for good":            {[]devtools.Phase{devtools.PhaseBuilding}, 0},
		"building, then ready in time": {[]devtools.Phase{devtools.PhaseBuilding, devtools.PhaseReady}, 1},
		"stopped":                      {[]devtools.Phase{devtools.PhaseStopped}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := list(t)
				plugin := devtools.Plugin{ID: "p", Name: "P", Phase: devtools.PhaseFailed, Problems: broken}
				source := linked(t, r, func() []devtools.Plugin { return []devtools.Plugin{plugin} })
				require.Len(t, r.Snapshot().Records, 1)
				for _, phase := range test.then {
					plugin.Phase, plugin.Problems = phase, nil
					source.Changed()
					settle()
				}
				cooled()
				assert.Empty(t, r.Snapshot().Records)
				assert.Equal(t, test.resolved, howMany(r))
			})
		})
	}
}

func TestTheStatesThatWereReadSayWhatIsWatched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := list(t)
		host := hostOf(map[string][]resource.ConnectionState{"p": {connection("up", "CONNECTED"), connection("down", "FAILED")}})
		source := connections(t, r, host, nil)
		why := func(id string) problems.Why {
			gaps := r.Gaps(time.Time{})[problems.Connection{Plugin: "p", ID: id}]
			require.NotEmpty(t, gaps)
			if last := gaps[len(gaps)-1]; last.To.IsZero() {
				return last.Why
			}
			return problems.Watched
		}
		assert.Equal(t, problems.Watched, why("up"))
		assert.Equal(t, problems.NotStarted, why("down"))
		time.Sleep(time.Hour)
		host.set(func() { host.fails["p"] = true })
		source.Changed()
		settle()
		assert.Equal(t, problems.NotReadable, why("up"))
		host.set(func() { host.fails["p"] = false; host.value = map[string][]resource.ConnectionState{} })
		source.Changed()
		settle()
		assert.Equal(t, problems.NotReadable, why("up"), "one gap, as it began")
	})
}

func TestAViteProblemIsNeverProvedResolved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := list(t)
		plugin := devtools.Plugin{ID: "p", Name: "P", Phase: devtools.PhaseReady, Problems: []devserver.Problem{{Message: "broken", Source: "vite"}}}
		source := linked(t, r, func() []devtools.Plugin { return []devtools.Plugin{plugin} })
		plugin.Problems = nil
		source.Changed()
		settle()
		source.Changed()
		settle()
		cooled()
		assert.Empty(t, r.Snapshot().Records)
		assert.Zero(t, howMany(r))
	})
}

func TestAConnectionThatComesBackAfterItsCooldownHasResolved(t *testing.T) {
	for name, test := range map[string]struct {
		last     string
		resolved int
	}{"connected": {"CONNECTED", 1}, "stopped, then connected": {"DISCONNECTED", 0}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := list(t)
				host := hostOf(map[string][]resource.ConnectionState{"p": {connection("c1", "FAILED")}})
				source := connections(t, r, host, nil)
				to := func(readiness string) {
					host.set(func() { host.value["p"] = []resource.ConnectionState{connection("c1", readiness)} })
					source.Changed()
					settle()
				}
				to("PENDING")
				cooled()
				to(test.last)
				to("CONNECTED")
				cooled()
				assert.Equal(t, test.resolved, howMany(r))
			})
		})
	}
}

func TestOneConnectionThatComesBackResolvesNoOtherThatIsStillOnItsWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := list(t)
		host := hostOf(map[string][]resource.ConnectionState{"p": {connection("c1", "FAILED"), connection("c2", "FAILED")}})
		source := connections(t, r, host, nil)
		to := func(first, second string) {
			host.set(func() {
				host.value["p"] = []resource.ConnectionState{connection("c1", first), connection("c2", second)}
			})
			source.Changed()
			settle()
		}
		to("PENDING", "PENDING")
		cooled()
		to("PENDING", "CONNECTED")
		entries, _ := r.Resolved(time.Time{})
		require.Len(t, entries, 1)
		assert.Equal(t, "c2", entries[0].Record.Subject.Connection)
	})
}

// What a person left off is no line. What was lost against their will is one, until a row says it itself.
func TestOnlyALostConnectionHasALine(t *testing.T) {
	held := func(state string) resource.ConnectionState {
		one := connection("c1", state)
		one.Held = true
		return one
	}
	for name, test := range map[string]struct {
		then  []resource.ConnectionState
		lines int
	}{
		"dropped":                       {[]resource.ConnectionState{connection("c1", "DISCONNECTED")}, 1},
		"disconnected by a person":      {[]resource.ConnectionState{held("DISCONNECTED")}, 0},
		"dropped then disconnected":     {[]resource.ConnectionState{connection("c1", "DISCONNECTED"), held("DISCONNECTED")}, 0},
		"dropped with a row of its own": {[]resource.ConnectionState{connection("c1", "FAILED")}, 0},
		"left, back and dropped":        {[]resource.ConnectionState{held("DISCONNECTED"), connection("c1", "CONNECTED"), connection("c1", "DISCONNECTED")}, 1},
		// A Disconnect within a minute of coming back does not take the ended loss with it.
		"lost, back and disconnected": {[]resource.ConnectionState{connection("c1", "DISCONNECTED"), connection("c1", "CONNECTED"), held("DISCONNECTED"), held("DISCONNECTED")}, 1},
		// Connect, and a start that ends with no row: lost, not left off. While it runs nothing is said yet.
		"disconnected, then a start that comes to nothing": {[]resource.ConnectionState{held("DISCONNECTED"), connection("c1", "PENDING"), connection("c1", "DISCONNECTED")}, 1},
		"disconnected, then a start that runs":             {[]resource.ConnectionState{held("DISCONNECTED"), connection("c1", "PENDING")}, 0},
		"never started":                                    {nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := list(t)
				first := connection("c1", "CONNECTED")
				if test.then == nil {
					first = connection("c1", "DISCONNECTED")
				}
				host := hostOf(map[string][]resource.ConnectionState{"p": {first}})
				source := connections(t, r, host, nil)
				for _, next := range test.then {
					time.Sleep(time.Second)
					host.set(func() { host.value["p"] = []resource.ConnectionState{next} })
					source.Changed()
					settle()
				}
				assert.Len(t, r.Lines(time.Time{}), test.lines)
				assert.Equal(t, test.lines > 0, r.HasGaps(time.Time{}))
			})
		})
	}
}

// The host holds a connection as a disconnect does where its plugin keeps stopping, and says so as a failure. That is a loss. Its row says it
// while it lasts, and the line does once the connection is back.
func TestAConnectionThatTheHostHoldsIsLostAndOneThatAPersonHoldsIsNot(t *testing.T) {
	held := func(state string) resource.ConnectionState {
		one := connection("c1", state)
		one.Held = true
		return one
	}
	for name, test := range map[string]struct {
		then  []resource.ConnectionState
		lines int
	}{
		"held by the host":                       {[]resource.ConnectionState{held("FAILED"), connection("c1", "CONNECTED")}, 1},
		"held by the host, then by a person":     {[]resource.ConnectionState{held("FAILED"), held("DISCONNECTED")}, 0},
		"failed, then disconnected by a person":  {[]resource.ConnectionState{connection("c1", "FAILED"), held("DISCONNECTED")}, 0},
		"disconnected, of a plugin that says no": {[]resource.ConnectionState{held("UNKNOWN"), connection("c1", "CONNECTED")}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := list(t)
				host := hostOf(map[string][]resource.ConnectionState{"p": {connection("c1", "CONNECTED")}})
				source := connections(t, r, host, nil)
				for _, next := range test.then {
					time.Sleep(time.Second)
					host.set(func() { host.value["p"] = []resource.ConnectionState{next} })
					source.Changed()
					settle()
					cooled()
				}
				assert.Len(t, r.Lines(time.Time{}), test.lines)
			})
		})
	}
}

// A plugin that the person turned off is as a disconnect of its connections, also one that had crashed before; one that
// stopped by itself is a loss.
func TestTheConnectionsOfAPluginThatWasTurnedOffAreNoLoss(t *testing.T) {
	for name, test := range map[string]struct {
		before, after bool
		lines         int
	}{
		"turned off while it runs": {before: true, after: true, lines: 0},
		"stopped by itself":        {before: false, after: false, lines: 1},
		"crashed, then turned off": {before: false, after: true, lines: 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := list(t)
				host := hostOf(map[string][]resource.ConnectionState{"p": {connection("c1", "CONNECTED")}})
				var off atomic.Bool
				source := sources.NewConnections(sources.ConnectionsConfig{
					Registry: r, Listed: host.listed, States: host.read, PluginName: func(id string) string { return id }, Read: nil,
					TurnedOff: func(string) (bool, bool) { return off.Load(), false },
				})
				t.Cleanup(source.Close)
				settle()
				off.Store(test.before)
				host.set(func() { delete(host.value, "p") })
				source.Changed()
				settle()
				off.Store(test.after)
				source.Changed()
				settle()
				assert.Len(t, r.Lines(time.Time{}), test.lines)
				// Turned on again it is not connected, and that is no loss of a plugin that the person had turned off.
				if test.after {
					off.Store(false)
					time.Sleep(time.Minute)
					host.set(func() { host.value["p"] = []resource.ConnectionState{connection("c1", "DISCONNECTED")} })
					source.Changed()
					settle()
					assert.Empty(t, r.Lines(time.Time{}))
				}
			})
		})
	}
}
