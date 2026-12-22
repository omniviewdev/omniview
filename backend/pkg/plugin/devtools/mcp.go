package devtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// The agent tools of the development plugins: the same service the window's
// developer page drives, as a family of host tools the MCP relay serves beside
// the plugins' own. The id of each is a host id, omniview/dev.<verb>.v1, and its
// name in MCP is omniview_dev_<verb>. The relay applies its policy and
// consent to them, using their host-authored effects for classification.

const (
	// FamilyID keys the tools' switch in the relay's policy: the host's reserved plugin id, which every host id is under.
	FamilyID = ident.HostPlugin
	// FamilyName is what a person reads for them.
	FamilyName = "Omniview"
)

// The ids of the tools. Each is named omniview_dev_<verb> in MCP, and the relay's policy overrides are keyed by that name.
const (
	toolPlugins  = "omniview/dev.plugins.v1"
	toolLoad     = "omniview/dev.load.v1"
	toolUnload   = "omniview/dev.unload.v1"
	toolReload   = "omniview/dev.reload.v1"
	toolRebuild  = "omniview/dev.rebuild.v1"
	toolLogs     = "omniview/dev.logs.v1"
	toolProblems = "omniview/dev.problems.v1"
)

// Tools is the service as a family of host tools for the MCP relay.
type Tools struct {
	service *Service

	mu sync.Mutex
	// allowed is the relay's rule for the plugins an agent may reach (SetPluginGate); nil until it is given: every plugin.
	allowed func(pluginID string) bool
}

// MCPTools returns the service's family of host tools.
func (s *Service) MCPTools() *Tools { return &Tools{service: s, mu: sync.Mutex{}, allowed: nil} }

// SetPluginGate gives the family the relay's rule for the plugins an agent may reach: the user's per-plugin switches (Settings, AI Tools). A tool lists only
// those plugins and refuses to act on any other.
func (t *Tools) SetPluginGate(allowed func(pluginID string) bool) {
	t.mu.Lock()
	t.allowed = allowed
	t.mu.Unlock()
}

// reachable says whether an agent may reach a plugin: every plugin until the relay gives its rule.
func (t *Tools) reachable(pluginID string) bool {
	t.mu.Lock()
	allowed := t.allowed
	t.mu.Unlock()
	return allowed == nil || allowed(pluginID)
}

// switchedOff is the answer of a tool asked about a plugin the user keeps from agents.
func switchedOff(pluginID string) toolcatalog.HostResult {
	return toolcatalog.HostResult{
		Reply:   toolcatalog.ErrorReply("Cannot reach %s: the user has switched this plugin off for agents.", echoed(pluginID)),
		Outcome: sdkaction.OutcomeDenied,
	}
}

// pluginFailure is the answer to a tool that asked for a plugin that cannot be read: the id that the agent gave is in the host's words only as the caller's, cut and in the envelope.
func pluginFailure(err error, pluginID string) toolcatalog.HostResult {
	var app *apperror.AppError
	switch {
	case !errors.As(err, &app):
		return toolFailure("Cannot read that plugin: %s", echoed(pluginID))
	case app.Type == apperror.TypePluginNotFound:
		return toolFailure("Plugin not found: No plugin with id %s was found.", echoed(pluginID))
	default:
		return toolFailure("Not linked for development: Plugin %s is not linked for development.", echoed(pluginID))
	}
}

// ID names the family.
func (t *Tools) ID() string { return FamilyID }

// Name is what a person reads for the family.
func (t *Tools) Name() string { return FamilyName }

// Subscribe calls changed when Tools may answer differently.
func (t *Tools) Subscribe(changed func()) func() { return t.service.Subscribe(changed) }

// wordBuild is the search word of the tools that concern a build.
const wordBuild = "build"

// Tools are the family's tools: none while no plugin is linked for
// development, so an agent of a person who develops no plugin is offered none.
func (t *Tools) Tools() []toolcatalog.HostTool {
	if !t.service.anyLinked() {
		return nil
	}
	return []toolcatalog.HostTool{
		t.tool(toolPlugins, "List development plugins", []string{"plugins", "list", "status", wordBuild},
			"List the plugins linked for development from a checkout, each with its phase (ready, starting, building, failed, stopped). "+
				"The answer also has what its source builds, the stages of its lifecycle, its last build, its problems and the actions it offers now.",
			sdkaction.EffectRead, closedArguments(nil, nil), nil, t.list),
		t.tool(toolLoad, "Load a development plugin", []string{"load", "start", wordBuild},
			"Start a development plugin that is stopped or whose start failed: its dev server and its build, then load it. Waits until "+
				"every stage it needs is ready and returns the plugin; a failure returns the plugin with its phase, error and problems.",
			sdkaction.EffectWrite, pluginArgument(), nil, t.action(ActionStart)),
		t.tool(toolUnload, "Unload a development plugin", []string{"unload", "stop"},
			"Stop a development plugin: its dev server, its build watcher and its backend. It stays linked; omniview_dev_load starts it again.",
			sdkaction.EffectDestructive, pluginArgument(), &sdkaction.Confirmation{
				Title: "Unload development plugin?", Message: "This stops the development server, build watcher, and backend of the selected plugin.",
				Label: "Unload plugin",
			}, t.action(ActionStop)),
		t.tool(toolReload, "Reload a development plugin", []string{"reload", "restart"},
			"Load a running development plugin again from what is built, with no build: its backend restarts and the window loads its interface again.",
			sdkaction.EffectWrite, pluginArgument(), nil, t.action(ActionReload)),
		t.tool(toolRebuild, "Rebuild a development plugin", []string{"rebuild", wordBuild, "compile"},
			"Build a development plugin's Go backend again and reload it, its dev server kept. Waits for the build and the reload and returns "+
				"the plugin: ok is false when the build or the reload failed, and its problems say where.",
			sdkaction.EffectWrite, pluginArgument(), nil, t.action(ActionRebuild)),
		t.tool(toolLogs, "Read development output", []string{"logs", "output", wordBuild, "errors"},
			"Read what a development plugin's build, build watcher and dev server wrote. Without after, the last lines; with after, the lines "+
				"after that line number (next of an earlier answer), so a caller can follow the output.",
			sdkaction.EffectRead, logArguments(), nil, t.logs),
		t.tool(toolProblems, "List development problems", []string{"errors", "problems", "compile", "diagnostics"},
			"List the problems of a development plugin's source, each with its file, line and column. "+
				"They are the Go compiler's errors and the errors of Vite's transform of its interface. The answer also says why the plugin failed, when it did.",
			sdkaction.EffectRead, pluginArgument(), nil, t.problems),
	}
}

func (t *Tools) tool(
	id, label string, keywords []string, description string, effect sdkaction.Effect, params sdkaction.Schema, confirmation *sdkaction.Confirmation,
	run toolcatalog.HostHandler,
) toolcatalog.HostTool {
	return toolcatalog.HostTool{
		Descriptor: sdkaction.Descriptor{
			ID:              id,
			Label:           label,
			Description:     description,
			Keywords:        keywords,
			Icon:            "",
			Scope:           sdkaction.ScopePlugin,
			Streaming:       false,
			Effect:          effect,
			ParamsSchema:    params.Ptr(),
			OutputSchema:    nil,
			Hidden:          false,
			Group:           "",
			Order:           0,
			Confirmation:    confirmation,
			Availability:    nil,
			Cancellation:    "",
			DeadlineSeconds: 0,
			ProgressSchema:  nil,
			Idempotent:      effect == sdkaction.EffectRead,
			OpenWorld:       false,
			Keybinding:      "",
			Presentation:    nil,
			Bulk:            false,
			ConnectionOwner: "",
		},
		Handler:          run,
		NativeOperations: nil,
	}
}

func closedArguments(properties map[string]sdkaction.SchemaProperty, required []string) sdkaction.Schema {
	return sdkaction.Schema{
		Properties:           properties,
		Required:             required,
		Description:          "",
		AdditionalProperties: new(false),
	}
}

func pluginArgument() sdkaction.Schema {
	return closedArguments(map[string]sdkaction.SchemaProperty{
		"plugin_id": {
			Type:                 sdkaction.SchemaString,
			Description:          "ID of a development plugin; omniview_dev_plugins lists them.",
			Enum:                 nil,
			Minimum:              nil,
			Maximum:              nil,
			MinLength:            new(uint64(1)),
			Properties:           nil,
			Required:             nil,
			AdditionalProperties: nil,
			Items:                nil,
		},
	}, []string{"plugin_id"})
}

func integerArgument(description string, minValue, maxValue *json.Number) sdkaction.SchemaProperty {
	return sdkaction.SchemaProperty{
		Type:                 sdkaction.SchemaInteger,
		Description:          description,
		Enum:                 nil,
		Minimum:              minValue,
		Maximum:              maxValue,
		MinLength:            nil,
		Properties:           nil,
		Required:             nil,
		AdditionalProperties: nil,
		Items:                nil,
	}
}

func logArguments() sdkaction.Schema {
	arguments := pluginArgument()
	arguments.Properties["after"] = integerArgument(
		"Return the lines after this line number; omit for the last lines.", sdkaction.Number("0"), nil,
	)
	arguments.Properties["limit"] = integerArgument(
		fmt.Sprintf("Most lines to return; %d when omitted.", agentout.DevLogLinesDefault),
		sdkaction.Number("1"), sdkaction.Number(strconv.Itoa(agentout.DevLogLinesMax)),
	)
	return arguments
}

type pluginRequest struct {
	PluginID string  `json:"plugin_id"`
	After    *uint64 `json:"after"`
	Limit    int     `json:"limit"`
}

func decode(arguments json.RawMessage) (pluginRequest, error) {
	var request pluginRequest
	if len(arguments) == 0 {
		return request, nil
	}
	if err := json.Unmarshal(arguments, &request); err != nil {
		return request, fmt.Errorf("arguments: %w", err)
	}
	return request, nil
}

func (t *Tools) list(ctx context.Context, _ json.RawMessage) (toolcatalog.HostResult, error) {
	snapshot := t.service.List()
	plugins := make([]Plugin, 0, len(snapshot.Plugins))
	for _, plugin := range snapshot.Plugins {
		if t.reachable(plugin.ID) {
			plugins = append(plugins, plugin)
		}
	}
	snapshot.Plugins, snapshot.Worst = plugins, order(plugins)
	answer, err := listAnswer(ctx, snapshot)
	if err != nil {
		return toolcatalog.HostResult{Reply: nil, Outcome: sdkaction.OutcomeFailed}, err
	}
	return toolAnswer(answer, sdkaction.OutcomeSucceeded)
}

// actionResult is the answer of an action: whether it did what it was asked,
// and the plugin as it left it.
type actionResult struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Plugin Plugin `json:"plugin"`
}

// action runs one action. A failed build is a normal answer with a failed
// native outcome, so the agent can read its diagnostics without implying success.
func (t *Tools) action(action Action) toolcatalog.HostHandler {
	return func(ctx context.Context, arguments json.RawMessage) (toolcatalog.HostResult, error) {
		request, err := decode(arguments)
		if err != nil {
			return toolFailure("%s", err.Error()), nil
		}
		if !t.reachable(request.PluginID) {
			return switchedOff(request.PluginID), nil
		}
		current, err := t.service.Get(request.PluginID)
		if err != nil {
			return pluginFailure(err, request.PluginID), nil
		}
		if reason := unavailable(current, action); reason != "" {
			return toolFailure("Cannot %s %s: %s", action, current.ID, reason), nil
		}
		if err = ctx.Err(); err != nil {
			return toolcatalog.HostResult{Reply: nil, Outcome: sdkaction.OutcomeCancelled}, err
		}
		plugin, err := t.service.Do(ctx, action, request.PluginID)
		return toolActionAnswer(ctx, plugin, err)
	}
}

func toolActionAnswer(ctx context.Context, plugin Plugin, err error) (toolcatalog.HostResult, error) {
	result := actionResult{OK: err == nil, Error: "", Plugin: plugin}
	outcome := sdkaction.OutcomeSucceeded
	if err != nil {
		result.Error = summary(err.Error())
		outcome = sdkaction.OutcomeFailed
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			// The development server may have started a build or reload before
			// the caller stopped observing it.
			outcome = sdkaction.OutcomeUnknown
		}
	}
	// The action ran. Its answer says so whatever the size of what the plugin found (see [actionAnswer]).
	answer, answerErr := actionAnswer(ctx, plugin, err, result)
	if answerErr != nil {
		return toolcatalog.HostResult{Reply: nil, Outcome: sdkaction.OutcomeFailed}, answerErr
	}
	return toolAnswer(answer, outcome)
}

func toolAnswer(answer any, outcome sdkaction.Outcome) (toolcatalog.HostResult, error) {
	result, err := toolcatalog.JSONReply(answer)
	return toolcatalog.HostResult{Reply: result, Outcome: outcome}, err
}

func toolFailure(format string, args ...any) toolcatalog.HostResult {
	return toolcatalog.HostResult{Reply: toolcatalog.ErrorReply(format, args...), Outcome: sdkaction.OutcomeFailed}
}

func (t *Tools) logs(ctx context.Context, arguments json.RawMessage) (toolcatalog.HostResult, error) {
	request, err := decode(arguments)
	if err != nil {
		return toolFailure("%s", err.Error()), nil
	}
	if !t.reachable(request.PluginID) {
		return switchedOff(request.PluginID), nil
	}
	limit := min(max(request.Limit, 0), agentout.DevLogLinesMax)
	if limit == 0 {
		limit = agentout.DevLogLinesDefault
	}
	var page LogPage
	if request.After == nil {
		page, err = t.service.Tail(request.PluginID, limit)
	} else {
		page, err = t.service.Logs(request.PluginID, *request.After, limit)
	}
	if err != nil {
		return pluginFailure(err, request.PluginID), nil
	}
	answer, err := logsAnswer(ctx, page, request.After == nil)
	if err != nil {
		return toolcatalog.HostResult{Reply: nil, Outcome: sdkaction.OutcomeFailed}, err
	}
	return toolAnswer(answer, sdkaction.OutcomeSucceeded)
}

// problemsResult is what the problems tool answers.
type problemsResult struct {
	Phase    Phase               `json:"phase"`
	Error    string              `json:"error,omitempty"`
	Problems []devserver.Problem `json:"problems"`
	// Omitted is how many problems the answer left out to fit the size of a reply.
	Omitted int `json:"omitted,omitempty"`
}

func (t *Tools) problems(ctx context.Context, arguments json.RawMessage) (toolcatalog.HostResult, error) {
	request, err := decode(arguments)
	if err != nil {
		return toolFailure("%s", err.Error()), nil
	}
	if !t.reachable(request.PluginID) {
		return switchedOff(request.PluginID), nil
	}
	plugin, err := t.service.Get(request.PluginID)
	if err != nil {
		return pluginFailure(err, request.PluginID), nil
	}
	answer, err := problemsAnswer(ctx, problemsResult{Phase: plugin.Phase, Error: plugin.Error, Problems: plugin.Problems, Omitted: 0})
	if err != nil {
		return toolcatalog.HostResult{Reply: nil, Outcome: sdkaction.OutcomeFailed}, err
	}
	return toolAnswer(answer, sdkaction.OutcomeSucceeded)
}
