package main

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// credentialStoreStartTimeout is how long the start waits to open the credential store. What it waits for is the
// store's lock file, which nothing but a foreign process holds. When it is spent the host runs without the store, and
// an uninstall opens one for the attempt that needs it.
const credentialStoreStartTimeout = 5 * time.Second

// The fixed reasons the start records when the credential store is not usable. A locked store gives the name of its
// state (credentialstore.State), which is a fixed code as well.
const (
	credentialStoreOpenFailed     = "open-failed"
	credentialStoreCustodyRefused = "development-custody-refused"
)

// credentialStoreManager is the part of the plugin manager that the credential store is wired through: what erases a plugin's
// records when it is uninstalled, and the stored credentials that its registries are served from.
type credentialStoreManager interface {
	AddUninstallObserver(observer plugin.UninstallObserver)
	SetCredentialRecords(records *plugin.CredentialRecords)
}

// credentialCustody selects the key custody of an instance from the descriptor that instance.Resolve made for it, and
// from nothing else: not the build, its version or the environment. A development instance gets the custody that
// keeps its key in a private file in the instance's state root (keycustody.DevelopmentFile). The marker that its
// constructor demands comes from keycustody.DevelopmentFrom, which accepts a descriptor of Kind "development" on the
// "local" channel with a workspace, and instance.Resolve makes one only for a workspace launch: a production instance
// (Kind "production", on a release or a feature channel) never has one. Every other instance gets
// keycustody.Unavailable, because the operating-system keystores do not exist yet: never a fallback, and never the
// development custody. The second result is the fixed reason the development custody was refused, or "".
func credentialCustody(descriptor devcontract.InstanceDescriptor, root *appstate.ScopedRoot) (keycustody.Custody, string) {
	marker, err := keycustody.DevelopmentFrom(descriptor)
	if err != nil {
		return keycustody.Unavailable{}, ""
	}
	custody, err := keycustody.NewDevelopmentFile(root, marker)
	if err != nil {
		return keycustody.Unavailable{}, credentialStoreCustodyRefused
	}
	return custody, ""
}

// wireCredentialStore opens the credential store in root, the state root of the instance, with the custody that the
// instance's descriptor selects, and registers with the manager what erases a plugin's records from it when the plugin
// is uninstalled, and settles the erasures that were left owed (plugin.CredentialRecords). It also hands the records to the
// manager, which makes of them the credentials that users enter by hand and serves them to the plugins as leases; nothing is
// stored until a user enters one. It runs once at the start, after the manager is built and before its Initialize, which is
// the first thing that can call it.
//
// It returns those records, and nothing else of the store: they are the one way to a plugin's records. Their OwnerView
// settles an erasure that an uninstall of the plugin left owed before it hands out a view of the plugin's records, and
// refuses while it cannot, so that a plugin installed again under an ID never reads or owns what the one before it left.
// Whatever reads or writes a plugin's record takes the records from here and never opens a store, nor a custody, of its
// own: a test fails when a package other than this one and the records' own imports credentialstore or keycustody, and
// another fails when a declaration that the records' package exports hands on the store or a custody.
//
// The host runs whatever happens to the store. One that cannot be opened (a file system failure, or the time the start
// waits for it) or is locked is logged with a fixed reason, and is not held: the records take the store from here for
// each attempt, the one opened at the start while it can be used (Empty or Ready), and another opened for the attempt
// when it cannot. A locked store stays locked until it is opened again, so each attempt looks again: a custody that
// was unlocked, or a key that was put back, since the start is seen by the next uninstall.
//
// Opening creates the store's lock file in root, an empty private file, and nothing else: no store file and no key
// before a first write. The list of erasures owed is made by the first uninstall that owes one, and by nothing else.
func wireCredentialStore(
	ctx context.Context, manager credentialStoreManager, descriptor devcontract.InstanceDescriptor,
	root *appstate.ScopedRoot, logger logging.Logger,
) *plugin.CredentialRecords {
	custody, reason := credentialCustody(descriptor, root)
	return wireCredentialStoreWith(ctx, manager, custody, reason, root, logger)
}

// wireCredentialStoreWith is wireCredentialStore for a custody that was already selected, with the fixed reason it was
// refused, if it was. The records are told the kind of that custody: a store file that a custody of kind
// keycustody.KindUnavailable cannot open needs a person, and one that a custody which exists did not answer for does not.
func wireCredentialStoreWith(
	ctx context.Context, manager credentialStoreManager, custody keycustody.Custody, reason string,
	root *appstate.ScopedRoot, logger logging.Logger,
) *plugin.CredentialRecords {
	open := func(openCtx context.Context) (*credentialstore.Store, error) {
		return credentialstore.Open(openCtx, root, custody, time.Now)
	}

	startCtx, cancel := context.WithTimeout(ctx, credentialStoreStartTimeout)
	defer cancel()
	held, err := open(startCtx)
	switch {
	case err != nil:
		reason = credentialStoreOpenFailed
	case reason == "" && !credentialStoreUsable(held.State()):
		reason = string(held.State())
	}
	if reason != "" {
		logger.Warnw(ctx, "credential store unavailable", "reason", reason)
	}

	records := plugin.NewCredentialRecords(root,
		func(attemptCtx context.Context) (*credentialstore.Store, error) {
			if held != nil && credentialStoreUsable(held.State()) {
				return held, nil
			}
			return open(attemptCtx)
		}, custody.Kind(), logger.Named("credentials"))
	manager.AddUninstallObserver(records)
	manager.SetCredentialRecords(records)
	return records
}

// credentialStoreUsable says whether a store can be used as it is. A locked store stays locked until it is opened
// again, and an Empty or Ready one sees what changed in the files at its next operation.
func credentialStoreUsable(state credentialstore.State) bool {
	return state == credentialstore.Empty || state == credentialstore.Ready
}
