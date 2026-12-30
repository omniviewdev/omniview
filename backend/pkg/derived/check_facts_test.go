package derived

import (
	"maps"
	"slices"
	"testing"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestCheckFactsLookupPreservesTypesAndIsolatesQueries(t *testing.T) {
	source := &resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{
		"text":      resourcev2.StringFact("false"),
		"amount":    resourcev2.NumberFact(-2.75),
		"enabled":   resourcev2.BoolFact(true),
		"items":     resourcev2.StringsFact([]string{"b", "a", "b"}),
		"tags":      resourcev2.StringMapFact(map[string]string{"group": "alpha"}),
		"blank":     resourcev2.StringFact(""),
		"zero":      resourcev2.NumberFact(0),
		"disabled":  resourcev2.BoolFact(false),
		"emptyList": resourcev2.StringsFact(nil),
		"emptyMap":  resourcev2.StringMapFact(nil),
	}}
	fs, err := NewFactSet(source, nil)
	if err != nil {
		t.Fatal(err)
	}
	reader := CheckFacts{Facts: fs}
	read := func(name string) resourcev2.FactValue {
		t.Helper()
		got, ok := reader.Lookup(name)
		if want := source.Facts[name].Kind(); !ok || got.Kind() != want {
			t.Fatalf("Lookup(%q) returned kind %q, present %t; want %q", name, got.Kind(), ok, want)
		}
		return got
	}

	*read("text").String = "changed"
	*read("amount").Number = 10
	*read("enabled").Bool = false
	read("items").Strings[0] = "changed"
	read("tags").StringMap["group"] = "changed"

	if got := *read("text").String; got != "false" {
		t.Errorf("text = %q, want literal false", got)
	}
	if got := *read("amount").Number; got != -2.75 {
		t.Errorf("amount = %v, want -2.75", got)
	}
	if !*read("enabled").Bool {
		t.Error("enabled changed to false")
	}
	if got := read("items").Strings; !slices.Equal(got, source.Facts["items"].Strings) {
		t.Errorf("items changed: %v", got)
	}
	if got := read("tags").StringMap; !maps.Equal(got, source.Facts["tags"].StringMap) {
		t.Errorf("tags changed: %v", got)
	}
	if *read("blank").String != "" || *read("zero").Number != 0 || *read("disabled").Bool {
		t.Error("zero-valued scalar changed")
	}
	if len(read("emptyList").Strings) != 0 || len(read("emptyMap").StringMap) != 0 {
		t.Error("empty collection changed")
	}
}

func TestCheckFactsObservedHostFieldsTakePrecedence(t *testing.T) {
	fs, err := NewFactSet(&resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{
		"name":   resourcev2.StringFact("provider name"),
		"type":   resourcev2.StringFact("provider type"),
		"zone":   resourcev2.StringFact("provider zone"),
		"labels": resourcev2.StringMapFact(map[string]string{"group": "provider"}),
		"amount": resourcev2.NumberFact(4.5),
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	observed := Observed{
		Reference: &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
			Provider: fixtureProvider, Authority: "authority", Type: "units", ID: "42",
			Scope: []resourcev2.ScopeEntry{{Dimension: "zone", Value: "west"}},
		}},
		Name:      "display name",
		Labels:    map[string]string{"group": "host"},
		HasLabels: true,
		Facts:     fs,
	}
	reader := CheckFacts(observed)
	for _, field := range []struct{ name, want string }{
		{"name", "display name"},
		{"type", "units"},
		{"zone", "west"},
	} {
		got, ok := reader.Lookup(field.name)
		if !ok || got.Kind() != resourcev2.FactKindString || *got.String != field.want {
			t.Fatalf("Lookup(%q) = %+v, %t; want %q", field.name, got, ok, field.want)
		}
		*got.String = "changed"
		again, ok := reader.Lookup(field.name)
		if !ok || again.Kind() != resourcev2.FactKindString || *again.String != field.want {
			t.Errorf("mutating %q changed the next lookup", field.name)
		}
	}

	labels, hasLabels := reader.Lookup("labels")
	if !hasLabels || labels.Kind() != resourcev2.FactKindStringMap || !maps.Equal(labels.StringMap, observed.Labels) {
		t.Fatalf("labels = %+v, %t; want host labels", labels, hasLabels)
	}
	labels.StringMap["group"] = "changed"
	again, hasLabels := reader.Lookup("labels")
	if !hasLabels || again.StringMap["group"] != "host" || observed.Labels["group"] != "host" {
		t.Error("mutating labels changed the observation or a subsequent lookup")
	}
	if got, ok := reader.Lookup("amount"); !ok || got.Kind() != resourcev2.FactKindNumber || *got.Number != 4.5 {
		t.Errorf("amount = %+v, %t; want provider number", got, ok)
	}

	observed.HasLabels = false
	if _, ok := CheckFacts(observed).Lookup("labels"); ok {
		t.Error("unavailable labels exposed a provider fact")
	}
	observed.HasLabels, observed.Labels = true, nil
	if got, ok := CheckFacts(observed).Lookup("labels"); !ok || got.Kind() != resourcev2.FactKindStringMap || len(got.StringMap) != 0 {
		t.Error("present empty labels should be an empty map")
	}
}

func TestCheckFactsLookupMissingOrUnset(t *testing.T) {
	fs, err := NewFactSet(&resourcev2.DerivedFacts{
		Facts: map[string]resourcev2.FactValue{"unset": {}},
		Parts: []resourcev2.DerivedPart{{Category: "unit", Name: "first", Facts: map[string]resourcev2.FactValue{
			"partOnly": resourcev2.NumberFact(3),
		}}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, reader := range []CheckFacts{{}, {Facts: fs}} {
		for _, name := range []string{"missing", "unset", "partOnly"} {
			if got, ok := reader.Lookup(name); ok || got.Kind() != "" {
				t.Errorf("Lookup(%q) returned %+v, %t; want no fact", name, got, ok)
			}
		}
	}
}
