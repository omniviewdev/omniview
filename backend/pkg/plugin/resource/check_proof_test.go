package resource_test

import (
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	checksdesktop "github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// samplePack is the checks of the SDK's sample pack that read facts, a body or the clock, renamed to the fixture plugin
// and its types: the rest of each check is the SDK's own, at the version the host is built with.
func samplePack(t *testing.T) check.Pack {
	t.Helper()
	command := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "github.com/omniviewdev/plugin-sdk")
	// The module's own requirement, not that of a go.work in a folder above the checkout.
	command.Env = append(command.Environ(), "GOWORK=off")
	out, err := command.Output()
	require.NoError(t, err)
	file, err := os.OpenInRoot(strings.TrimSpace(string(out)), "templates/checks/checks/example.yaml")
	require.NoError(t, err)
	defer file.Close()
	data, err := io.ReadAll(file)
	require.NoError(t, err)
	pack, err := check.DecodePack(data)
	require.NoError(t, err)

	types := map[string]string{"service": "pods", "job": "nodes"}
	kept := []string{"example/service.degraded", "example/service.too-few-replicas", "example/service.container-without-limit", "example/job.stuck"}
	pack.Checks = slices.DeleteFunc(pack.Checks, func(c check.Check) bool { return !slices.Contains(kept, c.ID) })
	require.Len(t, pack.Checks, len(kept))
	for i := range pack.Checks {
		c := &pack.Checks[i]
		c.ID = resource.ProofPlugin + "/" + strings.TrimPrefix(c.ID, "example/")
		c.Target = check.Target{Provider: resource.ProofPlugin, Type: types[c.Target.Type]}
		// The fixes name actions of the sample plugin, which there is none of.
		c.Fixes, c.SameAs = nil, nil
	}
	return pack
}

func service(statusRole string, replicas float64, proxyLimit bool) resource.ProofObject {
	text := func(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }
	container := func(name string, limited bool) resourcev2.Value {
		members := map[string]resourcev2.Value{"name": text(name)}
		if limited {
			members["memoryLimit"] = resourcev2.Value{Kind: "int64", Int: "256"}
		}
		return resourcev2.Value{Kind: "map", Map: members}
	}
	return resource.ProofObject{
		ID: "web",
		Facts: map[string]resourcev2.FactValue{
			"statusRole": resourcev2.StringFact(statusRole), "replicas": resourcev2.NumberFact(replicas),
		},
		Body: map[string]resourcev2.Value{
			"containers": {Kind: "list", List: []resourcev2.Value{container("api", true), container("proxy", proxyLimit)}},
		},
	}
}

type proof struct {
	rig     *resource.ProofRig
	service *checksdesktop.Service
}

const proofConnection = `{"plugin":"` + resource.ProofPlugin + `","connection":"` + resource.ProofConnection + `"`

// findings lists the findings of a state by the name of their check.
func (p proof) findings(t *testing.T, state string) map[string]checksdesktop.Finding {
	t.Helper()
	answer, err := p.service.List(t.Context(), proofConnection+`,"state":"`+state+`"}`)
	require.NoError(t, err)
	by := make(map[string]checksdesktop.Finding, len(answer.Findings))
	for _, f := range answer.Findings {
		by[strings.TrimPrefix(f.Check, resource.ProofPlugin+"/")] = f
	}
	require.Len(t, by, len(answer.Findings), "one finding for each check")
	return by
}

func names(findings map[string]checksdesktop.Finding) []string {
	out := make([]string, 0, len(findings))
	for name := range findings {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// The sample pack over a fixture plugin, read as a window reads it, through everything that happens to a finding.
func TestTheSamplePackFromConnectToStop(t *testing.T) {
	pack := samplePack(t)
	synctest.Test(t, func(t *testing.T) {
		rig := resource.NewProofRig(t, pack)
		events := checksdesktop.NewEvents(func(string, string) {})
		windows, err := checksdesktop.New(checksdesktop.Config{Engine: rig.Host().Engine(), Host: rig.Host(), Settings: noSettings{}, Packs: noPacks{}, Windows: anyWindow{}, Events: events, Fixes: windowFixes(t, rig.Host()), Press: noPress})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, windows.ServiceShutdown()) })
		p := proof{rig: rig, service: windows}
		ofThree := []string{"service.container-without-limit", "service.degraded", "service.too-few-replicas"}

		started := resourcev2.StringFact(time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339))
		rig.List(t, "pods", service("failed", 1, false))
		rig.List(t, "nodes", resource.ProofObject{
			ID: "report", Facts: map[string]resourcev2.FactValue{"state": resourcev2.StringFact("running"), "startedAt": started}, Body: nil,
		})

		// Open.
		open := p.findings(t, "open")
		require.Equal(t, ofThree, names(open))
		assert.Equal(t, "proxy", open["service.container-without-limit"].Part.Name)
		detail, err := p.service.Get(t.Context(), proofConnection+`,"id":"`+open["service.too-few-replicas"].ID+`"}`)
		require.NoError(t, err)
		require.Len(t, detail.Evidence, 1)
		assert.JSONEq(t, `1`, string(detail.Evidence[0].Value))

		// The clock alone: the job comes to have run for more than an hour.
		time.Sleep(32 * time.Minute)
		rig.Judge()
		require.Contains(t, p.findings(t, "open"), "job.stuck")

		// Clear.
		rig.Change("pods", service("healthy", 3, true))
		resolved := p.findings(t, "resolved")
		require.Equal(t, ofThree, names(resolved))
		for name, f := range resolved {
			assert.Equal(t, "cleared", f.Resolution, name)
		}

		// Reopen, with the history it had.
		rig.Change("pods", service("failed", 1, false))
		reopened := p.findings(t, "open")
		assert.Equal(t, open["service.degraded"].ID, reopened["service.degraded"].ID)
		assert.Equal(t, 2, reopened["service.degraded"].Count)

		// Suppress, until the suppression expires.
		rig.Suppress(t, resource.ProofPlugin+"/service.degraded", time.Now().Add(10*time.Minute))
		assert.Equal(t, []string{"service.degraded"}, names(p.findings(t, "suppressed")))
		time.Sleep(11 * time.Minute)
		rig.Judge()
		assert.Empty(t, p.findings(t, "suppressed"))
		require.Contains(t, p.findings(t, "open"), "service.degraded")

		// Stale on a dropped source: nothing is resolved.
		rig.Drop("pods")
		stale := p.findings(t, "open")
		require.Subset(t, names(stale), ofThree)
		for _, name := range ofThree {
			assert.NotEmpty(t, stale[name].StaleCause, name)
		}
		coverage, err := p.service.Coverage(t.Context(), proofConnection+`}`)
		require.NoError(t, err)
		assert.Equal(t, []checksdesktop.TypeCoverage{{Type: "pods", Reason: "unavailable"}}, coverage.Types)

		// Withdrawn on stop: nothing is served.
		rig.Stop(t)
		for _, state := range []string{"open", "resolved", "suppressed"} {
			assert.Empty(t, p.findings(t, state), state)
		}
		assert.Zero(t, rig.Host().Engine().Stats().Open)
	})
}
