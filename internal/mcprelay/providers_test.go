package mcprelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

func readParams(uri string) *mcp.ReadResourceParams { return &mcp.ReadResourceParams{URI: uri} }

// asData is text as the relay shows the content of a plugin: quoted as data of the plugin.
func asData(plugin, kind, text string) string {
	return agentout.Quote(agentout.Source{Plugin: plugin, Kind: kind, Connection: ""}, text)
}

func completePrompt(name, argument, prefix string) *mcp.CompleteParams {
	return &mcp.CompleteParams{Ref: &mcp.CompleteReference{Type: promptRefType, Name: name},
		Argument: mcp.CompleteParamsArgument{Name: argument, Value: prefix}}
}

// toldOf is what a client was told by an error, as code and message, and its data with the URI left out so that two
// answers can be compared.
func toldOf(t *testing.T, err error, uri string) (int64, string, string) {
	t.Helper()
	var wire *jsonrpc.Error
	require.ErrorAs(t, err, &wire)
	data := string(wire.Data)
	if uri != "" {
		data = strings.ReplaceAll(data, uri, "<uri>")
	}
	return wire.Code, wire.Message, data
}

func TestProvidersAreaSetIsClosed(t *testing.T) {
	want := map[Area]string{
		AreaContext: "context", AreaSkills: "skills", AreaPlugins: "plugins",
		AreaChecks: "checks", AreaProblems: "problems", AreaProblemGroups: "problem-groups",
	}
	for area, name := range want {
		require.Equal(t, name, string(area))
		require.True(t, area.known(), name)
	}
	for _, other := range []Area{"", "Context", "context/", "omniview", "tools", "settings", "problem_groups"} {
		require.False(t, other.known(), string(other))
	}
}

func TestProvidersInitializeCapabilities(t *testing.T) {
	const resources = `{"logging":{},"resources":{"listChanged":true},"tools":{"listChanged":true}}`
	cases := []struct {
		name      string
		resources []ResourceProvider
		prompts   []PromptProvider
		want      string
	}{
		{name: "no provider", want: `{"logging":{},"tools":{"listChanged":true}}`},
		{name: "resources", resources: []ResourceProvider{newFakeResources(fixtureResources()...)}, want: resources},
		{name: "resources with none listed yet", resources: []ResourceProvider{newFakeResources()}, want: resources},
		{name: "prompts", prompts: []PromptProvider{newFakePrompts(fixturePrompts()...)},
			want: `{"completions":{},"logging":{},"prompts":{"listChanged":true},"tools":{"listChanged":true}}`},
		{name: "prompts with none listed yet", prompts: []PromptProvider{newFakePrompts()},
			want: `{"completions":{},"logging":{},"prompts":{"listChanged":true},"tools":{"listChanged":true}}`},
		{name: "both", resources: []ResourceProvider{newFakeResources(fixtureResources()...)}, prompts: []PromptProvider{newFakePrompts(fixturePrompts()...)},
			want: `{"completions":{},"logging":{},"prompts":{"listChanged":true},"resources":{"listChanged":true},"tools":{"listChanged":true}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarnessWith(t, func(o *Options) { o.Resources, o.Prompts = c.resources, c.prompts })
			session := h.connect(t, nil)
			got, err := json.Marshal(session.InitializeResult().Capabilities)
			require.NoError(t, err)
			if len(c.resources)+len(c.prompts) == 0 {
				require.Equal(t, c.want, string(got), "with no provider the answer is the one the relay gave before providers")
				listed, listErr := session.ListResources(t.Context(), nil)
				require.NoError(t, listErr)
				require.Empty(t, listed.Resources)
			} else {
				require.JSONEq(t, c.want, string(got))
			}
			if len(c.prompts) == 0 {
				_, err = session.Complete(t.Context(), completePrompt("x", "y", ""))
				require.Error(t, err, "completion is served only with a prompt provider")
			}
			require.Contains(t, toolNames(t, session), "alpha_ping")
		})
	}
}

func TestProvidersServeResources(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)

	listed, err := session.ListResources(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{fixtureContext, fixtureInstructions}, uris(listed.Resources))
	var current *mcp.Resource
	for _, resource := range listed.Resources {
		if resource.URI == fixtureContext {
			current = resource
		}
	}
	require.Equal(t, "current", current.Name)
	require.Equal(t, "Current context", current.Title)
	require.Equal(t, "What the person has open.", current.Description)
	require.Equal(t, "application/json", current.MIMEType)

	templates, err := session.ListResourceTemplates(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, templates.ResourceTemplates, 1)
	require.Equal(t, "omniview://skills/fixture-plugin/{name}", templates.ResourceTemplates[0].URITemplate)

	for uri, mime := range map[string]string{
		fixtureContext:      "application/json",
		fixtureInstructions: "text/markdown",
		"omniview://skills/fixture-plugin/crashloop": "text/markdown",
	} {
		read, readErr := session.ReadResource(t.Context(), readParams(uri))
		require.NoError(t, readErr, uri)
		require.Len(t, read.Contents, 1)
		require.Equal(t, uri, read.Contents[0].URI)
		require.Equal(t, mime, read.Contents[0].MIMEType)
		wantText := "content of " + uri
		if uri != fixtureContext {
			wantText = asData(fixturePlugin, "resource", wantText)
		}
		require.Equal(t, wantText, read.Contents[0].Text, "the content of a plugin is data, and the relay quotes it")
		require.Equal(t, privateScope, read.CacheScope)
	}

	reads := f.resources.reads.Load()
	_, err = session.ReadResource(t.Context(), readParams("omniview://skills/other-plugin/x"))
	require.ErrorContains(t, err, "Resource not found")
	_, err = session.ReadResource(t.Context(), readParams("omniview://context/other"))
	require.ErrorContains(t, err, "Resource not found")
	require.Equal(t, reads, f.resources.reads.Load(), "a URI that no resource matches never reaches a provider")
}

func TestProvidersAcceptEveryShapeOfURIAndTemplate(t *testing.T) {
	resources := newFakeResources(
		ResourceSpec{Area: AreaChecks, Plugin: ident.HostPlugin, URI: "omniview://checks/prod%2Dcluster/summary-v1.json", Name: "escaped"},
		ResourceSpec{Area: AreaProblems, Plugin: ident.HostPlugin, URITemplate: "omniview://problems/{id}", Name: "problem"},
		ResourceSpec{Area: AreaProblemGroups, Plugin: ident.HostPlugin, URITemplate: "omniview://problem-groups/{group_1}-{Kind}", Name: "group"},
	)
	h := newHarnessWith(t, func(o *Options) { o.Resources = []ResourceProvider{resources} })
	session := h.connect(t, nil)
	for _, uri := range []string{"omniview://checks/prod%2Dcluster/summary-v1.json", "omniview://problems/a1", "omniview://problem-groups/g-Pod"} {
		read, err := session.ReadResource(t.Context(), readParams(uri))
		require.NoError(t, err, uri)
		require.Equal(t, "content of "+uri, read.Contents[0].Text)
	}
}

func TestProvidersServePrompts(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)

	listed, err := session.ListPrompts(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{fixturePrompt, "omniview_triage", "other-plugin_check"}, promptNames(listed.Prompts))
	for _, prompt := range listed.Prompts {
		if prompt.Name != fixturePrompt {
			continue
		}
		require.Equal(t, "Explain", prompt.Title)
		require.Equal(t, []*mcp.PromptArgument{
			{Name: "connection", Description: "Which connection.", Required: true},
			{Name: "kind"},
		}, prompt.Arguments)
	}

	got, err := session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: fixturePrompt, Arguments: map[string]string{"connection": "c1", "kind": "pods"}})
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	require.Equal(t, mcp.Role("user"), got.Messages[0].Role)
	text, ok := got.Messages[0].Content.(*mcp.TextContent)
	require.True(t, ok)
	require.Equal(t, asData(fixturePlugin, "prompt", "prompt "+fixturePrompt+" connection=c1,kind=pods"), text.Text)

	gets := f.prompts.gets.Load()
	big := strings.Repeat("x", maxArgumentBytes+1)
	many := map[string]string{"connection": "c1"}
	for i := range maxPromptArguments {
		many[fmt.Sprintf("extra-%d", i)] = "v"
	}
	for _, refused := range []struct {
		name string
		args map[string]string
		want string
	}{
		{"a required argument is missing", map[string]string{"kind": "pods"}, `missing required argument "connection"`},
		{"an argument the prompt does not declare", map[string]string{"connection": "c1", "other": "x"}, "unknown argument"},
		{"a value over 1 KiB", map[string]string{"connection": big}, `argument "connection" is too long`},
		{"more arguments than eight", many, "too many arguments"},
	} {
		_, err = session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: fixturePrompt, Arguments: refused.args})
		require.ErrorContains(t, err, refused.want, refused.name)
		code, _, _ := toldOf(t, err, "")
		require.Equal(t, int64(jsonrpc.CodeInvalidParams), code, refused.name)
	}
	require.Equal(t, gets, f.prompts.gets.Load(), "a request the spec does not allow never reaches a provider")

	_, err = session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "nothing_here"})
	require.ErrorContains(t, err, `unknown prompt "nothing_here"`)
}

func TestProvidersCompleteArguments(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	values := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("connection-%03d", i)
		}
		return out
	}

	f.prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) {
		return values(150), nil
	}
	got, err := session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", "conn"))
	require.NoError(t, err)
	require.Equal(t, values(100), got.Completion.Values)
	require.Equal(t, 150, got.Completion.Total)
	require.True(t, got.Completion.HasMore)
	require.Equal(t, []string{fixturePrompt + "/connection/conn"}, f.prompts.completions())

	f.prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) {
		return values(100), nil
	}
	got, err = session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", ""))
	require.NoError(t, err)
	require.Len(t, got.Completion.Values, 100)
	require.False(t, got.Completion.HasMore)

	f.prompts.complete = nil
	got, err = session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", "none"))
	require.NoError(t, err)
	require.Equal(t, []string{}, got.Completion.Values, "an answer with no value is an empty list, never null")

	asked := len(f.prompts.completions())
	got, err = session.Complete(t.Context(), &mcp.CompleteParams{Ref: &mcp.CompleteReference{Type: "ref/resource", URI: "omniview://skills/fixture-plugin/{name}"},
		Argument: mcp.CompleteParamsArgument{Name: "name", Value: "c"}})
	require.NoError(t, err)
	require.Equal(t, []string{}, got.Completion.Values)
	got, err = session.Complete(t.Context(), completePrompt(fixturePrompt, "undeclared", "c"))
	require.NoError(t, err)
	require.Equal(t, []string{}, got.Completion.Values)
	require.Len(t, f.prompts.completions(), asked, "a resource reference and an argument the prompt does not declare are answered by the relay")

	_, err = session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", strings.Repeat("c", maxArgumentBytes+1)))
	require.ErrorContains(t, err, "argument is too long")
	_, err = session.Complete(t.Context(), completePrompt("nothing_here", "connection", "c"))
	require.ErrorContains(t, err, `unknown prompt "nothing_here"`)

	f.prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) {
		return []string{strings.Repeat("v", maxCompletionValueBytes+1), "kept", "line\nbreak", "token=abc123def456", ""}, nil
	}
	got, err = session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", "c"))
	require.NoError(t, err)
	require.Equal(t, []string{"kept"}, got.Completion.Values, "a value that the relay would have to change is left out, not changed")
	require.Equal(t, 5, got.Completion.Total)
}

func TestProvidersSwitchedOffPluginIsNeitherListedNorReadable(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	skill := "omniview://skills/fixture-plugin/crashloop"
	never := "omniview://skills/never-existed/crashloop"

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, false))
	listed, err := session.ListResources(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{fixtureContext}, uris(listed.Resources))
	templates, err := session.ListResourceTemplates(t.Context(), nil)
	require.NoError(t, err)
	require.Empty(t, templates.ResourceTemplates)
	prompts, err := session.ListPrompts(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{"omniview_triage", "other-plugin_check"}, promptNames(prompts.Prompts))

	reads := f.resources.reads.Load()
	_, offErr := session.ReadResource(t.Context(), readParams(fixtureInstructions))
	_, offTemplateErr := session.ReadResource(t.Context(), readParams(skill))
	_, neverErr := session.ReadResource(t.Context(), readParams(never))
	_, unknownErr := session.ReadResource(t.Context(), readParams("omniview://plugins/never-existed/instructions"))
	offCode, offMessage, offData := toldOf(t, offErr, fixtureInstructions)
	neverCode, neverMessage, neverData := toldOf(t, unknownErr, "omniview://plugins/never-existed/instructions")
	require.Equal(t, neverCode, offCode)
	require.Equal(t, neverMessage, offMessage)
	require.Equal(t, neverData, offData, "content a person switched off cannot be told from content that does not exist")
	templateCode, templateMessage, templateData := toldOf(t, offTemplateErr, skill)
	_, _, neverTemplateData := toldOf(t, neverErr, never)
	require.Equal(t, offCode, templateCode)
	require.Equal(t, offMessage, templateMessage)
	require.Equal(t, neverTemplateData, templateData)
	require.Equal(t, reads, f.resources.reads.Load())

	_, offPrompt := session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: fixturePrompt, Arguments: map[string]string{"connection": "c1"}})
	_, neverPrompt := session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "never-existed_x"})
	require.EqualError(t, offPrompt, strings.ReplaceAll(neverPrompt.Error(), "never-existed_x", fixturePrompt))
	_, offCompletion := session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", "c"))
	_, neverCompletion := session.Complete(t.Context(), completePrompt("never-existed_x", "connection", "c"))
	require.EqualError(t, offCompletion, strings.ReplaceAll(neverCompletion.Error(), "never-existed_x", fixturePrompt))

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, true))
	listed, err = session.ListResources(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{fixtureContext, fixtureInstructions}, uris(listed.Resources))
	_, err = session.ReadResource(t.Context(), readParams(skill))
	require.NoError(t, err)
}

func TestProvidersReadAfterPolicyMovedBeforeProjectionIsNotFound(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	cfg := f.relay.authority.cfg.clone()
	cfg.PluginEnabled[fixturePlugin] = false
	// The authority has the new document and the server still holds the resource: the window a read can fall in.
	f.relay.authority.UpdatePolicy(cfg)
	f.audited()
	reads := f.resources.reads.Load()
	_, err := session.ReadResource(t.Context(), readParams(fixtureInstructions))
	code, message, _ := toldOf(t, err, fixtureInstructions)
	require.EqualValues(t, jsonrpc.CodeInvalidParams, code)
	require.Equal(t, "Resource not found", message)
	require.Equal(t, reads, f.resources.reads.Load())
	events := f.audited()
	require.Equal(t, []string{auditRefused}, outcomesOf(events))
	require.Equal(t, string(ResourcesRead), events[0].Operation)
	require.Equal(t, string(AreaPlugins), events[0].Tool)
	require.Equal(t, fixturePlugin, events[0].PluginID)
}

func TestProvidersPolicyChangeCancelsAReadInFlight(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	entered := make(chan struct{})
	cancelled := make(chan error, 1)
	f.resources.read = func(ctx context.Context, _ BoundRead, _ string) (agentout.Result, error) {
		close(entered)
		<-ctx.Done()
		cancelled <- ctx.Err()
		return agentout.Result{Text: "an answer the policy no longer allows", Structured: nil}, nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := session.ReadResource(t.Context(), readParams(fixtureInstructions))
		done <- err
	}()
	<-entered
	require.Equal(t, []string{auditAdmitted}, outcomesOf(f.audited()))
	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, false))
	require.ErrorIs(t, <-cancelled, context.Canceled, "the provider's context is cancelled")
	err := <-done
	require.ErrorContains(t, err, readExpiredSentence, "an answer made under the old document is dropped")
	require.NotContains(t, err.Error(), "an answer the policy no longer allows")
	require.Equal(t, []string{auditCancelled}, outcomesOf(f.audited()))
}

func TestProvidersRetiredSessionCannotRead(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	_, err := session.ReadResource(t.Context(), readParams(fixtureContext))
	require.NoError(t, err)
	f.relay.authority.Retire()
	reads, gets := f.resources.reads.Load(), f.prompts.gets.Load()
	_, err = session.ReadResource(t.Context(), readParams(fixtureContext))
	require.ErrorContains(t, err, readExpiredSentence)
	_, err = session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "omniview_triage"})
	require.ErrorContains(t, err, readExpiredSentence)
	_, err = session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", "c"))
	require.ErrorContains(t, err, readExpiredSentence)
	require.Equal(t, reads, f.resources.reads.Load())
	require.Equal(t, gets, f.prompts.gets.Load())
}

func TestProvidersUnauthenticatedRequestNeverReachesTheHandlers(t *testing.T) {
	f := newProvidersFixture(t)
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"` + fixtureContext + `"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"prompts/get","params":{"name":"omniview_triage"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"completion/complete","params":{"ref":{"type":"ref/prompt","name":"` + fixturePrompt + `"},"argument":{"name":"connection","value":""}}}`,
	} {
		for _, authorization := range []string{"", "Bearer not-the-token"} {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.url, strings.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			if authorization != "" {
				req.Header.Set("Authorization", authorization)
			}
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		}
	}
	require.Zero(t, f.resources.reads.Load())
	require.Zero(t, f.prompts.gets.Load())
	require.Empty(t, f.prompts.completions())
}

func TestProvidersRegistrationPanicsOnWhatCannotBeServed(t *testing.T) {
	resource := func(specs ...ResourceSpec) []ResourceProvider { return []ResourceProvider{newFakeResources(specs...)} }
	prompt := func(specs ...PromptSpec) []PromptProvider { return []PromptProvider{newFakePrompts(specs...)} }
	fixed := func(area Area, uri string) ResourceSpec {
		return ResourceSpec{Area: area, Plugin: ident.HostPlugin, URI: uri, Name: "n"}
	}
	template := func(area Area, uri string) ResourceSpec {
		return ResourceSpec{Area: area, Plugin: ident.HostPlugin, URITemplate: uri, Name: "n"}
	}
	cases := []struct {
		name      string
		resources []ResourceProvider
		prompts   []PromptProvider
		want      string
	}{
		{name: "a URI outside the area", resources: resource(fixed(AreaContext, "omniview://skills/x")), want: `URI outside its area: "omniview://skills/x"`},
		{name: "a URI of no area", resources: resource(fixed(AreaContext, "https://example.invalid/x")), want: `URI outside its area: "https://example.invalid/x"`},
		{name: "an area without a path", resources: resource(fixed(AreaContext, "omniview://context/")), want: `URI outside its area: "omniview://context/"`},
		{name: "an unknown area", resources: resource(fixed("bogus", "omniview://bogus/x")), want: `unknown area: "bogus"`},
		{name: "two providers for one area", resources: []ResourceProvider{newFakeResources(fixed(AreaContext, "omniview://context/a")), newFakeResources(fixed(AreaContext, "omniview://context/b"))},
			want: `area claimed by two providers: "context"`},
		{name: "a duplicate URI", resources: resource(fixed(AreaContext, "omniview://context/a"), fixed(AreaContext, "omniview://context/a")), want: `duplicate URI: "omniview://context/a"`},
		{name: "a duplicate template", resources: resource(template(AreaContext, "omniview://context/{a}"), template(AreaContext, "omniview://context/{a}")), want: `duplicate URI: "omniview://context/{a}"`},
		{name: "both a URI and a template", resources: resource(ResourceSpec{Area: AreaContext, Plugin: ident.HostPlugin, URI: "omniview://context/a", URITemplate: "omniview://context/{a}", Name: "n"}),
			want: `resource must set one of URI and URITemplate: "n"`},
		{name: "neither a URI nor a template", resources: resource(ResourceSpec{Area: AreaContext, Plugin: ident.HostPlugin, Name: "n"}), want: `resource must set one of URI and URITemplate: "n"`},
		{name: "no name", resources: resource(ResourceSpec{Area: AreaContext, Plugin: ident.HostPlugin, URI: "omniview://context/a"}), want: `resource without a name: "omniview://context/a"`},
		{name: "a resource with no plugin", resources: resource(ResourceSpec{Area: AreaContext, URI: "omniview://context/a", Name: "n"}), want: `invalid plugin: "n"`},
		{name: "a prompt with no plugin", prompts: prompt(PromptSpec{Name: "x"}), want: `invalid plugin: "x"`},
		{name: "a space in a URI", resources: resource(fixed(AreaContext, "omniview://context/a b")), want: `character not allowed in a URI: "omniview://context/a b"`},
		{name: "a query in a URI", resources: resource(fixed(AreaContext, "omniview://context/a?b=c")), want: `character not allowed in a URI: "omniview://context/a?b=c"`},
		{name: "a bad escape", resources: resource(fixed(AreaContext, "omniview://context/a%zz")), want: `character not allowed in a URI: "omniview://context/a%zz"`},
		{name: "braces in a fixed URI", resources: resource(fixed(AreaContext, "omniview://context/{a}")), want: `character not allowed in a URI: "omniview://context/{a}"`},
		{name: "an unclosed expression", resources: resource(template(AreaContext, "omniview://context/{a")), want: `unclosed URI template expression: "omniview://context/{a"`},
		{name: "an expression with an operator", resources: resource(template(AreaContext, "omniview://context/{+a}")), want: `invalid URI template variable: "omniview://context/{+a}"`},
		{name: "an empty expression", resources: resource(template(AreaContext, "omniview://context/{}")), want: `invalid URI template variable: "omniview://context/{}"`},
		{name: "a repeated variable", resources: resource(template(AreaContext, "omniview://context/{a}/{a}")), want: `URI template repeats a variable: "omniview://context/{a}/{a}"`},
		{name: "a template without a variable", resources: resource(template(AreaContext, "omniview://context/a")), want: `URI template without a variable: "omniview://context/a"`},
		{name: "a prompt name with a space", prompts: prompt(PromptSpec{Plugin: ident.HostPlugin, Name: "bad name"}), want: `invalid prompt name: "bad name"`},
		{name: "a prompt name with a capital", prompts: prompt(PromptSpec{Plugin: ident.HostPlugin, Name: "Triage"}), want: `invalid prompt name: "Triage"`},
		{name: "an empty prompt name", prompts: prompt(PromptSpec{Plugin: ident.HostPlugin, Name: ""}), want: `invalid prompt name: ""`},
		{name: "a duplicate prompt name", prompts: []PromptProvider{newFakePrompts(PromptSpec{Plugin: ident.HostPlugin, Name: "x"}), newFakePrompts(PromptSpec{Plugin: ident.HostPlugin, Name: "x"})},
			want: `duplicate prompt name: "omniview_x"`},
		{name: "too many arguments", prompts: prompt(PromptSpec{Plugin: ident.HostPlugin, Name: "x", Arguments: make([]PromptArgument, maxPromptArguments+1)}), want: `too many prompt arguments: "x"`},
		{name: "an argument without a name", prompts: prompt(PromptSpec{Plugin: ident.HostPlugin, Name: "x", Arguments: []PromptArgument{{Name: ""}}}), want: `invalid prompt argument name: "x "`},
		{name: "a repeated argument", prompts: prompt(PromptSpec{Plugin: ident.HostPlugin, Name: "x", Arguments: []PromptArgument{{Name: "a"}, {Name: "a"}}}), want: `duplicate prompt argument: "x a"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.PanicsWithValue(t, "mcprelay: providers: "+c.want, func() {
				New(Options{Log: logging.NewNop(), Resources: c.resources, Prompts: c.prompts})
			})
		})
	}
}

func TestProvidersRepliesAreFixedSentences(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	hostile := errors.New("token=hunter-two at https://u:pw-secret@cluster")
	cases := []struct {
		name  string
		reply agentout.Result
		err   error
		want  string
		// quiet says that a completion with this reply is no failure: the value is left out.
		quiet bool
	}{
		{name: "a reply over the maximum", reply: agentout.Result{Text: strings.Repeat("a", agentout.MaxResponseBytes+1)}, want: readTooLargeSentence, quiet: true},
		{name: "an error with hostile text", err: hostile, want: readFailedSentence},
		{name: "a wrapped error with hostile text", err: fmt.Errorf("while reading: %w", hostile), want: readFailedSentence},
		{name: "a JSON-RPC error a provider made", err: &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "token=hunter-two"}, want: readFailedSentence},
		{name: "content that is unavailable", err: fmt.Errorf("token=hunter-two: %w", ErrUnavailable), want: readUnavailableSentence},
		{name: "content that does not exist", err: fmt.Errorf("token=hunter-two: %w", ErrNotFound), want: "Resource not found"},
	}
	for _, c := range cases {
		f.resources.read = func(context.Context, BoundRead, string) (agentout.Result, error) { return c.reply, c.err }
		f.prompts.get = func(context.Context, BoundRead, PromptRef, map[string]string) (agentout.Result, error) {
			return c.reply, c.err
		}
		f.prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) {
			return []string{c.reply.Text}, c.err
		}
		_, readErr := session.ReadResource(t.Context(), readParams(fixtureInstructions))
		_, getErr := session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: fixturePrompt, Arguments: map[string]string{"connection": "c1"}})
		_, completeErr := session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", "c"))
		notFoundOfAPrompt := `unknown prompt "` + fixturePrompt + `"`
		for _, answer := range []struct {
			name string
			err  error
			want string
		}{
			{"read", readErr, c.want},
			{"get", getErr, strings.Replace(c.want, "Resource not found", notFoundOfAPrompt, 1)},
			{"complete", completeErr, strings.Replace(c.want, "Resource not found", notFoundOfAPrompt, 1)},
		} {
			if c.quiet && answer.name == "complete" {
				require.NoError(t, answer.err, "a value over its cap is left out, which is no failure")
				continue
			}
			require.ErrorContains(t, answer.err, answer.want, c.name+" "+answer.name)
			require.NotContains(t, answer.err.Error(), "hunter-two")
			require.NotContains(t, answer.err.Error(), "pw-secret")
		}
	}

	// The whole result, as it is written, is at most the size that the person set: 32 KiB here.
	room := agentout.DefaultResponseBytes - resultTypeReserve - wireSize(t, resourceReadResult(fixtureInstructions, "text/markdown", asData(fixturePlugin, "resource", "")))
	f.resources.read = func(context.Context, BoundRead, string) (agentout.Result, error) {
		return agentout.Result{Text: strings.Repeat("a", room)}, nil
	}
	read, err := session.ReadResource(t.Context(), readParams(fixtureInstructions))
	require.NoError(t, err, "a reply that is exactly the size is allowed")
	require.Equal(t, asData(fixturePlugin, "resource", strings.Repeat("a", room)), read.Contents[0].Text)
	require.Len(t, read.Contents[0].Text, room+len(asData(fixturePlugin, "resource", "")))

	f.resources.read = func(context.Context, BoundRead, string) (agentout.Result, error) { return agentout.Result{}, hostile }
	_, err = session.ReadResource(t.Context(), readParams(fixtureInstructions))
	require.Error(t, err)
	var failures []map[string]any
	for _, record := range f.logs.Records() {
		if record.Message != "mcp relay: a provider's read did not complete" {
			continue
		}
		fields := map[string]any{}
		for _, field := range record.Fields {
			fields[field.Key] = field.Value
		}
		require.NotEmpty(t, fields["errorClass"])
		require.NotEmpty(t, fields["operation"])
		failures = append(failures, fields)
	}
	require.NotEmpty(t, failures)
	require.Equal(t, "*errors.errorString", failures[len(failures)-1]["errorType"], "the log holds the class and the Go type of the error")
	for _, record := range f.logs.Records() {
		require.NotContains(t, record.Message, "hunter-two")
		for _, field := range record.Fields {
			require.NotContains(t, fmt.Sprint(field.Value), "hunter-two")
			require.NotContains(t, fmt.Sprint(field.Value), "pw-secret")
		}
	}
}

func TestProvidersBoundaryAdmitsNothingForARead(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	boundary := invocation.NewBoundary(f.relay.authority)
	target := invocation.Target{Provider: fixturePlugin, Connection: "c1"}
	var mu sync.Mutex
	asAgent, asHost := make(map[ReadOperation]error), make(map[ReadOperation]error)
	principals := make(map[ReadOperation]invocation.Kind)
	try := func(ctx context.Context, call BoundRead) {
		_, agentErr := boundary.Admit(ctx, "resource.GetConnection", target)
		_, hostErr := boundary.Admit(invocation.HostContext(ctx), "resource.GetConnection", target)
		mu.Lock()
		asAgent[call.Operation()], asHost[call.Operation()], principals[call.Operation()] = agentErr, hostErr, call.Principal().Kind()
		mu.Unlock()
	}
	f.resources.read = func(ctx context.Context, call BoundRead, _ string) (agentout.Result, error) {
		try(ctx, call)
		return agentout.Result{Text: "x"}, nil
	}
	f.prompts.get = func(ctx context.Context, call BoundRead, _ PromptRef, _ map[string]string) (agentout.Result, error) {
		try(ctx, call)
		return agentout.Result{Text: "x"}, nil
	}
	f.prompts.complete = func(ctx context.Context, call BoundRead, _ CompletionRef, _, _ string) ([]string, error) {
		try(ctx, call)
		return nil, nil
	}
	_, err := session.ReadResource(t.Context(), readParams(fixtureInstructions))
	require.NoError(t, err)
	_, err = session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: fixturePrompt, Arguments: map[string]string{"connection": "c1"}})
	require.NoError(t, err)
	_, err = session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", "c"))
	require.NoError(t, err)
	require.Len(t, asAgent, 3)
	for _, operation := range []ReadOperation{ResourcesRead, PromptsGet, CompletionComplete} {
		require.Equal(t, invocation.KindAgent, principals[operation])
		require.Error(t, asAgent[operation], "the boundary admits nothing for the agent of a read: %s", operation)
		require.NoError(t, asHost[operation], "a provider reads host stores as the host: %s", operation)
	}
}

func TestProvidersReachIsTheAccessPolicys(t *testing.T) {
	key := access.Key{Plugin: fixturePlugin, Connection: "c1"}
	sources := accesstest.NewSources(accesstest.Observing(fixturePlugin, "c1", "env-1", "widgets"))
	target := invocation.Target{Provider: fixturePlugin, Connection: "c1"}
	authority := NewAuthority()
	for _, c := range []struct {
		name   string
		policy *access.Policy
		// authority is the relay's authority when the policy asks it, as the host's does.
		authority *Authority
		denied    bool
	}{
		{name: "a policy that has no policy for agents", policy: access.New(sources), denied: true},
		{name: "no policy at all", policy: nil, denied: true},
		{name: "the policy of the host, which asks the relay's authority for the session of the read", policy: access.New(sources, access.WithAgents(authority)), authority: authority},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newProvidersFixture(t, func(o *Options) {
				o.Access = c.policy
				if c.authority != nil {
					o.Authority = c.authority
				}
			})
			require.NoError(t, f.service.SetGraphReads(f.settingsCtx, true))
			session := f.connect(t, nil)
			var mu sync.Mutex
			type outcome struct {
				err         error
				connections []access.Connection
			}
			got := make(map[ReadOperation]outcome)
			reach := func(ctx context.Context, call BoundRead) {
				answer, err := call.Reach(ctx, target)
				mu.Lock()
				got[call.Operation()] = outcome{err: err, connections: answer.Connections()}
				mu.Unlock()
			}
			f.resources.read = func(ctx context.Context, call BoundRead, _ string) (agentout.Result, error) {
				reach(ctx, call)
				return agentout.Result{Text: "x"}, nil
			}
			f.prompts.get = func(ctx context.Context, call BoundRead, _ PromptRef, _ map[string]string) (agentout.Result, error) {
				reach(ctx, call)
				return agentout.Result{Text: "x"}, nil
			}
			f.prompts.complete = func(ctx context.Context, call BoundRead, _ CompletionRef, _, _ string) ([]string, error) {
				reach(ctx, call)
				return nil, nil
			}
			_, err := session.ReadResource(t.Context(), readParams(fixtureInstructions))
			require.NoError(t, err)
			_, err = session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: fixturePrompt, Arguments: map[string]string{"connection": "c1"}})
			require.NoError(t, err)
			_, err = session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", "c"))
			require.NoError(t, err)
			require.Len(t, got, 3)
			for _, operation := range []ReadOperation{ResourcesRead, PromptsGet, CompletionComplete} {
				if c.denied {
					require.ErrorIs(t, got[operation].err, access.ErrDenied, string(operation))
					continue
				}
				require.NoError(t, got[operation].err, string(operation))
				require.Len(t, got[operation].connections, 1, string(operation))
				require.Equal(t, key, got[operation].connections[0].Key)
				require.Equal(t, access.Reads, got[operation].connections[0].Reason)
			}
		})
	}
}

func TestProvidersAuditEachOperationWithoutWhatWasAsked(t *testing.T) {
	type operation struct {
		name    string
		subject string
		do      func(session *mcp.ClientSession) error
		block   func(f *providersFixture, entered chan<- struct{})
		fail    func(f *providersFixture)
	}
	operations := []operation{
		{name: string(ResourcesRead), subject: string(AreaPlugins),
			do: func(s *mcp.ClientSession) error {
				_, err := s.ReadResource(context.Background(), readParams(fixtureInstructions))
				return err
			},
			block: func(f *providersFixture, entered chan<- struct{}) {
				f.resources.read = func(ctx context.Context, _ BoundRead, _ string) (agentout.Result, error) {
					entered <- struct{}{}
					<-ctx.Done()
					return agentout.Result{}, ctx.Err()
				}
			},
			fail: func(f *providersFixture) {
				f.resources.read = func(context.Context, BoundRead, string) (agentout.Result, error) {
					return agentout.Result{}, errors.New("failed")
				}
			}},
		{name: string(PromptsGet), subject: fixturePrompt,
			do: func(s *mcp.ClientSession) error {
				_, err := s.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: fixturePrompt, Arguments: map[string]string{"connection": "c1"}})
				return err
			},
			block: func(f *providersFixture, entered chan<- struct{}) {
				f.prompts.get = func(ctx context.Context, _ BoundRead, _ PromptRef, _ map[string]string) (agentout.Result, error) {
					entered <- struct{}{}
					<-ctx.Done()
					return agentout.Result{}, ctx.Err()
				}
			},
			fail: func(f *providersFixture) {
				f.prompts.get = func(context.Context, BoundRead, PromptRef, map[string]string) (agentout.Result, error) {
					return agentout.Result{}, errors.New("failed")
				}
			}},
		{name: string(CompletionComplete), subject: fixturePrompt,
			do: func(s *mcp.ClientSession) error {
				_, err := s.Complete(context.Background(), completePrompt(fixturePrompt, "connection", "c"))
				return err
			},
			block: func(f *providersFixture, entered chan<- struct{}) {
				f.prompts.complete = func(ctx context.Context, _ BoundRead, _ CompletionRef, _, _ string) ([]string, error) {
					entered <- struct{}{}
					<-ctx.Done()
					return nil, ctx.Err()
				}
			},
			fail: func(f *providersFixture) {
				f.prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) {
					return nil, errors.New("failed")
				}
			}},
	}
	for _, op := range operations {
		t.Run(op.name, func(t *testing.T) {
			f := newProvidersFixture(t)
			session := f.connect(t, nil)
			check := func(events []AuditEvent, outcomes ...string) {
				t.Helper()
				require.Equal(t, outcomes, outcomesOf(events))
				for _, event := range events {
					require.Equal(t, op.name, event.Operation)
					require.Equal(t, op.subject, event.Tool)
					require.Equal(t, fixturePlugin, event.PluginID)
					require.NotEmpty(t, event.InvocationID)
					require.NotEmpty(t, event.SessionID)
					require.Equal(t, events[0].InvocationID, event.InvocationID)
				}
			}

			require.NoError(t, op.do(session))
			check(f.audited(), auditAdmitted, auditSucceeded)

			op.fail(f)
			require.Error(t, op.do(session))
			check(f.audited(), auditAdmitted, auditFailed)

			entered := make(chan struct{}, 1)
			op.block(f, entered)
			done := make(chan error, 1)
			go func() { done <- op.do(session) }()
			<-entered
			require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, false), "any change of the document cancels what it was bound under")
			require.ErrorContains(t, <-done, readExpiredSentence)
			check(f.audited(), auditAdmitted, auditCancelled)

			cfg := f.relay.authority.cfg.clone()
			cfg.PluginEnabled[fixturePlugin] = false
			f.relay.authority.UpdatePolicy(cfg)
			f.audited()
			require.Error(t, op.do(session))
			check(f.audited(), auditRefused)
		})
	}
}

func TestProvidersAuditAndLogHoldNothingTheClientChoseOrTheProviderMade(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	f.resources.read = func(context.Context, BoundRead, string) (agentout.Result, error) {
		return agentout.Result{Text: "secret-content"}, nil
	}
	f.prompts.get = func(context.Context, BoundRead, PromptRef, map[string]string) (agentout.Result, error) {
		return agentout.Result{Text: "secret-content"}, nil
	}
	f.prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) {
		return []string{"secret-content"}, nil
	}
	_, err := session.ReadResource(t.Context(), readParams("omniview://skills/fixture-plugin/secret-uri-token"))
	require.NoError(t, err)
	_, err = session.ReadResource(t.Context(), readParams("omniview://skills/fixture-plugin/secret-uri-token/not-registered"))
	require.Error(t, err)
	_, err = session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: fixturePrompt, Arguments: map[string]string{"connection": "secret-arg"}})
	require.NoError(t, err)
	_, err = session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "secret-name-token"})
	require.Error(t, err)
	_, err = session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", "secret-arg"))
	require.NoError(t, err)
	_, err = session.Complete(t.Context(), completePrompt("secret-name-token", "connection", "secret-arg"))
	require.Error(t, err)
	_, err = session.Complete(t.Context(), &mcp.CompleteParams{Ref: &mcp.CompleteReference{Type: "ref/resource", URI: "omniview://secret-uri-token/{x}"},
		Argument: mcp.CompleteParamsArgument{Name: "x", Value: "secret-arg"}})
	require.NoError(t, err)

	events := f.audited()
	require.NotEmpty(t, events)
	for _, event := range events {
		encoded, marshalErr := json.Marshal(event)
		require.NoError(t, marshalErr)
		for _, secret := range []string{"secret-uri-token", "secret-arg", "secret-content", "secret-name-token"} {
			require.NotContains(t, string(encoded), secret)
		}
		require.Contains(t, []string{string(AreaSkills), fixturePrompt, unknownSubject}, event.Tool)
	}
	var out bytes.Buffer
	for _, record := range f.logs.Records() {
		out.WriteString(record.Message)
		for _, field := range record.Fields {
			fmt.Fprint(&out, field.Key, field.Value)
		}
	}
	for _, secret := range []string{"secret-uri-token", "secret-arg", "secret-content", "secret-name-token"} {
		require.NotContains(t, out.String(), secret)
	}
}

func TestProvidersChangedRefreshesTheLists(t *testing.T) {
	f := newProvidersFixture(t)
	resourcesChanged, promptsChanged := make(chan struct{}, 8), make(chan struct{}, 8)
	session := f.connect(t, &mcp.ClientOptions{
		ResourceListChangedHandler: func(context.Context, *mcp.ResourceListChangedRequest) { resourcesChanged <- struct{}{} },
		PromptListChangedHandler:   func(context.Context, *mcp.PromptListChangedRequest) { promptsChanged <- struct{}{} },
	})

	added := ResourceSpec{Area: AreaProblems, Plugin: ident.HostPlugin, URI: "omniview://problems/summary", Name: "summary"}
	f.resources.set(append(fixtureResources(), added)...)
	f.relay.refresh.passes.Wait()
	listed, err := session.ListResources(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{fixtureContext, fixtureInstructions, added.URI}, uris(listed.Resources))
	<-resourcesChanged
	read, err := session.ReadResource(t.Context(), readParams(added.URI))
	require.NoError(t, err)
	require.Equal(t, "content of "+added.URI, read.Contents[0].Text)

	f.prompts.set(fixturePrompts()[:2]...)
	f.relay.refresh.passes.Wait()
	prompts, err := session.ListPrompts(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{fixturePrompt, "omniview_triage"}, promptNames(prompts.Prompts))
	<-promptsChanged

	f.resources.set()
	f.relay.refresh.passes.Wait()
	listed, err = session.ListResources(t.Context(), nil)
	require.NoError(t, err)
	require.Empty(t, listed.Resources)
	<-resourcesChanged
	_, err = session.ReadResource(t.Context(), readParams(added.URI))
	require.ErrorContains(t, err, "Resource not found")

	// An entry that cannot be served is left out and logged with its reason, never with its detail.
	f.resources.set(ResourceSpec{Area: AreaContext, Plugin: ident.HostPlugin, URI: "omniview://skills/secret-detail", Name: "bad"}, fixtureResources()[0])
	f.relay.refresh.passes.Wait()
	listed, err = session.ListResources(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{fixtureContext}, uris(listed.Resources))
	refused := 0
	for _, record := range f.logs.Records() {
		if record.Message == "mcp relay: a provider's entry cannot be served" {
			refused++
			require.Equal(t, []string{"reason", "URI outside its area"}, []string{record.Fields[0].Key, fmt.Sprint(record.Fields[0].Value)})
			require.Len(t, record.Fields, 1)
		}
	}
	require.Equal(t, 1, refused)
}

func TestProvidersChangesThatArriveDuringAPassAreOnePass(t *testing.T) {
	f := newProvidersFixture(t)
	before := f.resources.asked.Load()
	f.resources.gate = make(chan struct{})
	f.resources.fire()
	<-f.resources.entered
	for range 20 {
		f.resources.fire()
	}
	close(f.resources.gate)
	f.relay.refresh.passes.Wait()
	require.Equal(t, before+2, f.resources.asked.Load(), "twenty one changes are two passes: the one that ran and the one that was owed")
}

func TestProvidersShutdownStopsTheProviders(t *testing.T) {
	f := newProvidersFixture(t)
	f.resources.mu.Lock()
	var kept func()
	for _, changed := range f.resources.watchers {
		kept = changed
	}
	f.resources.mu.Unlock()
	require.NotNil(t, kept)

	require.NoError(t, f.relay.ServiceShutdown())
	require.EqualValues(t, 1, f.resources.stopped.Load())
	require.EqualValues(t, 1, f.prompts.stopped.Load())
	asked := f.resources.asked.Load()
	kept() // A provider that kept the function after it was stopped.
	f.relay.refresh.passes.Wait()
	require.Equal(t, asked, f.resources.asked.Load())
}

func TestProvidersAtRestHoldNoPassAndNoRead(t *testing.T) {
	f := newProvidersFixture(t)
	f.resources.set(manyResources(20, 50)...)
	f.prompts.set(manyPrompts(20, 50)...)
	f.relay.refresh.passes.Wait()
	for range 32 {
		session := f.connect(t, nil)
		resources, err := session.ListResources(t.Context(), nil)
		require.NoError(t, err)
		require.Len(t, resources.Resources, 1000)
		prompts, err := session.ListPrompts(t.Context(), nil)
		require.NoError(t, err)
		require.Len(t, prompts.Prompts, 1000)
	}
	var dump bytes.Buffer
	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&dump, 2))
	for _, symbol := range []string{"listRefresh", "refreshProviders", "askProviders", "serveRead", "BindRead", "EndRead"} {
		require.NotContains(t, dump.String(), symbol, "a goroutine of the providers' machinery outlived its work")
	}
	f.relay.refresh.mu.Lock()
	require.False(t, f.relay.refresh.running)
	require.False(t, f.relay.refresh.dirty)
	f.relay.refresh.mu.Unlock()
}

func TestProvidersProjectionGivesTheServerOnlyWhatChanged(t *testing.T) {
	held := map[string]*heldEntry[listedResource]{}
	first := listedResource{provider: 0, spec: ResourceSpec{Area: AreaContext, Plugin: ident.HostPlugin, URI: "omniview://context/a", Name: "a"}}
	changed := first
	changed.spec.Description = "different"

	require.True(t, keep(held, "a", first, 1, sameResource), "a new entry is given")
	require.False(t, keep(held, "a", first, 2, sameResource), "an entry that is as it was is not")
	require.True(t, keep(held, "a", changed, 3, sameResource), "a changed one is")
	require.True(t, keep(held, "b", first, 3, sameResource))
	require.Empty(t, sweep(held, 3), "both were listed in the last pass")
	require.False(t, keep(held, "a", changed, 4, sameResource))
	require.Equal(t, []string{"b"}, sweep(held, 4), "an entry the last pass did not list is taken away")
	require.Len(t, held, 1)
}
