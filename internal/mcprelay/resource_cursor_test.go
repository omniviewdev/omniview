package mcprelay

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// listPage is one page of a list, as an agent reads it.
type listPage struct {
	ids          []string
	continuation string
	refused      string
}

func readListPage(t *testing.T, session *mcp.ClientSession, cursor string) listPage {
	t.Helper()
	arguments := map[string]any{"limit": 2}
	if cursor != "" {
		arguments["cursor"] = cursor
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "alpha_resource_read", Arguments: map[string]any{
		"connection_id": "route-a", "operation": "enumerate", "resource_type": "opaque/items", "arguments": arguments,
	}})
	require.NoError(t, err)
	if result.IsError {
		return listPage{refused: blockText(t, result.Content[0])}
	}
	payload, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	var read struct {
		Records []struct {
			Record struct {
				Reference struct {
					Address struct {
						ID string `json:"id"`
					} `json:"address"`
				} `json:"reference"`
			} `json:"record"`
		} `json:"records"`
		Continuation string `json:"continuation"`
	}
	require.NoError(t, json.Unmarshal(payload, &read))
	page := listPage{continuation: read.Continuation}
	for _, record := range read.Records {
		page.ids = append(page.ids, record.Record.Reference.Address.ID)
	}
	return page
}

func emptyResourceCursors(t *testing.T) {
	t.Helper()
	empty := func() {
		resourceCursors.Lock()
		defer resourceCursors.Unlock()
		clear(resourceCursors.entries)
		resourceCursors.bytes = 0
	}
	empty()
	t.Cleanup(empty)
}

// The rest of a list is read by later calls, each of which observes the plugin's catalog anew; it is gone once the catalog
// is another, and it is of its own session alone.
func TestAContinuationIsFollowedByALaterCall(t *testing.T) {
	emptyResourceCursors(t)
	h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{}, nil)
	session := h.connect(t, nil)
	first := readListPage(t, session, "")
	second := readListPage(t, session, first.continuation)
	third := readListPage(t, session, second.continuation)
	require.Empty(t, second.refused+third.refused)
	require.Equal(t, []string{"0", "1", "2", "3", "4", "5"}, append(append(first.ids, second.ids...), third.ids...))

	assert.Equal(t, continuationGone, readListPage(t, h.connect(t, nil), third.continuation).refused, "another session")
	assert.Equal(t, continuationGone, readListPage(t, session, first.continuation).refused, "a page is read once")

	provider.catalogMu.Lock()
	provider.revision = "two"
	provider.catalogMu.Unlock()
	assert.Equal(t, continuationGone, readListPage(t, session, third.continuation).refused, "the catalog is another")
}

// Pages that one agent never follows do not stop a read, and take no page of another agent.
func TestUnfollowedPagesOfOneSessionStopNoReadAndTakeNoPageOfAnother(t *testing.T) {
	emptyResourceCursors(t)
	h, _, _ := newNativeRelayHarness(t, &generatedNativeSource{}, nil)
	other, busy := h.connect(t, nil), h.connect(t, nil)
	kept := readListPage(t, other, "")
	var first, last listPage
	// Each keeps the rest of a page of 256 records: some 40 of them are all that fits.
	for i := range 201 {
		page := readListPage(t, busy, "")
		require.Empty(t, page.refused, "read %d", i)
		require.NotEmpty(t, page.continuation)
		if i == 0 {
			first = page
		}
		last = page
	}
	assert.Equal(t, continuationGone, readListPage(t, busy, first.continuation).refused, "its own oldest made room")
	assert.Equal(t, []string{"2", "3"}, readListPage(t, busy, last.continuation).ids)
	assert.Equal(t, []string{"2", "3"}, readListPage(t, other, kept.continuation).ids, "the other session keeps its page")
}

// The pages are bounded in number too, and the session that holds the most makes the room.
func TestTheSessionThatHoldsTheMostPagesMakesRoom(t *testing.T) {
	emptyResourceCursors(t)
	save := func(owner string) string {
		token, err := saveResourceCursor(resourceContinuation{owner: owner})
		require.NoError(t, err)
		return *token
	}
	held := func(token string) bool {
		var observation resource.Observation
		_, err := loadResourceCursor(token, [32]byte{}, observation)
		return err == nil
	}
	few := save("few")
	many := []string{save("many")}
	for range maxResourceCursors {
		many = append(many, save("many"))
	}
	assert.True(t, held(few))
	assert.False(t, held(many[0]))
	assert.False(t, held(many[1]))
	assert.True(t, held(many[2]))
}

// A rest that is more than all that may be kept has no continuation, and takes no page of anybody.
func TestARestTooLargeToKeepHasNoContinuation(t *testing.T) {
	emptyResourceCursors(t)
	kept, err := saveResourceCursor(resourceContinuation{owner: "few"})
	require.NoError(t, err)
	large := viewdata.HostRecord{Record: generatedRecord(resourcev2.ReadTarget{Provider: "alpha", Authority: "a", Type: "opaque/items"}, "one")}
	large.Record.Body = resourcev2.Value{Kind: "string", String: strings.Repeat("x", maxResourceCursorBytes)}
	token, err := saveResourceCursor(resourceContinuation{owner: "many", pending: []viewdata.HostRecord{large}})
	require.NoError(t, err)
	assert.Nil(t, token)
	var observation resource.Observation
	_, err = loadResourceCursor(*kept, [32]byte{}, observation)
	assert.NoError(t, err)
}
