package actions

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// catalogFamily is a family whose tools a test sets, and whose change it can tell.
type catalogFamily struct {
	id   string
	mu   sync.Mutex
	tool []MCPHostTool
	subs map[int]func()
	next int
}

func newCatalogFamily(id string, tools ...MCPHostTool) *catalogFamily {
	return &catalogFamily{id: id, mu: sync.Mutex{}, tool: tools, subs: map[int]func(){}, next: 0}
}

func (f *catalogFamily) ID() string   { return f.id }
func (f *catalogFamily) Name() string { return "Fixture family" }

func (f *catalogFamily) Tools() []MCPHostTool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]MCPHostTool(nil), f.tool...)
}

func (f *catalogFamily) Subscribe(changed func()) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.next
	f.next++
	f.subs[id] = changed
	return func() {
		f.mu.Lock()
		delete(f.subs, id)
		f.mu.Unlock()
	}
}

// set replaces the tools and tells the subscribers, as a family does after it changed.
func (f *catalogFamily) set(tools ...MCPHostTool) {
	f.mu.Lock()
	f.tool = tools
	subs := make([]func(), 0, len(f.subs))
	for _, changed := range f.subs {
		subs = append(subs, changed)
	}
	f.mu.Unlock()
	for _, changed := range subs {
		changed()
	}
}

func (f *catalogFamily) subscribers() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}

func catalogTool(id string) MCPHostTool {
	return MCPHostTool{
		Descriptor: sdkaction.Descriptor{
			ID: id, Label: "Fixture", Description: "A fixture tool.", Icon: "", Scope: sdkaction.ScopePlugin, Streaming: false, Effect: sdkaction.EffectRead,
			ParamsSchema: sdkaction.Schema{Properties: nil, Required: nil, Description: "", AdditionalProperties: new(false)}.Ptr(), OutputSchema: nil, Hidden: false,
			Group: "", Order: 0, Confirmation: nil, Availability: nil, Cancellation: "", DeadlineSeconds: 0, ProgressSchema: nil, Idempotent: true, OpenWorld: false,
			Keybinding: "", Presentation: nil, Bulk: false, Preview: "", Follows: nil, MinIntervalMs: 0, ConnectionOwner: "",
		},
		Handler:          func(context.Context, json.RawMessage) (MCPHostResult, error) { return MCPHostResult{}, nil },
		NativeOperations: nil,
	}
}

func catalogPaletteTool(id string) MCPHostTool {
	tool := catalogTool(id)
	tool.Presentation = &sdkaction.Presentation{Primary: false, Palette: new(true), Agent: nil}
	return tool
}

func hubEntryOf(id string) HubEntry {
	entry := DeleteHubEntry()
	entry.Descriptor.ID = id
	return entry
}

func listedIDs(entries []HostEntry) []string {
	ids := make([]string, len(entries))
	for i := range entries {
		ids[i] = entries[i].Descriptor.ID
	}
	return ids
}

func TestOneCallListsTheHubsDeleteAndEveryFamilysTools(t *testing.T) {
	dev := newCatalogFamily(ident.HostPlugin, catalogTool("omniview/dev.plugins.v1"), catalogTool("omniview/dev.load.v1"))
	graph := newCatalogFamily(ident.HostPlugin, catalogTool("omniview/graph.find.v1"))
	catalog := NewHostCatalog(dev, graph)
	t.Cleanup(catalog.Close)
	require.NoError(t, catalog.RegisterHub(DeleteHubEntry()))

	entries, revision := catalog.List()
	require.Equal(t, []string{DeleteActionID, "omniview/dev.load.v1", "omniview/dev.plugins.v1", "omniview/graph.find.v1"}, listedIDs(entries))
	require.Equal(t, HostRevision(1), revision)
	require.Equal(t, RunnerHub, entries[0].Runner)
	require.Empty(t, entries[0].Family)
	for _, entry := range entries[1:] {
		require.Equal(t, RunnerFamily, entry.Runner)
		require.Equal(t, ident.HostPlugin, entry.Family)
	}
	for _, entry := range entries {
		digest, err := sdkaction.DescriptorDigest(entry.Descriptor)
		require.NoError(t, err)
		require.Equal(t, digest, entry.Digest)
		require.Equal(t, entry.ID.String(), entry.Descriptor.ID)
	}
}

func TestTheDeleteDescriptorIsDeclaredOnceInGo(t *testing.T) {
	entry := DeleteHubEntry()
	d := entry.Descriptor
	parsed, err := ident.ParseHostActionID(DeleteActionID)
	require.NoError(t, err)
	require.Equal(t, DeleteActionID, parsed.String())
	require.Equal(t, DeleteActionID, d.ID)
	require.NoError(t, sdkaction.Validate(d))
	require.Equal(t, sdkaction.ScopeInstance, d.Scope)
	require.Equal(t, sdkaction.EffectDestructive, d.Effect)
	require.True(t, d.Bulk)
	require.False(t, d.Streaming)
	require.NotNil(t, d.Confirmation)
	require.NotEmpty(t, d.Confirmation.Title)
	require.NotEmpty(t, d.Confirmation.Message)
	// Params come from the review, not a form: the schema is closed and empty.
	require.NotNil(t, d.ParamsSchema)
	require.Empty(t, d.ParamsSchema.Properties)
	require.NotNil(t, d.ParamsSchema.AdditionalProperties)
	require.False(t, *d.ParamsSchema.AdditionalProperties)
	// An agent is offered a delete by the relay's resource lane, never by this entry, and the palette default of an instance action holds.
	require.NotNil(t, d.Presentation)
	require.NotNil(t, d.Presentation.Agent)
	require.False(t, *d.Presentation.Agent)
	require.Nil(t, d.Presentation.Palette)
	require.False(t, MCPEligible(&d))
	require.False(t, paletteDeclared(&d))
}

func TestAFamilysChangeReadsItAgainAndMovesTheRevisionOnlyWhenTheListChanged(t *testing.T) {
	family := newCatalogFamily(ident.HostPlugin, catalogTool("omniview/fixture.one.v1"))
	catalog := NewHostCatalog(family)
	t.Cleanup(catalog.Close)
	var told int
	stop := catalog.Subscribe(func() { told++ })
	defer stop()
	_, first := catalog.List()

	family.set(catalogTool("omniview/fixture.one.v1")) // Said changed, and declares the same.
	_, same := catalog.List()
	require.Equal(t, first, same)
	require.Zero(t, told)

	family.set(catalogTool("omniview/fixture.one.v1"), catalogTool("omniview/fixture.two.v1"))
	entries, moved := catalog.List()
	require.Equal(t, []string{"omniview/fixture.one.v1", "omniview/fixture.two.v1"}, listedIDs(entries))
	require.Equal(t, first+1, moved)
	require.Equal(t, 1, told)

	changed := catalogTool("omniview/fixture.two.v1")
	changed.Label = "Another label"
	family.set(changed)
	entries, again := catalog.List()
	require.Equal(t, []string{"omniview/fixture.two.v1"}, listedIDs(entries))
	require.Equal(t, "Another label", entries[0].Descriptor.Label)
	require.Equal(t, moved+1, again)
	require.Equal(t, 2, told)
}

func TestACatalogLeavesItsFamiliesWhenClosed(t *testing.T) {
	family := newCatalogFamily(ident.HostPlugin, catalogTool("omniview/fixture.one.v1"))
	catalog := NewHostCatalog(family)
	require.Equal(t, 1, family.subscribers())
	catalog.Close()
	require.Zero(t, family.subscribers())
	family.set()
	entries, _ := catalog.List()
	require.Equal(t, []string{"omniview/fixture.one.v1"}, listedIDs(entries))
	require.Error(t, catalog.RegisterHub(DeleteHubEntry()))
}

func TestACatalogDropsADescriptorThatFailsTheChecksAndKeepsTheOthers(t *testing.T) {
	noEffect := catalogTool("omniview/fixture.noeffect.v1")
	noEffect.Effect = ""
	noScope := catalogTool("omniview/fixture.noscope.v1")
	noScope.Scope = ""
	noHandler := catalogTool("omniview/fixture.nohandler.v1")
	noHandler.Handler = nil
	family := newCatalogFamily(ident.HostPlugin, noEffect, noScope, noHandler, catalogTool("omniview/fixture.good.v1"))
	catalog := NewHostCatalog(family)
	t.Cleanup(catalog.Close)
	entries, _ := catalog.List()
	require.Equal(t, []string{"omniview/fixture.good.v1"}, listedIDs(entries))
}

func TestAnIdThatIsNotAHostIdIsNotListed(t *testing.T) {
	var tools []MCPHostTool
	for _, id := range []string{
		"fixture_echo", "host/delete", "omniview/Delete.v1", "omniview/fixture.echo", "omniview/fixture.echo.v0", "omniview/fixture.echo.v01",
		"omniview/fixture.echo.v1/", " omniview/fixture.echo.v1", "omniview/fixture.v1", "omniview/fixture..v1", "",
	} {
		tools = append(tools, catalogTool(id))
	}
	catalog := NewHostCatalog(newCatalogFamily(ident.HostPlugin, tools...))
	t.Cleanup(catalog.Close)
	entries, revision := catalog.List()
	require.Empty(t, entries)
	require.Zero(t, revision)
	require.Error(t, catalog.RegisterHub(hubEntryOf("host/delete")))
	require.Error(t, catalog.RegisterHub(hubEntryOf("omniview/Delete.v1")))
}

// A name in MCP does not say which id it came from. Two majors of one area and verb, and two ids that differ only where an underscore falls, write one name:
// neither entry is listed, as the relay refuses both.
func TestTwoIdsOfOneMCPNameAreBothRefused(t *testing.T) {
	first := newCatalogFamily(ident.HostPlugin, catalogTool("omniview/fixture.echo.v1"), catalogTool("omniview/fixture_a.b.v1"), catalogTool("omniview/fixture.alone.v1"))
	second := newCatalogFamily(ident.HostPlugin, catalogTool("omniview/fixture.echo.v2"), catalogTool("omniview/fixture.a_b.v1"))
	catalog := NewHostCatalog(first, second)
	t.Cleanup(catalog.Close)
	entries, _ := catalog.List()
	require.Equal(t, []string{"omniview/fixture.alone.v1"}, listedIDs(entries))

	// The conflict ends with one of them.
	second.set(catalogTool("omniview/fixture.a_b.v1"))
	entries, _ = catalog.List()
	require.Equal(t, []string{"omniview/fixture.alone.v1", "omniview/fixture.echo.v1"}, listedIDs(entries))
}

// The relay refuses a family's delete in nameTool; the catalog holds the same rule whichever comes first, the family's read or the hub's registration.
func TestAFamilyCannotListTheHubsDeleteWhicheverCameFirst(t *testing.T) {
	family := newCatalogFamily(ident.HostPlugin, catalogTool(DeleteActionID), catalogTool("omniview/fixture.echo.v1"))
	catalog := NewHostCatalog(family)
	t.Cleanup(catalog.Close)
	entries, _ := catalog.List()
	require.Equal(t, []string{"omniview/fixture.echo.v1"}, listedIDs(entries), "no delete before the hub registers it")

	require.NoError(t, catalog.RegisterHub(DeleteHubEntry()))
	entries, _ = catalog.List()
	require.Equal(t, []string{DeleteActionID, "omniview/fixture.echo.v1"}, listedIDs(entries))
	require.Equal(t, RunnerHub, entries[0].Runner)

	// A later read of the family is held to the same rule.
	family.set(catalogTool(DeleteActionID), catalogTool("omniview/fixture.echo.v1"), catalogTool("omniview/fixture.more.v1"))
	entries, _ = catalog.List()
	require.Equal(t, []string{DeleteActionID, "omniview/fixture.echo.v1", "omniview/fixture.more.v1"}, listedIDs(entries))
	require.Equal(t, RunnerHub, entries[0].Runner)
}

func TestAFamilyToolCannotTakeTheNameOfAHubEntry(t *testing.T) {
	catalog := NewHostCatalog(newCatalogFamily(ident.HostPlugin, catalogTool("omniview/resource.delete.v2"), catalogTool("omniview/fixture.echo.v1")))
	t.Cleanup(catalog.Close)
	require.NoError(t, catalog.RegisterHub(DeleteHubEntry()))
	entries, _ := catalog.List()
	require.Equal(t, []string{DeleteActionID, "omniview/fixture.echo.v1"}, listedIDs(entries))
}

func TestAHubEntryIsRefusedWhenItBreaksTheRules(t *testing.T) {
	catalog := NewHostCatalog()
	t.Cleanup(catalog.Close)
	require.NoError(t, catalog.RegisterHub(DeleteHubEntry()))

	streaming := hubEntryOf("omniview/fixture.stream.v1")
	streaming.Descriptor.Streaming = true
	invalid := hubEntryOf("omniview/fixture.invalid.v1")
	invalid.Descriptor.Effect = ""
	for name, entry := range map[string]HubEntry{
		"the same id twice":                 DeleteHubEntry(),
		"the name of another hub entry":     hubEntryOf("omniview/resource.delete.v2"),
		"an id that is not a host id":       hubEntryOf("resource.delete"),
		"a descriptor the SDK refuses":      invalid,
		"a stream":                          streaming,
		"an id that does not round trip":    hubEntryOf("omniview/fixture.echo.v1 "),
		"an id with a plugin's own prefix":  hubEntryOf("plugin/fixture.echo.v1"),
		"an id of another namespace's form": hubEntryOf("omniview.fixture.echo.v1"),
	} {
		require.Error(t, catalog.RegisterHub(entry), name)
	}
	entries, revision := catalog.List()
	require.Equal(t, []string{DeleteActionID}, listedIDs(entries))
	require.Equal(t, HostRevision(1), revision)
}

func TestTheHubsEntriesStayInTheOrderTheyWereRegistered(t *testing.T) {
	catalog := NewHostCatalog(newCatalogFamily(ident.HostPlugin, catalogTool("omniview/fixture.echo.v1")))
	t.Cleanup(catalog.Close)
	require.NoError(t, catalog.RegisterHub(hubEntryOf("omniview/resource.apply.v1")))
	require.NoError(t, catalog.RegisterHub(DeleteHubEntry()))
	entries, _ := catalog.List()
	require.Equal(t, []string{"omniview/resource.apply.v1", DeleteActionID, "omniview/fixture.echo.v1"}, listedIDs(entries))
}

func TestAListedEntryCannotBeChangedThroughTheDescriptorTheFamilyKept(t *testing.T) {
	tool := catalogTool("omniview/fixture.echo.v1")
	family := newCatalogFamily(ident.HostPlugin, tool)
	catalog := NewHostCatalog(family)
	t.Cleanup(catalog.Close)
	*tool.ParamsSchema.AdditionalProperties = true
	entries, _ := catalog.List()
	require.False(t, *entries[0].Descriptor.ParamsSchema.AdditionalProperties)
}

func TestWhoMayListTheHostEntries(t *testing.T) {
	window := invocation.ForWindow(func(string) application.Window { return nil }, "", nil)
	catalog := NewHostCatalog(newCatalogFamily(ident.HostPlugin, catalogTool("omniview/fixture.echo.v1"), catalogPaletteTool("omniview/fixture.open.v1")))
	t.Cleanup(catalog.Close)
	require.NoError(t, catalog.RegisterHub(DeleteHubEntry()))
	for _, tc := range []struct {
		scope *invocation.Scope
		may   bool
	}{
		{invocation.NewScope(invocation.KindHost), true},
		{window, true},
		{invocation.ForAgent("session-1"), false},
		{invocation.ForPluginUI("plugin-a", window.Principal()), false},
		{invocation.ForPlugin("plugin-a"), false},
		{invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "plugin-a", "connection-a")), false},
	} {
		kind := tc.scope.Principal().Kind()
		t.Run(string(kind), func(t *testing.T) {
			entries, revision, err := catalog.Visible(kind)
			if !tc.may {
				require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
				require.Nil(t, entries)
				require.Zero(t, revision)
				return
			}
			require.NoError(t, err)
			// The hub's entry, and a family's tool only when it opts into the palette: a handler of a family is not one a window can run.
			require.Equal(t, []string{DeleteActionID, "omniview/fixture.open.v1"}, listedIDs(entries))
			require.Equal(t, HostRevision(1), revision)
		})
	}
}

func TestListHostAnswersAWindowTheHubsEntriesAndNoFamilyTool(t *testing.T) {
	catalog := NewHostCatalog(newCatalogFamily(ident.HostPlugin, catalogTool("omniview/fixture.echo.v1")))
	t.Cleanup(catalog.Close)
	require.NoError(t, catalog.RegisterHub(DeleteHubEntry()))
	window := &wailsTestNativePage{Window: nil}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(register func(application.Window)) { register(window) }))
	windows := invocation.NewAuthenticatedWindows(realm)
	service := NewService(&wailsLaneController{Hub: nil, bulk: nil, retry: nil, delete: nil, withdrawDelete: nil, command: nil}, windows, nil, catalog)
	ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())

	encoded, err := service.ListHost(ctx)
	require.NoError(t, err)
	var answer struct {
		Revision uint64 `json:"revision"`
		Entries  []struct {
			Descriptor sdkaction.Descriptor `json:"descriptor"`
			Digest     string               `json:"digest"`
		} `json:"entries"`
	}
	require.NoError(t, json.Unmarshal([]byte(encoded), &answer))
	require.Equal(t, uint64(1), answer.Revision)
	require.Len(t, answer.Entries, 1)
	require.Equal(t, DeleteActionID, answer.Entries[0].Descriptor.ID)
	digest, err := sdkaction.DescriptorDigest(answer.Entries[0].Descriptor)
	require.NoError(t, err)
	require.Equal(t, digest, answer.Entries[0].Digest)

	// A call that is not an authenticated window's is refused before the list is read.
	_, err = service.ListHost(t.Context())
	requireActionBindingCode(t, err, "FORBIDDEN")
}

func TestListHostWithNoEntriesIsAnEmptyList(t *testing.T) {
	encoded, err := encodeHostCatalog(nil, 0)
	require.NoError(t, err)
	require.JSONEq(t, `{"revision":0,"entries":[]}`, encoded)
}

func hostBenchmarkFamily(count int) *catalogFamily {
	tools := make([]MCPHostTool, count)
	for i := range tools {
		tools[i] = catalogTool("omniview/fixture.verb" + strconv.Itoa(i) + ".v1")
	}
	return newCatalogFamily(ident.HostPlugin, tools...)
}

func benchmarkHostCatalog(b *testing.B, family *catalogFamily) *HostCatalog {
	b.Helper()
	catalog := NewHostCatalog(family)
	b.Cleanup(catalog.Close)
	for i := range 5 {
		require.NoError(b, catalog.RegisterHub(hubEntryOf("omniview/hub.verb"+strconv.Itoa(i)+".v1")))
	}
	return catalog
}

// A warm list is a copy of one slice header's worth of entries under a lock: it makes no allocation for an entry.
func BenchmarkHostCatalogList(b *testing.B) {
	catalog := benchmarkHostCatalog(b, hostBenchmarkFamily(200))
	b.ReportAllocs()
	for b.Loop() {
		entries, _ := catalog.List()
		if len(entries) != 205 {
			b.Fatal("the list lost entries")
		}
	}
}

// Observe is the read of a family after it said it changed: its tools checked again, the list made again.
func BenchmarkHostCatalogObserve(b *testing.B) {
	family := hostBenchmarkFamily(200)
	catalog := benchmarkHostCatalog(b, family)
	state := catalog.families[0]
	b.ReportAllocs()
	for b.Loop() {
		catalog.reread(state)
	}
}
