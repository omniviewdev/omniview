package resourcecatalog

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestCatalogClonesDeclaredHistory(t *testing.T) {
	declared := resourcev2.ResourceType{Type: "t", History: &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: []string{"owner", "*-hash"}}}
	cloned := cloneResourceType(declared)
	if cloned.History == nil || !cloned.History.Sensitive || !slices.Equal(cloned.History.WithholdLabelValues, []string{"owner", "*-hash"}) {
		t.Fatal("the cached descriptor loses the provider's history declaration")
	}
	cloned.History.Sensitive = false
	cloned.History.WithholdLabelValues[0] = "changed"
	if !declared.History.Sensitive || declared.History.WithholdLabelValues[0] != "owner" {
		t.Fatal("mutating the cached descriptor changed the provider's catalog")
	}
	if cloneResourceType(resourcev2.ResourceType{Type: "t"}).History != nil {
		t.Fatal("an undeclared history became a declared one")
	}
	if empty := cloneResourceType(resourcev2.ResourceType{Type: "t", History: &resourcev2.HistoryPolicy{}}).History; empty == nil || empty.Sensitive || len(empty.WithholdLabelValues) != 0 {
		t.Fatalf("an empty declaration was not kept as one: %+v", empty)
	}
}

// A history declaration says how a host records a type, so a type whose
// declaration changes is the same target: its cached schema, its pending work and
// its entry stay.
func TestCatalogComparesNoHistoryDeclaration(t *testing.T) {
	phase := func(track resourcev2.FactTrack) []resourcev2.FactField {
		return []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Track: track}}
	}
	declared := resourcev2.ResourceType{Type: "t", Facts: phase(resourcev2.FactTrackChanges)}
	for name, changed := range map[string]resourcev2.ResourceType{
		"unchanged":                {Type: "t", Facts: phase(resourcev2.FactTrackChanges)},
		"becomes sensitive":        {Type: "t", Facts: phase(resourcev2.FactTrackChanges), History: &resourcev2.HistoryPolicy{Sensitive: true}},
		"withholds label values":   {Type: "t", Facts: phase(resourcev2.FactTrackChanges), History: &resourcev2.HistoryPolicy{WithholdLabelValues: []string{"owner"}}},
		"a fact is no longer kept": {Type: "t", Facts: phase(resourcev2.FactTrackNone)},
		"a fact keeps the latest":  {Type: "t", Facts: phase("")},
	} {
		if !sameTargetContract(declared, changed) {
			t.Errorf("%s: a history-only change is another target", name)
		}
		if !sameTargetContract(changed, declared) {
			t.Errorf("%s: a history-only change is another target, read the other way", name)
		}
	}
	// What backs the type still decides.
	other := declared
	other.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
	if sameTargetContract(declared, other) {
		t.Fatal("a changed identity dimension is the same target")
	}
}

// Observing a catalog that changes only what a type declares for history keeps the
// selected target and what it resolved, and the support descriptor is the current
// one.
func TestObserveKeepsTheTargetOfAHistoryOnlyChange(t *testing.T) {
	c := NewCatalog(DefaultPolicy())
	before := typeOf("pod", "r0")
	before.Facts = []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackChanges}}
	s := c.Observe(key("a"), catalogOf("c1", before))
	pod := entry(t, s, "pod", "r0")
	bindings := bindingMap{"pod": {"r0": inlineBinding(d2020, podSchema, "")}}
	first, err := pod.Resolve(context.Background(), bindings.resolve, nil)
	if err != nil {
		t.Fatal(err)
	}

	after := typeOf("pod", "r0")
	after.Facts = []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackNone}}
	after.History = &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: []string{"owner"}}
	next := c.Observe(key("a"), catalogOf("c2", after))
	if next != s || next.Revision() != "c2" {
		t.Fatal("a history-only change must reconcile the current route snapshot")
	}
	if entry(t, next, "pod", "r0") != pod {
		t.Fatal("a history-only change replaced the selected target")
	}
	if err = pod.Current(first.Observation); err != nil {
		t.Fatalf("a history-only change invalidated the target observation: %v", err)
	}
	var calls atomic.Int32
	unexpected := func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		calls.Add(1)
		return resourcev2.SchemaBinding{}, errors.New("a preserved target resolved again")
	}
	if again := resolve(t, pod, unexpected, nil); again != first.Schema || calls.Load() != 0 {
		t.Fatal("a history-only change dropped the fresh schema")
	}

	descriptor, err := next.Descriptor("pod")
	if err != nil {
		t.Fatal(err)
	}
	if descriptor.History == nil || !descriptor.History.Sensitive || descriptor.Facts[0].Track != resourcev2.FactTrackNone {
		t.Fatalf("the support descriptor is not the current declaration: %+v", descriptor)
	}
	descriptor.History.WithholdLabelValues[0] = "changed"
	reread, err := next.Descriptor("pod")
	if err != nil || reread.History == nil || reread.History.WithholdLabelValues[0] != "owner" {
		t.Fatalf("a caller changed the cached declaration: %+v, %v", reread.History, err)
	}
}
