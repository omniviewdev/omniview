package exec

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	execsdk "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

// admitSessionReference keeps built-in and native resource execution on the same
// host authorization path. Native planning does not grant broader permissions.
func (c *controller) admitSessionReference(
	ctx context.Context, plugin, connectionID string, ref *resourcev2.ResourceReference, route *resourcev2.AccessRoute,
) (context.Context, error) {
	if ref == nil {
		return ctx, nil
	}
	if c.referenceAdmitter == nil {
		return nil, resourcev2.NewError("UNSUPPORTED", "Resource reference admission is unavailable.")
	}
	if route == nil || route.Connection != connectionID {
		return nil, resourcev2.NewError("INVALID_REQUEST", "Resource route does not match the selected connection.")
	}
	return c.referenceAdmitter(ctx, "exec.CreateSession", plugin, *route, *ref)
}

func (c *controller) launcher() nativeTerminalLauncher {
	if c.nativeLauncher != nil {
		return c.nativeLauncher
	}
	return macNativeTerminal{}
}

func (c *controller) GetNativeTerminalSupport() bool {
	var err error
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.GetNativeTerminalSupport")
	defer end(&err)
	return c.launcher().Supported()
}

// OpenNativeSession plans and launches a fresh process for an admitted resource.
// It never creates, indexes, attaches, closes, or transfers a terminal session.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) OpenNativeSession(
	ctx context.Context, plugin, connectionID string, opts execsdk.SessionOptions,
) (err error) {
	ctx, end := telemetryutil.StartOp(ctx, tracer, "exec.OpenNativeSession",
		attribute.String("plugin_id", plugin),
		telemetryutil.ConnectionID(connectionID),
	)
	defer end(&err)
	if err := execsdk.ValidateNativeCommandOptions(opts); err != nil {
		return err
	}
	if plugin == localPluginID {
		return resourcev2.NewError("INVALID_REQUEST", "Native resource shells require a resource plugin.")
	}
	launcher := c.launcher()
	if !launcher.Supported() {
		return resourcev2.NewError("UNSUPPORTED", "External resource shells are supported only on macOS.")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Read before anything is looked up: what is admitted or found from here on may be of the connection as it was before a move.
	closes := c.closesOf(plugin, connectionID)
	if err = c.notMoved(plugin, connectionID); err != nil {
		return err
	}
	ctx, err = c.admitSessionReference(ctx, plugin, connectionID, opts.Reference, opts.Route)
	if err != nil {
		return err
	}
	c.mu.RLock()
	client, ok := c.clients[plugin]
	c.mu.RUnlock()
	if !ok {
		return apperror.PluginNotFound(plugin)
	}
	provider, ok := client.(execsdk.NativeCommandProvider)
	if !ok {
		return resourcev2.NewError("UNSUPPORTED", "Native command planning is unavailable for this plugin.")
	}
	application := "terminal"
	if c.settingsProvider != nil {
		application, err = c.settingsProvider.GetString("terminal.nativeApplication")
		if err != nil {
			return resourcev2.NewError("UNAVAILABLE", "Cannot read the native terminal setting. Choose Terminal or iTerm2 in Settings.")
		}
	}
	if _, err := nativeApplicationID(application); err != nil {
		return err
	}
	pc := c.getConnectedCtx(ctx, plugin, connectionID)
	if pc == nil {
		return resourcev2.NewError("UNAVAILABLE", "The selected resource connection is unavailable. Reconnect and retry.")
	}
	if opts.Labels, err = c.withRemoteShells(opts.Labels); err != nil {
		return err
	}
	pass, err := c.gate.Ask(ctx, plugin, connectionID, writegate.Session)
	if err != nil {
		return err
	}
	if err = c.sameSystem(plugin, connectionID, pc.Connection, closes); err != nil {
		return err
	}
	command, err := planNativeCommand(pc, pass, provider, plugin, opts)
	if err != nil {
		return err
	}
	if err := execsdk.ValidateNativeCommand(command); err != nil {
		return err
	}
	// Nothing can call this shell back once it is open.
	if err = c.sameSystem(plugin, connectionID, pc.Connection, closes); err != nil {
		return err
	}
	return launcher.Launch(ctx, application, command)
}

// planNativeCommand makes the call that has a plugin plan a shell for a terminal outside this app, which nothing can call back once it is open.
func planNativeCommand(
	pc *sdktypes.PluginContext, pass writegate.Pass, provider execsdk.NativeCommandProvider, plugin string, opts execsdk.SessionOptions,
) (*execsdk.NativeCommand, error) {
	if err := pass.Take(plugin, pc.Connection.ID); err != nil {
		return nil, err
	}
	return provider.PlanNativeCommand(pc, opts)
}
