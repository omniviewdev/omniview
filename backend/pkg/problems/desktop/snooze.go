package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// SnoozeID is the action that hides one problem for a while, or shows it again.
const SnoozeID = "omniview/problems.snooze.v1"

type snoozeInput struct {
	ID string `json:"id"`
	// Until is empty to hide the problem until it says something else.
	Until string `json:"until"`
	Clear bool   `json:"clear"`
}

type snoozeArguments struct {
	Problem string `json:"problem"`
	Source  string `json:"source,omitempty"`
	Target  string `json:"target,omitempty"`
	Until   string `json:"until,omitempty"`
}

type snooze struct{ registry *problems.Registry }

// Prepare implements [actions.HubRun].
func (s snooze) Prepare(_ context.Context, encoded []byte) (actions.HubCall, error) {
	var none actions.HubCall
	var in snoozeInput
	if err := transportjson.Decode(string(encoded), &in); err != nil || in.ID == "" || len(in.ID) > maxIDBytes ||
		len(in.Until) > len(time.RFC3339Nano) || in.Clear && in.Until != "" {
		return none, actions.Refuse(codeInvalid, "The request is not valid.")
	}
	var until time.Time
	if in.Until != "" {
		parsed, err := time.Parse(time.RFC3339, in.Until)
		if err != nil || !parsed.After(time.Now()) {
			return none, actions.Refuse(codeInvalid, "A snooze ends at a time to come.")
		}
		until = parsed.UTC()
	}
	r := find(s.registry, in.ID)
	if r == nil {
		return none, actions.Refuse(codeNotFound, "The problem was not found.")
	}
	arguments := snoozeArguments{Problem: clean(r.Title), Source: clean(r.SourceName), Target: clean(r.TargetName), Until: ""}
	title, message := "Snooze this problem?", "It is hidden until what it says changes."
	switch {
	case in.Clear:
		title, message = "Show this problem again?", "Its snooze ends now."
	case !until.IsZero():
		arguments.Until = until.Format(time.RFC3339)
		message = fmt.Sprintf("It is hidden until %s.", arguments.Until)
	}
	shown, err := json.Marshal(arguments)
	if err != nil {
		return none, actions.Refuse(codeLimit, "The change is too large to be shown.")
	}
	source, key := r.Source, r.Key
	return actions.HubCall{
		// The question names the host: a problem need be of no plugin and of no connection.
		Plugin: ident.HostPlugin, Connection: "", Subject: "problem", Kind: "problem",
		Title: title, Message: message, Arguments: shown,
		Commit: func(context.Context) error {
			if find(s.registry, in.ID) == nil {
				return actions.ErrNothingWritten
			}
			var written error
			if in.Clear {
				written = s.registry.Unsnooze(source, key)
			} else {
				written = s.registry.Snooze(source, key, until)
			}
			if errors.Is(written, problems.ErrNoRecord) {
				return actions.ErrNothingWritten
			}
			return written
		},
	}, nil
}

// SnoozeEntry is the action, as the host's catalog registers it.
func SnoozeEntry(registry *problems.Registry) actions.HubEntry {
	text := sdkaction.SchemaProperty{Type: sdkaction.SchemaString}  //nolint:exhaustruct // A member declares its type alone.
	flag := sdkaction.SchemaProperty{Type: sdkaction.SchemaBoolean} //nolint:exhaustruct // As above.
	//nolint:exhaustruct // What an action of the host lane does not declare is left out.
	descriptor := sdkaction.Descriptor{
		ID: SnoozeID, Label: "Snooze a problem", Description: "Snooze a problem.",
		Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectWrite,
		ParamsSchema: sdkaction.Schema{
			Properties: map[string]sdkaction.SchemaProperty{"id": text, "until": text, "clear": flag},
			Required:   []string{"id"}, AdditionalProperties: new(false),
		}.Ptr(),
		Presentation: &sdkaction.Presentation{Palette: new(false), Agent: new(false)},
	}
	return actions.HubEntry{Descriptor: descriptor, Run: snooze{registry: registry}, NoConnection: true}
}
