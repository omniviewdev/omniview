// Package credentials wires the host's credential store: it chooses the key custody of the instance, opens the store with
// it and hands the plugin manager the records. No store and no custody leaves the package.
package credentials

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/omniview/internal/keyhash"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// credentialStoreStartTimeout is how long the start waits to open the credential store. What it waits for is the
// store's lock file, which nothing but a foreign process holds. When it is spent the host runs without the store, and
// an uninstall opens one for the attempt that needs it. The start opens it without prompts (keycustody.WithoutPrompts):
// it never waits for a person, and never holds up the window for one. A keychain that is locked then leaves the store
// locked (the state locked-custody-locked) and the host running, and the next attempt, which is a person's own, may ask.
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

// DevelopmentInstance says whether the instance has the development custody of keys, which is also what lets it answer a grant itself
// (signalshost.CredentialApprover).
func DevelopmentInstance(descriptor devcontract.InstanceDescriptor) bool {
	_, err := keycustody.DevelopmentFrom(descriptor)
	return err == nil
}

// credentialCustody selects the key custody of an instance from the descriptor that instance.Resolve made for it, and
// from nothing else: not the build, its version or the environment. A development instance gets the custody that
// keeps its key in a private file in the instance's state root (keycustody.DevelopmentFile). The marker that its
// constructor demands comes from keycustody.DevelopmentFrom, which accepts a descriptor of Kind "development" on the
// "local" channel with a workspace, and instance.Resolve makes one only for a workspace launch: a production instance
// (Kind "production", on a release or a feature channel) never has one. A production instance gets the keystore of the
// platform (productionCustody), and every other instance gets keycustody.Unavailable: never a fallback, and never the
// development custody. The second result is the fixed reason the development custody was refused, or "".
func credentialCustody(descriptor devcontract.InstanceDescriptor, root *appstate.ScopedRoot) (keycustody.Custody, string) {
	marker, err := keycustody.DevelopmentFrom(descriptor)
	if err != nil {
		return productionCustody(descriptor), ""
	}
	custody, err := keycustody.NewDevelopmentFile(root, marker)
	if err != nil {
		return keycustody.Unavailable{}, credentialStoreCustodyRefused
	}
	return custody, ""
}

// productionCustody is the key custody of a production instance: the login keychain on macOS (in a build that has cgo),
// Credential Manager on Windows and the Secret Service on Linux, and keycustody.Unavailable in every other build, the server
// build among them (keycustody.ForProduction). The marker that it
// demands comes from keycustody.ProductionFrom, which accepts a descriptor of Kind "production" on a release or a feature
// channel, and refuses every other, the descriptor of a development instance among them: the descriptor that is none of
// the two gets keycustody.Unavailable.
func productionCustody(descriptor devcontract.InstanceDescriptor) keycustody.Custody {
	marker, err := keycustody.ProductionFrom(descriptor)
	if err != nil {
		return keycustody.Unavailable{}
	}
	return keycustody.ForProduction(marker)
}

// GraphKeys is the keyed hash of the keys of sensitive kinds in the graph, under a key of the custody of the instance. An
// instance whose custody is refused gets one that hashes nothing; Wire records why. The caller closes it.
func GraphKeys(descriptor devcontract.InstanceDescriptor, root *appstate.ScopedRoot) *keyhash.Hasher {
	custody, _ := credentialCustody(descriptor, root)
	return keyhash.New(custody, root)
}

// Wire opens the credential store in root, the state root of the instance, with the custody that the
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
// own: tests in internal/repolayout fix which packages import credentialstore and keycustody and which name their
// constructors, and fail when a declaration that this package or the records' package exports hands on the store or a custody.
//
// The host runs whatever happens to the store. One that cannot be opened (a file system failure, or the time the start
// waits for it) or is locked is logged with a fixed reason, and is not held: the records take the store from here for
// each attempt, the one opened at the start while it can be used (Empty or Ready), and another opened for the attempt
// when it cannot. A locked store stays locked until it is opened again, so each attempt looks again: a custody that
// was unlocked, or a key that was put back, since the start is seen by the next uninstall. The start looks without
// prompts, as credentialStoreStartTimeout says, and an attempt may prompt. A store that did not answer within that time is not
// asked again before the window (plugin.CredentialRecords.StoreDidNotAnswerAtStart).
//
// Opening creates the store's lock file in root, an empty private file, and nothing else: no store file and no key
// before a first write. The list of erasures owed is made by the first uninstall that owes one, and by nothing else.
func Wire(
	ctx context.Context, manager credentialStoreManager, descriptor devcontract.InstanceDescriptor,
	root *appstate.ScopedRoot, logger logging.Logger,
) *plugin.CredentialRecords {
	custody, reason := credentialCustody(descriptor, root)
	return wireCredentialStoreWith(ctx, manager, custody, reason, root, logger)
}

// wireCredentialStoreWith is Wire for a custody that was already selected, with the fixed reason it was
// refused, if it was. The records are told the kind of that custody: a store file that a custody of kind
// keycustody.KindUnavailable cannot open needs a person, and one that a custody which exists did not answer for does not.
func wireCredentialStoreWith(
	ctx context.Context, manager credentialStoreManager, custody keycustody.Custody, reason string,
	root *appstate.ScopedRoot, logger logging.Logger,
) *plugin.CredentialRecords {
	open := func(openCtx context.Context) (*credentialstore.Store, error) {
		return credentialstore.Open(openCtx, root, custody, time.Now)
	}

	startCtx, cancel := context.WithTimeout(keycustody.WithoutPrompts(ctx), credentialStoreStartTimeout)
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
	if err != nil && errors.Is(startCtx.Err(), context.DeadlineExceeded) {
		records.StoreDidNotAnswerAtStart()
	}
	manager.AddUninstallObserver(records)
	manager.SetCredentialRecords(records)
	return records
}

// credentialStoreUsable says whether a store can be used as it is. A locked store stays locked until it is opened
// again, and an Empty or Ready one sees what changed in the files at its next operation.
func credentialStoreUsable(state credentialstore.State) bool {
	return state == credentialstore.Empty || state == credentialstore.Ready
}
