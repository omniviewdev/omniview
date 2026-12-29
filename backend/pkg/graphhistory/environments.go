package graphhistory

import (
	"maps"
	"slices"
)

// EnvironmentsOf gives the environments of the populations, each once and in order.
func EnvironmentsOf(populations []Population) []Environment {
	found := make(map[Environment]struct{})
	for _, population := range populations {
		found[population.Environment] = struct{}{}
	}
	return slices.Sorted(maps.Keys(found))
}
