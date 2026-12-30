package telemetry_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	hostregistry "github.com/omniviewdev/omniview/telemetry"
)

func TestTheEmbeddedCatalogIsTheGeneratedFile(t *testing.T) {
	generated, err := os.ReadFile("gen/CATALOG.md")
	require.NoError(t, err)
	note := "Requests for updates and plugins are not telemetry"
	before, after, _ := strings.Cut(string(generated), "\n## ")
	require.True(t, strings.HasPrefix(hostregistry.Catalog(), before+"\n"+note), "the note follows the introduction")
	require.True(t, strings.HasSuffix(hostregistry.Catalog(), "\n## "+after), "the sections are the generated ones")
	require.Contains(t, hostregistry.Catalog(), "# Omniview telemetry catalogue")
}
