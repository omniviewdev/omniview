package hostactions

import (
	"context"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// BackgroundOffID is the action that turns the checks of every connection off.
const BackgroundOffID = "omniview/checks.background_off.v1"

// BackgroundOffEntry is the action, as the host's catalog registers it. turnOff writes that checks no longer run in the
// background.
func BackgroundOffEntry(turnOff func() error) actions.HubEntry {
	//nolint:exhaustruct // What an action of the host lane does not declare is left out.
	descriptor := sdkaction.Descriptor{
		ID: BackgroundOffID, Label: "Turn background checks off", Description: "Turn background checks off.",
		Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectWrite,
		ParamsSchema: sdkaction.Schema{AdditionalProperties: new(false)}.Ptr(),
		Presentation: &sdkaction.Presentation{Palette: new(false), Agent: new(false)},
	}
	run := prepare(func(_ context.Context, encoded []byte) (actions.HubCall, error) {
		if err := decode(encoded, new(noInput)); err != nil {
			var none actions.HubCall
			return none, err
		}
		return actions.HubCall{
			// The question names the host: the setting is of no plugin and of no connection.
			Plugin: ident.HostPlugin, Connection: "", Subject: "background checks", Kind: "setting",
			Title: "Turn background checks off?", Message: "No check runs on any connection, and what was found is withdrawn.",
			Arguments: json.RawMessage(`{}`),
			Commit:    func(context.Context) error { return turnOff() },
		}, nil
	})
	return actions.HubEntry{Descriptor: descriptor, Run: run, NoConnection: true}
}

type noInput struct{}

func (noInput) check() error { return nil }

// AskBeforeBackgroundOff is what a commit of the host's settings runs first: one that turns the background checks off,
// while on says they run, is asked of the person as every other narrowing is. A page of a plugin shares the window, so
// the host cannot tell who pressed. ask runs [BackgroundOffID] for the caller, and fails when the person does not say
// yes. key is the setting as a commit names it.
func AskBeforeBackgroundOff(key string, on func() bool, ask func(context.Context) error) func(context.Context, map[string]any) error {
	return func(ctx context.Context, values map[string]any) error {
		// Anything but a plain yes turns them off.
		if value, set := values[key]; !set || value == true || !on() {
			return nil
		}
		return ask(ctx)
	}
}
