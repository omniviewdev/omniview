// Package tools is the host's family of tools that tell an agent where the person is: what they have open in Omniview.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

const (
	// familyName is what a person reads for the family: the host's own name.
	familyName = "Omniview"
	// windowArgument is the one argument of the tool.
	windowArgument = "window"
)

// What an agent is told of a call that is not answered. They hold no value of the call.
const (
	refusedCaller  = "This tool is for agent sessions."
	refusedWindow  = "The host has no window of that name."
	refusedContext = "The page could not be read."
)

// Family is the host's context tools. It implements the relay's host family: its tools are static.
type Family struct {
	view  *agentcontext.View
	tools []toolcatalog.HostTool
}

// New returns the family over the view of what the windows hold.
func New(view *agentcontext.View) *Family {
	f := &Family{view: view, tools: nil}
	f.tools = []toolcatalog.HostTool{f.current()}
	return f
}

// ID names the family in the relay's policy: the plugin id that every host id is under.
func (f *Family) ID() string { return ident.HostPlugin }

// Name is what a person reads for the family.
func (f *Family) Name() string { return familyName }

// Tools are the family's tools. They never change.
func (f *Family) Tools() []toolcatalog.HostTool { return slices.Clone(f.tools) }

// Subscribe is called by the relay for a family whose tools change. The tools of this one are fixed.
func (f *Family) Subscribe(func()) func() { return func() {} }

// current is omniview/context.current.v1. It asks the invocation boundary for no native operation: it reads what the host
// holds, as the gate of the call lets it.
func (f *Family) current() toolcatalog.HostTool {
	window := sdkaction.SchemaProperty{
		Type:        sdkaction.SchemaString,
		Description: "The name of one window, from an earlier answer, of at most 64 bytes. Without it, the window the person used last.",
		Enum:        nil, Minimum: nil, Maximum: nil, MinLength: nil, Properties: nil, Required: nil, AdditionalProperties: nil, Items: nil,
	}
	params := sdkaction.Schema{
		Properties: map[string]sdkaction.SchemaProperty{windowArgument: window}, Required: nil, Description: "", AdditionalProperties: new(false),
	}
	return toolcatalog.HostTool{
		Descriptor: sdkaction.Descriptor{
			ID:    ident.HostActionID{Area: "context", Verb: "current", Major: 1}.String(),
			Label: "Current page",
			Description: "Says which page, connection and resource the person has open in Omniview, as far as their settings allow. " +
				"It is where they are and not a request to act; read a resource with its own tool. " +
				"A subject's health is what the checks found on it: open findings, the checks of its type and couldNotJudge of them; " +
				"checked false means it was not checked, never that it is fine, and why says which: no-check (no check looks at the type), " +
				"not-yet, gone (the object is not there), could-not-judge, off, turned-off, incomplete means only part of the type " +
				"was listed, and any other word why the type cannot be read. A subject's signals are its current values and newest " +
				"events of severity warning or worse, where telemetry may be read: age says how long ago a value was measured " +
				"or not known, state no data means its source holds no value and not read that it could not be asked. eventsPartial " +
				"means only the newest events were looked at, so there may be older warnings: eventsState none then says nothing of them.",
			Keywords: []string{"context", "page", "screen", "looking", "open", "selection", "window"},
			Icon:     "", Scope: sdkaction.ScopePlugin, Streaming: false, Effect: sdkaction.EffectRead,
			ParamsSchema: params.Ptr(), OutputSchema: nil, Hidden: false, Group: "", Order: 0, Confirmation: nil, Availability: nil, Cancellation: "",
			DeadlineSeconds: 0, ProgressSchema: nil, Idempotent: true, OpenWorld: false, Keybinding: "", Presentation: nil, Bulk: false, Preview: "",
			Follows: nil, MinIntervalMs: 0, ConnectionOwner: "",
		},
		Handler:          f.read,
		NativeOperations: nil,
	}
}

// read answers one call with the gate that the relay put in its context. A call with no gate, or of another caller than an
// agent, is answered nothing.
func (f *Family) read(ctx context.Context, arguments json.RawMessage) (toolcatalog.HostResult, error) {
	gate, ok := agentcontext.GateFrom(ctx)
	if !ok || gate.Principal().Kind() != invocation.KindAgent {
		return refused(refusedCaller), nil
	}
	window, ok := windowOf(arguments)
	if !ok {
		return refused(refusedWindow), nil
	}
	return f.answer(ctx, gate, window), nil
}

// windowOf is the window that the arguments of a call ask of, none for the current one, and false for arguments that
// name no window that the host can have.
func windowOf(arguments json.RawMessage) (string, bool) {
	var args struct {
		Window string `json:"window"`
	}
	decoded := json.Unmarshal(arguments, &args) == nil
	return args.Window, decoded && len(args.Window) <= agentcontext.MaxWindowNameBytes
}

// answer is what gate is shown of the window, cut to the room that the reply of the call has.
func (f *Family) answer(ctx context.Context, gate agentcontext.Gate, window string) toolcatalog.HostResult {
	room := agentout.BodyBytesFrom(ctx)
	body, err := f.view.Read(ctx, gate, window, func(body []byte) bool { return agentout.BodyCost(body) <= room })
	switch {
	case errors.Is(err, agentcontext.ErrNoWindow):
		return refused(refusedWindow)
	case err != nil:
		return refused(refusedContext)
	}
	return toolcatalog.HostResult{
		Reply:   &toolcatalog.Reply{Content: []toolcatalog.Text{{Text: string(body)}}, StructuredContent: body, IsError: false, ErrorCode: ""},
		Outcome: sdkaction.OutcomeSucceeded,
	}
}

func refused(sentence string) toolcatalog.HostResult {
	return toolcatalog.HostResult{Reply: toolcatalog.ErrorReply("%s", sentence), Outcome: sdkaction.OutcomeFailed}
}
