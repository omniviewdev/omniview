package devtools

import (
	"encoding/json"
	"fmt"
	"strconv"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// The agent tools of the development plugins: the same service the window's
// developer page drives, as a family of host tools the MCP relay serves beside
// the plugins' own (`omniview_dev_<tool>`). The relay applies its policy and
// consent to them, using their host-authored effects for classification.

const (
	// FamilyID names the tools in MCP and keys their switch in the relay's policy.
	FamilyID = "omniview"
	// FamilyName is what a person reads for them.
	FamilyName = "Omniview"
	// defaultLogLines is how many lines dev_logs returns when not asked for a number.
	defaultLogLines = 200
	// maxToolLogLines bounds one dev_logs answer: enough for a build's output.
	maxToolLogLines = 1000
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
func switchedOff(pluginID string) *sdktools.Result {
	return sdktools.ErrorResult("Cannot reach %s: the user has switched this plugin off for agents.", pluginID)
}

// ID names the family.
func (t *Tools) ID() string { return FamilyID }

// Name is what a person reads for the family.
func (t *Tools) Name() string { return FamilyName }

// Subscribe calls changed when Tools may answer differently.
func (t *Tools) Subscribe(changed func()) func() { return t.service.Subscribe(changed) }

// Tools are the family's tools: none while no plugin is linked for
// development, so an agent of a person who develops no plugin is offered none.
func (t *Tools) Tools() []sdktools.Tool {
	if !t.service.anyLinked() {
		return nil
	}
	return []sdktools.Tool{
		t.tool("dev_plugins", "List development plugins",
			"List the plugins linked for development from a checkout: their phase (ready, starting, building, failed, stopped), "+
				"what their source builds, the stages of their lifecycle, their last build, their problems and the actions each offers now.",
			sdkaction.EffectRead, closedArguments(nil, nil), nil, t.list),
		t.tool("dev_load", "Load a development plugin",
			"Start a development plugin that is stopped or whose start failed: its dev server and its build, then load it. Waits until "+
				"every stage it needs is ready and returns the plugin; a failure returns the plugin with its phase, error and problems.",
			sdkaction.EffectWrite, pluginArgument(), nil, t.action(ActionStart)),
		t.tool("dev_unload", "Unload a development plugin",
			"Stop a development plugin: its dev server, its build watcher and its backend. It stays linked; dev_load starts it again.",
			sdkaction.EffectDestructive, pluginArgument(), &sdkaction.Confirmation{
				Title: "Unload development plugin?", Message: "This stops the development server, build watcher, and backend of the selected plugin.",
				Label: "Unload plugin",
			}, t.action(ActionStop)),
		t.tool("dev_reload", "Reload a development plugin",
			"Load a running development plugin again from what is built, with no build: its backend restarts and the window loads its interface again.",
			sdkaction.EffectWrite, pluginArgument(), nil, t.action(ActionReload)),
		t.tool("dev_rebuild", "Rebuild a development plugin",
			"Build a development plugin's Go backend again and reload it, its dev server kept. Waits for the build and the reload and returns "+
				"the plugin: ok is false when the build or the reload failed, and its problems say where.",
			sdkaction.EffectWrite, pluginArgument(), nil, t.action(ActionRebuild)),
		t.tool("dev_logs", "Read development output",
			"Read what a development plugin's build, build watcher and dev server wrote. Without after, the last lines; with after, the lines "+
				"after that line number (next of an earlier answer), so a caller can follow the output.",
			sdkaction.EffectRead, logArguments(), nil, t.logs),
		t.tool("dev_problems", "List development problems",
			"List the problems of a development plugin's source: the Go compiler's errors and the errors of Vite's transform of its interface, "+
				"each with its file, line and column, and why the plugin failed when it did.",
			sdkaction.EffectRead, pluginArgument(), nil, t.problems),
	}
}

func (t *Tools) tool(id, label, description string, effect sdkaction.Effect, params sdkaction.Schema, confirmation *sdkaction.Confirmation, run sdktools.Handler) sdktools.Tool {
	return sdktools.Tool{
		Descriptor: sdkaction.Descriptor{
			ID:              id,
			Label:           label,
			Description:     description,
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
		Handler: run,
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
			Description:          "ID of a development plugin; dev_plugins lists them.",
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
		fmt.Sprintf("Most lines to return; %d when omitted.", defaultLogLines),
		sdkaction.Number("1"), sdkaction.Number(strconv.Itoa(maxToolLogLines)),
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

func (t *Tools) list(*sdktypes.PluginContext, json.RawMessage) (*sdktools.Result, error) {
	snapshot := t.service.List()
	plugins := make([]Plugin, 0, len(snapshot.Plugins))
	for _, plugin := range snapshot.Plugins {
		if t.reachable(plugin.ID) {
			plugins = append(plugins, plugin)
		}
	}
	snapshot.Plugins, snapshot.Worst = plugins, order(plugins)
	return sdktools.JSONResult(snapshot)
}

// actionResult is the answer of an action: whether it did what it was asked,
// and the plugin as it left it.
type actionResult struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Plugin Plugin `json:"plugin"`
}

// action runs one action. An action the plugin does not offer now, or a
// plugin that is not linked, is an error of the call; an action that ran and
// failed (a build that did not compile) is an answer: ok is false.
func (t *Tools) action(action Action) sdktools.Handler {
	return func(ctx *sdktypes.PluginContext, arguments json.RawMessage) (*sdktools.Result, error) {
		request, err := decode(arguments)
		if err != nil {
			return sdktools.ErrorResult("%s", err.Error()), nil
		}
		if !t.reachable(request.PluginID) {
			return switchedOff(request.PluginID), nil
		}
		current, err := t.service.Get(request.PluginID)
		if err != nil {
			return sdktools.ErrorResult("%s", summary(err.Error())), nil
		}
		if reason := unavailable(current, action); reason != "" {
			return sdktools.ErrorResult("Cannot %s %s: %s", action, current.ID, reason), nil
		}
		plugin, err := t.service.Do(ctx.Context, action, request.PluginID)
		result := actionResult{OK: err == nil, Error: "", Plugin: plugin}
		if err != nil {
			result.Error = summary(err.Error())
		}
		return sdktools.JSONResult(result)
	}
}

func (t *Tools) logs(_ *sdktypes.PluginContext, arguments json.RawMessage) (*sdktools.Result, error) {
	request, err := decode(arguments)
	if err != nil {
		return sdktools.ErrorResult("%s", err.Error()), nil
	}
	if !t.reachable(request.PluginID) {
		return switchedOff(request.PluginID), nil
	}
	limit := min(max(request.Limit, 0), maxToolLogLines)
	if limit == 0 {
		limit = defaultLogLines
	}
	var page LogPage
	if request.After == nil {
		page, err = t.service.Tail(request.PluginID, limit)
	} else {
		page, err = t.service.Logs(request.PluginID, *request.After, limit)
	}
	if err != nil {
		return sdktools.ErrorResult("%s", summary(err.Error())), nil
	}
	return sdktools.JSONResult(page)
}

// problemsResult is what dev_problems answers.
type problemsResult struct {
	Phase    Phase               `json:"phase"`
	Error    string              `json:"error,omitempty"`
	Problems []devserver.Problem `json:"problems"`
}

func (t *Tools) problems(_ *sdktypes.PluginContext, arguments json.RawMessage) (*sdktools.Result, error) {
	request, err := decode(arguments)
	if err != nil {
		return sdktools.ErrorResult("%s", err.Error()), nil
	}
	if !t.reachable(request.PluginID) {
		return switchedOff(request.PluginID), nil
	}
	plugin, err := t.service.Get(request.PluginID)
	if err != nil {
		return sdktools.ErrorResult("%s", summary(err.Error())), nil
	}
	return sdktools.JSONResult(problemsResult{Phase: plugin.Phase, Error: plugin.Error, Problems: plugin.Problems})
}
