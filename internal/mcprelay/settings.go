package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const settingsConfirmationPrefix = "relay.settings."

// keyChangedMessage records changes to the agent sharing controls (see [ServiceWrapper.updateKey]).
const keyChangedMessage = "mcp relay: a key of what agents are shown changed"

var (
	errSettingsNotLoaded = errors.New("mcp relay is not initialised")
	errSettingsStale     = errors.New("mcp relay settings changed while awaiting approval; try again")
	errSettingsWindow    = errors.New("mcp relay settings approval requires an authenticated native window")
	// errQuestionUnshown is the refusal of a change whose question the person never saw. It is a sentence of the settings page's.
	errQuestionUnshown = errors.New("the question could not be shown")
	// errSettingsUnchanged is what a change answers when it leaves the document as it is: updateKey says so to updateSettings, which
	// then saves nothing.
	errSettingsUnchanged = errors.New("mcp relay settings are as the change makes them")
	// errNotSaved is what a change that takes something away answers when it is in force and the document could not be saved.
	errNotSaved = errors.New("the change is in force, but it could not be saved: a restart would undo it")
)

// revokeKey marks the context of a change that takes something away from agents (revoking).
type revokeKey struct{}

// revoking marks a change that takes something away: it is put in force before it is saved, so that a disk that cannot be
// written does not leave agents with what the person took from them.
func revoking(ctx context.Context, takesAway bool) context.Context {
	if !takesAway {
		return ctx
	}
	return context.WithValue(ctx, revokeKey{}, true)
}

// explains divides a question of the host's: each line ahead of it is a consequence that stays in the open, and what follows it
// explains (see [access.Confirmation]).
const explains = "\n\n"

func settingsConfirmation(operation, title, message, label string, scope Scope, details map[string]string) access.Confirmation {
	var request access.Confirmation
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
	if scope.OwnerID != "" {
		// The owner is part of what is approved: two owners' connections of one id are two questions.
		details["owner"] = scope.OwnerID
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
	// The notifier says whether the call is from a native window and not from a browser document; a relay with no
	// application (the headless notifier) refuses every call here.
	if s.Windows.WindowRealm == nil || !s.Relay.notifier.NativeWindowCall(ctx) {
		return ctx, errSettingsWindow
	}
	_, scope, err := s.Windows.AdmitCaller(ctx)
	if err != nil {
		return ctx, errSettingsWindow
	}
	// A realm that is not attached to the window manager (the server build's) admits a window by the number it is given. Only a window that
	// the realm saw the host create is the person's own: what they alone may do is not inferred from a caller being a window.
	if !s.Windows.HostWindow(scope.Principal()) {
		return ctx, errSettingsWindow
	}
	// No authorizer on purpose: only the person's own native window is admitted here, which needs none; an external caller was refused above.
	var boundary invocation.Boundary
	return boundary.Admit(scope.Context(ctx), operation, target)
}

// approveSettingsLocked drops mu while the broker waits and reacquires it
// before checking the revision. The caller retains mu through commit or copy
// snapshot so a new revision cannot slip between approval and admission.
func (s *ServiceWrapper) approveSettingsLocked(ctx context.Context, request access.Confirmation) error {
	admitted, err := s.admitSettings(ctx, request.MCPName, request.Target)
	if err != nil {
		return err
	}
	if err = invocation.Recheck(admitted); err != nil {
		return err
	}
	call, _ := invocation.FromContext(admitted)
	principal := call.Principal()
	request.Kind = string(principal.Kind())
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
	// What the person approved may have stopped existing while they decided (a loan that ended): it is checked again, outside the
	// lock, before anything is saved.
	var recheckErr error
	if recheck, _ := ctx.Value(settingsRecheckKey{}).(func() error); allowed && recheck != nil {
		recheckErr = recheck()
	}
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
	if !allowed && reason == string(errConsentUnavailable) {
		return errQuestionUnshown
	}
	if !allowed {
		return fmt.Errorf("mcp relay settings approval %s", reason)
	}
	return recheckErr
}

// settingsRecheckKey carries a check that an approved settings change runs after the person's answer and before it is saved.
type settingsRecheckKey struct{}

type settingsChange func(before, next *Config) (access.Confirmation, error)

func settingsWithoutConfirmation(err error) (access.Confirmation, error) {
	var request access.Confirmation
	return request, err
}

// updateSettings saves a policy edit and projects it over discovered inventory.
// A zero confirmation describes an edit that does not increase privileges.
func (s *ServiceWrapper) updateSettings(ctx context.Context, change settingsChange) error {
	r := s.Relay
	r.mu.Lock()
	ready, err := s.updateSettingsLocked(ctx, change)
	r.mu.Unlock()
	if err != nil && !errors.Is(err, errNotSaved) {
		return err
	}
	if !ready {
		r.resync()
	}
	r.emit(EventConfigChanged, "")
	return err
}

// HasConnectionGrants says that saved rules give agents something on a connection. Rules that are not loaded may.
func (r *Relay) HasConnectionGrants(pluginID, connectionID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		return true
	}
	ended := r.cfg.clone()
	return ended.endGrants(pluginID, connectionID, r.readTools())
}

// EndConnectionGrants ends what the rules of a connection give agents (Config.endGrants): it was given for the system that the connection
// reached before. It asks no one, being a narrowing, and fails where the change could not be saved: a restart would give it back.
func (r *Relay) EndConnectionGrants(ctx context.Context, pluginID, connectionID string) error {
	r.mu.Lock()
	if !r.loaded {
		r.mu.Unlock()
		return errSettingsNotLoaded
	}
	next := r.cfg.clone()
	if !next.endGrants(pluginID, connectionID, r.readTools()) && !r.unsaved {
		r.mu.Unlock()
		return nil
	}
	r.adoptPolicyLocked(next)
	r.projectPolicyLocked(r.configRevision, false)
	ready, err := r.inventoryReady, r.save(next)
	r.unsaved = err != nil
	r.mu.Unlock()
	if !ready {
		r.resync()
	}
	r.emit(EventConfigChanged, "")
	if err != nil {
		r.log.Errorw(ctx, "mcp relay: a change that takes access away is in force and could not be saved", errorLogFields(err)...)
		return fmt.Errorf("%w: %w", errNotSaved, err)
	}
	return nil
}

// keyChange describes a change of an agent sharing control to [ServiceWrapper.updateKey].
type keyChange struct {
	// operation names the change in the question to the person, in the admission and in the record.
	operation string
	// plugin is empty for a global control.
	plugin string
	// value says what a document holds of the key, as the record says it.
	value func(*Config) string
	// edit makes the change in next, and answers the question to put to the person when the change shows an agent more.
	edit settingsChange
}

// keyApplied is what the record of a change that applied says besides its operation and the plugin.
type keyApplied struct {
	principal     invocation.Kind
	asked         bool
	before, after string
}

// updateKey is updateSettings for an agent sharing control, which differs in two ways. Every change is
// admitted from the native window of the person, a narrowing as well as one that asks: a narrowing asks no one, but a caller that is no
// such window may lower a key as little as it may raise one. And a change that applies is recorded. The relay keeps no record of its
// settings but its log, so the record is one Info line there ([keyChangedMessage]), which is not a durable one: the operation, the plugin
// if the change is a plugin's, the kind of the principal, whether the person was asked, and the value of the key before and after, a
// level or a switch and never what anyone typed. A change that changes nothing, and one that was refused, is not recorded; and one that
// changes nothing saves nothing and moves no revision, so that it withdraws no question that the person is being asked.
func (s *ServiceWrapper) updateKey(ctx context.Context, key keyChange) error {
	var applied keyApplied
	err := s.updateSettings(ctx, func(before, next *Config) (access.Confirmation, error) {
		operation := settingsConfirmationPrefix + key.operation
		var target invocation.Target
		target.Provider, target.Action = key.plugin, operation
		admitted, err := s.admitSettings(ctx, operation, target)
		if err != nil {
			return settingsWithoutConfirmation(err)
		}
		request, err := key.edit(before, next)
		if err != nil {
			return request, err
		}
		if key.value(before) == key.value(next) {
			return settingsWithoutConfirmation(errSettingsUnchanged)
		}
		call, _ := invocation.FromContext(admitted)
		applied = keyApplied{principal: call.Principal().Kind(), asked: request.MCPName != "", before: key.value(before), after: key.value(next)}
		return request, nil
	})
	switch {
	case errors.Is(err, errSettingsUnchanged):
		return nil
	case err != nil:
		return err
	}
	fields := []any{"operation", key.operation, "principalKind", string(applied.principal), "asked", applied.asked,
		"before", applied.before, "after", applied.after}
	if key.plugin != "" {
		fields = append(fields, "plugin", key.plugin)
	}
	s.Relay.log.Infow(ctx, keyChangedMessage, fields...)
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
	if errors.Is(err, errSettingsUnchanged) && r.unsaved {
		// What is in force was not saved: the person who chooses it again is told of that, or it is saved now.
		if saveErr := r.save(r.cfg); saveErr != nil {
			return false, fmt.Errorf("%w: %w", errNotSaved, saveErr)
		}
		r.unsaved = false
	}
	if err != nil {
		return false, err
	}
	if err = next.Validate(); err != nil {
		return false, err
	}
	if request.MCPName != "" {
		// One disclosure for every grant, including future tools, saved presets
		// and connections that inherit the default and are not yet discovered.
		if next.GraphReads {
			// That they are read is one more line in the open; what a graph read holds explains it.
			open, why, _ := strings.Cut(request.Message, explains)
			request.Message = open + "\nGraph reads are on: agents can read what is recorded of the connections they may read." + explains +
				strings.TrimSpace(why+" Graph reads include resources, relationships, the facts recorded of them and counts of them, changes, trimmed action runs and the rows of read-only statements.")
		}
		if err = s.approveSettingsLocked(ctx, request); err != nil {
			return false, err
		}
	}
	if check, ok := ctx.Value(settingsLockedRecheckKey{}).(func() error); ok {
		if err = check(); err != nil {
			return false, err
		}
	}
	next.ids = r.cfg.ids // The connections may have been read again while the person decided.
	next.putRows(next.closedRows())
	takesAway := request.MCPName == "" && ctx.Value(revokeKey{}) != nil
	if !takesAway {
		if err = r.save(next); err != nil {
			return false, err
		}
		r.unsaved = false
	}
	r.adoptPolicyLocked(next)
	r.projectPolicyLocked(r.configRevision, false)
	if takesAway {
		err = r.save(next)
		r.unsaved = err != nil
		if err != nil {
			r.log.Errorw(ctx, "mcp relay: a change that takes access away is in force and could not be saved", errorLogFields(err)...)
			return r.inventoryReady, fmt.Errorf("%w: %w", errNotSaved, err)
		}
	}
	return r.inventoryReady, nil
}
