package checks_test

import (
	"os"
	"slices"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The workload pack that the Kubernetes plugin ships (checks/workloads.yaml of its feature/ui-next branch) gives these
// findings, on the facts the plugin derives for a pod.
func TestKubernetesWorkloadPack(t *testing.T) {
	const pods = "k8s:/pods"
	data, err := os.ReadFile("testdata/kubernetes-workloads.yaml")
	if err != nil {
		t.Fatal(err)
	}
	pack, err := check.DecodePack(data)
	if err != nil {
		t.Fatal(err)
	}
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		if errs := r.engine.LoadPacks("kubernetes", []check.Pack{pack}); len(errs) != 0 {
			t.Fatalf("load errors: %v", errs)
		}
		cluster := checks.Connection{ID: "cluster", Provider: "kubernetes"}
		facts, factsErr := eval.NewFacts(resourcev2.ResourceType{
			Type: pods, Facts: []resourcev2.FactField{{Name: "restarts", Kind: resourcev2.FactKindNumber}},
		})
		if factsErr != nil {
			t.Fatal(factsErr)
		}
		r.inputs.SetSchema(cluster, pods, eval.Env{Facts: facts, Body: nil}, nil)
		restarts := func(key string, n float64) memports.Object {
			return memports.Object{Key: key, Facts: map[string]resourcev2.FactValue{"restarts": resourcev2.NumberFact(n)}}
		}
		r.inputs.Put(cluster, pods,
			restarts("quiet", 0), restarts("at-threshold", 5), restarts("over", 6), memports.Object{Key: "unreported"},
		)
		r.observe(t, cluster)
		if got, want := r.live(cluster.ID), []string{"kubernetes/pod.restarts|over"}; !slices.Equal(got, want) {
			t.Fatalf("live = %q, want %q", got, want)
		}
		rows := r.engine.Coverage(cluster.ID).Rows
		if len(rows) != 1 || rows[0].Fired != 1 || rows[0].Cleared != 2 || rows[0].Unknown[check.ReasonMissing] != 1 {
			t.Fatalf("coverage = %+v, want 1 fired, 2 cleared, 1 missing", rows)
		}
	})
}
