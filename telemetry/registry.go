// Package telemetry holds the host's telemetry registry (registry.yaml), the contract every
// span, metric, event and attribute the host emits is checked against. Code generated from it
// is under gen/.
package telemetry

import (
	_ "embed"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

//go:embed registry.yaml
var registryYAML []byte

//nolint:gochecknoglobals // parsed once, on first use
var loadPolicy = sync.OnceValues(func() (*registry.Policy, error) {
	reg, err := registry.Parse(registryYAML)
	if err != nil {
		return nil, err
	}
	return reg.Policy(), nil
})

// Policy is the host registry's policy: what the policy exporters keep for each destination.
// It is parsed once; the registry is checked in CI, so an error here means a broken build.
func Policy() (*registry.Policy, error) { return loadPolicy() }
