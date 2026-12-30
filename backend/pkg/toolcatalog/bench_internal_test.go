package toolcatalog

import (
	"strconv"
	"testing"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// benchSource is a warm source of 500 actions over five plugins.
func benchSource() *fakeSource {
	source := newFakeSource()
	for plugin := range 5 {
		actions := make([]sdkaction.Descriptor, 0, 100)
		for i := range 50 {
			actions = append(actions, pluginAction("check_"+strconv.Itoa(i)), connectionAction("drain_"+strconv.Itoa(i)))
		}
		source.add("fixture-plugin-"+strconv.Itoa(plugin), actions...)
	}
	return source
}

// BenchmarkCatalogBuild is a whole build and fill of 500 resource actions, over 250 types of five plugins, none of them
// seen before.
func BenchmarkCatalogBuild(b *testing.B) {
	source := newFakeSource()
	types := make([]resourcev2.ResourceType, 50)
	for i := range types {
		types[i] = resourceType("t" + strconv.Itoa(i))
	}
	for plugin := range 5 {
		source.connect("fixture-plugin-"+strconv.Itoa(plugin), []string{"c1"}, types...)
	}
	for route := range source.typeActions {
		source.typeActions[route] = []sdkaction.Descriptor{resourceAction("check"), resourceAction("drain")}
	}
	b.ReportAllocs()
	for b.Loop() {
		builder := New(Options{Source: source})
		builder.Build(b.Context())
		release := builder.HoldResources()
		builder.Wait()
		release()
		builder.Close()
	}
}

// BenchmarkCatalogPartitionRebuild is a build of 500 entries in which one plugin of five changed.
func BenchmarkCatalogPartitionRebuild(b *testing.B) {
	source := benchSource()
	builder := New(Options{Source: source})
	defer builder.Close()
	builder.Build(b.Context())
	routes := source.actions["fixture-plugin-0"]
	variants := [2]string{"One.", "Other."}
	b.ReportAllocs()
	for turn := 0; b.Loop(); turn++ {
		for _, list := range routes {
			for i := range list {
				list[i].Description = variants[turn%2]
			}
		}
		builder.Build(b.Context())
	}
}

// BenchmarkCatalogSearch ranks a catalog of operations and actions for two words, one of which names a kind.
func BenchmarkCatalogSearch(b *testing.B) {
	for _, size := range []int{1_000, 10_000} {
		entries := make([]*Entry, size)
		for i := range entries {
			kind := "Widget" + strconv.Itoa(i/8)
			name := []string{"get", "enumerate", "create", "update", "delete", "events", "health", "logs"}[i%8]
			entry := newOpEntry("fixture-plugin", name, "digest", &ResourceFacet{
				Type: "t" + strconv.Itoa(i/8), Kind: kind, ShortNames: []string{"w" + strconv.Itoa(i/8)}, Categories: []string{"all"},
			}, []string{"replicas", "resize"})
			entries[i] = settle(entry, resourceID("fixture-plugin", LaneOp, "t"+strconv.Itoa(i/8), name), []string{"c1"}, nil, 0, nil, 1)
		}
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			words := []string{"restart", "widget7"}
			view := func(e *Entry) ([]string, bool) { return e.Connections, true }
			b.ReportAllocs()
			for b.Loop() {
				rank(entries, view, ranking{words: words, keep: 8})
			}
		})
	}
}

// BenchmarkCatalogEntryWords is what the words of one entry cost, made once for each entry object.
func BenchmarkCatalogEntryWords(b *testing.B) {
	entry := newOpEntry("fixture-plugin", "enumerate", "digest", &ResourceFacet{
		Type: "t", Kind: "PersistentVolumeClaim", ShortNames: []string{"pvc"}, Categories: []string{"all"},
	}, []string{"replicas", "resize"})
	b.ReportAllocs()
	for b.Loop() {
		entry.words = wordsOfEntry(entry)
	}
}

// BenchmarkCatalogFind is a lookup of the last of 500 entries: one scan, and the slice of its connections.
func BenchmarkCatalogFind(b *testing.B) {
	builder := New(Options{Source: benchSource()})
	defer builder.Close()
	builder.Build(b.Context())
	snapshot := builder.Snapshot()
	id := snapshot.Entries[len(snapshot.Entries)-1].ID
	access := open()
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := Find(snapshot, access, id); !ok {
			b.Fatal("not found")
		}
	}
}
