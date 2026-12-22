package plugin

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
)

const readTestOwner = `{"schemaVersion":1,"id":"owner","points":[{"id":"slot","label":"Inspect","kind":"view","placement":"detail-tab","protocol":"owner/view@1","fields":{"rank":"number","kind":"string","flavor":"string"},"optional":["kind","flavor"],"read":{"id":"owner/near@2","row":{"num":"number","name":"string"}},"contract":{"package":"@example/points","version":"1.4.0-rc.1+dev.003","export":"slot"}},{"id":"side","label":"Side","kind":"view","placement":"sidebar","protocol":"owner/side@1","fields":{},"contract":{"package":"@example/points","version":"1.4.0-rc.1+dev.003","export":"side"}}],"offers":[],"bindings":[]}`

func TestDeclaredReadsIndex(t *testing.T) {
	reads, err := declaredReads([]byte(readTestOwner))
	require.NoError(t, err)
	require.Equal(t, map[string]declaredRead{
		"slot": {ID: "owner/near@2", Row: map[string]string{"name": "string", "num": "number"}},
	}, reads, "a point that declares no read is not in the index")

	wide := func(n int) string {
		fields := make([]string, n)
		for i := range fields {
			fields[i] = fmt.Sprintf(`"n%d":"number"`, i)
		}
		return strings.Replace(readTestOwner, `"row":{"num":"number","name":"string"}`, `"row":{`+strings.Join(fields, ",")+`}`, 1)
	}
	points := func(n int) string {
		list := make([]string, n)
		for i := range list {
			list[i] = fmt.Sprintf(`{"id":"p%d"}`, i)
		}
		return `{"points":[` + strings.Join(list, ",") + `]}`
	}
	for name, ok := range map[string]struct {
		manifest string
		reads    int
	}{
		"64 row fields": {wide(64), 1},
		"1024 points":   {points(extmanifest.MaxItems), 0},
		"no points":     {`{"schemaVersion":1}`, 0},
	} {
		got, decodeErr := declaredReads([]byte(ok.manifest))
		require.NoError(t, decodeErr, name)
		require.Len(t, got, ok.reads, name)
	}
	for name, bad := range map[string]string{
		"a list row type":   strings.Replace(readTestOwner, `"num":"number"`, `"num":"list"`, 1),
		"a boolean row":     strings.Replace(readTestOwner, `"num":"number"`, `"num":"boolean"`, 1),
		"65 row fields":     wide(65),
		"an empty row":      strings.Replace(readTestOwner, `"row":{"num":"number","name":"string"}`, `"row":{}`, 1),
		"an unnamed field":  strings.Replace(readTestOwner, `"num":"number"`, `"a b":"number"`, 1),
		"no read ID":        strings.Replace(readTestOwner, `"id":"owner/near@2"`, `"id":""`, 1),
		"1025 points":       points(extmanifest.MaxItems + 1),
		"an unknown member": strings.Replace(readTestOwner, `"offers":[]`, `"offers":[],"extra":{"a":[1,2]}`, 1),
		"a duplicate point": strings.Replace(readTestOwner, `"id":"side"`, `"id":"slot"`, 1),
		"a bad point ID":    strings.Replace(readTestOwner, `"id":"side"`, `"id":"../side"`, 1),
		"a duplicate name":  strings.Replace(readTestOwner, `"flavor":"string"}`, `"flavor":"string","flavor":"number"}`, 1),
		"not JSON":          `{`,
		"empty":             ``,
		"over the limit":    readTestOwner + strings.Repeat(" ", extensionManifestLimit),
	} {
		_, refusal := declaredReads([]byte(bad))
		require.ErrorIs(t, refusal, errExtensionUnavailable, name)
	}
}

func readFixture(t *testing.T) (*pluginManager, extensionread.Binding) {
	t.Helper()
	t.Setenv("OMNIVIEW_DISABLE_UI_EXTENSIONS", "")
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(extensionPackage(t, "owner", readTestOwner, tarEntry{name: "assets/entry.js", mode: 0644, body: "page"}))
	require.NoError(t, err)
	installExtension(t, pm, "peer")
	return pm, extensionread.Binding{
		Point: "owner/slot", Offer: "peer/peer-view", Read: "owner/near@2",
		OwnerGeneration: extensionGeneration(t, pm, "owner"), ContributorGeneration: extensionGeneration(t, pm, "peer"),
	}
}

func TestResolveExtensionReadRefusesRetiredGenerations(t *testing.T) {
	pm, key := readFixture(t)
	resolve := func(key extensionread.Binding) extensionread.Contract {
		t.Helper()
		c, ok := pm.ResolveExtensionRead(key)
		require.True(t, ok, "a running owner and peer with a declared read need no grant, no pin and no signature")
		require.Equal(t, "owner/near@2", c.Operation)
		require.Equal(t, map[string]string{"name": "string", "num": "number"}, c.Row)
		require.NoError(t, c.OwnerLife.Err())
		require.NoError(t, c.ContributorLife.Err())
		return c
	}
	deny := func(key extensionread.Binding, why string) {
		t.Helper()
		c, ok := pm.ResolveExtensionRead(key)
		require.False(t, ok, why)
		require.Equal(t, extensionread.Contract{}, c, why)
	}
	before := resolve(key)

	// A binding names exactly two loads and one declared read. Nothing else resolves.
	for why, forge := range map[string]func(*extensionread.Binding){
		"another read":        func(k *extensionread.Binding) { k.Read = "owner/near@3" },
		"no read":             func(k *extensionread.Binding) { k.Read = "" },
		"another point":       func(k *extensionread.Binding) { k.Point = "owner/side" },
		"an undeclared point": func(k *extensionread.Binding) { k.Point = "owner/absent" },
		"another owner":       func(k *extensionread.Binding) { k.Point = "peer/slot" },
		"swapped generations": func(k *extensionread.Binding) {
			k.OwnerGeneration, k.ContributorGeneration = k.ContributorGeneration, k.OwnerGeneration
		},
		"the contributor's generation": func(k *extensionread.Binding) { k.OwnerGeneration = k.ContributorGeneration },
		"the owner's generation":       func(k *extensionread.Binding) { k.ContributorGeneration = k.OwnerGeneration },
		"no owner generation":          func(k *extensionread.Binding) { k.OwnerGeneration = "" },
		"no contributor generation":    func(k *extensionread.Binding) { k.ContributorGeneration = "" },
		"an unknown contributor":       func(k *extensionread.Binding) { k.Offer = "nobody/peer-view" },
		"a reserved owner":             func(k *extensionread.Binding) { k.Point = "host/slot" },
		"an endpoint that is no ID":    func(k *extensionread.Binding) { k.Offer = "peer" },
	} {
		forged := key
		forge(&forged)
		deny(forged, why)
	}

	// The contributor reloads: the answer of the old load, and any read still waiting for it, are fenced.
	_, err := pm.ReloadPlugin("peer")
	require.NoError(t, err)
	require.ErrorIs(t, before.ContributorLife.Err(), context.Canceled, "a reload cancels the reads blocked on the old contributor")
	require.NoError(t, before.OwnerLife.Err(), "and leaves the owner's alone")
	deny(key, "the old contributor generation")
	key.ContributorGeneration = extensionGeneration(t, pm, "peer")
	after := resolve(key)

	// So does the owner's.
	_, err = pm.ReloadPlugin("owner")
	require.NoError(t, err)
	require.ErrorIs(t, after.OwnerLife.Err(), context.Canceled)
	require.NoError(t, after.ContributorLife.Err())
	deny(key, "the old owner generation")
	key.OwnerGeneration = extensionGeneration(t, pm, "owner")
	resolve(key)
}

func TestResolveExtensionReadDecodesTheOwnerManifestOncePerLoad(t *testing.T) {
	pm, key := readFixture(t)
	c, ok := pm.ResolveExtensionRead(key)
	require.True(t, ok)
	require.Equal(t, map[string]string{"name": "string", "num": "number"}, c.Row)
	edited := strings.Replace(readTestOwner, `"num":"number"`, `"count":"number"`, 1)
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/assets/extensions.v1.json", []byte(edited), 0644))
	c, ok = pm.ResolveExtensionRead(key)
	require.True(t, ok)
	require.Equal(t, map[string]string{"name": "string", "num": "number"}, c.Row, "a file edited in place does not change what this load can read")
	_, err := pm.ReloadPlugin("owner")
	require.NoError(t, err)
	key.OwnerGeneration = extensionGeneration(t, pm, "owner")
	c, ok = pm.ResolveExtensionRead(key)
	require.True(t, ok)
	require.Equal(t, map[string]string{"name": "string", "count": "number"}, c.Row, "the next load reads the file again")
}

// A read is answered from the manifest the window was given, not from whatever the file holds when the read is first asked.
func TestResolveExtensionReadRefusesAFileThatIsNotTheOneThatWasPublished(t *testing.T) {
	pm, key := readFixture(t)
	widened := strings.Replace(readTestOwner, `"num":"number"`, `"num":"number","secret":"string"`, 1)
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/assets/extensions.v1.json", []byte(widened), 0644))

	_, ok := pm.ResolveExtensionRead(key)
	require.False(t, ok, "edited in place before the first read")
}

func TestResolveExtensionReadRefusesALoadThatPublishedNoManifest(t *testing.T) {
	pm, key := readFixture(t)
	_, err := pm.ReloadPlugin("owner")
	require.NoError(t, err)
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/assets/extensions.v1.json", []byte(strings.Repeat(" ", extensionManifestLimit+1)), 0644))
	key.OwnerGeneration = extensionGeneration(t, pm, "owner")
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/assets/extensions.v1.json", []byte(readTestOwner), 0644))

	_, ok := pm.ResolveExtensionRead(key)
	require.False(t, ok, "nothing was published for the load")
}

func TestDisablingAContributorFencesItsReadsBeforeAnythingIsAnnounced(t *testing.T) {
	pm, key := readFixture(t)
	c, ok := pm.ResolveExtensionRead(key)
	require.True(t, ok)
	// The contributor's reads end before the window is told or its provider is torn down.
	notified := false
	pm.emitter = extensionEventFunc(func(event string, _ ...any) {
		if event == "plugin/enablement_changed" {
			notified = true
			require.ErrorIs(t, c.ContributorLife.Err(), context.Canceled, "fence before notifying or tearing down")
		}
	})
	_, err := pm.SetPluginEnabled("peer", false)
	require.NoError(t, err)
	require.True(t, notified)
	require.NoError(t, c.OwnerLife.Err())
	_, ok = pm.ResolveExtensionRead(key)
	require.False(t, ok)
}
