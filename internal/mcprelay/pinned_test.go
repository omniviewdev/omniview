package mcprelay

import (
	"context"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const pinnedGroup = "alpha_resource_write"

// oneObject is a plugin that holds one object, which others change too.
type oneObject struct {
	*lazyCatalogProvider

	mu     sync.Mutex
	held   *resourcev2.Record
	failed error
	writes []resourcev2.MutationRequest
}

func (o *oneObject) set(uid, revision string, body map[string]resourcev2.Value) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.held = &resourcev2.Record{Body: resourcev2.Value{Kind: "map", Map: body}, SourceRevision: &revision}
	if uid != "" {
		o.held.Reference.Incarnation = &uid
	}
}

func (o *oneObject) gone() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.held = nil
}

func (o *oneObject) written() []resourcev2.MutationRequest {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.writes
}

func (o *oneObject) Get(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.failed != nil {
		return resourcev2.Record{}, o.failed
	}
	if o.held == nil {
		return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "gone")
	}
	record, err := o.lazyCatalogProvider.Get(ctx, request)
	record.Body, record.SourceRevision, record.Reference.Incarnation = o.held.Body, o.held.SourceRevision, o.held.Reference.Incarnation
	return record, err
}

func (o *oneObject) Mutate(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
	o.mu.Lock()
	o.writes = append(o.writes, request)
	o.mu.Unlock()
	record, err := o.lazyCatalogProvider.Mutate(ctx, request)
	record.Reference.Incarnation = request.Reference.Incarnation
	return record, err
}

func text(value string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: value} }

func newPinnedHarness(t *testing.T) (*harness, *oneObject, func(operation string, change map[string]any) <-chan relayToolReply) {
	t.Helper()
	object := &oneObject{}
	h, _, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{gets: true, writes: true, unmarked: true}, nil, func(p *lazyCatalogProvider) any {
		object.lazyCatalogProvider = p
		return object
	})
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, pinnedGroup, ToolOverride{Enabled: new(true), Confirm: new(true)}))
	route := resourcev2.AccessRoute{Connection: "route-a"}
	host := invocation.HostContext(t.Context())
	_, err := h.relay.connections.StartConnection(host, "alpha", route.Connection)
	require.NoError(t, err)
	tools, err := BuildResourceCatalog(host, h.relay.connections, []ResourceRoute{{PluginID: "alpha", PluginName: "Alpha", Route: route}})
	require.NoError(t, err)
	mutation := findGenerated(t, tools, route.Connection, opResourceMutate)
	session := h.connect(t, nil)
	return h, object, func(operation string, change map[string]any) <-chan relayToolReply {
		reference := laneReference(mutation, mutation.Resource.Type)
		arguments := map[string]any{"reference": reference, "input": resourcev2.Value{Kind: "null"}}
		for name, value := range change {
			if name == "incarnation" {
				reference[name] = value
				continue
			}
			arguments[name] = value
		}
		return asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: pinnedGroup, Arguments: map[string]any{
			"connection_id": route.Connection, "operation": operation, "resource_type": mutation.Resource.Type, "arguments": arguments,
		}})
	}
}

// refused is the text of a call that ran nothing.
func refused(t *testing.T, object *oneObject, reply relayToolReply) string {
	t.Helper()
	said, failed := toolText(t, reply.result, reply.err)
	require.True(t, failed)
	require.Empty(t, object.written())
	return said
}

func exactQuestion(t *testing.T, h *harness, done <-chan relayToolReply) shownConsent {
	t.Helper()
	shown := h.presenter.nextForCall(t.Context(), t, done)
	if shown.request.Stage == "group" {
		shown.decide <- true
		shown = h.presenter.nextForCall(t.Context(), t, done)
	}
	return shown
}

func TestAYesIsForTheObjectThatThePersonWasAskedAbout(t *testing.T) {
	body := map[string]resourcev2.Value{"size": text("1"), "owner": text("me"), "status": text("fine")}
	input := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"size": text("2"), "owner": text("me")}}
	for _, tc := range []struct {
		name, operation string
		meanwhile       func(*oneObject)
		runs            bool
	}{
		{name: "the same one is deleted", operation: "delete", meanwhile: func(*oneObject) {}, runs: true},
		{name: "one that was busy is deleted", operation: "delete", meanwhile: func(o *oneObject) { o.set("one", "8", body) }, runs: true},
		{name: "another of its name is not deleted", operation: "delete", meanwhile: func(o *oneObject) { o.set("two", "7", body) }},
		{name: "one that is gone is not deleted", operation: "delete", meanwhile: (*oneObject).gone},
		{name: "another of its name is not overwritten", operation: "update", meanwhile: func(o *oneObject) { o.set("two", "7", body) }},
		{name: "one whose status went on is updated", operation: "update", runs: true, meanwhile: func(o *oneObject) {
			o.set("one", "8", map[string]resourcev2.Value{"size": text("1"), "owner": text("me"), "status": text("busy")})
		}},
		{name: "what somebody else wrote is not undone", operation: "update", meanwhile: func(o *oneObject) {
			o.set("one", "8", map[string]resourcev2.Value{"size": text("1"), "owner": text("you"), "status": text("fine")})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			object.set("one", "7", body)
			change := map[string]any{}
			if tc.operation == "update" {
				change["input"] = input
			}
			done := write(tc.operation, change)
			shown := exactQuestion(t, h, done)
			require.Equal(t, "one", shown.request.Incarnation, "the question says of which one it speaks")
			tc.meanwhile(object)
			shown.decide <- true
			reply := receiveRelay(t, done)
			if !tc.runs {
				require.Equal(t, errConsentReplaced.message(), refused(t, object, reply))
				require.Equal(t, "Changed since you were asked", requireAgentActivity(t, h, sdkaction.OutcomeCancelled).Presentation.Details)
				return
			}
			_, failed := toolText(t, reply.result, reply.err)
			require.False(t, failed)
			require.Len(t, object.written(), 1)
			sent := object.written()[0]
			require.Equal(t, "one", *sent.Reference.Incarnation)
			if tc.operation == "update" {
				require.Equal(t, "8", *sent.ExpectedRevision, "nothing comes between the look and the write")
			} else {
				require.Nil(t, sent.ExpectedRevision)
			}
		})
	}
}

func TestNobodyIsAskedAboutAnObjectThatIsNotTheOneNamed(t *testing.T) {
	for name, tc := range map[string]struct {
		operation string
		change    map[string]any
		meanwhile func(*oneObject)
	}{
		"gone":             {operation: "delete", meanwhile: (*oneObject).gone},
		"another one":      {operation: "delete", change: map[string]any{"incarnation": "zero"}},
		"another revision": {operation: "update", change: map[string]any{"expectedRevision": "6", "input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}}},
	} {
		t.Run(name, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			object.set("one", "7", nil)
			if tc.meanwhile != nil {
				tc.meanwhile(object)
			}
			done := write(tc.operation, tc.change)
			group := h.presenter.nextForCall(t.Context(), t, done)
			require.Equal(t, "group", group.request.Stage)
			group.decide <- true
			require.Equal(t, errConsentNotThere.message(), refused(t, object, receiveRelay(t, done)))
			require.Empty(t, h.presenter.shown)
		})
	}
}

func TestAnObjectWithoutAnIdentityIsAskedAboutAsBefore(t *testing.T) {
	for name, setup := range map[string]func(*oneObject){
		"the plugin says none":     func(o *oneObject) { o.set("", "7", nil) },
		"the host may not read it": func(o *oneObject) { o.failed = resourcev2.NewError("FORBIDDEN", "no") },
	} {
		t.Run(name, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			setup(object)
			done := write("delete", nil)
			shown := exactQuestion(t, h, done)
			require.Empty(t, shown.request.Incarnation)
			shown.decide <- true
			reply := receiveRelay(t, done)
			_, failed := toolText(t, reply.result, reply.err)
			require.False(t, failed)
			require.Nil(t, object.written()[0].Reference.Incarnation)
		})
	}
}
