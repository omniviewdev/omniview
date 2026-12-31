package mcprelay

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const pinnedGroup = "alpha_resource_write"

// oneObject is a plugin that holds one object, which others change too.
type oneObject struct {
	*lazyCatalogProvider

	mu     sync.Mutex
	held   *resourcev2.Record
	failed error
	// refuses is what a write answers.
	refuses error
	// misanswers has a write made and answered with a record of another object, which the host cannot accept.
	misanswers bool
	// afterWrite has a write made and answered with this.
	afterWrite error
	// listed is what its connection says of itself, and reached the system that a start finds.
	listed, reached atomic.Value
	// unread has its plugin answer no catalog.
	unread atomic.Bool
	// beside has it list a second connection.
	beside atomic.Bool
	// listFails has it answer no list of its connections.
	listFails atomic.Bool
	// unsaid has it give no revision any more.
	unsaid bool
	writes []resourcev2.MutationRequest
	// before is called when a write arrives, which the object refuses when it is no longer at the revision that was named.
	before func()
	// asked counts the starts, and login is the code that each fails with, where it is set.
	asked atomic.Int32
	login atomic.Value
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
	if o.unsaid {
		record.SourceRevision = nil
	}
	return record, err
}

func (o *oneObject) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	if o.unread.Load() {
		return resourcev2.Catalog{}, resourcev2.NewError("UNAVAILABLE", "not now")
	}
	return o.lazyCatalogProvider.Catalog(ctx, request)
}

func (o *oneObject) LoadConnections(context.Context) ([]sdktypes.Connection, error) {
	if o.listFails.Load() {
		return nil, resourcev2.NewError("UNAVAILABLE", "not now")
	}
	listed, _ := o.listed.Load().(sdktypes.Connection)
	listed.ID, listed.Name = "route-a", "Disconnected cluster"
	if o.beside.Load() {
		return []sdktypes.Connection{listed, {ID: "route-b", Name: "Another cluster"}}, nil
	}
	return []sdktypes.Connection{listed}, nil
}

func (o *oneObject) StartConnection(ctx context.Context, id string) (sdktypes.ConnectionStatus, error) {
	o.asked.Add(1)
	if code, _ := o.login.Load().(string); code != "" {
		return sdktypes.ConnectionStatus{}, resourcev2.NewError(code, "")
	}
	status, err := o.lazyCatalogProvider.StartConnection(ctx, id)
	if status.Connection != nil {
		listed, _ := o.listed.Load().(sdktypes.Connection)
		status.Connection.SignIn = listed.SignIn
		status.Connection.Target, _ = o.reached.Load().(string)
	}
	return status, err
}

func (o *oneObject) Mutate(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
	if o.before != nil {
		o.before()
	}
	if o.refuses != nil {
		return resourcev2.Record{}, o.refuses
	}
	o.mu.Lock()
	if o.held == nil && o.failed == nil {
		o.mu.Unlock()
		return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "gone")
	}
	moved := request.ExpectedRevision != nil && *request.ExpectedRevision != *o.held.SourceRevision
	if !moved {
		o.writes = append(o.writes, request)
	}
	o.mu.Unlock()
	if moved {
		return resourcev2.Record{}, resourcev2.NewError("CONFLICT", "moved")
	}
	record, err := o.lazyCatalogProvider.Mutate(ctx, request)
	record.Reference.Incarnation = request.Reference.Incarnation
	if o.misanswers {
		record.Reference.Address.ID = "another"
	}
	if o.afterWrite != nil {
		return resourcev2.Record{}, o.afterWrite
	}
	return record, err
}

func text(value string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: value} }

func newPinnedHarness(t *testing.T) (*harness, *oneObject, func(operation string, change map[string]any) <-chan relayToolReply) {
	t.Helper()
	return newPinnedHarnessOf(t, "")
}

func signIn(profile string) link.SignIns { return link.SignIns{{Kind: "aws.profile", Value: profile}} }

// newPinnedHarnessOf has the connection say which system it reaches.
func newPinnedHarnessOf(t *testing.T, target string, declares ...resourcev2.WriteDeclaration) (*harness, *oneObject, func(operation string, change map[string]any) <-chan relayToolReply) {
	t.Helper()
	object := &oneObject{}
	object.listed.Store(sdktypes.Connection{Target: target, SignIn: signIn("one")})
	object.reached.Store(target)
	h, _, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{gets: true, writes: true, unmarked: true, declares: declares}, nil, func(p *lazyCatalogProvider) any {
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
		params := &mcp.CallToolParams{Name: pinnedGroup, Arguments: map[string]any{
			"connection_id": route.Connection, "operation": operation, "resource_type": mutation.Resource.Type, "arguments": arguments,
		}}
		if progress, ok := change["progress"]; ok {
			delete(arguments, "progress")
			params.SetProgressToken(progress)
		}
		return asyncRelayTool(t.Context(), session, params)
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

// kept is an object with what its server keeps, and with a note that an update of size and owner leaves out.
func kept(generation, note string) map[string]resourcev2.Value {
	return map[string]resourcev2.Value{"size": text("1"), "owner": text("me"), "note": text(note), "metadata": {Kind: "map", Map: map[string]resourcev2.Value{
		"generation": text(generation), "resourceVersion": text(generation), "managedFields": text(generation), "creationTimestamp": text("2026-12-01T10:00:00Z"),
	}}}
}

func TestAYesIsForTheObjectThatThePersonWasAskedAbout(t *testing.T) {
	body := map[string]resourcev2.Value{"size": text("1"), "owner": text("me"), "status": text("fine")}
	input := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"size": text("2"), "owner": text("me")}}
	for _, tc := range []struct {
		name, operation string
		before          map[string]resourcev2.Value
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
		{name: "a status that is new is none of the change", operation: "update", runs: true, before: map[string]resourcev2.Value{"size": text("1"), "owner": text("me")}, meanwhile: func(o *oneObject) {
			o.set("one", "8", map[string]resourcev2.Value{"size": text("1"), "owner": text("me"), "status": text("new")})
		}},
		{name: "what the server keeps is none of the change", operation: "update", runs: true, before: kept("1", "a"), meanwhile: func(o *oneObject) { o.set("one", "8", kept("2", "a")) }},
		{name: "what somebody else wrote is not taken away", operation: "update", before: kept("1", "a"), meanwhile: func(o *oneObject) { o.set("one", "8", kept("1", "b")) }},
		{name: "what somebody else wrote is not undone", operation: "update", meanwhile: func(o *oneObject) {
			o.set("one", "8", map[string]resourcev2.Value{"size": text("1"), "owner": text("you"), "status": text("fine")})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			object.set("one", "7", body)
			if tc.before != nil {
				object.set("one", "7", tc.before)
			}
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
			require.Equal(t, errConsentNotThere.message(), refused(t, object, receiveRelay(t, done)))
			require.Empty(t, h.presenter.shown)
			requireAgentActivity(t, h, sdkaction.OutcomeCancelled)
		})
	}
}

func TestAnObjectWithoutAnIdentityIsAskedAboutAsBefore(t *testing.T) {
	for name, setup := range map[string]func(*oneObject){
		"the plugin says none":     func(o *oneObject) { o.set("", "7", nil) },
		"the host may not read it": func(o *oneObject) { o.failed = resourcev2.NewError("FORBIDDEN", "no") },
	} {
		for _, named := range []map[string]any{nil, {"incarnation": "invented"}} {
			t.Run(fmt.Sprint(name, named), func(t *testing.T) {
				h, object, write := newPinnedHarness(t)
				setup(object)
				done := write("delete", named)
				shown := exactQuestion(t, h, done)
				require.Empty(t, shown.request.Incarnation)
				shown.decide <- true
				reply := receiveRelay(t, done)
				_, failed := toolText(t, reply.result, reply.err)
				require.False(t, failed)
				require.Len(t, object.written(), 1)
				require.Equal(t, "Delete an Items", requireAgentActivity(t, h, sdkaction.OutcomeSucceeded).Presentation.Title, "no word of the agent's")
			})
		}
	}
}

func TestTheQuestionSaysWhenTheObjectWasMade(t *testing.T) {
	h, object, write := newPinnedHarness(t)
	object.set("one", "7", kept("1", "a"))
	done := write("delete", nil)
	shown := exactQuestion(t, h, done)
	require.Equal(t, "2026-12-01T10:00:00Z", shown.request.CreatedAt.Format(time.RFC3339))
	shown.decide <- false
	receiveRelay(t, done)
}

func TestAnUpdateOfABusyObjectIsTriedAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		moves int
		size  string
		want  consentError
	}{
		{name: "a few times", moves: 3, size: "1"},
		{name: "all the time", moves: 1000, size: "1", want: errConsentRestless},
		{name: "by somebody", moves: 1, size: "5", want: errConsentReplaced},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			body := func(size string, at int) map[string]resourcev2.Value {
				return map[string]resourcev2.Value{"size": text(size), "status": text(strconv.Itoa(at))}
			}
			object.set("one", "0", body("1", 0))
			at := 0
			object.before = func() {
				if at < tc.moves {
					at++
					object.set("one", strconv.Itoa(at), body(tc.size, at))
				}
			}
			done := write("update", map[string]any{"input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"size": text("2")}}})
			exactQuestion(t, h, done).decide <- true
			reply := receiveRelay(t, done)
			if tc.want != "" {
				require.Equal(t, tc.want.message(), refused(t, object, reply))
				require.Equal(t, whyConsentEnded(tc.want), requireAgentActivity(t, h, sdkaction.OutcomeCancelled).Presentation.Details)
				return
			}
			_, failed := toolText(t, reply.result, reply.err)
			require.False(t, failed)
			require.Len(t, object.written(), 1)
			require.Equal(t, "Update Items item", requireAgentActivity(t, h, sdkaction.OutcomeSucceeded).Presentation.Title)
		})
	}
}

func TestAnObjectThatGoesJustBeforeTheWriteIsSaidToHaveChanged(t *testing.T) {
	h, object, write := newPinnedHarness(t)
	object.set("one", "7", nil)
	object.before = object.gone
	done := write("delete", nil)
	exactQuestion(t, h, done).decide <- true
	require.Equal(t, errConsentReplaced.message(), refused(t, object, receiveRelay(t, done)))
}

func TestAnUpdateIsNotTriedAgainWithoutARevision(t *testing.T) {
	h, object, write := newPinnedHarness(t)
	object.set("one", "7", nil)
	object.before = func() {
		object.set("one", "8", nil)
		object.mu.Lock()
		defer object.mu.Unlock()
		object.unsaid = true
	}
	done := write("update", map[string]any{"input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}})
	exactQuestion(t, h, done).decide <- true
	require.Equal(t, errConsentReplaced.message(), refused(t, object, receiveRelay(t, done)))
}

func TestTheRowOfAFailedRunSaysWhyInTheWordsOfTheHost(t *testing.T) {
	// Nobody knows whether these deleted where the class does not say: the row of the delete says so.
	// Where the plugin answered that it did not do it, the row says what a person's row says.
	for code, want := range map[string]struct{ action, deleted string }{
		"FORBIDDEN":       {"The operation is not permitted.", "The operation is not permitted."},
		"INVALID_REQUEST": {"The server refused this change.", "It is not known whether this was deleted. The request is invalid."},
		"RESOURCE_LIMIT":  {"A limit was reached.", "A limit was reached."}, // Proven, as a quota is.
		// An action's plugin says these for reasons of its own: it read nothing that could have changed, and replaced nothing.
		"CONFLICT":       {"The change conflicts with what is there.", "The resource changed since it was read."},
		"RESET_REQUIRED": {"The action or its target changed since it was read.", "The resource or its connection changed since it was read."},
		"UNAVAILABLE":    {"Action outcome unknown", "It is not known whether this was deleted. The source is unavailable."}, // A plugin with no mark of its own: the action may have run.
	} {
		failure := resourcev2.NewError(code, "a word of the plugin")
		if code == "RESOURCE_LIMIT" || code == "CONFLICT" || code == "RESET_REQUIRED" {
			failure = resourcev2.WriteRefused(failure)
		}
		t.Run("action "+code, func(t *testing.T) {
			h := newGroupHarness(t, func(context.Context, resourcev2.ActionRequest) error { return failure })
			done := asyncRelayTool(t.Context(), h.connect(t, nil), groupChangeCall())
			exactQuestion(t, h, done).decide <- true
			receiveRelay(t, done)
			require.Equal(t, want.action, h.endedRecords(t, 1)[0].Presentation.Details)
		})
		t.Run("delete "+code, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			object.set("one", "7", nil)
			object.refuses = failure
			done := write("delete", nil)
			exactQuestion(t, h, done).decide <- true
			receiveRelay(t, done)
			require.Equal(t, want.deleted, h.endedRecords(t, 1)[0].Presentation.Details)
		})
	}
}

func TestATitleNeverPassesForAnother(t *testing.T) {
	const secret = "password=hunter2hunter2"
	name := func(id string) *resourcev2.Record {
		return &resourcev2.Record{Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{ID: id}}}
	}
	for _, tc := range []struct {
		label, kind string
		read        *resourcev2.Record
		want        string
	}{
		{label: "Restart", kind: "Secret", read: name("api"), want: "Restart Secret api"},
		{label: secret, kind: "Secret", read: name("api"), want: "Run an action on Secret api"},
		{label: "omniview_graph_find", kind: "Secret", read: name("api"), want: "Run an action on Secret api"},
		{label: "Omniview_graph_find", kind: "Secret", want: "Run an action on a Secret"},
		{label: "omniview_graph_find", kind: "omniview_x", read: name("api"), want: "Run an action"},
		{label: "Restart", kind: "Secret", read: name(secret), want: "Restart a Secret"},
		// A credential that is split over two words of a title.
		{label: "Restart", kind: "Bea\u200brer", read: name("s3cr3tvalue"), want: "Restart Bearer [REDACTED]"},
	} {
		exact := &resourceInvocation{observed: tc.read}
		exact.args.Reference = &resourcev2.ResourceReference{}
		tool := ToolInfo{MCPName: "alpha_resource_action", Resource: &ResourceBinding{
			Operation: opResourceAction, ActionDescriptor: &sdkaction.Descriptor{Label: tc.label}, Descriptor: resourcev2.ResourceType{DisplayName: tc.kind},
		}}
		require.Equal(t, tc.want, runTitle(tool, exact))
	}
	require.Empty(t, runTitle(ToolInfo{MCPName: "acme_sync", Title: "omniview_graph_find"}, nil), "the name that the agent called stands there")
}

// Only a client that asked to hear that its call goes on is one that waits for long, and only a yes that means the same later is waited for.
func TestAQuestionWaitsLongForWhatIsHeldToItsObject(t *testing.T) {
	for _, tc := range []struct {
		name, operation, uid string
		stays                bool
		minutes              float64
	}{
		{name: "the object is known", operation: "delete", uid: "one", stays: true, minutes: 15},
		{name: "the client hears nothing", operation: "delete", uid: "one", minutes: 2},
		{name: "the plugin gives no identity", operation: "delete", stays: true, minutes: 2},
		{name: "there is none yet", operation: "create", stays: true, minutes: 15},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			object.set(tc.uid, "7", nil)
			change := map[string]any{"input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}}
			if tc.stays {
				change["progress"] = "p"
			}
			done := write(tc.operation, change)
			left := func(shown shownConsent) float64 {
				end, ok := shown.ctx.Deadline()
				require.True(t, ok)
				return time.Until(end).Minutes()
			}
			shown := h.presenter.nextForCall(t.Context(), t, done)
			if shown.request.Stage == "group" {
				if tc.stays {
					require.InDelta(t, 15, left(shown), 0.5, "a yes to go on")
				}
				shown.decide <- true
				shown = h.presenter.nextForCall(t.Context(), t, done)
			}
			require.InDelta(t, tc.minutes, left(shown), 0.5)
			shown.decide <- false
			receiveRelay(t, done)
		})
	}
}
func TestAYesHoldsWhileTheDefinitionItWasGivenForIsTheSame(t *testing.T) {
	restart := func(t *testing.T, h *harness, object *oneObject) {
		controller, ok := h.relay.connections.(resource.Controller)
		require.True(t, ok)
		require.NoError(t, controller.OnPluginStop("alpha", config.PluginMeta{}))
		h.relay.resync()
		object.started.Store(false)
		require.NoError(t, controller.OnPluginStart("alpha", config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]any{"resource": object}})))
		h.relay.resync()
	}
	catalog := func(object *oneObject, change func(*generatedNativeSource)) {
		object.catalogMu.Lock()
		defer object.catalogMu.Unlock()
		change(object.generatedNativeSource)
	}
	another := func(source *generatedNativeSource) { source.revision, source.typeCount = "two", 2 }
	// Another connection of the plugin that the person blocked: the one that is asked about must not inherit its block while
	// the plugin lists nothing.
	blockedBeside := func(t *testing.T, h *harness, o *oneObject) {
		o.beside.Store(true)
		controller, ok := h.relay.connections.(resource.Controller)
		require.True(t, ok)
		_, err := controller.LoadConnections(invocation.HostContext(t.Context()), "alpha")
		require.NoError(t, err)
		h.relay.resync()
		require.NoError(t, h.service.SetAgentReach(h.settingsCtx, Scope{PluginID: "alpha", ConnectionID: "route-b"}, ReachNever))
	}
	// A login that came to nothing while the question stood: the yes to the change begins no other.
	noLogin := func(code string) func(*testing.T, *harness, *oneObject) {
		return func(t *testing.T, h *harness, o *oneObject) {
			restart(t, h, o)
			o.login.Store(code)
			_, err := h.relay.connections.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-a")
			require.Error(t, err)
			asked := o.asked.Load()
			t.Cleanup(func() { require.Equal(t, asked, o.asked.Load(), "no login is begun") })
		}
	}
	for _, tc := range []struct {
		name      string
		setup     func(*testing.T, *harness, *oneObject)
		meanwhile func(*testing.T, *harness, *oneObject)
		want      consentError
	}{
		{name: "its plugin was restarted while another connection is blocked", setup: blockedBeside, meanwhile: restart},
		{name: "another type was added", meanwhile: func(_ *testing.T, _ *harness, o *oneObject) { catalog(o, another) }},
		{name: "its plugin was restarted", meanwhile: restart},
		{name: "its plugin was restarted, and has another type", meanwhile: func(t *testing.T, h *harness, o *oneObject) {
			catalog(o, another)
			restart(t, h, o)
		}},
		{name: "its plugin was restarted, and its login is refused", want: errConsentUnread, meanwhile: noLogin("UNAUTHORIZED")},
		{name: "its plugin was restarted, and its login is not finished", want: errConsentUnread, meanwhile: noLogin("CONFLICT")},
		{name: "its plugin was restarted, and a login is refused as it is needed", want: errConsentUnread, meanwhile: func(t *testing.T, h *harness, o *oneObject) {
			restart(t, h, o)
			o.login.Store("UNAUTHORIZED")
		}},
		{name: "its plugin was restarted, and a login is not finished as it is needed", want: errConsentUnread, meanwhile: func(t *testing.T, h *harness, o *oneObject) {
			restart(t, h, o)
			o.login.Store("CONFLICT")
		}},
		{name: "its type is defined anew", want: errConsentChanged, meanwhile: func(_ *testing.T, _ *harness, o *oneObject) {
			catalog(o, func(source *generatedNativeSource) { source.revision, source.displayName = "two", "Other items" })
		}},
		{name: "its plugin was restarted with another definition", want: errConsentChanged, meanwhile: func(t *testing.T, h *harness, o *oneObject) {
			catalog(o, func(source *generatedNativeSource) { source.revision, source.displayName = "two", "Other items" })
			restart(t, h, o)
		}},
		{name: "its plugin was restarted, and the server behind it is another", want: errConsentMoved, meanwhile: func(t *testing.T, h *harness, o *oneObject) {
			o.reached.Store("sha256:other")
			restart(t, h, o)
		}},
		{name: "its plugin was restarted, and its connection says another server", want: errConsentMoved, meanwhile: func(t *testing.T, h *harness, o *oneObject) {
			o.listed.Store(sdktypes.Connection{Target: "sha256:other", SignIn: signIn("one")})
			o.reached.Store("sha256:other")
			restart(t, h, o)
		}},
		{name: "its plugin was restarted, and it signs in otherwise", want: errConsentChanged, meanwhile: func(t *testing.T, h *harness, o *oneObject) {
			o.listed.Store(sdktypes.Connection{Target: "sha256:same", SignIn: signIn("two")})
			restart(t, h, o)
		}},
		{name: "another system stands behind its connection", want: errConsentChanged, meanwhile: func(_ *testing.T, _ *harness, o *oneObject) {
			catalog(o, func(source *generatedNativeSource) { source.revision, source.system = "two", "other" })
		}},
		{name: "nobody can read it", want: errConsentUnread, meanwhile: func(_ *testing.T, _ *harness, o *oneObject) { o.unread.Store(true) }},
	} {
		for _, operation := range []string{"delete", "update"} {
			t.Run(operation+", "+tc.name, func(t *testing.T) {
				h, object, write := newPinnedHarnessOf(t, "sha256:same")
				object.set("one", "7", nil)
				if tc.setup != nil {
					tc.setup(t, h, object)
				}
				change := map[string]any{}
				if operation == "update" {
					change["input"] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
				}
				done := write(operation, change)
				shown := exactQuestion(t, h, done)
				tc.meanwhile(t, h, object)
				require.NoError(t, shown.ctx.Err(), "the question stands")
				shown.decide <- true
				reply := receiveRelay(t, done)
				if tc.want != "" {
					require.Equal(t, tc.want.message(), refused(t, object, reply))
					require.Equal(t, whyConsentEnded(tc.want), requireAgentActivity(t, h, sdkaction.OutcomeCancelled).Presentation.Details)
					return
				}
				said, failed := toolText(t, reply.result, reply.err)
				require.False(t, failed, said)
				require.Len(t, object.written(), 1, "the plugin got it, once")
			})
		}
	}
}

// A list that could not be loaded says nothing about the connections: what runs on one of them goes on, also through the
// list that succeeds afterwards with the same connections.
func TestAListThatFailsDoesNotEndARunningWrite(t *testing.T) {
	for name, again := range map[string]bool{"while it fails": false, "and then succeeds": true} {
		t.Run(name, func(t *testing.T) {
			h, object, write := newPinnedHarnessOf(t, "sha256:same")
			object.set("one", "7", nil)
			arrived, release := make(chan struct{}), make(chan struct{})
			object.before = func() {
				close(arrived)
				<-release
			}
			done := write("delete", map[string]any{})
			exactQuestion(t, h, done).decide <- true
			receiveRelay(t, arrived)

			object.listFails.Store(true)
			controller, ok := h.relay.connections.(resource.Controller)
			require.True(t, ok)
			_, err := controller.LoadConnections(invocation.HostContext(t.Context()), "alpha")
			require.Error(t, err)
			h.relay.resync()
			if again {
				object.listFails.Store(false)
				_, err = controller.LoadConnections(invocation.HostContext(t.Context()), "alpha")
				require.NoError(t, err)
				h.relay.resync()
			}
			close(release)

			reply := receiveRelay(t, done)
			said, failed := toolText(t, reply.result, reply.err)
			require.False(t, failed, said)
			require.Len(t, object.written(), 1)
		})
	}
}

func TestAYesToAnActionOnATypeHoldsForItsOwnDefinition(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*generatedNativeSource)
		want   consentError
	}{
		"another type was added": {change: func(source *generatedNativeSource) { source.typeCount = 2 }},
		"it asks in other words": {want: errConsentChanged, change: func(source *generatedNativeSource) {
			anew := groupChangeDescriptor()
			anew.Confirmation = &sdkaction.Confirmation{Title: "Clean all", Message: "Everything goes.", Label: "Clean"}
			source.actionDescriptors = []sdkaction.Descriptor{anew}
		}},
		"it does more": {want: errConsentChanged, change: func(source *generatedNativeSource) {
			anew := groupChangeDescriptor()
			anew.Description = "Cleans more."
			source.actionDescriptors = []sdkaction.Descriptor{anew}
		}},
		"another system stands behind its connection": {want: errConsentChanged, change: func(source *generatedNativeSource) { source.system = "other" }},
		"it is gone": {want: errConsentChanged, change: func(source *generatedNativeSource) { source.actionDescriptors = nil }},
	} {
		t.Run(name, func(t *testing.T) {
			ran := 0
			h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}}, nil)
			provider.actionHook = func(context.Context, resourcev2.ActionRequest) error { ran++; return nil }
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true)}))
			done := asyncRelayTool(t.Context(), h.connect(t, nil), groupChangeCall())
			shown := exactQuestion(t, h, done)
			provider.catalogMu.Lock()
			provider.revision = "two"
			tc.change(provider.generatedNativeSource)
			provider.catalogMu.Unlock()
			shown.decide <- true
			reply := receiveRelay(t, done)
			said, failed := toolText(t, reply.result, reply.err)
			if tc.want != "" {
				require.Equal(t, tc.want.message(), said)
				require.Zero(t, ran)
				return
			}
			require.False(t, failed, said)
			require.Equal(t, 1, ran)
		})
	}
}

func TestAQuestionEndsWhenItsPluginStaysAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var a Authority
		a.calls = map[string]*authorityCall{}
		ctx, cancel := context.WithCancel(t.Context())
		lifetime, ends := context.WithCancel(t.Context())
		c := &authorityCall{ctx: ctx, cancel: cancel, asking: true}
		a.mu.Lock()
		a.watchGenerationLocked(lifetime, c)
		a.mu.Unlock()
		ends()
		time.Sleep(restartTime - time.Second)
		require.NoError(t, ctx.Err(), "it may be started anew")
		time.Sleep(2 * time.Second)
		require.Error(t, ctx.Err())
	})
}

func TestAnAgentHearsThatItsWriteMayHaveBeenDone(t *testing.T) {
	maybe := []string{"UNAVAILABLE", "TIMEOUT", "INTERNAL", "RESET_REQUIRED", "INVALID_REQUEST"}
	// A proof that nothing was written says more than the class does.
	const proven = "proven TIMEOUT"
	for _, code := range append(maybe, "FORBIDDEN", "NOT_FOUND", "CONFLICT", proven) {
		t.Run(code, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			object.refuses = resourcev2.NewError(code, "a word of the plugin")
			if code == proven {
				object.refuses = resourcev2.WriteRefused(resourcev2.NewError("TIMEOUT", "a word of the plugin"))
			}
			done := write("create", map[string]any{"input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}})
			exactQuestion(t, h, done).decide <- true
			reply := receiveRelay(t, done)
			said, failed := toolText(t, reply.result, reply.err)
			require.True(t, failed)
			state := h.endedRecords(t, 1)[0].Task.State
			if slices.Contains(maybe, code) {
				require.Equal(t, mayBeDone, said)
				require.Equal(t, string(sdkaction.OutcomeUnknown), state)
				return
			}
			require.NotEqual(t, mayBeDone, said, "the cluster said that it did not do it")
			require.Equal(t, string(sdkaction.OutcomeFailed), state)
		})
	}
}

// An agent whose edit was refused reads why, in the host's sentence for the class, and that nothing was written only where the plugin proved it.
func TestAnAgentReadsWhyItsEditWasRefused(t *testing.T) {
	answer := func(code string) error { return resourcev2.NewError(code, "a word of the plugin") }
	for name, c := range map[string]struct {
		refuses error
		says    string
	}{
		"not permitted":     {answer("FORBIDDEN"), "The operation is not permitted."},
		"a name in use":     {answer("ALREADY_EXISTS"), "The resource already exists."},
		"proven forbidden":  {resourcev2.WriteRefused(answer("FORBIDDEN")), "The operation is not permitted. Refused. Nothing was written."},
		"proven conflict":   {resourcev2.WriteRefused(answer("ALREADY_EXISTS")), "The resource already exists. Refused. Nothing was written."},
		"proven rate limit": {resourcev2.WriteRefused(answer("RESOURCE_LIMIT")), "A limit was reached. Refused. Nothing was written."},
		"proven not valid":  {resourcev2.WriteRefused(answer("INVALID_REQUEST")), "The server refused this change. Nothing was written."},
		// A create read nothing that could have changed since.
		"proven create conflict": {resourcev2.WriteRefused(answer("CONFLICT")), "The change conflicts with what is there. Refused. Nothing was written."},
		"a limit, not proven":    {answer("RESOURCE_LIMIT"), mayBeDone},
	} {
		t.Run(name, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			object.refuses = c.refuses
			done := write("create", map[string]any{"input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}})
			exactQuestion(t, h, done).decide <- true
			reply := receiveRelay(t, done)
			said, failed := toolText(t, reply.result, reply.err)
			require.True(t, failed)
			require.Equal(t, c.says, said)
		})
	}
}

// Where nobody knows how an agent's write ended, its record says so, and why as far as the class does.
func TestTheRecordOfAnAgentsWriteOfAnUnknownEndSaysSo(t *testing.T) {
	h, object, write := newPinnedHarness(t)
	object.refuses = resourcev2.NewError("PROVIDER_ERROR", "a word of the plugin")
	done := write("create", map[string]any{"input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}})
	exactQuestion(t, h, done).decide <- true
	receiveRelay(t, done)

	record := h.endedRecords(t, 1)[0]
	require.Equal(t, string(sdkaction.OutcomeUnknown), record.Task.State)
	require.Equal(t, "It is not known whether the change was made. The provider could not complete the operation.", record.Presentation.Details)
}

// A read and a write on a connection that the person disconnected say that it is disconnected.
func TestAnAgentReadsThatAConnectionIsDisconnected(t *testing.T) {
	h, object, _ := newPinnedHarness(t)
	object.set("one", "7", nil)
	route := resourcev2.AccessRoute{Connection: "route-a"}
	host := invocation.HostContext(t.Context())
	person, ok := h.relay.connections.(interface{ HoldConnection(string, string) func() })
	require.True(t, ok)
	person.HoldConnection("alpha", route.Connection)
	_, err := h.relay.connections.StopConnection(host, "alpha", route.Connection)
	require.NoError(t, err)
	tools, err := BuildResourceCatalog(host, h.relay.connections, []ResourceRoute{{PluginID: "alpha", PluginName: "Alpha", Route: route}})
	require.NoError(t, err)
	mutation := findGenerated(t, tools, route.Connection, opResourceMutate)

	reply := receiveRelay(t, asyncRelayTool(t.Context(), h.connect(t, nil), &mcp.CallToolParams{Name: "alpha_resource_read", Arguments: map[string]any{
		"connection_id": route.Connection, "operation": "get", "resource_type": mutation.Resource.Type,
		"arguments": map[string]any{"reference": laneReference(mutation, mutation.Resource.Type)},
	}}))

	said, failed := toolText(t, reply.result, reply.err)
	require.True(t, failed)
	require.Equal(t, "The connection is disconnected.", said)
}

func TestAConflictOfAnUnknownOutcomeIsNotTriedAgain(t *testing.T) {
	h, object, write := newPinnedHarness(t)
	object.set("one", "7", nil)
	sends := 0
	object.before = func() { sends++ }
	object.refuses = actions.MarkOutcomeUnknown(resourcev2.NewError("CONFLICT", "half of it"))
	done := write("update", map[string]any{"input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}})
	exactQuestion(t, h, done).decide <- true
	receiveRelay(t, done)
	require.Equal(t, 1, sends)
}

func TestADisconnectEndsTheQuestionsAboutTheConnection(t *testing.T) {
	h, object, write := newPinnedHarness(t)
	object.set("one", "7", nil)
	done := write("delete", nil)
	shown := exactQuestion(t, h, done)
	h.relay.ConnectionStopped("alpha", "another")
	require.NoError(t, shown.ctx.Err())
	h.relay.ConnectionStopped("alpha", "route-a")
	receiveRelay(t, shown.ctx.Done())
	shown.decide <- true
	require.Equal(t, errConsentDisconnected.message(), refused(t, object, receiveRelay(t, done)))
	require.Equal(t, "Disconnect asked", requireAgentActivity(t, h, sdkaction.OutcomeCancelled).Presentation.Details)
}

// An action of a connection names no type: what it was asked under is held whole.
func TestAYesToAnActionOfAConnectionIsForTheSystemBehindIt(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*generatedNativeSource)
		runs   int
	}{
		"nothing changed": {runs: 1, change: func(*generatedNativeSource) {}},
		"another system stands behind its connection": {change: func(source *generatedNativeSource) { source.system = "other" }},
		"its revision says so too":                    {change: func(source *generatedNativeSource) { source.revision, source.system = "two", "other" }},
	} {
		t.Run(name, func(t *testing.T) {
			ran := 0
			clean := actionDescriptor("sweep", sdkaction.ScopeConnection, sdkaction.EffectWrite, new(true), "")
			h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, connectionActions: []sdkaction.Descriptor{clean}}, nil)
			provider.actionHook = func(context.Context, resourcev2.ActionRequest) error { ran++; return nil }
			_, err := h.relay.connections.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-a")
			require.NoError(t, err)
			rediscover(h.relay)
			enableTools(t, h, "alpha_sweep")
			done := asyncRelayTool(t.Context(), h.connect(t, nil), &mcp.CallToolParams{Name: "alpha_sweep", Arguments: map[string]any{"connection_id": "route-a", "name": "x"}})
			shown := h.presenter.nextForCall(t.Context(), t, done)
			provider.catalogMu.Lock()
			tc.change(provider.generatedNativeSource)
			provider.catalogMu.Unlock()
			shown.decide <- true
			reply := receiveRelay(t, done)
			said, failed := toolText(t, reply.result, reply.err)
			require.Equal(t, tc.runs, ran, said)
			require.Equal(t, tc.runs == 0, failed, said)
		})
	}
}

// The host's own reading of a reply refuses it in the classes a plugin refuses a write in, and a plugin from before the proof answers so of what it stored:
// the write was made all the same. Only the proof says that it was not.
func TestAnAgentHearsThatAStoredWriteMayHaveBeenDone(t *testing.T) {
	invalid := resourcev2.NewError("INVALID_REQUEST", "a word of the plugin")
	for name, c := range map[string]struct {
		misanswers bool
		afterWrite error
		made       bool
	}{
		"a record of another object":        {misanswers: true, made: true},
		"an invalid request with no proof":  {afterWrite: invalid, made: true},
		"an invalid request with the proof": {afterWrite: resourcev2.WriteRefused(invalid)},
	} {
		t.Run(name, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			object.set("one", "7", nil)
			object.misanswers, object.afterWrite = c.misanswers, c.afterWrite
			done := write("update", map[string]any{"input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}})
			exactQuestion(t, h, done).decide <- true
			reply := receiveRelay(t, done)
			said, failed := toolText(t, reply.result, reply.err)
			require.True(t, failed)
			require.Len(t, object.written(), 1)
			state := sdkaction.OutcomeFailed
			if c.made {
				require.Equal(t, mayBeDone, said)
				state = sdkaction.OutcomeUnknown
			} else {
				require.NotEqual(t, mayBeDone, said)
			}
			require.Equal(t, string(state), h.endedRecords(t, 1)[0].Task.State)
		})
	}
}

// A yes does not write on a connection that the host does not list: the list failed while the question waited, and what
// stands behind the id is not known.
func TestAYesGivenWhileTheListFailsWritesNothing(t *testing.T) {
	h, object, write := newPinnedHarnessOf(t, "sha256:same")
	object.set("one", "7", nil)
	done := write("delete", map[string]any{})
	question := exactQuestion(t, h, done)

	object.listFails.Store(true)
	controller, ok := h.relay.connections.(resource.Controller)
	require.True(t, ok)
	_, err := controller.LoadConnections(invocation.HostContext(t.Context()), "alpha")
	require.Error(t, err)
	question.decide <- true

	reply := receiveRelay(t, done)
	refused(t, object, reply)
	require.Empty(t, object.written())
}
