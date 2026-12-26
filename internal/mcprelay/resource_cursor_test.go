package mcprelay

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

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

// refusesToGoOn is the provider whose source no longer takes its own page token, as a cluster's does after a few minutes.
type refusesToGoOn struct {
	*lazyCatalogProvider
	code *string
}

func (p refusesToGoOn) Enumerate(ctx context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	if request.Cursor != nil {
		return resourcev2.SourcePage{}, resourcev2.NewError(*p.code, "the token of the source ran out")
	}
	return p.lazyCatalogProvider.Enumerate(ctx, request)
}

// A list that its source cannot go on with is read again from the start, and the agent hears that. A read that brought no
// continuation keeps the word for its own failure.
func TestASourceThatCannotGoOnSaysToReadAgain(t *testing.T) {
	code := codeResetRequired
	h, _, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{}, nil, func(p *lazyCatalogProvider) any {
		return refusesToGoOn{lazyCatalogProvider: p, code: &code}
	})
	session := h.connect(t, nil)
	follow := func(cursor string, limit int) string {
		t.Helper()
		arguments := map[string]any{"limit": limit}
		if cursor != "" {
			arguments["cursor"] = cursor
		}
		text, failed := callText(t, session, "alpha_resource_read", map[string]any{
			"connection_id": "route-a", "operation": "enumerate", "resource_type": "opaque/items", "arguments": arguments,
		})
		require.True(t, failed, text)
		return text
	}
	for _, each := range []string{codeResetRequired, codeContinuationExpired} {
		code = each
		// The rest of the first page of the source is read from what is held, and the next one is asked of the source.
		assert.Equal(t, continuationGone, follow(readListPage(t, session, "").continuation, 500), each)
	}
	code = codeResetRequired
	assert.Equal(t, targetChanged, follow("", 500))
}

// The pages of a session that ended hold what a plugin answered: none is kept, not even by a read that ends after it.
func TestThePagesOfAnEndedSessionAreDropped(t *testing.T) {
	emptyResourceCursors(t)
	h, _, _ := newNativeRelayHarness(t, &generatedNativeSource{}, nil)
	ending, staying := h.connect(t, nil), h.connect(t, nil)
	require.NotEmpty(t, readListPage(t, ending, "").continuation)
	require.NotEmpty(t, readListPage(t, staying, "").continuation)
	count := func() int {
		resourceCursors.Lock()
		defer resourceCursors.Unlock()
		return len(resourceCursors.entries)
	}
	require.Equal(t, 2, count())
	require.NoError(t, ending.Close())
	require.Eventually(t, func() bool { return count() == 1 }, 10*time.Second, 5*time.Millisecond)

	ended, end := context.WithCancel(t.Context())
	end()
	token, err := saveResourceCursor(resourceContinuation{owner: "c" + cursorOwnerSeparator + "s", lifetime: ended})
	require.NoError(t, err)
	assert.Nil(t, token)
	assert.Equal(t, 1, count())
}
