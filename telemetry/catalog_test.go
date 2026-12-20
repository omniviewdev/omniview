package telemetry_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	hostregistry "github.com/omniviewdev/omniview/telemetry"
)

func TestTheEmbeddedCatalogIsTheGeneratedFile(t *testing.T) {
	generated, err := os.ReadFile("gen/CATALOG.md")
	require.NoError(t, err)
	require.Equal(t, string(generated), hostregistry.Catalog())
	require.Contains(t, hostregistry.Catalog(), "# Omniview telemetry catalogue")
}
