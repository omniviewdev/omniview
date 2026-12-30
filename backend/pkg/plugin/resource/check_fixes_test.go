package resource

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type heardFixes struct {
	mu    sync.Mutex
	heard []string
}

func (h *heardFixes) add(parts ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.heard = append(h.heard, strings.Join(parts, " "))
}

func (h *heardFixes) took(line string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.heard, line)
}

func (h *heardFixes) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.heard)
}

func (h *heardFixes) Changed(p, c, finding string) { h.add("changed", p, c, finding) }
func (h *heardFixes) Retired(p, c string)          { h.add("retired", p, c) }
func (h *heardFixes) Quarantined(p, c, id string)  { h.add("quarantined", p, c, id) }
func (h *heardFixes) Removed(p, c string)          { h.add("removed", p, c) }
func (h *heardFixes) listen(rig *checkRig)         { rig.host.fixes = h }

func TestTheHostTellsTheRunsOfFixesWhatBearsOnThem(t *testing.T) {
	retired := "retired p1 " + checkRigConnection
	for name, tc := range map[string]struct {
		do    func(t *testing.T, rig *checkRig, open scriptedSourceOpen)
		heard []string
	}{
		"the connection stops": {
			func(_ *testing.T, rig *checkRig, _ scriptedSourceOpen) {
				rig.host.connectionStopped("p1", checkRigConnection)
			},
			[]string{retired},
		},
		"checks go off": {
			func(_ *testing.T, rig *checkRig, _ scriptedSourceOpen) {
				rig.background.Store(false)
				rig.host.SettingsChanged()
			},
			[]string{retired},
		},
		"the connection is removed": {
			func(_ *testing.T, rig *checkRig, _ scriptedSourceOpen) {
				rig.host.connectionRemoved("p1", checkRigConnection)()
			},
			[]string{retired, "removed p1 " + checkRigConnection},
		},
		"the plugin is uninstalled": {
			func(t *testing.T, rig *checkRig, _ scriptedSourceOpen) {
				require.NoError(t, rig.host.pluginUninstalled("p1"))
			},
			[]string{retired, "removed p1 "},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, open, _ := brokenRig(t)
				heard := new(heardFixes)
				heard.listen(rig)

				tc.do(t, rig, open)

				// Told at once: the runs are unproven before the engine says what it withdraws.
				for _, line := range tc.heard {
					require.True(t, heard.took(line), "%q in %q", line, heard.all())
				}
				synctest.Wait()
			})
		})
	}
}

func TestTheHostTellsTheRunsOfFixesOfAFindingThatClears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, open, id := brokenRig(t)
		heard := new(heardFixes)
		heard.listen(rig)

		ingestChanged(open, ingestObservation(open, "one", "uid-1", checkBody("fine"), nil))
		rig.judge()

		require.True(t, heard.took("changed p1 "+checkRigConnection+" "+id), "%q", heard.all())
	})
}

func TestTheHostTellsTheRunsOfFixesOfAQuarantine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		heard := new(heardFixes)
		heard.listen(rig)
		schemaOf(rig.provider, `{"type":"object","properties":{"spec":{"type":"object","properties":{"parts":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"}}}}}}}}`)
		each := bodyCheck("part", `p.name != "fine"`, nil)
		each.Each = &check.Each{In: "self.body.spec.parts", As: "p"}
		loadChecks(t, rig, each)
		rig.start(t, "p1", checkRigConnection)
		body := func(count int) map[string]resourcev2.Value {
			parts := make([]resourcev2.Value, count)
			for i := range parts {
				parts[i] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: strconv.Itoa(i)}}}
			}
			return map[string]resourcev2.Value{"spec": {Kind: "map", Map: map[string]resourcev2.Value{"parts": {Kind: "list", List: parts}}}}
		}
		open := rig.listBody(t, body(1))

		for i := range checks.BreachLimit {
			ingestChanged(open, ingestObservation(open, "one", "uid-1", body(checks.MaxOpenFindings+i), nil))
			rig.judge()
		}

		require.True(t, heard.took("quarantined p1 "+checkRigConnection+" p1/part"), "%q", heard.all())
	})
}
