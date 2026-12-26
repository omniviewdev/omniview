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

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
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
	if request.Cursor != nil && *p.code != "" {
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

// A read that could not fetch the next page of the source gave out nothing: the same continuation reads from the same place.
func TestAContinuationWhoseFetchFailedIsKept(t *testing.T) {
	code := codeUnavailable
	h, _, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{}, nil, func(p *lazyCatalogProvider) any {
		return refusesToGoOn{lazyCatalogProvider: p, code: &code}
	})
	session := h.connect(t, nil)
	cursor := readListPage(t, session, "").continuation
	arguments := map[string]any{"connection_id": "route-a", "operation": "enumerate", "resource_type": "opaque/items",
		"arguments": map[string]any{"limit": 500, "cursor": cursor}}
	text, failed := callText(t, session, "alpha_resource_read", arguments)
	require.True(t, failed, text)
	require.NotEqual(t, continuationGone, text)

	code = ""
	next := readListPage(t, session, cursor)
	require.Empty(t, next.refused)
	require.Equal(t, []string{"2", "3"}, next.ids)
	assert.Equal(t, continuationGone, readListPage(t, session, cursor).refused, "a page that was given is not given again")
}

// largeObjects is the provider whose objects of some ids are large.
type largeObjects struct {
	*lazyCatalogProvider
	sizes map[string]int
}

func (p largeObjects) Enumerate(ctx context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	page, err := p.lazyCatalogProvider.Enumerate(ctx, request)
	for i := range page.Records {
		if size := p.sizes[page.Records[i].Reference.Address.ID]; size > 0 {
			page.Records[i].Body = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
				"data": {Kind: "string", String: strings.Repeat("a few words ", size/12)},
			}}
		}
	}
	return page, err
}

// An object that no reply holds is named and left out, wherever it stands in its page, and the list goes on.
func TestAnObjectTooLargeForAReplyDoesNotEndTheList(t *testing.T) {
	// 16 KiB is just over what a reply of 32 KiB holds, as it holds a record twice; 300 KiB is over every reply.
	sizes := map[string]int{"1": 16 << 10, "3": 300 << 10, "8": 16 << 10, "9": 300 << 10}
	h, _, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{}, nil, func(p *lazyCatalogProvider) any {
		return largeObjects{lazyCatalogProvider: p, sizes: sizes}
	})
	session := h.connect(t, nil)
	type record struct {
		Record struct {
			Reference struct {
				Address struct {
					ID string `json:"id"`
				} `json:"address"`
			} `json:"reference"`
		} `json:"record"`
		LeftOut string `json:"leftOut"`
	}
	said := map[string]string{}
	var ids []string
	cursor := ""
	// Pages of three: an object stands in the middle, first and last of one, and one alone.
	for _, limit := range []int{3, 3, 3, 1, 3} {
		arguments := map[string]any{"limit": limit}
		if cursor != "" {
			arguments["cursor"] = cursor
		}
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "alpha_resource_read", Arguments: map[string]any{
			"connection_id": "route-a", "operation": "enumerate", "resource_type": "opaque/items", "arguments": arguments,
		}})
		require.NoError(t, err)
		require.False(t, result.IsError, blockText(t, result.Content[0]))
		payload, err := json.Marshal(result.StructuredContent)
		require.NoError(t, err)
		var page struct {
			Records      []record `json:"records"`
			Continuation string   `json:"continuation"`
		}
		require.NoError(t, json.Unmarshal(payload, &page))
		require.Len(t, page.Records, limit, string(payload))
		require.NotEmpty(t, page.Continuation, "the list goes on after %v", ids)
		require.LessOrEqual(t, len(blockText(t, result.Content[0])), agentout.DefaultResponseBytes)
		cursor = page.Continuation
		for _, one := range page.Records {
			ids = append(ids, one.Record.Reference.Address.ID)
			if one.LeftOut != "" {
				said[one.Record.Reference.Address.ID] = one.LeftOut
			}
		}
	}
	require.Equal(t, []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"}, ids)
	assert.Equal(t, map[string]string{"1": leftOutForNow, "3": leftOutAlways, "8": leftOutForNow, "9": leftOutAlways}, said)
}

// manyEvents is the service whose object has some events.
type manyEvents struct {
	resource.Service
	held int
}

func (s manyEvents) GetResourceEvents(_ context.Context, _ string, _ resourcev2.GetRequest, limit uint32) ([]resourcev2.ResourceEvent, error) {
	return make([]resourcev2.ResourceEvent, min(s.held, int(limit))), nil
}

// A read of events that does not give them all says so.
func TestEventsSayThatThereAreMore(t *testing.T) {
	tool := ToolInfo{Resource: &ResourceBinding{Operation: opGetResourceEvents}}
	for name, c := range map[string]struct {
		held  int
		limit uint32
		given int
		more  string
	}{
		"more than the limit":    {held: 300, limit: 100, given: 100, more: moreEvents},
		"as many as the limit":   {held: 100, limit: 100, given: 100},
		"fewer":                  {held: 40, given: 40},
		"more than the default":  {held: 300, given: agentout.EventsDefault, more: moreEvents},
		"more than a read gives": {held: 300, limit: agentout.EventsMax, given: agentout.EventsMax, more: mostEvents},
	} {
		value, err := dispatchRouteLane(t.Context(), manyEvents{held: c.held}, tool,
			resourceArguments{Reference: &resourcev2.ResourceReference{}, Limit: c.limit}, resourcev2.ReadTarget{})
		require.NoError(t, err, name)
		result, ok := value.(ResourceEventsResult)
		require.True(t, ok, name)
		assert.Len(t, result.Events, c.given, name)
		assert.Equal(t, c.more, result.More, name)
	}
}
