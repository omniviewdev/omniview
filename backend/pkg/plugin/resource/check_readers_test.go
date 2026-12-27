package resource_test

import (
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/checks/healthsource"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// said is all that the readers of the checks say of a connection, and of its pod. It leaves out the list of the checks
// that did not run, which only the Checks page reads.
type said struct {
	Uncovered                             resource.CheckCoverageReason
	Checks, Unjudged, Undecided           int
	Pending                               bool
	Types, TurnedOff, Skipped, Dimensions []string
	Rows, Quarantines                     []string
	Answered, Off                         bool
	Problems                              []string
	Object                                agentcontext.Findings
	ListWhy                               string
	List                                  []healthsource.RowFindings
}

func readAll(t *testing.T, rig *resource.ReaderRig) said {
	t.Helper()
	registry := problems.New(nil)
	defer registry.Close()
	published := problemsource.New(problemsource.Config{
		Host: rig.Host, Registry: registry, Checks: rig.Host.Engine().Checks,
		Damaged: func(string, string) bool { return false }, Background: func() bool { return true }, Holding: nil,
	})
	defer published.Close()
	health := healthsource.New(healthsource.Config{Host: rig.Host, Registry: registry, Published: published, Checks: rig.Host.Engine().Checks, Causes: nil})
	published.Changed("p1", rig.Connection)
	time.Sleep(time.Second)
	synctest.Wait()

	coverage := rig.Host.Coverage("p1", rig.Connection)
	none := func(string) bool { return false }
	out := said{
		Uncovered: coverage.Uncovered("pods"), Checks: coverage.Checks("pods"), Unjudged: coverage.Unjudged("pods", none),
		Pending: coverage.Pending("pods", none), TurnedOff: coverage.TurnedOff,
	}
	for _, one := range coverage.Types {
		out.Types = append(out.Types, one.Type+": "+string(one.Reason))
	}
	for _, one := range coverage.Skipped {
		out.Skipped = append(out.Skipped, fmt.Sprint(one))
	}
	for _, one := range coverage.Dimensions {
		out.Dimensions = append(out.Dimensions, fmt.Sprint(one))
	}
	for i := range coverage.Engine.Rows {
		out.Rows = append(out.Rows, coverage.Engine.Rows[i].Check+"@"+coverage.Engine.Rows[i].Type)
	}
	for _, one := range coverage.Engine.Quarantines {
		out.Quarantines = append(out.Quarantines, one.Check)
	}
	for _, one := range rig.Host.Reads() {
		out.Answered, out.Off = one.Answered, one.Off
	}
	for _, record := range registry.Snapshot().Records {
		if record.State == problems.StateOpen {
			out.Problems = append(out.Problems, record.Title)
		}
	}
	slices.Sort(out.Problems)
	if key := rig.AddressKey(); key != "" {
		subject, _ := rig.Host.Subject("p1", rig.Connection, "pods", key, "")
		out.Undecided = rig.Host.Undecided("p1", rig.Connection, "pods", subject)
		out.Object = health.Findings("p1", rig.Connection, "pods", key, "", func(string) bool { return true })
		out.ListWhy, out.List = health.Rows("p1", rig.Connection, "pods", []healthsource.Row{{Key: key, Incarnation: ""}})
	}
	return out
}

// A check of another plugin counts where it runs, and nowhere else is it heard of: every reader says what it says
// without it.
func TestEveryReaderTakesTheChecksThatCount(t *testing.T) {
	quiet := []check.Check{resource.PodCheck("p1/quiet", "pods", `has(self.facts.labels.never)`, nil)}
	web := []check.Check{resource.PodCheck("acme/web", "pods", `self.facts.labels.app == "web"`, nil)}
	star := []check.Check{resource.PodCheck("acme/any", "*", `self.facts.labels.app == "web"`, nil)}
	for name, one := range map[string]struct {
		asked []string
		lent  []check.Check
		// off turns the owner's check off, and then is what happens while the connection runs.
		off  bool
		then []string
		// more is what the lent check adds to what the owner's checks alone say.
		more func(*said)
	}{
		"a lent * check asking only one type": {
			asked: []string{"nodes"}, lent: star, off: false, then: nil,
			// Nothing but the lent check targets nodes, which it is lent: that is why nodes are not checked.
			more: func(s *said) {
				s.Types = append(s.Types, "nodes: not-followed")
				s.Problems = append(s.Problems, "Not checked: 1 type (nothing else reads what the check needs): nodes. Checks: Lent.")
			},
		},
		"a lent body check beside the owner's facts check": {
			asked: []string{"pods"}, off: false, then: nil, more: nil,
			lent: []check.Check{resource.PodCheck("acme/body", "pods", `self.body.spec.mode == "broken"`, map[string]string{"mode": "self.body.spec.mode"})},
		},
		"a lent check that reads a fact that is not lent": {
			asked: []string{"pods"}, off: false, then: nil, more: nil,
			lent: []check.Check{resource.PodCheck("acme/phase", "pods", `self.facts.phase == "Running"`, nil)},
		},
		"the owner's checks all off":   {asked: []string{"pods"}, lent: star, off: true, then: nil, more: nil},
		"the grant lost while running": {asked: []string{"pods"}, lent: web, off: false, then: []string{"nodes"}, more: nil},
		"the grant given while running": {
			asked: []string{"nodes"}, lent: web, off: false, then: []string{"pods"},
			more: func(s *said) {
				lent := agentcontext.Finding{Check: "acme/web", Title: "Lent", Severity: "warning"}
				s.Checks, s.Object.Checks, s.Object.Open, s.Object.Worst = 2, 2, 1, "warning"
				s.Object.Listed = []agentcontext.Finding{lent}
				s.Rows = []string{"acme/web@pods", "p1/quiet@pods"}
				s.Problems = []string{"Lent"}
				s.List[0].Checks, s.List[0].Open, s.List[0].Worst, s.List[0].Listed = 2, 1, "warning", []agentcontext.Finding{lent}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			run := func(lent []check.Check) said {
				var out said
				synctest.Test(t, func(t *testing.T) {
					rig := resource.NewReaderRig(t, one.asked, quiet, lent)
					if one.off {
						rig.TurnOff(t, "p1/quiet")
					}
					rig.Start(t, !one.off)
					if one.then != nil {
						rig.Lend(one.then...)
					}
					out = readAll(t, rig)
				})
				return out
			}
			without, with := run(nil), run(one.lent)
			if one.more != nil {
				one.more(&without)
			}
			assert.Equal(t, without, with)
		})
	}
}
