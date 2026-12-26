package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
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

// largeObjects is the provider whose objects of some ids are large: of one long value, or of many small members. Its
// records say that a part is missing, as every record of a Kubernetes provider does.
type largeObjects struct {
	*lazyCatalogProvider
	sizes   map[string]int
	members map[string]int
}

func (p largeObjects) Enumerate(ctx context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	page, err := p.lazyCatalogProvider.Enumerate(ctx, request)
	for i := range page.Records {
		id := page.Records[i].Reference.Address.ID
		page.Records[i].Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{}, Reason: "a part is not projected"}
		body := map[string]resourcev2.Value{}
		if size := p.sizes[id]; size > 0 {
			body["data"] = resourcev2.Value{Kind: "string", String: strings.Repeat("a few words ", size/12)}
		}
		for member := range p.members[id] {
			body[fmt.Sprintf("member-%04d", member)] = resourcev2.Value{Kind: "string", String: "v"}
		}
		if len(body) > 0 {
			page.Records[i].Body = resourcev2.Value{Kind: "map", Map: body}
		}
	}
	return page, err
}

type namedRecord struct {
	Record struct {
		Reference struct {
			Address struct {
				ID string `json:"id"`
			} `json:"address"`
		} `json:"reference"`
		Body struct {
			Kind string `json:"kind"`
		} `json:"body"`
	} `json:"record"`
	LeftOut string `json:"leftOut"`
}

type namedPage struct {
	Records      []namedRecord `json:"records"`
	Continuation string        `json:"continuation"`
	Cut          *cutNotice    `json:"cut"`
}

func readNamedPage(t *testing.T, session *mcp.ClientSession, cursor string, limit int) namedPage {
	t.Helper()
	arguments := map[string]any{"limit": limit}
	if cursor != "" {
		arguments["cursor"] = cursor
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "alpha_resource_read", Arguments: map[string]any{
		"connection_id": "route-a", "operation": "enumerate", "resource_type": "opaque/items", "arguments": arguments,
	}})
	require.NoError(t, err)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	require.LessOrEqual(t, len(blockText(t, result.Content[0])), agentout.DefaultResponseBytes)
	payload, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	var page namedPage
	require.NoError(t, json.Unmarshal(payload, &page))
	return page
}

func (p namedPage) ids() []string {
	var ids []string
	for _, record := range p.Records {
		ids = append(ids, record.Record.Reference.Address.ID)
	}
	return ids
}

func largeHarness(t *testing.T, sizes, members map[string]int) *mcp.ClientSession {
	t.Helper()
	h, _, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{}, nil, func(p *lazyCatalogProvider) any {
		return largeObjects{lazyCatalogProvider: p, sizes: sizes, members: members}
	})
	return h.connect(t, nil)
}

// An object that no reply holds is named and left out, wherever it stands in its page, and the list goes on.
func TestAnObjectTooLargeForAReplyDoesNotEndTheList(t *testing.T) {
	// 16 KiB is just over what a reply of 32 KiB holds, as it holds a record twice; 300 KiB is over every reply. The object
	// of many members is large by its names, which its values hidden would not make small.
	session := largeHarness(t, map[string]int{"1": 16 << 10, "3": 300 << 10, "8": 16 << 10, "9": 300 << 10}, map[string]int{"11": 2000})
	said := map[string]string{}
	var ids []string
	cursor := ""
	// Pages of three: an object stands in the middle, first and last of one, and one alone.
	for _, limit := range []int{3, 3, 3, 1, 3} {
		page := readNamedPage(t, session, cursor, limit)
		require.Len(t, page.Records, limit, "after %v", ids)
		require.NotEmpty(t, page.Continuation, "the list goes on after %v", ids)
		cursor = page.Continuation
		ids = append(ids, page.ids()...)
		for _, one := range page.Records {
			if one.LeftOut != "" {
				said[one.Record.Reference.Address.ID] = one.LeftOut
				assert.Equal(t, "null", one.Record.Body.Kind, "nothing of it but its reference")
			}
		}
	}
	require.Equal(t, []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"}, ids)
	assert.Equal(t, map[string]string{
		"1": leftOutForNow, "3": leftOutAlways, "8": leftOutForNow, "9": leftOutAlways, "11": leftOutForNow,
	}, said)
}

// A later page that is cut for its size keeps the place: the same continuation reads it with a smaller limit.
func TestACutPageGivesItsContinuationBack(t *testing.T) {
	session := largeHarness(t, map[string]int{"2": 10 << 10, "3": 10 << 10}, nil)
	first := readNamedPage(t, session, "", 2)
	cut := readNamedPage(t, session, first.Continuation, 3)
	require.NotNil(t, cut.Cut)
	require.Empty(t, cut.Continuation)
	require.Equal(t, askSmallerLimit, cut.Cut.Ask)

	next := readNamedPage(t, session, first.Continuation, 1)
	require.Equal(t, []string{"2"}, next.ids())
	require.NotEmpty(t, next.Continuation)
	assert.Equal(t, []string{"3"}, readNamedPage(t, session, next.Continuation, 1).ids())
	assert.Equal(t, continuationGone, readListPage(t, session, first.Continuation).refused, "a page that was shown whole is not given again")
}

// eventSource is a plugin whose object has some events, behind the SDK's own server.
type eventSource struct {
	*generatedNativeSource
	held int
}

func (eventSource) GetHealth(context.Context, resourcev2.GetRequest, resourcev2.Value) (*resourcev2.ResourceHealth, error) {
	return nil, nil
}

func (s eventSource) GetResourceEvents(_ context.Context, _ resourcev2.GetRequest, limit uint32) ([]resourcev2.ResourceEvent, error) {
	out := make([]resourcev2.ResourceEvent, min(s.held, int(limit)))
	for i := range out {
		out[i] = resourcev2.ResourceEvent{Type: resourcev2.SeverityNormal, Reason: "Seen", Message: "seen", FirstSeen: time.Unix(1, 0), LastSeen: time.Unix(2, 0)}
	}
	return out, nil
}

// overSDK is the resource service as far as events go: the SDK's client, which refuses what a plugin may not be asked.
type overSDK struct {
	resource.Service
	client *resourceplugin.Client
}

func (s overSDK) GetResourceEvents(ctx context.Context, _ string, request resourcev2.GetRequest, limit uint32) ([]resourcev2.ResourceEvent, error) {
	return s.client.GetResourceEvents(ctx, request, limit)
}

// It answers with a context that has accepted the catalog, which the SDK's client asks of every read.
func sdkEvents(t *testing.T, held int) (context.Context, overSDK) {
	t.Helper()
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	resourceplugin.RegisterServer(server, eventSource{generatedNativeSource: &generatedNativeSource{epoch: epoch, revision: "one"}, held: held})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///events", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	client := resourceplugin.NewClient(conn)
	catalog, err := client.Catalog(t.Context(), resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: "route-a"}})
	require.NoError(t, err)
	return resourcev2.WithCatalogRevision(t.Context(), catalog.Revision), overSDK{client: client}
}

// A read of events that does not give them all says so, and one of the most that a read gives is still one that the SDK
// takes.
func TestEventsSayThatThereAreMore(t *testing.T) {
	tool := ToolInfo{Resource: &ResourceBinding{Operation: opGetResourceEvents, Route: resourcev2.AccessRoute{Connection: "route-a"}}}
	reference := &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: "fixture-native", Authority: "authority", Type: "opaque/items", ID: "item", Scope: []resourcev2.ScopeEntry{},
	}}
	target := resourcev2.ReadTarget{Representation: generatedRepresentation().ID}
	for name, c := range map[string]struct {
		held  int
		limit uint32
		given int
		more  string
	}{
		"more than the limit":              {held: 300, limit: 100, given: 100, more: moreEvents},
		"as many as the limit":             {held: 100, limit: 100, given: 100},
		"fewer":                            {held: 40, given: 40},
		"more than the default":            {held: 300, given: agentout.EventsDefault, more: moreEvents},
		"one under the most":               {held: 300, limit: agentout.EventsMax - 1, given: agentout.EventsMax - 1, more: moreEvents},
		"more than a read gives":           {held: 300, limit: agentout.EventsMax, given: agentout.EventsMax, more: mostEvents},
		"fewer than the most, at the most": {held: 40, limit: agentout.EventsMax, given: 40},
	} {
		ctx, service := sdkEvents(t, c.held)
		value, err := dispatchRouteLane(ctx, service, tool, resourceArguments{Reference: reference, Limit: c.limit}, target)
		require.NoError(t, err, name)
		result, ok := value.(ResourceEventsResult)
		require.True(t, ok, name)
		assert.Len(t, result.Events, c.given, name)
		assert.Equal(t, c.more, result.More, name)
	}
}

// A reply of events that is cut asks for a smaller limit, and says nothing of a larger one.
func TestACutReplyOfEventsAsksOneThingOnly(t *testing.T) {
	said := func(count int, message string) string {
		events := make([]resourcev2.ResourceEvent, count)
		for i := range events {
			events[i] = resourcev2.ResourceEvent{Message: message}
		}
		result, err := resourceReply(sizedContext(agentout.DefaultResponseBytes), replyTool(opGetResourceEvents),
			ResourceEventsResult{Reference: fixtureReference(), Events: events, More: moreEvents})
		require.NoError(t, err)
		return blockText(t, result.Content[0])
	}
	whole := said(10, "seen")
	assert.Contains(t, whole, moreEvents)
	assert.NotContains(t, whole, askSmallerLimit)
	cut := said(agentout.EventsMax-1, "seen")
	assert.Contains(t, cut, askSmallerLimit)
	assert.NotContains(t, cut, moreEvents)
}
