package host

import (
	"context"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/data"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

type toldSystems struct {
	listed  func(string, []resource.Listed)
	seen    func(string, string, []link.ConnectionKey)
	removed func(string, string) func() error
	shown   func(string)
	// connections are what the windows show, by the plugin.
	connections map[string][]sdktypes.Connection
	connected   map[string]bool
}

func (s *toldSystems) OnConnectionsListed(listed func(string, []resource.Listed))   { s.listed = listed }
func (s *toldSystems) OnSystemSeen(seen func(string, string, []link.ConnectionKey)) { s.seen = seen }
func (s *toldSystems) OnConnectionsUnread(func(string))                             {}
func (s *toldSystems) OnConnectionRenamed(func(string))                             {}
func (s *toldSystems) OnChange(shown func(string))                                  { s.shown = shown }
func (s *toldSystems) Visit(plugin string, visit func(string, *sdktypes.Connection, bool)) {
	for i := range s.connections[plugin] {
		one := &s.connections[plugin][i]
		visit(one.Name, one, s.connected[one.ID])
	}
}
func (s *toldSystems) OnConnectionRemoved(removed func(string, string) func() error) {
	s.removed = removed
}

func TestTheHostKeepsEvidenceFromTheFirstListingOn(t *testing.T) {
	root := t.TempDir()
	open := func() (*organization.Service, *settingsstore.Store) {
		settings, err := settingsstore.Open(filepath.Join(root, "settings.db"))
		require.NoError(t, err)
		return Open(root, "stable", settings, Names{}, logging.NewNop()), settings
	}
	service, settings := open()
	require.NotNil(t, service)
	assert.Equal(t, organization.StateNew, service.Opening().State)
	assert.NoFileExists(t, filepath.Join(root, organization.FileName), "a start writes nothing")
	resources := &toldSystems{}
	Follow(resources, resources, service, logging.NewNop())

	resources.listed("acme", []resource.Listed{{ID: "c", Name: "prod", Former: []string{"was-c"}, Target: "t1", Keys: nil, Version: "1.2.3"}})
	resources.seen("acme", "c", []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: "u1"}})
	first := service.Snapshot().Revision()
	require.Equal(t, uint64(2), first, "one listing and one sign-in")
	was := uint64(0)
	_, err := service.Change(organization.As(context.Background(), "person"), organization.Change{Operation: "x", Seen: first, Steps: []organization.Step{{
		Do: organization.Set, At: &organization.AddressKey{Plugin: "acme", Connection: "c"}, Field: "owner", Value: jsontext.Value(`"red"`), Was: &was,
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
	assert.Equal(t, "red", marks.Owner.Value, "a removal erases nothing")
}

func TestARemovalDoesNotFailForItsCard(t *testing.T) {
	service := Open(t.TempDir(), "stable", nil, Names{}, logging.NewNop())
	require.NotNil(t, service)
	resources := &toldSystems{}
	Follow(resources, resources, service, logging.NewNop())
	was := uint64(0)
	_, err := service.Change(organization.As(context.Background(), "person"), organization.Change{Operation: "x", Seen: 0, Steps: []organization.Step{{
		Do: organization.Set, At: &organization.AddressKey{Plugin: "acme", Connection: "c"}, Field: "owner", Value: jsontext.Value(`"red"`), Was: &was,
	}}})
	require.NoError(t, err)
	service.Close()
	assert.NoError(t, resources.removed("acme", "c")(), "the service has ended")
}

var _ plugin.FirstInstallObserver = NewPlugins(nil, nil)

func TestTheHostSaysWhichPluginsThereAre(t *testing.T) {
	service := Open(t.TempDir(), "stable", nil, Names{}, logging.NewNop())
	require.NotNil(t, service)
	defer service.Close()
	plugins := NewPlugins(service, nil)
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

	none := NewPlugins(nil, nil)
	require.NoError(t, none.OnPluginFirstInstall(t.Context(), "acme"))
	none.Installed(func(string) bool { return true })
	assert.NoError(t, none.OnPluginUninstalled(t.Context(), "acme"), "a host without the service")
}

func TestAHostRunsWithoutAFileThatItCannotOpen(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, organization.FileName), 0o700))
	service := Open(root, "stable", nil, Names{}, logging.NewNop())
	assert.Nil(t, service)
	resources := &toldSystems{}
	Follow(resources, resources, service, logging.NewNop())
	assert.Nil(t, resources.listed)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

type savedData struct {
	mu     sync.Mutex
	values map[string]any
	failed map[string]bool
	reads  int
}

func (s *savedData) GetSnapshot(_, key string) (data.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == "identities.v1" {
		s.reads++
	}
	if s.failed[key] {
		return data.Snapshot{}, os.ErrPermission
	}
	if value, there := s.values[key]; there {
		return data.Snapshot{Value: value, Revision: "r"}, nil
	}
	return data.Snapshot{}, nil
}

func TestHomeFollowsWhatTheKubernetesPluginSaves(t *testing.T) {
	service := Open(t.TempDir(), "stable", nil, Names{}, logging.NewNop())
	require.NotNil(t, service)
	defer service.Close()
	service.Listed("kubernetes", []organization.Listed{{Connection: "a", Name: "a"}})
	saved := &savedData{values: map[string]any{}, failed: map[string]bool{}}
	kept := &Kept{service: service, data: saved, log: logging.NewNop()}
	kept.read("kubernetes")
	assert.Empty(t, service.Home().Folders)

	saved.values["folders.v1"] = map[string]any{"version": 1.0, "folders": []any{map[string]any{"id": "f", "name": "Mine", "members": []any{"a"}}}}
	kept.Changed(data.Changed{PluginID: "acme", Key: "folders.v1"})
	kept.Changed(data.Changed{PluginID: "kubernetes", Key: "helm"})
	assert.Empty(t, service.Home().Folders, "it is not of the plugin, or not one of the documents")
	kept.Changed(data.Changed{PluginID: "kubernetes", Key: "folders.v1"})
	require.Len(t, service.Home().Folders, 1)
	assert.Equal(t, "Mine", service.Home().Folders[0].Name)

	saved.failed["folders.v1"] = true
	kept.Changed(data.Changed{PluginID: "kubernetes", Key: "folders.v1"})
	assert.Empty(t, service.Home().Folders)
	assert.Equal(t, []organization.Unread{{Plugin: "kubernetes", Kind: organization.KindFolders}}, service.Home().Unread)

	(&Kept{}).read("kubernetes")
	(*Kept)(nil).read("kubernetes")
}

// A question of the host says what the windows say of a connection, also of one that is on no page.
func TestAQuestionSaysTheEnvironmentOfItsConnection(t *testing.T) {
	var service *organization.Service
	environments := Environments(func() *organization.Service { return service })
	of := func(plugin, connection string) string {
		said := environments(access.ConnectionRef{Plugin: plugin, Connection: connection})
		if said == nil {
			return ""
		}
		production := "?"
		if said.Production != nil {
			production = strconv.FormatBool(*said.Production)
		}
		return said.Word + " " + production + " " + said.Doubt
	}
	assert.Equal(t, "Not known here ? unread", of("kubernetes", "a"), "a host that cannot read any of it")

	service = Open(t.TempDir(), "stable", nil, Names{}, logging.NewNop())
	require.NotNil(t, service)
	defer service.Close()
	assert.Equal(t, "Not known here ? unread", of("kubernetes", "a"), "before the documents of the plugin were read")
	saved := &savedData{values: map[string]any{"identities.v1": map[string]any{"version": 1.0, "entries": map[string]any{
		"a": map[string]any{"environment": "production"}, "b": map[string]any{"environment": "staging"},
	}}}, failed: map[string]bool{}}
	kept := &Kept{service: service, data: saved, log: logging.NewNop()}
	kept.read("kubernetes")
	assert.Equal(t, "Production true ", of("kubernetes", "a"))
	assert.Equal(t, "Staging false ", of("kubernetes", "b"))
	assert.Empty(t, of("kubernetes", "c"), "nobody said a word of it")
	saved.failed["identities.v1"] = true
	kept.read("kubernetes")
	assert.Equal(t, "Production true unread", of("kubernetes", "a"), "the last word stays, with its doubt")
	assert.Equal(t, "Not known here ? unread", of("kubernetes", "c"))

	long := "customer-facing-cluster-production"
	service.Lay("laid", organization.Rows{Words: []organization.Word{{ID: "w", Label: long}}, Marks: map[string]organization.Marks{"l": {Environment: organization.Field[organization.WordID]{Set: true, Value: "w"}}}}, nil)
	cut := environments(access.ConnectionRef{Plugin: "laid", Connection: "l"})
	assert.NotEqual(t, long, cut.Word)
	assert.Equal(t, long, cut.Whole)
	assert.Equal(t, long, cut.Said(), "the dialog of the system has room for all of it")

	was := uint64(0)
	_, err := service.Change(organization.As(t.Context(), "person"), organization.Change{Operation: "x", Seen: 0, Steps: []organization.Step{{
		Do: organization.Set, At: &organization.AddressKey{Plugin: "acme", Connection: "c"}, Field: "environment", Value: jsontext.Value(`"production"`), Was: &was,
	}}})
	require.NoError(t, err)
	assert.Equal(t, "Production true ", of("acme", "c"))
	assert.Empty(t, of("acme", "d"))
	for _, connection := range []string{"a", "b", "c"} {
		card, row := service.Card("kubernetes", connection).Says, service.Environment("kubernetes", connection)
		if card.Word != "" {
			assert.Equal(t, *card, row, "as the panel has it")
		}
	}
}

func TestAReadThatFailedIsMadeAgainAndLosesNoMark(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := Open(t.TempDir(), "stable", nil, Names{}, logging.NewNop())
		require.NotNil(t, service)
		defer service.Close()
		saved := &savedData{values: map[string]any{
			"identities.v1": map[string]any{"version": 1.0, "entries": map[string]any{"a": map[string]any{"environment": "production"}}},
		}, failed: map[string]bool{}}
		kept := NewKept(service, logging.NewNop())
		kept.ReadFrom(saved)
		says := func() organization.KeptWord { return *service.Card("kubernetes", "a").Says }
		reads := func(after time.Duration) int {
			was := saved.count()
			time.Sleep(after)
			synctest.Wait()
			return saved.count() - was
		}
		require.Equal(t, "Production", says().Word)
		assert.Zero(t, reads(time.Hour), "a good read is the last one")

		saved.fail("identities.v1", true)
		started := time.Now()
		kept.Changed(data.Changed{PluginID: "kubernetes", Key: "folders.v1"})
		assert.Equal(t, "Production", says().Word)
		assert.True(t, says().Unread)
		for _, seconds := range []int{10, 40, 100, 400, 700, 1000} { // 10, 30 and 60 seconds, and then five minutes each time.
			at := time.Duration(seconds) * time.Second
			assert.Zero(t, reads(time.Until(started.Add(at-time.Second))), "nothing before %s", at)
			assert.Equal(t, 1, reads(2*time.Second), "once at %s", at)
		}

		saved.fail("identities.v1", false)
		assert.Equal(t, 1, reads(time.Hour), "nobody writes, and it is read again")
		assert.Equal(t, "Production", says().Word)
		assert.False(t, says().Unread)

		// A file that somebody broke by hand can be read and says nothing. Nobody hears that it was mended.
		for _, broken := range []any{"nonsense", map[string]any{"version": 1.0, "entries": map[string]any{"a": map[string]any{"environment": 7.0}}}} {
			saved.set("identities.v1", broken)
			kept.read("kubernetes")
			assert.True(t, says().Unread)
			saved.set("identities.v1", map[string]any{"version": 1.0, "entries": map[string]any{"a": map[string]any{"environment": "production"}}})
			assert.Equal(t, 1, reads(time.Hour), "%v is read again", broken)
			assert.False(t, says().Unread)
		}

		saved.fail("identities.v1", true)
		kept.read("kubernetes")
		time.Sleep(9 * time.Second)
		kept.read("kubernetes")
		assert.Equal(t, 1, reads(2*time.Second), "the pauses begin anew, and a change in between puts none off")
		service.Close()
		assert.Zero(t, reads(time.Hour), "nothing reads for a service that is closed")
	})
}

func TestACardThatCannotBeReadIsNotShownAsUnmarked(t *testing.T) {
	service := Open(t.TempDir(), "stable", nil, Names{}, logging.NewNop())
	require.NotNil(t, service)
	defer service.Close()
	saved := &savedData{values: map[string]any{}, failed: map[string]bool{}}
	kept := &Kept{service: service, data: saved, log: logging.NewNop()}
	says := func(cards map[string]any, key string) organization.KeptWord {
		saved.values["identities.v1"] = map[string]any{"version": 1.0, "entries": cards}
		kept.read("kubernetes")
		return *service.Card("kubernetes", key).Says
	}
	broken := map[string]any{"environment": 7.0}
	assert.Equal(t, organization.KeptWord{Unread: true}, says(map[string]any{"a": broken}, "a"), "nobody knows")
	assert.Equal(t, organization.KeptWord{}, says(map[string]any{"a": broken}, "b"), "the others are read")

	says(map[string]any{"a": map[string]any{"environment": "production"}, "b": map[string]any{"environment": "edge"}}, "a")
	both := map[string]any{"a": broken, "b": "text"}
	for range 2 {
		was := says(both, "a")
		assert.Equal(t, "Production", was.Word, "the last that was read of it stays")
		assert.True(t, was.Unread)
		assert.Equal(t, organization.KeptWord{Word: "edge", Unread: true}, says(both, "b"), "with a word that no card has any more")
	}
	assert.Equal(t, organization.KeptWord{}, says(map[string]any{"a": map[string]any{}}, "a"), "a good read that has none takes it away")
}

func (s *savedData) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

func (s *savedData) set(key string, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = value
}

func (s *savedData) fail(key string, failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed[key] = failed
}

type ranPlugins map[string]plugintypes.PluginInfo

func (r ranPlugins) PluginEnabled(id string) (bool, bool) {
	info, installed := r[id]
	return info.Enabled, installed
}

func (r ranPlugins) GetPlugin(id string) (plugintypes.PluginInfo, error) { return r[id], nil }

func TestHomeSaysHowThePluginOfAConnectionRuns(t *testing.T) {
	service := Open(t.TempDir(), "stable", nil, Names{}, logging.NewNop())
	require.NotNil(t, service)
	defer service.Close()
	plugins := NewPlugins(service, nil)
	service.Listed("acme", []organization.Listed{{Connection: "a", Name: "a"}})
	for _, test := range []struct {
		phase lifecycle.PluginPhase
		place organization.Place
	}{
		{lifecycle.PhaseRunning, organization.PlaceListed}, {lifecycle.PhaseStarting, organization.PlaceStarting}, {lifecycle.PhaseRecovering, organization.PlaceStarting}, {lifecycle.PhaseFailed, organization.PlaceUnreadable},
	} {
		plugins.Stand(ranPlugins{"acme": {PluginInfo: sdktypes.PluginInfo{Enabled: true, Phase: string(test.phase)}}})
		assert.Equal(t, test.place, service.Home().Rows[0].Place, test.phase)
	}
	plugins.Stand(ranPlugins{"acme": {PluginInfo: sdktypes.PluginInfo{Enabled: false, Phase: string(lifecycle.PhaseInstalled)}}})
	assert.Equal(t, organization.PlaceTurnedOff, service.Home().Rows[0].Place)
	plugins.Settled(ranPlugins{})
	assert.Equal(t, organization.PlaceNotStarted, service.Home().Rows[0].Place, "a safe start holds no record of a plugin")
	plugins.Stand(ranPlugins{"acme": {PluginInfo: sdktypes.PluginInfo{Enabled: true, Phase: string(lifecycle.PhaseInstalled)}}})
	assert.Equal(t, organization.PlaceNotStarted, service.Home().Rows[0].Place, "turned on, and nobody started it")
	NewPlugins(nil, nil).Settled(ranPlugins{})
}

func TestOfTheLabelsOfAConnectionTheFactsAloneAreTaken(t *testing.T) {
	service := Open(t.TempDir(), "stable", nil, Names{}, logging.NewNop())
	require.NotNil(t, service)
	defer service.Close()
	resources := &toldSystems{}
	Follow(resources, resources, service, logging.NewNop())
	resources.listed("acme", []resource.Listed{{ID: "c", Name: "prod", Facts: resource.Facts{Provider: "aws", Account: "1", Region: "eu"}}})
	row := service.Home().Rows[0]
	assert.Equal(t, []string{"aws", "1", "eu"}, []string{row.Provider, row.Account, row.Region})
}
