package grafana

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func unescape(value string) (string, error) { return url.QueryUnescape(value) }

// What the host takes from the built-in is the client of a plugin's signals, which it saves a datasource through,
// describes and reads.
func TestTheBuiltinServesSignalsAsAPluginDoes(t *testing.T) {
	dir := t.TempDir()
	entry := CatalogEntry(func() (*os.Root, error) { return os.OpenRoot(dir) })
	assert.Equal(t, []string{"signals", "ui"}, entry.Metadata.Capabilities)
	require.NotNil(t, entry.Credentials)
	backend, err := entry.Credentials.NewBackend(t.Context(), &keys{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, backend.Stop()) })
	raw, err := backend.Dispense("signals")
	require.NoError(t, err)
	client, ok := raw.(interface {
		signals.Provider
		signals.Configurer
	})
	require.True(t, ok, "%T", raw)

	saved := datasourceAt("ds-1", "http://127.0.0.1:1")
	response, err := client.Configure(t.Context(), signals.ConfigureRequest{Connection: ConnectionID, Deadline: time.Second, Save: &saved})
	require.NoError(t, err)
	assert.Equal(t, "ds-1", response.Saved.ID)
	catalog, err := client.Describe(t.Context(), signals.DescribeRequest{Connection: ConnectionID})
	require.NoError(t, err)
	assert.True(t, catalog.Configure)
	require.Len(t, catalog.Evaluators, 1)
	assert.Equal(t, source(ConnectionID, "ds-1"), catalog.Evaluators[0].Source)

	_, err = client.Configure(context.Background(), signals.ConfigureRequest{Connection: "other", Deadline: time.Second, List: &signals.ListDatasources{}})
	require.Error(t, err, "the host fixes one connection")
}
