package mcprelay

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// titlesOf are the titles of the records of Activity.
func titlesOf(h *harness) []string {
	var titles []string
	for _, record := range h.activity.Snapshot().Records {
		titles = append(titles, record.Presentation.Title)
	}
	return titles
}

// entriesOf are the entry and the tool that each audit event names.
func entriesOf(events <-chan AuditEvent) ([]string, []string) {
	var entries, tools []string
	for len(events) > 0 {
		event := <-events
		entries, tools = append(entries, event.Entry), append(tools, event.Tool)
	}
	return entries, tools
}

func TestACatalogCallsQuestionRecordAndAuditNameTheEntry(t *testing.T) {
	h, _ := cleanRig(t, nil)
	events := captureRelayAudit(h.relay)
	session := h.connect(t, nil)

	// The operation declares no question of its own, so the entry titles it.
	asked, result := answeredCall(t, h, entryParams(t, h, callToolName, deleteEntry, "route-a", removalOf(t, h)), session, true)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	require.NotEmpty(t, asked)
	for _, question := range asked {
		assert.Equal(t, "Items delete (alpha)", question.Title)
		assert.Equal(t, "alpha_resource_write", question.MCPName, "the tool that is asked about is the one that runs")
	}
	assert.Equal(t, []string{"Delete an Items (alpha)"}, titlesOf(h), "the record says what the host knows of the object")
	entries, tools := entriesOf(events)
	require.NotEmpty(t, entries)
	for i := range entries {
		assert.Equal(t, deleteEntry, entries[i])
		assert.Equal(t, "alpha_resource_write", tools[i])
	}

	// A declared question keeps its own title; the record is still the entry's.
	asked, result = answeredCall(t, h, entryParams(t, h, callToolName, cleanEntry, "route-a", cleanArguments()), session, true)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	assert.Equal(t, "Clean resources", asked[len(asked)-1].Title)
	assert.Contains(t, titlesOf(h), "Clean Items (alpha)")
}

func TestADirectCallIsTitledAndAuditedAsItWas(t *testing.T) {
	h, _ := cleanRig(t, nil)
	events := captureRelayAudit(h.relay)
	session := h.connect(t, nil)
	asked, result := answeredCall(t, h, groupChangeCall(), session, true)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	assert.Equal(t, "Clean resources", asked[len(asked)-1].Title)
	assert.Equal(t, []string{"Clean Items"}, titlesOf(h))
	entries, _ := entriesOf(events)
	require.NotEmpty(t, entries)
	for _, entry := range entries {
		assert.Empty(t, entry)
	}
}

func TestARefusedCatalogCallIsAuditedWithItsEntry(t *testing.T) {
	h := hubRig(t)
	publishPolicy(h.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "kubernetes", ConnectionID: "test"}, actions.AccessBlocked))
	})
	events := captureRelayAudit(h.relay)
	session := h.connect(t, nil)
	for _, connection := range []string{"test", ""} {
		params := entryParams(t, h, callToolName, deleteResourceEntry, connection, map[string]any{"name": "cm"})
		if connection == "" {
			args, ok := params.Arguments.(map[string]any)
			require.True(t, ok)
			args[argDigest] = strings.Repeat("0", digestBytes)
		}
		_, failed := callNow(t, session, params)
		require.True(t, failed)
		entries, _ := entriesOf(events)
		assert.Equal(t, []string{deleteResourceEntry}, entries)
	}
}

// A title of a plugin reaches the question and the record cleaned and capped.
func TestAHostileTitleOfAnEntryIsCleanedAndCapped(t *testing.T) {
	for name, label := range map[string]string{
		"controls":     "Wipe\x1b[31m\u202e\n\tall\u200b of it",
		"10,000 runes": "Wipe " + strings.Repeat("é ", 5_000),
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarnessWith(t, func(o *Options) {
				hub, ok := o.Connections.(*hubFake)
				require.True(t, ok)
				d := optedIn(actionDescriptor("wipe", sdkaction.ScopeConnection, sdkaction.EffectWrite, nil, ""))
				d.Label = label
				hub.declared["kubernetes"] = append(hub.declared["kubernetes"], d)
			})
			publishPolicy(h.relay, func(c *Config) {
				c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
			})
			serveCall(h)
			session := h.connect(t, nil)
			asked, result := answeredCall(t, h,
				entryParams(t, h, callToolName, "kubernetes/connection-action/wipe", "test", map[string]any{"name": "a"}), session, true)
			require.False(t, result.IsError, blockText(t, result.Content[0]))
			require.Len(t, asked, 1)
			titles := titlesOf(h)
			require.Len(t, titles, 1)
			for _, title := range []string{asked[0].Title, titles[0]} {
				assert.True(t, strings.HasPrefix(title, "Wipe"), title)
				assert.True(t, strings.HasSuffix(title, " (Kubernetes)"), title)
				assert.LessOrEqual(t, utf8.RuneCountInString(title), maxTitleRunes+maxTitleOwnerRunes+3, title)
				assert.False(t, strings.ContainsFunc(title, func(r rune) bool { return !unicode.IsPrint(r) }), "%q", title)
			}
		})
	}
}

// incarnated is the lazy provider whose objects say which one of their name they are, so that the host can read the one
// that a delete names.
type incarnated struct{ *lazyCatalogProvider }

func (p incarnated) Get(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
	record, err := p.lazyCatalogProvider.Get(ctx, request)
	uid := "uid-" + request.Reference.Address.ID
	record.Reference.Incarnation = &uid
	return record, err
}

func (p incarnated) Mutate(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
	record, err := p.lazyCatalogProvider.Mutate(ctx, request)
	uid := "uid-" + request.Reference.Address.ID
	record.Reference.Incarnation = &uid
	return record, err
}

// Ten deletes through the catalog are ten records that name ten objects: the Stop question of each is made from its own.
func TestTheRecordOfACatalogCallNamesItsObject(t *testing.T) {
	h, _ := entriesRig(t, &generatedNativeSource{gets: true, writes: true}, func(p *lazyCatalogProvider) any { return incarnated{p} })
	serveCall(h)
	session := h.connect(t, nil)
	var want []string
	for i := range 10 {
		id := fmt.Sprintf("item-%d", i)
		arguments := removalOf(t, h)
		reference, ok := arguments["reference"].(resourcev2.ResourceReference)
		require.True(t, ok)
		reference.Address.ID = id
		arguments["reference"] = reference
		_, result := answeredCall(t, h, entryParams(t, h, callToolName, deleteEntry, "route-a", arguments), session, true)
		require.False(t, result.IsError, blockText(t, result.Content[0]))
		want = append(want, "Delete Items "+id+" (alpha)")
	}
	assert.ElementsMatch(t, want, titlesOf(h))
}
