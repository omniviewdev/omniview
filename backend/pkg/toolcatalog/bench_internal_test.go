package toolcatalog

import (
	"strconv"
	"testing"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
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

// BenchmarkCatalogBuild is a whole build of 500 entries, none of them seen before.
func BenchmarkCatalogBuild(b *testing.B) {
	source := benchSource()
	b.ReportAllocs()
	for b.Loop() {
		builder := New(Options{Source: source})
		builder.Build(b.Context())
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
