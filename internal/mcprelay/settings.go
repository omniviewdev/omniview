package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const settingsConfirmationPrefix = "relay.settings."

var (
	errSettingsNotLoaded = errors.New("mcp relay is not initialised")
	errSettingsStale     = errors.New("mcp relay settings changed while awaiting approval; try again")
	errSettingsWindow    = errors.New("mcp relay settings approval requires an authenticated native window")
)

func settingsConfirmation(operation, title, message, label string, scope Scope, details map[string]string) actions.Confirmation {
	var request actions.Confirmation
	request.Stage = "settings"
	request.MCPName = settingsConfirmationPrefix + operation
	request.Title, request.Message, request.Label = title, message, label
	request.Effect = string(sdkaction.EffectWrite)
	request.PluginID, request.ConnectionID = scope.PluginID, scope.ConnectionID
	request.Target.Provider, request.Target.Connection = scope.PluginID, scope.ConnectionID
	request.Target.Action = request.MCPName
	if scope.PluginID != "" {
		details["plugin"] = scope.PluginID
	}
	if scope.ConnectionID != "" {
		details["connection"] = scope.ConnectionID
	}
	request.Target.Scope = details
	encoded, _ := json.Marshal(details) // A map of strings cannot fail to encode.
	request.ArgumentsJSON = string(encoded)
	return request
}

func (s *ServiceWrapper) admitSettings(ctx context.Context, operation string, target invocation.Target) (context.Context, error) {
	window, _ := ctx.Value(application.WindowKey).(application.Window)
	// A browser caller is identified by its document, not its Wails window.
	// Reject it, including when Wails selected a native fallback window.
	if s.Windows.WindowRealm == nil || window == nil || invocation.CallerOf(ctx, window) != invocation.IdentityOf(window) {
		return ctx, errSettingsWindow
	}
	_, scope, err := s.Windows.AdmitCaller(ctx)
	if err != nil {
		return ctx, errSettingsWindow
	}
	var boundary invocation.Boundary
	return boundary.Admit(scope.Context(ctx), operation, target)
}

// approveSettingsLocked drops mu while the broker waits and reacquires it
// before checking the revision. The caller retains mu through commit or copy
// snapshot so a new revision cannot slip between approval and admission.
func (s *ServiceWrapper) approveSettingsLocked(ctx context.Context, request actions.Confirmation) error {
	admitted, err := s.admitSettings(ctx, request.MCPName, request.Target)
	if err != nil {
		return err
	}
	if err = invocation.Recheck(admitted); err != nil {
		return err
	}
	call, _ := invocation.FromContext(admitted)
	principal := call.Principal()
	request.Origin = string(principal.Origin())
	request.SessionID = principal.Owner()
	request.InvocationID = call.ID()

	r := s.Relay
	if r.settingsCtx == nil {
		r.settingsCtx, r.settingsCancel = context.WithCancel(r.lifecycleCtx)
	}
	request.PolicyRevision = r.configRevision
	approvalCtx, cancel := context.WithCancel(admitted)
	defer cancel()
	stopSettings := context.AfterFunc(r.settingsCtx, cancel)
	defer stopSettings()
	window := principal.WindowLifetime()
	stopWindow := context.AfterFunc(window, cancel)
	defer stopWindow()
	if window.Err() != nil || r.settingsCtx.Err() != nil {
		return context.Canceled
	}

	broker := r.broker
	r.mu.Unlock()
	allowed, reason := broker.Ask(approvalCtx, request)
	r.mu.Lock()

	if r.configRevision != request.PolicyRevision {
		return errSettingsStale
	}
	if err = invocation.Recheck(admitted); err != nil {
		return err
	}
	if r.stopped || r.lifecycleCtx.Err() != nil || !s.Windows.CallerCurrent(ctx, principal) {
		return context.Canceled
	}
	if !allowed {
		return fmt.Errorf("mcp relay settings approval %s", reason)
	}
	return nil
}

type settingsChange func(before, next *Config) (actions.Confirmation, error)

func settingsWithoutConfirmation(err error) (actions.Confirmation, error) {
	var request actions.Confirmation
	return request, err
}

// updateSettings saves a policy edit and projects it over discovered inventory.
// A zero confirmation describes an edit that does not increase privileges.
func (s *ServiceWrapper) updateSettings(ctx context.Context, change settingsChange) error {
	r := s.Relay
	r.mu.Lock()
	ready, err := s.updateSettingsLocked(ctx, change)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if !ready {
		r.resync()
	}
	r.emit(EventConfigChanged, "")
	return nil
}

func (s *ServiceWrapper) updateSettingsLocked(ctx context.Context, change settingsChange) (bool, error) {
	r := s.Relay
	if !r.loaded {
		return false, errSettingsNotLoaded
	}
	if r.stopped || r.lifecycleCtx.Err() != nil {
		return false, context.Canceled
	}
	next := r.cfg.clone()
	request, err := change(&r.cfg, &next)
	if err != nil {
		return false, err
	}
	if err = next.Validate(); err != nil {
		return false, err
	}
	if request.MCPName != "" {
		if err = s.approveSettingsLocked(ctx, request); err != nil {
			return false, err
		}
	}
	if err = r.save(next); err != nil {
		return false, err
	}
	r.cfg = next
	r.configRevision++
	if r.settingsCancel != nil {
		r.settingsCancel()
		r.settingsCtx, r.settingsCancel = nil, nil
	}
	r.authority.UpdatePolicy(next)
	r.projectPolicyLocked(r.configRevision, false)
	return r.inventoryReady, nil
}
