// The process behind the seam's connections fixture (`fixture-f-conn`, ui-next/plugins/fixture/build.mjs, `buildConnectionsProcess`) and behind the owner of the extension pair (`fixture-x-owner`, `writeExtensionPair`, which needs a connection to place its
// points in): a plugin backend with a `resource` capability that serves TWO connections,
// so that the checks of the connection picker, the Home page and the palette have real connections to list, start and fail to start, in the real host. Each says a `Description` besides its name (the SDK's secondary
// text for a connection: the host lists the whole connection, and its Home and its picker draw the line under the name); `src/connection.test.ts` holds the page's copy of every fact stated here to this file.
//
//	north-57a082bd74   starts after about 300 ms (a "connecting" state is visible)
//	south-0c3d9e1f42   starts as the file `connection-mode` next to bin/ says: no file or `ok` starts it at once, `unauthorized` fails it
//	                   with the SDK's UNAUTHORIZED class, `unreachable` with its UNAVAILABLE class (the server did not answer),
//	                   `unreachable-path` with the same class and a sentence that names a path under a home directory (a sentence the
//	                   host never shows: it refuses it and says its own for the class, so a check can tell the plugin's text from the host's),
//	                   `hang` keeps the start waiting for 20 s (it ends at once when the host cancels it)
//
// The file is read on every start, so a check can change it between two presses. A failed start leaves the process running and both connections configured: the SDK keeps a failed start as FAILED until the
// next start or stop. One resource type, `fixture::v1::Item`, makes the controller valid; it lists three records whose names depend on the connection.
//
// A file `connections` next to bin/ gives the process other connections in the place of those two, as a JSON list of `{id, name, description}`: the contributor of the extension pair has a backend of its own that serves one (`writeExtensionPair`), which is how a check tells its data from the
// owner's, whose process is this same program. Such a connection can be listed and checked, and it has no records and cannot be started.
//
// The process declares one setting, `note`, so that the host's Settings has a page for the plugin (LH1: a custom page asks Settings to open on its own plugin's page, and a plugin that declares no setting has no page there to open on). Each connection may hold its own (LH5: `ConnectionOverridable`),
// and the setting refuses the one note `refused`, in its own words (`refuseWord`): the seam's phase `connection-settings` reads and writes it through `context.settings.connection`.
//
//nolint:exhaustruct // A fixture sets the fields its one resource type needs; the SDK's other fields take their zero values on purpose.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/ui-next/plugins/fixture/activityscript"
	"github.com/omniviewdev/plugin-sdk/pkg/action"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/settings"
)

// installedAs is the id of the plugin this process belongs to: the name of the directory it is installed in (`<id>/bin/plugin`), which the SDK holds to the id in the plugin.yaml next to the binary and refuses to start without.
func installedAs() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}

	return filepath.Base(filepath.Dir(filepath.Dir(executable))), nil
}

const (
	northID = "north-57a082bd74"
	southID = "south-0c3d9e1f42"

	// northDescription and southDescription are what each connection says of itself besides its name: the SDK's `Description`, which the host passes through as `connection.description`.
	northDescription = "Fixture · region one"
	southDescription = "Fixture · region two"

	resourceType = "fixture::v1::Item"

	// connectionModeFile is the file in the plugin's own directory (next to bin/) that says how the south connection starts.
	connectionModeFile = "connection-mode"

	// copyActionFile is the file in the plugin's own directory (next to bin/) that gives an Item the action `copy`, which runs until it is stopped.
	copyActionFile = "copy-action"
	copyAction     = "copy"
	copyTotal      = 900
	copyStep       = 100 * time.Millisecond

	// connectionsFile is the file in the plugin's own directory (next to bin/) that lists the connections it serves in the place of north and south.
	connectionsFile = "connections"

	// northDelay is how long north takes to start.
	northDelay = 300 * time.Millisecond
	// hangFor is how long a start that was told to hang waits.
	hangFor = 20 * time.Second

	// unreachableWithPath is the sentence the `unreachable-path` mode fails with. The path in it is what the host's public-text rules refuse (a path
	// into a user's home directory), so none of this text may reach a window: the seam looks for `/Users/seam/.config/fixture/address` and `Its address is in`.
	unreachableWithPath = "The server did not answer. Its address is in /Users/seam/.config/fixture/address."

	// coverageComplete is the coverage every answer of this process says.
	coverageComplete = "complete"
)

// northLabels are the labels the process puts on north (the SDK's `Labels`, which the host passes through and a landing reads as `connection.labels`): two that are text, and a number, which the host leaves out because a label is text. South has
// none, which the host's list says as null.
func northLabels() map[string]any {
	const replicas = 3

	return map[string]any{"env": "fixture", "tier": "one", "replicas": replicas}
}

// itemsOf are the three records each connection lists, by connection ID; none for an ID the process does not serve.
func itemsOf(connection string) []string {
	switch connection {
	case northID:
		return []string{"orders-api", "ledger-sync", "billing-sync"}
	case southID:
		return []string{"harbor-gate", "tide-table", "keel-check"}
	}

	return nil
}

// loadConnections is the connections this plugin serves: those its `connections` file lists, else north and south.
func loadConnections(context.Context) ([]types.Connection, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}

	text, err := os.ReadFile(filepath.Join(filepath.Dir(executable), "..", connectionsFile))
	if errors.Is(err, os.ErrNotExist) {
		return []types.Connection{
			{ID: northID, Name: "north", Description: northDescription, Labels: northLabels()},
			{ID: southID, Name: "south", Description: southDescription},
		}, nil
	}

	if err != nil {
		return nil, err
	}

	var listed []types.Connection
	if err = json.Unmarshal(text, &listed); err != nil {
		return nil, err
	}

	return listed, nil
}

type client struct{ connection string }

// countItems is a read of a type of a connection: no request without a connection reaches it.
func countItems() action.Descriptor {
	return action.Descriptor{ID: "fixture.items.count", Label: "Count items", Icon: "box", Scope: action.ScopeType, Effect: action.EffectRead, Hidden: true}
}

// pluginActions are the actions of the plugin itself, which need no connection: one that reads and one that the person is asked about.
func pluginActions() []action.Descriptor {
	return []action.Descriptor{
		{ID: "fixture.about", Label: "Read about", Icon: "info", Scope: action.ScopePlugin, Effect: action.EffectRead, Hidden: true},
		{ID: "fixture.touch", Label: "Touch", Icon: "check", Scope: action.ScopePlugin, Effect: action.EffectWrite, Hidden: true},
		{
			ID: "fixture.forget", Label: "Forget", Icon: "trash", Scope: action.ScopePlugin, Effect: action.EffectDestructive, Hidden: true,
			Confirmation: &action.Confirmation{Title: "Forget the notes?", Message: "They are gone for every connection.", Label: "Forget"},
		},
	}
}

func runOfPlugin(_ context.Context, request resource.ActionRequest) (resource.Value, error) {
	return textValue(request.Action + " with connection [" + request.Route.Connection + "]"), nil
}

func textValue(text string) resource.Value { return resource.Value{Kind: "string", String: text} }

func main() {
	id, err := installedAs()
	if err != nil {
		panic(err)
	}

	items := resource.Registration[client]{
		Type: resourceType, Enumerate: enumerate, Get: get,
		Actions: []action.Descriptor{countItems()},
		Action: func(_ context.Context, client *client, _ resource.ActionRequest) (resource.Value, error) {
			return textValue(client.connection), nil
		},
	}
	if beside(copyActionFile) {
		items.Actions = append(items.Actions, action.Descriptor{ID: copyAction, Label: "Copy", Scope: action.ScopeInstance, Effect: action.EffectWrite, Streaming: true, Cancellation: action.CancellationStop})
		items.StreamAction = copyItem
	}

	controller, err := resource.NewController(resource.Config[client]{
		Catalog: func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
			return catalog(ctx, id, request)
		},
		Registrations: []resource.Registration[client]{items},
		PluginActions: &resource.PluginActionRegistration{Actions: pluginActions(), Action: runOfPlugin},
		Lifecycle: &resource.Lifecycle[client]{
			LoadConnections: loadConnections,
			CreateClient:    create,
			DestroyClient:   func(context.Context, *client) error { return nil },
			CheckConnection: func(_ context.Context, connection types.Connection, _ *client) (types.ConnectionStatus, error) {
				return types.ConnectionStatus{Connection: &connection, Status: types.ConnectionStatusConnected}, nil
			},
		},
	})
	if err != nil {
		panic(err)
	}
	defer controller.Close()

	plugin := sdk.NewPlugin(sdk.PluginOpts{
		ID: id,
		Settings: []settings.Setting{
			{ID: "note", Label: "Note", Description: "A setting the seam check finds on the plugin's page of Settings.", Type: settings.Text, Default: "", ConnectionOverridable: true, Validator: refuseWord},
		},
	})
	plugin.RegisterCapability("resource", &resourceplugin.GRPCPlugin{Impl: controller, SettingsProvider: plugin.SettingsProvider})
	// Reports the activity the check scripts in the file `activity-script`, once the host has bound the reporter.
	defer activityscript.Start(plugin.Activities())()
	plugin.Serve()
}

// beside says whether the plugin's own directory has a file of this name.
func beside(name string) bool {
	executable, err := os.Executable()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(executable), "..", name))

	return err == nil
}

// copyItem counts to copyTotal, ten steps a second, until it is stopped.
func copyItem(ctx context.Context, _ *client, request resource.ActionRequest, events chan<- action.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
	said := func(kind action.EventType, step int) action.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation] {
		return action.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: kind, Activity: &resource.ActivityPresentation{
			Title:    "Copying " + request.Reference.Address.ID,
			Progress: &resource.ActivityProgress{Kind: "units", Current: strconv.Itoa(step), Total: strconv.Itoa(copyTotal), Unit: "items"},
		}}
	}
	events <- action.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: action.EventReady}
	ticker := time.NewTicker(copyStep)
	defer ticker.Stop()
	for step := 1; step < copyTotal; step++ {
		select {
		case <-ctx.Done():
			events <- said(action.EventCancelled, step)

			return nil
		case <-ticker.C:
			events <- said(action.EventProgress, step)
		}
	}
	events <- said(action.EventComplete, copyTotal)

	return nil
}

// create is a start: north after its delay, south as the mode file says.
func create(ctx context.Context, connection types.Connection) (*client, error) {
	switch connection.ID {
	case northID:
		return wait(ctx, connection.ID, northDelay)
	case southID:
		switch connectionMode() {
		case "unauthorized":
			return nil, resource.NewError("UNAUTHORIZED", "The server refused the credentials.")
		case "unreachable":
			return nil, resource.NewError("UNAVAILABLE", "The server did not answer.")
		case "unreachable-path":
			return nil, resource.NewError("UNAVAILABLE", unreachableWithPath)
		case "hang":
			return wait(ctx, connection.ID, hangFor)
		}
		return &client{connection: connection.ID}, nil
	}
	return nil, resource.NewError("NOT_FOUND", "unknown connection")
}

// wait answers a client after `delay`, or the context's error when it ends first.
func wait(ctx context.Context, connection string, delay time.Duration) (*client, error) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return &client{connection: connection}, nil
	}
}

// connectionMode is what the file next to bin/ says, "" when there is none.
func connectionMode() string {
	executable, err := os.Executable()
	if err != nil {
		return ""
	}

	text, err := os.ReadFile(filepath.Join(filepath.Dir(executable), "..", connectionModeFile))
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(text))
}

func representation() resource.Representation {
	return resource.Representation{ID: "native", Revision: "1"}
}

// refusedNote is the one note the fixture's `note` refuses, in its own words: the seam's phase `connection-settings` writes it to see a refusal carry the setting's words.
const refusedNote = "refused"

func refuseWord(value any) settings.ValidationResult {
	return settings.ValidationResult{Valid: value != refusedNote, Code: "refused", Message: "That note is not allowed."}
}

func catalog(ctx context.Context, provider string, request resource.CatalogRequest) (resource.Catalog, error) {
	if err := ctx.Err(); err != nil {
		return resource.Catalog{}, err
	}
	if itemsOf(request.Route.Connection) == nil {
		return resource.Catalog{}, resource.NewError("NOT_FOUND", "unknown connection")
	}
	capabilities := []resource.Capability{{Operation: resource.OperationEnumerate}, {Operation: resource.OperationGet}}
	if beside(copyActionFile) {
		capabilities = append(capabilities, resource.Capability{Operation: resource.OperationAction})
	}
	return resource.Catalog{Provider: provider, Revision: "1", Coverage: resource.Coverage{Kind: coverageComplete}, Types: []resource.ResourceType{{
		Type: resourceType, DisplayName: "Items",
		Representations: []resource.Representation{representation()}, DefaultRepresentation: "native",
		Capabilities: capabilities,
	}}}, nil
}

func record(target resource.ReadTarget, connection, name string) (resource.Record, error) {
	bodyJSON, err := json.Marshal(map[string]string{"name": name, "connection": connection})
	if err != nil {
		return resource.Record{}, err
	}
	body, err := resource.JSONToValue(bodyJSON)
	if err != nil {
		return resource.Record{}, err
	}
	return resource.Record{
		Reference: resource.ResourceReference{Address: resource.ResourceAddress{Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: name}, Incarnation: &name},
		Body:      body, Representation: representation(), Coverage: resource.Coverage{Kind: coverageComplete},
	}, nil
}

func enumerate(ctx context.Context, _ *client, input resource.EnumerateRequest) (resource.SourcePage, error) {
	if err := ctx.Err(); err != nil {
		return resource.SourcePage{}, err
	}
	if input.Cursor != nil {
		return resource.SourcePage{}, resource.NewError("INVALID_REQUEST", "no continuation cursor")
	}
	names := itemsOf(input.Target.Route.Connection)
	records := make([]resource.Record, 0, len(names))
	for _, name := range names {
		item, err := record(input.Target, input.Target.Route.Connection, name)
		if err != nil {
			return resource.SourcePage{}, err
		}
		records = append(records, item)
	}
	count := "3"
	return resource.SourcePage{Records: records, Count: resource.Count{Kind: "exact", Value: &count}, Coverage: resource.Coverage{Kind: coverageComplete}, Consistency: "bestEffort"}, nil
}

func get(ctx context.Context, _ *client, input resource.GetRequest) (resource.Record, error) {
	if err := ctx.Err(); err != nil {
		return resource.Record{}, err
	}
	address := input.Reference.Address
	for _, name := range itemsOf(input.Route.Connection) {
		if name == address.ID && address.Type == resourceType {
			return record(resource.ReadTarget{Route: input.Route, Provider: address.Provider, Authority: address.Authority, Type: address.Type, Representation: input.Representation}, input.Route.Connection, name)
		}
	}
	return resource.Record{}, resource.NewError("NOT_FOUND", "unknown record")
}
