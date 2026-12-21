//go:build devcontrol

package devcontrol

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/extensiondiagnostics"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

func publicPlugin(p plugintypes.PluginInfo) plugintypes.PluginInfo {
	if p.LastError != "" {
		p.LastError = "plugin reported an error; inspect local diagnostics"
	}
	return p
}
func (s *Server) dispatch(ctx context.Context, r devcontract.Request) devcontract.Response {
	bad := func() devcontract.Response { return s.result(r, nil, invalidParams()) }
	switch r.Operation {
	case "connection.list", "connection.start", "connection.check":
		return s.dispatchConnection(r)
	case "extensions.windows", "documents.windows":
		var p EmptyParams
		if strictParams(r.Params, &p) != nil {
			return bad()
		}
		if s.adapters.Extensions == nil {
			return s.result(r, nil, extensiondiagnostics.ErrUnavailable)
		}
		windows, err := s.adapters.Extensions.Windows(ctx)
		if err == nil && r.Operation == "extensions.windows" && nextShell {
			return s.result(r, nil, errNextExtensions)
		}
		return s.result(r, windows, err)
	case "extensions.inspect", "extensions.lookup", "documents.inspect":
		var p ExtensionParams
		if strictParams(r.Params, &p) != nil || p.TimeoutMS < 0 || p.TimeoutMS > 30000 {
			return bad()
		}
		if p.WindowName == "" && r.Operation != "documents.inspect" {
			p.WindowName = "main"
		}
		operation := "snapshot"
		switch r.Operation {
		case "extensions.lookup":
			operation = "lookup"
		case "documents.inspect":
			operation = "document"
		}
		if !extensiondiagnostics.ValidRequest(p.WindowName, operation, p.Options) {
			return bad()
		}
		if nextShell && operation != "document" {
			return s.result(r, nil, errNextExtensions)
		}
		if s.adapters.Extensions == nil {
			return s.result(r, nil, extensiondiagnostics.ErrUnavailable)
		}
		if p.TimeoutMS == 0 {
			p.TimeoutMS = 30000
		}
		queryCtx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutMS)*time.Millisecond)
		defer cancel()
		stop := context.AfterFunc(s.ctx, cancel)
		defer stop()
		value, err := s.adapters.Extensions.Query(queryCtx, p.WindowName, operation, p.Options)
		if errors.Is(err, extensiondiagnostics.ErrUnavailable) {
			// Only inspect registrations on a miss. Never derive window names
			// or registry contents from plugin inventory or MCP windows.
			if windows, listErr := s.adapters.Extensions.Windows(queryCtx); listErr == nil {
				if len(windows) == 0 {
					err = errNoExtensionWindows
				} else {
					err = errUnknownExtensionWindow
					for _, window := range windows {
						if window.WindowName == p.WindowName {
							err = extensiondiagnostics.ErrUnavailable
							break
						}
					}
				}
			}
		}
		return s.result(r, value, err)
	case "instance.inspect", "plugin.list":
		var p EmptyParams
		if strictParams(r.Params, &p) != nil {
			return bad()
		}
		if r.Operation == "plugin.list" {
			plugins := s.adapters.Plugins.ListPlugins()
			for i := range plugins {
				plugins[i] = publicPlugin(plugins[i])
			}
			return s.result(r, plugins, nil)
		}
		d, err := s.adapters.Inspect(ctx)
		if err != nil {
			return s.result(r, nil, err)
		}
		s.mu.Lock()
		d.Endpoints.Control = s.descriptor.Endpoints.Control
		s.mu.Unlock()
		// Raw downstream error strings are never control protocol diagnostics.
		if d.LastError != nil {
			d.LastError = safeError(d.LastError)
		}
		for i := range d.Plugins {
			if d.Plugins[i].LastError != nil {
				d.Plugins[i].LastError = safeError(d.Plugins[i].LastError)
			}
		}
		ui := "current"
		if nextShell {
			ui = "next"
		}
		return s.result(r, InstanceInspection{InstanceDescriptor: d, HostMode: hostBuildMode, HostUI: ui}, nil)
	case "plugin.install-archive", "plugin.dev.link":
		var p PathParams
		if strictParams(r.Params, &p) != nil || p.Path == "" {
			return bad()
		}
		return s.accept(r, func(ctx context.Context) (any, error) {
			if r.Operation == "plugin.install-archive" {
				return s.adapters.Plugins.InstallPluginFromPath(p.Path)
			}
			plugin, err := s.adapters.Plugins.InstallDevPluginFromPath(p.Path)
			if err != nil {
				return nil, err
			}
			state, err := s.adapters.Dev.Status(plugin.ID)
			if err != nil {
				return nil, err
			}
			_, err = s.adapters.Dev.WaitReady(ctx, plugin.ID, state.Generation)
			return publicPlugin(plugin), err
		})
	case "plugin.install-version":
		var p VersionParams
		if strictParams(r.Params, &p) != nil || p.ID == "" || p.Version == "" {
			return bad()
		}
		return s.accept(r, func(context.Context) (any, error) { return s.adapters.Plugins.InstallPluginVersion(p.ID, p.Version) })
	case "plugin.get", "plugin.uninstall", "plugin.dev.unlink", "plugin.dev.start", "plugin.dev.stop", "plugin.dev.restart", "plugin.dev.status":
		var p PluginParams
		if strictParams(r.Params, &p) != nil || p.ID == "" {
			return bad()
		}
		switch r.Operation {
		case "plugin.get":
			plugin, err := s.adapters.Plugins.GetPlugin(p.ID)
			return s.result(r, publicPlugin(plugin), err)
		case "plugin.dev.status":
			state, err := s.adapters.Dev.Status(p.ID)
			return s.result(r, state, err)
		default:
			return s.accept(r, func(ctx context.Context) (any, error) {
				switch r.Operation {
				case "plugin.uninstall":
					plugin, err := s.adapters.Plugins.UninstallPlugin(p.ID)
					return publicPlugin(plugin), err
				case "plugin.dev.unlink":
					plugin, err := s.adapters.Plugins.UnlinkDevPlugin(p.ID)
					return publicPlugin(plugin), err
				case "plugin.dev.start":
					return s.adapters.Dev.Start(ctx, p.ID)
				case "plugin.dev.restart":
					return s.adapters.Dev.Restart(ctx, p.ID)
				default:
					return nil, s.adapters.Dev.Stop(ctx, p.ID)
				}
			})
		}
	case "plugin.dev.rebuild":
		var p RebuildParams
		if strictParams(r.Params, &p) != nil || p.ID == "" || p.Generation == "" {
			return bad()
		}
		return s.accept(r, func(ctx context.Context) (any, error) { return s.adapters.Dev.Rebuild(ctx, p.ID, p.Generation) })
	case "plugin.dev.dependencies":
		var p struct {
			ID         string `json:"id"`
			Generation string `json:"generation"`
			Enabled    *bool  `json:"enabled"`
		}
		if strictParams(r.Params, &p) != nil || p.ID == "" || p.Generation == "" || p.Enabled == nil {
			return bad()
		}
		enabled := *p.Enabled
		return s.accept(r, func(ctx context.Context) (any, error) {
			return nil, s.adapters.Dev.SetDependencyWatching(ctx, p.ID, p.Generation, enabled)
		})
	case "plugin.dev.logs":
		var p LogsParams
		if strictParams(r.Params, &p) != nil || p.ID == "" || p.Cursor < 0 || p.Limit < 0 || p.Limit > 500 {
			return bad()
		}
		if p.Limit == 0 {
			p.Limit = 100
		}
		logs, err := s.adapters.Dev.Logs(p.ID, p.Cursor, p.Limit, p.IncludeOutput)
		return s.result(r, logs, err)
	case "settings.schema", "settings.get", "settings.set", "settings.bulk":
		var p SettingsParams
		if strictParams(r.Params, &p) != nil || (p.Scope != "host" && p.Scope != "plugin") || (p.Scope == "plugin" && p.PluginID == "") || (p.Scope == "host" && p.PluginID != "") {
			return bad()
		}
		if r.Operation == "settings.schema" || r.Operation == "settings.get" {
			if len(p.Value) != 0 || p.Values != nil || r.Operation == "settings.schema" && p.ID != "" {
				return bad()
			}
			if r.Operation == "settings.schema" {
				schema, err := s.adapters.Settings.Schema(p)
				return s.result(r, schema, err)
			}
			value, err := s.adapters.Settings.Get(p)
			return s.result(r, value, err)
		}
		if r.Operation == "settings.set" {
			if p.ID == "" || len(p.Value) == 0 || p.Values != nil {
				return bad()
			}
			return s.accept(r, func(context.Context) (any, error) { return s.adapters.Settings.Set(p) })
		}
		if p.ID != "" || len(p.Value) != 0 || len(p.Values) == 0 {
			return bad()
		}
		return s.accept(r, func(context.Context) (any, error) { return s.adapters.Settings.Bulk(p) })
	case "operation.get", "operation.wait":
		var p OperationParams
		if strictParams(r.Params, &p) != nil || p.OperationID == "" || p.TimeoutMS < 0 || p.TimeoutMS > 30000 || r.Operation == "operation.get" && p.TimeoutMS != 0 {
			return bad()
		}
		return s.getOperation(ctx, r, p, r.Operation == "operation.wait")
	case "credentials.status", "credentials.declarations", "credentials.list", "credentials.bindings", "credentials.create", "credentials.replace", "credentials.rename", "credentials.delete", "credentials.bind", "credentials.unbind", "credentials.reset",
		"credentials.issuers", "credentials.candidates", "credentials.create-issued", "credentials.reset-recipe", "credentials.types", "credentials.uses", "credentials.revocations":
		return s.dispatchCredentials(ctx, r)
	default:
		return s.result(r, nil, devcontract.Fail(2, "unknown_operation", ""))
	}
}

// dispatchCredentials serves the credential operations. A read answers at once, and a change is an accepted operation that runs for the life
// of the host, as every other change of control does, so that a caller that gives up does not leave one half made. The parameters are held
// to the schema of their operation and to nothing else: what a plugin, a credential, a label, a slot or an apply mode must be is for the
// credential service to say, in its own words.
func (s *Server) dispatchCredentials(ctx context.Context, r devcontract.Request) devcontract.Response {
	credentials := s.adapters.Credentials
	if credentials == nil {
		return s.result(r, nil, ErrCredentialsUnavailable)
	}
	switch r.Operation {
	case "credentials.status":
		return credentialRead(s, r, func(EmptyParams) (any, error) { return credentials.StoreStatus(ctx) })
	case "credentials.declarations":
		return credentialRead(s, r, func(p CredentialPluginParams) (any, error) { return credentials.Declarations(ctx, p) })
	case "credentials.list":
		return credentialRead(s, r, func(EmptyParams) (any, error) { return credentials.List(ctx) })
	case "credentials.types":
		return credentialRead(s, r, func(EmptyParams) (any, error) { return credentials.Types(ctx) })
	case "credentials.uses":
		return credentialRead(s, r, func(p CredentialUsesParams) (any, error) { return credentials.Uses(ctx, p) })
	case "credentials.revocations":
		return credentialRead(s, r, func(EmptyParams) (any, error) { return credentials.Revocations(ctx) })
	case "credentials.bindings":
		return credentialRead(s, r, func(p CredentialBindingsParams) (any, error) { return credentials.Bindings(ctx, p) })
	case "credentials.create":
		return credentialChange(s, r, credentials.Create)
	case "credentials.replace":
		return credentialChange(s, r, credentials.Replace)
	case "credentials.rename":
		return credentialChange(s, r, credentials.Rename)
	case "credentials.delete":
		return credentialChange(s, r, credentials.Delete)
	case "credentials.bind":
		return credentialChange(s, r, credentials.Bind)
	case "credentials.unbind":
		return credentialChange(s, r, credentials.Unbind)
	case "credentials.reset":
		return credentialChange(s, r, credentials.Reset)
	case "credentials.issuers":
		return credentialRead(s, r, func(EmptyParams) (any, error) { return credentials.Issuers(ctx) })
	case "credentials.candidates":
		return credentialRead(s, r, func(p CredentialCandidatesParams) (any, error) { return credentials.Candidates(ctx, p) })
	case "credentials.create-issued":
		return credentialChange(s, r, credentials.CreateIssued)
	case "credentials.reset-recipe":
		return credentialChange(s, r, credentials.ResetRecipe)
	}
	return s.result(r, nil, devcontract.Fail(credentialInvalidExit, "unknown_operation", ""))
}

// credentialRead answers a read of the credential service with what run answers for the parameters of the request.
func credentialRead[P any](s *Server, r devcontract.Request, run func(P) (any, error)) devcontract.Response {
	var p P
	if strictParams(r.Params, &p) != nil {
		return s.result(r, nil, invalidParams())
	}
	value, err := run(p)
	return s.result(r, value, err)
}

// credentialChange accepts a change of the credential service as an operation, which run makes with the parameters of the request.
func credentialChange[P any](s *Server, r devcontract.Request, run func(context.Context, P) (any, error)) devcontract.Response {
	var p P
	if strictParams(r.Params, &p) != nil {
		return s.result(r, nil, invalidParams())
	}
	return s.accept(r, func(ctx context.Context) (any, error) { return run(ctx, p) })
}
