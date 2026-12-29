package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/wkperf"
)

func TestCompareServiceTypesAllowsOnlyTheProfilingServiceToBeAbsent(t *testing.T) {
	var registered []any
	for _, service := range boundServiceTypes() {
		if _, isProfiling := service.(*wkperf.Service); !isProfiling {
			registered = append(registered, service)
		}
	}
	require.NoError(t, compareServiceTypes(boundServiceTypes(), registered))
	require.NoError(t, compareServiceTypes(boundServiceTypes(), append(registered, &wkperf.Service{})))

	err := compareServiceTypes(boundServiceTypes(), registered[1:])
	require.ErrorContains(t, err, "but not registered")
}
