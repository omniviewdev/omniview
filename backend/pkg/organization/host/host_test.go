package host

import (
	"context"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

type toldSystems struct {
	listed  func(string, []resource.Listed)
	seen    func(string, string, []link.ConnectionKey)
	removed func(string, string) func() error
}

func (s *toldSystems) OnConnectionsListed(listed func(string, []resource.Listed))   { s.listed = listed }
func (s *toldSystems) OnSystemSeen(seen func(string, string, []link.ConnectionKey)) { s.seen = seen }
func (s *toldSystems) OnConnectionRemoved(removed func(string, string) func() error) {
	s.removed = removed
}

func TestTheHostKeepsEvidenceFromTheFirstListingOn(t *testing.T) {
	root := t.TempDir()
	open := func() (*organization.Service, *settingsstore.Store) {
		settings, err := settingsstore.Open(filepath.Join(root, "settings.db"))
		require.NoError(t, err)
		return Open(root, "stable", settings, logging.NewNop()), settings
	}
	service, settings := open()
	require.NotNil(t, service)
	assert.Equal(t, organization.StateNew, service.Opening().State)
	assert.NoFileExists(t, filepath.Join(root, organization.FileName), "a start writes nothing")
	resources := &toldSystems{}
	Follow(resources, service, logging.NewNop())

	resources.listed("acme", []resource.Listed{{ID: "c", Name: "prod", Former: []string{"was-c"}, Target: "t1", Keys: nil, Version: "1.2.3"}})
	resources.seen("acme", "c", []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: "u1"}})
	first := service.Snapshot().Revision()
	require.Equal(t, uint64(2), first, "one listing and one sign-in")
	was := uint64(0)
	_, err := service.Change(organization.As(context.Background(), "person"), organization.Change{Operation: "x", Seen: first, Steps: []organization.Step{{
		Do: organization.Set, At: &organization.AddressKey{Plugin: "acme", Connection: "c"}, Field: "colour", Value: jsontext.Value(`"red"`), Was: &was,
	}}})
	require.NoError(t, err)
	require.NoError(t, resources.removed("acme", "c")())
	service.Close()
	require.NoError(t, settings.Close())

	service, settings = open()
	defer settings.Close()
	defer service.Close()
	assert.Equal(t, organization.StateSound, service.Opening().State)
	last := service.Snapshot().Revision()
	assert.Equal(t, last, service.Opening().Known, "the settings know of the last revision")
	id, there := service.Snapshot().At("acme", "c")
	require.True(t, there)
	thing, _ := service.Snapshot().Thing(id)
	assert.False(t, thing.PutAway.IsZero())
	marks, _ := service.Snapshot().Marks(id)
	assert.Equal(t, "red", marks.Colour.Value, "a removal erases nothing")
}

func TestARemovalDoesNotFailForItsCard(t *testing.T) {
	service := Open(t.TempDir(), "stable", nil, logging.NewNop())
	require.NotNil(t, service)
	resources := &toldSystems{}
	Follow(resources, service, logging.NewNop())
	was := uint64(0)
	_, err := service.Change(organization.As(context.Background(), "person"), organization.Change{Operation: "x", Seen: 0, Steps: []organization.Step{{
		Do: organization.Set, At: &organization.AddressKey{Plugin: "acme", Connection: "c"}, Field: "colour", Value: jsontext.Value(`"red"`), Was: &was,
	}}})
	require.NoError(t, err)
	service.Close()
	assert.NoError(t, resources.removed("acme", "c")(), "the service has ended")
}

var _ plugin.FirstInstallObserver = NewPlugins(nil)

func TestTheHostSaysWhichPluginsThereAre(t *testing.T) {
	service := Open(t.TempDir(), "stable", nil, logging.NewNop())
	require.NotNil(t, service)
	defer service.Close()
	plugins := NewPlugins(service)
	service.Listed("acme", []organization.Listed{{Connection: "c", Target: "t1"}})
	before := service.Snapshot()
	asked := ""
	plugins.Installed(func(id string) bool { asked = id; return true })
	assert.Equal(t, "acme", asked, "each plugin of which something is known is asked for")
	require.NoError(t, plugins.OnPluginUninstalled(t.Context(), "acme"))
	assert.Same(t, before, service.Snapshot(), "nothing is erased")
	assert.Equal(t, organization.ListLacks, service.InList("acme", "c"))
	require.NoError(t, plugins.OnPluginFirstInstall(t.Context(), "acme"))
	assert.Equal(t, organization.ListUnread, service.InList("acme", "c"))

	none := NewPlugins(nil)
	require.NoError(t, none.OnPluginFirstInstall(t.Context(), "acme"))
	none.Installed(func(string) bool { return true })
	assert.NoError(t, none.OnPluginUninstalled(t.Context(), "acme"), "a host without the service")
}

func TestAHostRunsWithoutAFileThatItCannotOpen(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, organization.FileName), 0o700))
	service := Open(root, "stable", nil, logging.NewNop())
	assert.Nil(t, service)
	resources := &toldSystems{}
	Follow(resources, service, logging.NewNop())
	assert.Nil(t, resources.listed)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}
