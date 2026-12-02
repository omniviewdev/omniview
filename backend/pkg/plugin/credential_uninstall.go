package plugin

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// credentialLeftBehind is the log line of an uninstall that completed without erasing what the credential store may
// hold for the plugin; its fields are the plugin's ID and a fixed reason code, the store's name of its state.
const credentialLeftBehind = "plugin uninstalled; its credential records, if any, stay in a store this host cannot open"

// credentialEraser is what an uninstall asks of the credential store.
type credentialEraser interface {
	EraseOwner(ctx context.Context, owner string) error
	State() credentialstore.State
}

// credentialUninstallObserver erases the records the credential store holds for a plugin whose uninstall is durable.
// It is not a controller; the application registers it with AddUninstallObserver. It holds no lock while it calls
// the store: EraseOwner takes file locks and does I/O.
//
// What an uninstall does depends on the store this attempt has, and on the state it is in once the erase was tried:
//
//   - No store could be had for this attempt (the application could not open one: a file system failure, or the
//     context of the attempt ended): an error, and the uninstall stays incomplete. That cause can end by itself, and
//     the manager tries the erase again at the next start and whenever the plugin is uninstalled again.
//   - Empty: there is nothing to erase, and the uninstall completes.
//   - Ready: the plugin's records are erased, and the uninstall completes only when EraseOwner answers nil. Any other
//     answer keeps it incomplete and retried, whatever its class: a Ready store is not locked, and a custody that did
//     not answer the erase (which EraseOwner reports as the error of a locked store, leaving the store Ready) may
//     answer the next time.
//   - Locked because the key custody is locked or denies access, or because a custody that exists did not answer when
//     the store was opened: an error, likewise.
//   - Locked in a way that this installation cannot leave without a person's action (the key is missing, the file is
//     damaged or was keyed by another kind of custody, its version is not supported, or the build has no custody at
//     all, keycustody.KindUnavailable, and a store file exists): the uninstall completes, and a fixed reason is
//     logged. The plugin's records are then ciphertext that this host cannot open, erasing them takes the reset of
//     the store by a person, and holding the uninstall until then would keep the plugin's ID from ever being
//     installed again. This is a deliberate trade. What it leaves on disk is the store file, with the plugin's
//     records in it. Known limit: ownership is by plugin ID, so the same ID installed again owns those records once
//     the store can be read. Closing that takes a durable list of the erasures that are owed, applied when the store
//     next opens Ready. It is a change of its own, and it has to come before anything in a production host writes a
//     record.
type credentialUninstallObserver struct {
	storeFor func(ctx context.Context) (credentialEraser, error)
	custody  keycustody.Kind
	logger   logging.Logger
}

var _ UninstallObserver = (*credentialUninstallObserver)(nil)

// NewCredentialUninstallObserver returns the observer that erases an uninstalled plugin's records from the credential
// store. storeFor gives the store for one attempt: the one the host holds, or one opened for the attempt when the host
// has none that can be used. It answers an error when no store can be had right now, and that keeps the uninstall
// incomplete. custody is the kind of key custody the host wired: a store file that a build with no custody
// (keycustody.KindUnavailable) cannot open is a state that only a person can end, while a custody that exists and did
// not answer may answer the next time.
func NewCredentialUninstallObserver(
	storeFor func(ctx context.Context) (*credentialstore.Store, error), custody keycustody.Kind, logger logging.Logger,
) UninstallObserver {
	return &credentialUninstallObserver{
		storeFor: func(ctx context.Context) (credentialEraser, error) {
			store, err := storeFor(ctx)
			if err != nil {
				return nil, err
			}
			return store, nil
		},
		custody: custody,
		logger:  logger,
	}
}

// OnPluginUninstalled erases the plugin's records. The errors it returns are the store's own fixed values and the
// context's: none carries a record, a key or a path.
func (o *credentialUninstallObserver) OnPluginUninstalled(ctx context.Context, pluginID string) error {
	store, err := o.storeFor(ctx)
	if err != nil {
		return err
	}
	err = store.EraseOwner(ctx, pluginID)
	if err == nil || errors.Is(err, credentialstore.ErrInvalid) {
		// ErrInvalid is the store's refusal of an owner it cannot name: the one argument EraseOwner has. A plugin ID
		// that is not 1 to credentialstore.MaxOwnerBytes of its alphabet can own no record, so nothing is owed.
		return nil
	}
	state := store.State()
	if !o.needsAPerson(state) {
		return err
	}
	o.logger.Warnw(ctx, credentialLeftBehind, "pluginID", pluginID, "reason", string(state))
	return nil
}

// needsAPerson says whether the store, in this state, is one that this installation cannot leave without a person's
// action. An error of the erase in any other state keeps the uninstall incomplete, and so does a state this code does
// not know: it never completes over what it has not decided.
func (o *credentialUninstallObserver) needsAPerson(state credentialstore.State) bool {
	switch state {
	case credentialstore.LockedKeyMissing, credentialstore.LockedKindMismatch, credentialstore.LockedDamaged,
		credentialstore.LockedUnsupportedVersion:
		return true
	case credentialstore.LockedNoCustody:
		// The store says "no custody" both for a build that has none and for a custody that did not answer.
		return o.custody == keycustody.KindUnavailable
	case credentialstore.Empty, credentialstore.Ready, credentialstore.LockedCustodyLocked:
		return false
	}
	return false
}
