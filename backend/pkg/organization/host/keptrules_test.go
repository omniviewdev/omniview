package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/organization/imports"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/data"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// kubernetesHome is Home over what the Kubernetes plugin lists and keeps.
type kubernetesHome struct {
	*toldSystems
	service *organization.Service
	saved   *savedData
	kept    *Kept
	root    string
}

func newKubernetesHome(t *testing.T) *kubernetesHome {
	t.Helper()
	root := t.TempDir()
	service := Open(root, "stable", nil, Names{}, logging.NewNop())
	require.NotNil(t, service)
	t.Cleanup(service.Close)
	h := &kubernetesHome{
		toldSystems: &toldSystems{connections: map[string][]sdktypes.Connection{}, connected: map[string]bool{}}, service: service, root: root,
		saved: &savedData{values: map[string]any{}, failed: map[string]bool{}},
	}
	h.kept = &Kept{service: service, data: h.saved, log: logging.NewNop()}
	Follow(h, h, service, logging.NewNop())
	return h
}

func (h *kubernetesHome) lists(connections ...sdktypes.Connection) {
	h.connections[imports.Kubernetes] = connections
	listed := make([]resource.Listed, len(connections))
	for i := range connections {
		listed[i] = resource.Listed{ID: connections[i].ID, Name: connections[i].Name}
	}
	h.listed(imports.Kubernetes, listed)
	h.shown(imports.Kubernetes)
}

func (h *kubernetesHome) saves(t *testing.T, key, text string) {
	t.Helper()
	var value any
	require.NoError(t, json.Unmarshal([]byte(text), &value))
	h.saved.values[key] = value
	h.kept.Changed(data.Changed{PluginID: imports.Kubernetes, Key: key})
}

// folder is who is listed in a folder on Home, by the ids, and the number that it says: -1 where it says none.
func (h *kubernetesHome) folder(id string) ([]string, int, organization.RuleState) {
	home := h.service.Home()
	i := slices.IndexFunc(home.Folders, func(one organization.Folder) bool { return one.Key == imports.Kubernetes+"/"+id })
	if i < 0 {
		return nil, -1, "gone"
	}
	members, count := []string{}, -1
	for _, at := range home.Folders[i].Rows {
		if home.Rows[at].Place == organization.PlaceListed {
			members = append(members, home.Rows[at].Key)
		}
	}
	if home.Folders[i].Count != nil {
		count = *home.Folders[i].Count
	}
	return members, count, home.Folders[i].Rule
}

// The file was written by the code of the plugin itself, over the code of the window that hands the connections to its page: "want" is who that page shows in each folder.
func TestAKeptFolderHasTheMembersThatThePageOfThePluginShows(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "keptrules.json"))
	require.NoError(t, err)
	var file struct {
		Cases []struct {
			Says        string `json:"says"`
			Connections []struct {
				ID          string         `json:"id"`
				Name        string         `json:"name"`
				Description string         `json:"description"`
				Labels      map[string]any `json:"labels"`
				Connected   bool           `json:"connected"`
			} `json:"connections"`
			Folders    any                 `json:"folders"`
			Identities any                 `json:"identities"`
			Want       map[string][]string `json:"want"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(raw, &file))
	require.NotEmpty(t, file.Cases)
	h := newKubernetesHome(t)
	added := 0
	for _, one := range file.Cases {
		connections := make([]sdktypes.Connection, len(one.Connections))
		for i, c := range one.Connections {
			connections[i] = sdktypes.Connection{ID: c.ID, Name: c.Name, Description: c.Description, Labels: c.Labels}
			h.connected[c.ID] = c.Connected
		}
		h.saved.values = map[string]any{"folders.v1": one.Folders}
		if one.Identities != nil {
			h.saved.values["identities.v1"] = one.Identities
		}
		h.kept.read(imports.Kubernetes)
		h.lists(connections...)
		read, _ := imports.Read(map[string]imports.Document{"identities.v1": {Value: one.Identities}})
		unreadable := read.Unreadable
		require.Len(t, h.service.Home().Folders, len(one.Want), one.Says)
		for id, want := range one.Want {
			members, count, state := h.folder(id)
			slices.Sort(members)
			if state == organization.RuleUnknown {
				// The page takes a card that it cannot read for one without tags. The host does not say that of it.
				assert.Equal(t, -1, count, "%s: %s", one.Says, id)
				assert.Subset(t, want, members, "%s: %s", one.Says, id)
				for _, left := range want {
					assert.True(t, slices.Contains(members, left) || slices.Contains(unreadable, left), "%s: %s: %s", one.Says, id, left)
				}
			} else {
				assert.Equal(t, want, members, "%s: %s", one.Says, id)
				assert.Len(t, want, count, "%s: %s", one.Says, id)
				added += count
			}
		}
	}
	assert.Greater(t, added, 100, "the cases say something")
}

func cluster(id, name string, labels map[string]any) sdktypes.Connection {
	return sdktypes.Connection{ID: id, Name: name, Labels: labels}
}

func rules(items string) string {
	return `{"version":1,"folders":[{"id":"f","name":"Mine","members":["b","gone"],"rules":{"mode":"all","items":[` + items + `]}}]}`
}

func TestAKeptFolderSaysNoNumberBeforeTheFirstListing(t *testing.T) {
	h := newKubernetesHome(t)
	h.service.Listed("acme", []organization.Listed{{Connection: "x", Name: "x"}})
	h.saves(t, "folders.v1", rules(`{"field":"platform","op":"equals","value":"eks"}`))
	_, count, state := h.folder("f")
	assert.Equal(t, -1, count)
	assert.Equal(t, organization.RuleUnknown, state)

	h.lists(cluster("a", "a", map[string]any{"kubernetes.platform": "eks"}), cluster("b", "b", nil), cluster("c", "c", map[string]any{"kubernetes.platform": "gke"}))
	members, count, state := h.folder("f")
	assert.Equal(t, []string{"b", "a"}, members, "first those that were put into it")
	assert.Equal(t, 2, count, "one that is not listed is not of the number")
	assert.Empty(t, state)
	assert.Equal(t, 1, h.service.Home().Folders[0].Unlisted)

	h.service.Stand(func(string) organization.Standing { return organization.StandingOff })
	_, count, state = h.folder("f")
	assert.Equal(t, -1, count, "the plugin is turned off")
	assert.Equal(t, organization.RuleUnknown, state)
	h.service.Stand(func(string) organization.Standing { return organization.StandingRunning })
	members, _, _ = h.folder("f")
	assert.Equal(t, []string{"b", "a"}, members)
	h.service.Uninstalled(imports.Kubernetes)
	_, _, state = h.folder("f")
	assert.Equal(t, organization.RuleState("gone"), state)
}

func TestAKeptFolderWithoutARuleSaysNoNumberWhileThePluginIsNotListed(t *testing.T) {
	h := newKubernetesHome(t)
	h.saves(t, "folders.v1", `{"version":1,"folders":[{"id":"f","name":"Mine","members":["b"]}]}`)
	_, count, state := h.folder("f")
	assert.Equal(t, -1, count, "nobody knows whether the plugin still lists it")
	assert.Empty(t, state, "there is no rule to say anything of")
	h.lists(cluster("b", "b", nil))
	_, count, _ = h.folder("f")
	assert.Equal(t, 1, count)
	h.service.Stand(func(string) organization.Standing { return organization.StandingOff })
	_, count, _ = h.folder("f")
	assert.Equal(t, -1, count)
}

func TestAKeptFolderFollowsWhatTheWindowsShow(t *testing.T) {
	h := newKubernetesHome(t)
	h.lists(cluster("a", "a", nil), cluster("b", "b", nil))
	h.saves(t, "folders.v1", rules(`{"field":"status","op":"equals","value":"connected"}`))
	members, _, _ := h.folder("f")
	assert.Equal(t, []string{"b"}, members)
	stored := h.service.Snapshot()

	h.connected["a"] = true
	h.shown(imports.Kubernetes)
	members, _, _ = h.folder("f")
	assert.Equal(t, []string{"b", "a"}, members)
	home := h.service.Home()
	h.connected["b"] = true // It is in the folder already.
	h.shown(imports.Kubernetes)
	assert.Same(t, home, h.service.Home(), "no window is sent what it has")
	h.connected["a"] = false
	h.shown(imports.Kubernetes)
	members, _, _ = h.folder("f")
	assert.Equal(t, []string{"b"}, members)

	h.saves(t, "folders.v1", rules(`{"field":"region","op":"contains","value":"eu"}`))
	h.lists(cluster("a", "a", map[string]any{"cloud.region": "eu-west-1"}), cluster("b", "b", nil))
	members, _, _ = h.folder("f")
	assert.Equal(t, []string{"b", "a"}, members)
	assert.Same(t, stored, h.service.Snapshot(), "a label is no evidence of a system")

	h.saves(t, "folders.v1", rules(`{"field":"tag","op":"equals","value":"mine"}`))
	h.saves(t, "identities.v1", `{"version":1,"entries":{"a":{"tags":["Mine"]}}}`)
	members, _, _ = h.folder("f")
	assert.Equal(t, []string{"b", "a"}, members)
	h.saved.failed["identities.v1"] = true
	h.kept.read(imports.Kubernetes)
	_, count, state := h.folder("f")
	assert.Equal(t, -1, count, "no tag is known")
	assert.Equal(t, organization.RuleUnknown, state)

	h.saves(t, "folders.v1", rules(`{"field":"tag","op":"equals","value":"mine"},{"field":"owner","op":"equals","value":"me"}`))
	members, count, state = h.folder("f")
	assert.Equal(t, []string{"b"}, members)
	assert.Equal(t, 1, count, "the page of the plugin says that number too")
	assert.Equal(t, organization.RuleUnreadable, state)
}

// The tags of a card that cannot be read are not none: nobody knows whether the rule adds that connection.
func TestAKeptFolderDoesNotGuessTheTagsOfACardThatCannotBeRead(t *testing.T) {
	h := newKubernetesHome(t)
	h.lists(cluster("a", "a", nil), cluster("b", "b", nil), cluster("c", "c", nil))
	h.saves(t, "identities.v1", `{"version":1,"entries":{"a":{"tags":["prod"],"environment":"production"}}}`)
	for _, op := range []string{"equals", "not-equals"} {
		h.saves(t, "folders.v1", rules(`{"field":"tag","op":"`+op+`","value":"prod"}`))
		_, _, state := h.folder("f")
		assert.Empty(t, state, op)
	}
	h.saves(t, "identities.v1", `{"version":1,"entries":{"a":{"tags":"prod"}}}`)
	for _, items := range []string{
		`{"field":"tag","op":"equals","value":"prod"}`, `{"field":"tag","op":"not-equals","value":"prod"}`, `{"field":"environment","op":"not-equals","value":"production"}`,
	} {
		h.saves(t, "folders.v1", rules(items))
		members, count, state := h.folder("f")
		assert.Equal(t, organization.RuleUnknown, state, items)
		assert.Equal(t, -1, count, items)
		assert.NotContains(t, members, "a", items)
	}

	// Another test says that it is not of the folder, whatever its tags are.
	h.saves(t, "folders.v1", rules(`{"field":"tag","op":"not-equals","value":"prod"},{"field":"name","op":"equals","value":"c"}`))
	members, _, state := h.folder("f")
	assert.Empty(t, state)
	assert.Equal(t, []string{"b", "c"}, members)

	// Nothing states the platform or the region: the page adds nobody then, whatever the card says.
	for _, items := range []string{
		`{"field":"platform","op":"equals","value":"eks"}`, `{"field":"region","op":"contains","value":"eu"}`,
		`{"field":"platform","op":"equals","value":"eks"},{"field":"tag","op":"equals","value":"prod"}`,
		`{"field":"tag","op":"not-equals","value":"prod"},{"field":"region","op":"not-contains","value":"eu"}`,
	} {
		h.saves(t, "folders.v1", rules(items))
		shown, count, doubt := h.folder("f")
		assert.Empty(t, doubt, items)
		assert.Equal(t, 1, count, items)
		assert.Equal(t, []string{"b"}, shown, items)
	}
	h.lists(cluster("a", "a", map[string]any{"kubernetes.platform": "eks"}), cluster("b", "b", nil))
	h.saves(t, "folders.v1", rules(`{"field":"platform","op":"equals","value":"eks"},{"field":"tag","op":"equals","value":"prod"}`))
	_, count, state := h.folder("f")
	assert.Equal(t, organization.RuleUnknown, state, "the tag alone decides")
	assert.Equal(t, -1, count)
}

// Another list is on its way to the windows while the service has it already, or the other way round.
func TestAKeptFolderSaysNoNumberWhileTheTwoListsDiffer(t *testing.T) {
	h := newKubernetesHome(t)
	h.saves(t, "folders.v1", rules(`{"field":"name","op":"contains","value":"a"}`))
	h.lists(cluster("a", "a", nil), cluster("b", "b", nil))
	h.listed(imports.Kubernetes, []resource.Listed{{ID: "a", Name: "a"}, {ID: "b", Name: "b"}, {ID: "a2", Name: "a"}})
	_, count, _ := h.folder("f")
	assert.Equal(t, -1, count)
	h.connections[imports.Kubernetes] = append(h.connections[imports.Kubernetes], cluster("a2", "a", nil))
	h.shown(imports.Kubernetes)
	_, count, _ = h.folder("f")
	assert.Equal(t, 3, count)

	// The windows have one more, and it can change the names of the others.
	h.connections[imports.Kubernetes] = append(h.connections[imports.Kubernetes], cluster("b2", "b", nil))
	h.shown(imports.Kubernetes)
	_, count, state := h.folder("f")
	assert.Equal(t, -1, count)
	assert.Equal(t, organization.RuleUnknown, state)
}

func TestWhatTheRulesAreMadeOfLeavesTheMemoryNowhere(t *testing.T) {
	h := newKubernetesHome(t)
	h.saves(t, "folders.v1", rules(`{"field":"name","op":"contains","value":"prod"}`))
	one := cluster("a", "prod", map[string]any{"kubeconfig.path": "/secretpath/one", "cloud.region": "secretregion", "kubernetes.server": "secretserver"})
	other := cluster("c", "prod", map[string]any{"kubeconfig.path": "/secretpath/two"})
	one.Description = "secretdescription"
	h.lists(one, other, cluster("b", "b", nil))
	_, count, _ := h.folder("f")
	require.Equal(t, 3, count)
	told, err := json.Marshal(h.service.Home().Page(0))
	require.NoError(t, err)
	assert.NotContains(t, string(told), "secret")
	h.service.Close()
	files, err := os.ReadDir(h.root)
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, file := range files {
		var raw []byte
		raw, err = os.ReadFile(filepath.Join(h.root, file.Name()))
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "secret", file.Name())
	}
}
