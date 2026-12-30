package plugin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// uninstallCleanupError reports that the installation of an uninstalled plugin
// is gone but the erase of the state it kept outside the installation did not
// complete. The uninstall is incomplete: it fails, and the host retries the erase
// at its next start and whenever the plugin is uninstalled again. Its text reaches
// the plugin's recorded last error and the UI, so it names the class of the cause
// and never the cause text, which a store could fill with a value; the cause stays
// attached for errors.Is and errors.As.
type uninstallCleanupError struct {
	cause error
	// subjects is what could not be erased.
	subjects []string
}

func (e *uninstallCleanupError) Error() string {
	return "the plugin's files are removed, but the host could not erase " + strings.Join(e.subjects, " or ") + " (" +
		telemetryutil.ErrorClass(e.cause) + "); it retries at the next start, and uninstalling the plugin again retries now"
}

// defaultSubject is what an observer's failure is taken to have left, unless its error says otherwise with UninstallSubject.
const defaultSubject = "the credential state it stored for it"

// uninstallSubjects are what the failures say they left, each once.
func uninstallSubjects(errs []error) []string {
	var out []string
	for _, err := range errs {
		subject := defaultSubject
		var named interface{ UninstallSubject() string }
		if errors.As(err, &named) {
			subject = named.UninstallSubject()
		}
		if !slices.Contains(out, subject) {
			out = append(out, subject)
		}
	}
	return out
}

func (e *uninstallCleanupError) Unwrap() error { return e.cause }

// finishUninstall runs once the uninstall has disposed of the installation, from
// inside the recovery path: after the installation directory and its staging are
// gone and the inventory is persisted, and before the recovery marker is
// removed. Disposal is irrevocable by then, so nothing is erased for an uninstall
// that rolls back, while a failure here, or a process that dies here, leaves the
// marker behind and the erase is retried until it succeeds: at the next start,
// before any plugin loads, and by uninstalling the plugin again. Until it has
// succeeded the ID cannot be installed again, so a new installation does not
// inherit what an observer failed to erase. The exception is what an observer says
// it cannot erase and completes without: the credential store's records, when the
// store is in a state that only a person can end (see CredentialRecords). The
// observer first records the erasure as owed, durably, and a plugin installed
// again under the ID cannot read or own those records until it is settled. What
// the manager holds of the plugin's credential bindings in memory goes with the erase of the credential records, under the gate of
// their writes (CredentialRecords.erase), and again after it whatever it came to, which covers an erase that was not made: a plugin
// installed again under the ID reads its own.
func (pm *pluginManager) finishUninstall(ctx context.Context, id string) error {
	// A holder that kept a root on the disposed directories gets os.ErrClosed, and
	// a plugin installed again under the ID gets roots on its own new ones. This
	// cannot fail and is repeated by a retry.
	pm.releasePluginState(id)
	err := pm.notifyUninstalled(ctx, id)
	pm.forgetCredentialBindings(id)
	return err
}

// releasePluginState tells whoever caches handles on the plugin's state
// directories that the installation is gone for good.
func (pm *pluginManager) releasePluginState(id string) {
	if pm.pluginStateRelease != nil {
		pm.pluginStateRelease(id)
	}
}

// UninstallObserver is an observer of plugin uninstalls that is not a controller: something that keeps state for a
// plugin outside every controller, such as the credential store's records. The manager calls it after the
// controllers, under the contract of plugintypes.PluginUninstallObserver: once per attempt, after disposal and
// before the recovery marker is removed; an error keeps the uninstall incomplete and is retried at the next start and
// by uninstalling again; the hook is idempotent; only the class of an error is shown. ctx is the context of the
// attempt, and ends what the observer waits for: the uninstall's own context, or, for a pending uninstall at the
// start of the host, one with the deadline of the time budget for finishing pending uninstalls. An observer that
// completes an uninstall with an erasure still owed (CredentialRecords) also settles it: the manager asks it to when
// the host starts, before any plugin loads, and before a plugin is installed.
//
// A first installation that rolls back is told to the observers with the same call, once its plugin's process is gone and before
// any file of the installation is moved (eraseFailedInstall), because a plugin that does not end up installed keeps nothing outside
// its directory. The controllers are not called. The manager does not retry the erase of a rollback as it does an uninstall's, so an
// observer that keeps erasures owed has the erasure owed instead of an error, and any other observer's error makes the rollback one
// that requires recovery. A rollback that cannot stop its candidate cannot erase: an observer that keeps erasures owed is asked to
// owe the plugin's records, and no observer is told of an uninstall.
type UninstallObserver interface {
	OnPluginUninstalled(ctx context.Context, pluginID string) error
}

// earlierNotForgotten is the refusal of an installation whose ID a FirstInstallObserver could not forget.
const earlierNotForgotten = "What was saved for an earlier plugin of this ID could not be removed"

// FirstInstallObserver is an UninstallObserver that is also told before a plugin is installed under an ID that is not
// installed: what it keeps of the ID is of a plugin whose end nobody told it, as one whose directory was removed by hand.
type FirstInstallObserver interface {
	OnPluginFirstInstall(ctx context.Context, pluginID string) error
}

// forgetBeforeFirstInstall has every FirstInstallObserver forget an ID that is not installed, before anything of the plugin
// that is to be installed under it is there. A failure stops the installation: the plugin would have what was kept.
func (pm *pluginManager) forgetBeforeFirstInstall(ctx context.Context, id string) error {
	if pm.Installed(id) {
		return nil
	}
	var errs []error
	for _, observer := range pm.uninstallObservers {
		if first, ok := observer.(FirstInstallObserver); ok {
			errs = append(errs, first.OnPluginFirstInstall(ctx, id))
		}
	}
	return errors.Join(errs...)
}

// notifyUninstalled asks every controller that keeps state for the plugin outside
// its directory to erase the credential-class part of it and to release what was
// bound to the removed directory, and then every observer registered with
// AddUninstallObserver to erase what it keeps. A failure is logged by class, never
// by cause text, and returned as an uninstallCleanupError.
func (pm *pluginManager) notifyUninstalled(ctx context.Context, id string) error {
	var errs []error
	for capability, ctrl := range pm.connfullControllers {
		if err := observeUninstalled(ctrl, id); err != nil {
			errs = append(errs, fmt.Errorf("erase %s state: %w", capability, err))
		}
	}
	for capability, ctrl := range pm.connlessControllers {
		if err := observeUninstalled(ctrl, id); err != nil {
			errs = append(errs, fmt.Errorf("erase %s state: %w", capability, err))
		}
	}
	for _, observer := range pm.uninstallObservers {
		if err := observer.OnPluginUninstalled(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("erase registered observer state: %w", err))
		}
	}
	err := errors.Join(errs...)
	if err == nil {
		return nil
	}
	pm.installLogger().Errorw(ctx, "plugin uninstall left stored credential state behind",
		"pluginID", id, "errorClass", telemetryutil.ErrorClass(err))
	return &uninstallCleanupError{cause: err, subjects: uninstallSubjects(errs)}
}

// observeUninstalled calls the controller's PluginUninstallObserver hook, if it has one.
func observeUninstalled(ctrl any, id string) error {
	observer, ok := ctrl.(plugintypes.PluginUninstallObserver)
	if !ok {
		return nil
	}
	return observer.OnPluginUninstalled(id)
}

// finishPendingUninstall completes an uninstall whose disposal had begun when the
// host last stopped: it removes what is left of the staged installation, releases
// and erases the state kept outside it, and removes the marker. It tells the window
// nothing: no window holds an interface of a plugin in a host that has just started,
// and the stop was told when the uninstall began. ctx carries the deadline of the
// time budget for the start's pass over the pending uninstalls.
func (pm *pluginManager) finishPendingUninstall(ctx context.Context, recovery *uninstallRecovery) error {
	id := recovery.Plugin.ID
	err := pm.removeUninstallRecovery(recovery, func() error { return pm.completeUninstall(ctx, id, recovery.Stage) })
	if err != nil {
		pm.installLogger().Warnw(ctx, "pending plugin uninstall could not be completed at startup",
			"pluginID", id, "errorClass", telemetryutil.ErrorClass(err))
		return err
	}
	pm.installLogger().Infow(ctx, "pending plugin uninstall completed at startup", "pluginID", id)
	return nil
}
