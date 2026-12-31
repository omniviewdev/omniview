package plugin

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"golang.org/x/mod/semver"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/telemetry"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// CatalogEntry is trusted application composition, never installed metadata.
// NewBackend must return fresh providers and aggregate lifetime on every call.
type CatalogEntry struct {
	Metadata       config.PluginMeta
	FrontendModule string
	NewBackend     func(context.Context) (plugintypes.PluginBackend, error)
	// Credentials, when it is not nil, is what the built-in declares of the credentials that its datasources take, and
	// makes its backend in the place of NewBackend.
	Credentials *BuiltinCredentials
	// TakeUnreadSetup, when it is not nil, answers one time only the file of a setup of an earlier build that this one
	// does not read, and "" when there is none to tell of.
	TakeUnreadSetup func() (string, error)
}

// TakeUnreadSetups answers the built-ins that are on and hold a setup that this build does not read: for each name, the
// file that still holds what the earlier build saved, secrets included. Each is answered one time only, so the caller
// shows what it takes.
func (pr *pluginRecords) TakeUnreadSetups() map[string]string {
	out := map[string]string{}
	if pr.catalog == nil {
		return out
	}
	for _, id := range slices.Sorted(maps.Keys(pr.catalog.entries)) {
		entry := pr.catalog.entries[id]
		pr.recordsMu.RLock()
		record := pr.records[id]
		on := record != nil && record.Enabled
		pr.recordsMu.RUnlock()
		if !on || entry.TakeUnreadSetup == nil {
			continue
		}
		file, err := entry.TakeUnreadSetup()
		if err != nil {
			telemetryutil.LogError(pr.hostContext(), pr.logger, logging.LevelWarn, "failed to look for an earlier setup of a built-in", err, "pluginID", id)
			continue
		}
		if file != "" {
			out[entry.Metadata.Name] = fromHome(file)
		}
	}
	return out
}

// fromHome writes a path under the person's home from "~", as they write it: a notice has room for a short line.
func fromHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	// The state root holds the path with its links resolved, so the home is compared the same way.
	if resolved, resolveErr := filepath.EvalSymlinks(home); resolveErr == nil {
		home = resolved
	}
	rel, err := filepath.Rel(home, path)
	if err != nil || !filepath.IsLocal(rel) {
		return path
	}
	return filepath.Join("~", rel)
}

// BuiltinCredentials is what a built-in that takes credentials is composed of (credential_builtin.go).
type BuiltinCredentials struct {
	// Declarations are the slots that a datasource of the built-in binds a credential to.
	Declarations credential.Inventory
	// NewBackend is CatalogEntry.NewBackend, with the port that the activation reads its secrets through.
	NewBackend func(context.Context, plugintypes.CredentialPort) (plugintypes.PluginBackend, error)
}

// Catalog owns immutable snapshots of product descriptors and factories.
type Catalog struct {
	entries map[string]CatalogEntry
}

func NewCatalog(entries []CatalogEntry) (*Catalog, error) {
	catalog := &Catalog{entries: make(map[string]CatalogEntry, len(entries))}
	for _, entry := range entries {
		id := entry.Metadata.ID
		if err := checkPluginID(id); err != nil {
			return nil, fmt.Errorf("invalid built-in ID %q: %w", id, err)
		}
		if _, exists := catalog.entries[id]; exists {
			return nil, fmt.Errorf("duplicate built-in ID %q", id)
		}
		if !semver.IsValid("v"+entry.Metadata.Version) || strings.HasPrefix(entry.Metadata.Version, "v") {
			return nil, fmt.Errorf("built-in %q requires a semantic version", id)
		}
		// Validate refuses a capability that is not on the one list (pkg/types/capability) and a repeated one.
		if err := entry.Metadata.Validate(); err != nil {
			return nil, fmt.Errorf("invalid built-in %q metadata: %w", id, err)
		}
		if entry.Metadata.HasBackendCapabilities() && entry.NewBackend == nil && entry.Credentials == nil {
			return nil, fmt.Errorf("built-in %q requires a backend factory", id)
		}
		if entry.Metadata.HasUICapabilities() && strings.TrimSpace(entry.FrontendModule) == "" {
			return nil, fmt.Errorf("built-in %q requires a frontend module", id)
		}
		if entry.Credentials != nil {
			if err := validateBuiltinCredentials(entry); err != nil {
				return nil, fmt.Errorf("invalid built-in %q: %w", id, err)
			}
			declared := *entry.Credentials
			declared.Declarations = cloneInventory(declared.Declarations)
			entry.Credentials = &declared
		}
		entry.Metadata = cloneMetadata(entry.Metadata)
		catalog.entries[id] = entry
	}
	return catalog, nil
}

func cloneMetadata(meta config.PluginMeta) config.PluginMeta {
	plugintypes.CloneThemeDeclarations(&meta)
	meta.Maintainers = slices.Clone(meta.Maintainers)
	meta.Tags = slices.Clone(meta.Tags)
	meta.Capabilities = slices.Clone(meta.Capabilities)
	if meta.Author != nil {
		author := *meta.Author
		meta.Author = &author
	}
	if meta.StateIsolation != nil {
		isolation := *meta.StateIsolation
		meta.StateIsolation = &isolation
	}
	if meta.Checks != nil {
		checks := *meta.Checks
		checks.Packs = slices.Clone(checks.Packs)
		meta.Checks = &checks
	}
	if meta.Visuals != nil {
		visuals := *meta.Visuals
		visuals.Packs = slices.Clone(visuals.Packs)
		meta.Visuals = &visuals
	}
	if meta.Exports != nil {
		exports := *meta.Exports
		if exports.Connections != nil {
			connections := *exports.Connections
			connections.Operations = slices.Clone(connections.Operations)
			connections.ResourceTypes = slices.Clone(connections.ResourceTypes)
			connections.Grants = cloneGrants(connections.Grants)
			exports.Connections = &connections
		}
		meta.Exports = &exports
	}
	if meta.Requires != nil {
		requires := *meta.Requires
		requires.Connections = slices.Clone(requires.Connections)
		for index := range requires.Connections {
			connection := &requires.Connections[index]
			connection.Operations, connection.ResourceTypes = slices.Clone(connection.Operations), slices.Clone(connection.ResourceTypes)
			connection.Grants = cloneGrants(connection.Grants)
		}
		meta.Requires = &requires
	}
	return meta
}

func (pr *pluginRecords) builtin(id string) (CatalogEntry, bool) {
	if pr.catalog == nil {
		return CatalogEntry{}, false
	}
	entry, ok := pr.catalog.entries[id]
	return entry, ok
}

// pluginIDError is the refusal of a plugin ID. It says which rule the ID broke and never holds the ID: a caller that names the plugin does so in its own words (see
// [refusePluginID]). Even a development link reports the same sentence without source paths or plugin output.
type pluginIDError struct{ cause error }

func (e pluginIDError) Error() string { return e.cause.Error() }
func (e pluginIDError) Unwrap() error { return e.cause }

// A reserved ID is a host refusal, not a build failure. Its sentence is the product's own.
type reservedPluginIDError struct{}

func (reservedPluginIDError) Error() string { return "This plugin ID is reserved for the host." }

// windowSourceID is how a window of the app names itself where a plugin's ID may stand too.
const windowSourceID = "host"

// checkPluginID is the one rule for the ID of a plugin, from [ident.CheckPluginID]: an archive, a development link, a built-in and an installation all meet it.
// "host" is reserved beside the SDK's own word: a window of the app names itself by it, in what it tells and in what it opens.
// Plugin tools and prompts are named <plugin>_<name>, so an ID with an underscore, one over 63 bytes and the host's own ID would each make a name that is not one plugin's.
func checkPluginID(id string) error {
	if ident.ReservedPluginID(id) || id == windowSourceID {
		return pluginIDError{cause: reservedPluginIDError{}}
	}
	if err := ident.CheckPluginID(id); err != nil {
		return pluginIDError{cause: err}
	}
	return nil
}

// manifestIDRefusal is the host's refusal of a manifest whose id the SDK's loader refused (config.ErrInvalidPluginID): the
// same refusal checkPluginID makes, so the reserved id keeps the product's sentence and any other id the rule's sentence,
// without the loader's "plugin.yaml: id: " prefix. It reports false for any other error.
func manifestIDRefusal(err error) (pluginIDError, bool) {
	if errors.Is(err, config.ErrReservedPluginID) {
		return pluginIDError{cause: reservedPluginIDError{}}, true
	}
	if rule := idRuleError(err); rule != nil {
		return pluginIDError{cause: rule}, true
	}
	return pluginIDError{cause: nil}, false
}

// idRuleError finds, in the chain of err, the error of the loader that joins config.ErrInvalidPluginID with the id rule's own
// error, and answers the rule's error, whose text is the rule's sentence. It answers nil when there is none.
func idRuleError(err error) error {
	sentinels := []error{config.ErrInvalidPluginID, config.ErrReservedPluginID}
	switch wrapped := err.(type) { //nolint:errorlint // The chain is walked by hand to find the error that holds the sentinel.
	case interface{ Unwrap() []error }:
		causes := wrapped.Unwrap()
		if slices.Contains(causes, config.ErrInvalidPluginID) {
			for _, cause := range causes {
				if !slices.Contains(sentinels, cause) {
					return cause
				}
			}
		}
		for _, cause := range causes {
			if rule := idRuleError(cause); rule != nil {
				return rule
			}
		}
	case interface{ Unwrap() error }:
		return idRuleError(wrapped.Unwrap())
	}
	return nil
}

// maxNamedPluginIDBytes bounds how much of an ID a message repeats: the name of a plugin directory is whatever is on disk.
const maxNamedPluginIDBytes = 64

// refusePluginID is the load of a plugin that the ID rule refuses, in words for a person: it names the ID and the rule and says the plugin's files are kept. The
// ID is quoted and cut, because it is the name of a directory, not text that the host wrote.
func refusePluginID(id string, refusal error) error {
	shown := id
	if len(shown) > maxNamedPluginIDBytes {
		shown = shown[:maxNamedPluginIDBytes] + "…"
	}
	return apperror.Wrap(refusal, apperror.TypePluginLoadFailed, http.StatusUnprocessableEntity,
		fmt.Sprintf("Plugin %s cannot be loaded", strconv.Quote(shown))).
		WithInstance(id).
		WithSuggestions("The plugin's files and data are left as they are. Uninstall it, or install a release of it whose ID follows the rule.")
}

// IDRefused says whether the plugin ID rule refuses id. It reads nothing but the id, so a caller on a hot path (the asset handler) can ask it for every request.
func IDRefused(id string) bool { return checkPluginID(id) != nil }

// idRefusedSentence is what the host says first of a plugin it refuses for its ID; the rule's own sentence follows. It is the plugin's last error, and the window words the same refusal from the rule alone.
const idRefusedSentence = "This plugin's id is not valid for this version of Omniview: "

// idRefusalOf finds the refusal of a plugin ID in err, by type, and answers the rule it broke.
func idRefusalOf(err error) (*plugintypes.IDRefusal, bool) {
	var refusal pluginIDError
	if !errors.As(err, &refusal) {
		return nil, false
	}
	return &plugintypes.IDRefusal{Rule: refusal.cause.Error()}, true
}

// storeRefusedRecord keeps a plugin that the ID rule refuses listed as failed, with the rule's sentence, in every mode (installed, development link, workspace link). What the state file holds
// of the plugin (durable) is kept as it is: startup never rewrites it, and it is not marked failed there. A plugin with no durable record has none written beyond what the load makes.
func (pr *pluginRecords) storeRefusedRecord(id string, record *plugintypes.PluginRecord, refusal *plugintypes.IDRefusal, durable *plugintypes.PluginStateRecord) {
	pr.recordsMu.Lock()
	record.Phase = lifecycle.PhaseFailed
	record.LastError = idRefusedSentence + refusal.Rule
	record.Incompatible, record.Unfit = nil, nil
	record.IDRefused = refusal
	record.Durable = durable
	if durable != nil {
		record.ErrorCount = durable.ErrorCount
	}
	pr.records[id] = record
	pr.noteRefusedIDLocked(id)
	machine := record.StateMachine
	pr.recordsMu.Unlock()
	if machine != nil {
		machine.ForcePhase(lifecycle.PhaseFailed, record.LastError)
	}
}

func (pr *pluginRecords) guardProductOwned(id string) error {
	if err := checkPluginID(id); err != nil {
		return err
	}
	if err := pr.guardCaseAlias(id); err != nil {
		return err
	}
	return pr.guardBuiltin(id)
}

// guardCaseAlias refuses an ID that differs from another installed plugin's only in letter case, before any file is touched. On a file system that ignores case the two would share one directory: installing or linking
// the valid ID would overwrite the manifest and remove the binary of the refused one. A new ID is otherwise a separate installation: the data of an installation under another ID is not migrated.
func (pr *pluginRecords) guardCaseAlias(id string) error {
	alias := false
	pr.recordsMu.RLock()
	for other := range pr.records {
		alias = alias || (other != id && strings.EqualFold(other, id))
	}
	pr.recordsMu.RUnlock()
	if !alias {
		entries, err := os.ReadDir(pr.pluginsRoot.ResolvePath(""))
		if err != nil {
			return nil //nolint:nilerr // No plugin directory yet: no other installation to alias.
		}
		for _, entry := range entries {
			alias = alias || (entry.Name() != id && strings.EqualFold(entry.Name(), id))
		}
	}
	if alias {
		return apperror.New(apperror.TypeValidation, http.StatusConflict,
			"Plugin folder name is taken", "Another installed plugin uses this folder name. Uninstall it first.")
	}
	return nil
}

// Only built-ins are protected against removal. An older installation
// with a now-refused ID can still be uninstalled or unlinked.
func (pr *pluginRecords) guardBuiltin(id string) error {
	if _, ok := pr.builtin(id); ok {
		return fmt.Errorf("plugin %q is built into this product and cannot be installed, replaced, dev-linked, or uninstalled", id)
	}
	return nil
}

func (pr *pluginRecords) builtinCollision(id string) error {
	// #nosec G703 -- id is one of the product's own built-ins.
	_, err := os.Lstat(pr.pluginsRoot.ResolvePath(id))
	if err == nil {
		return fmt.Errorf("installed plugin %q collides with product-owned built-in; remove or relocate external installation explicitly", id)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (pm *pluginManager) discoverBuiltins(states []plugintypes.PluginStateRecord) error {
	if pm.catalog == nil {
		return nil
	}
	var collisions []error
	for id, entry := range pm.catalog.entries {
		record := plugintypes.NewPluginRecord(id, cloneMetadata(entry.Metadata), lifecycle.PhaseInstalled)
		record.Origin = "builtin"
		record.FrontendModule = entry.FrontendModule
		for _, state := range states {
			if state.ID == id {
				record.Enabled = state.Enabled
				break
			}
		}
		if err := pm.builtinCollision(id); err != nil {
			record.Phase = lifecycle.PhaseFailed
			record.LastError = err.Error()
			record.StateMachine.ForcePhase(record.Phase, record.LastError)
			collisions = append(collisions, err)
		}
		pm.recordsMu.Lock()
		pm.records[id] = record
		pm.recordsMu.Unlock()
	}
	return errors.Join(collisions...)
}

func (pm *pluginManager) loadBuiltinLocked(id string, entry CatalogEntry, opts *LoadPluginOptions) (info plugintypes.PluginInfo, resultErr error) {
	if opts != nil && (opts.DevMode || (opts.ExistingState != nil && opts.ExistingState.DevMode)) {
		return plugintypes.PluginInfo{}, pm.guardProductOwned(id)
	}
	if err := pm.guardUninstallRecovery(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	if err := pm.guardArchiveRecovery(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	pm.recordsMu.RLock()
	existing := pm.records[id]
	pm.recordsMu.RUnlock()
	if existing != nil {
		if !existing.Enabled {
			return existing.ToInfo(), fmt.Errorf("built-in plugin %q is disabled", id)
		}
		if existing.Phase == lifecycle.PhaseRunning {
			if opts == nil || !opts.dependencyOwner {
				if ctrl, ok := pm.connfullControllers[capability.Resource].(interface{ PromoteDependencyStart(string) }); ok {
					ctrl.PromoteDependencyStart(id)
				}
			}
			return existing.ToInfo(), nil
		}
	}
	op := telemetry.BeginOperation(telemetry.WithPlugin(context.Background(), id), "plugin", "load")
	defer func() { op.End(resultErr) }()
	if err := pm.builtinCollision(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	record := newLoadRecord(id, cloneMetadata(entry.Metadata), nil)
	record.Origin = "builtin"
	record.FrontendModule = entry.FrontendModule
	if err := pm.startRequiredOwners(record.Metadata); err != nil {
		pm.storeFailedRecord(id, record, err)
		return record.ToInfo(), err
	}
	if record.Metadata.HasBackendCapabilities() {
		backend, err := pm.startBackend(id, record, record.Metadata, "", opts != nil && opts.dependencyOwner)
		if err != nil {
			return record.ToInfo(), err
		}
		record.Backend = backend
	} else {
		if err := pm.initPlugin(record); err != nil {
			cleanupErr := pm.shutdownPlugin(id, record)
			err = errors.Join(err, cleanupErr)
			pm.storeFailedRecord(id, record, err)
			return record.ToInfo(), err
		}
		for name, manager := range pm.managers {
			if err := manager.OnPluginStart(context.Background(), id, record.Metadata); err != nil {
				cleanupErr := errors.Join(pm.stopPlugin(record), pm.shutdownPlugin(id, record))
				err = errors.Join(fmt.Errorf("start plugin manager %s: %w", name, err), cleanupErr)
				pm.storeFailedRecord(id, record, err)
				return record.ToInfo(), err
			}
		}
	}
	record.Phase = lifecycle.PhaseRunning
	pm.registerStateObserver(id, record.StateMachine)
	pm.recordsMu.Lock()
	pm.records[id] = record
	pm.recordsMu.Unlock()
	record.StateMachine.ForcePhase(record.Phase, "built-in activated")
	return record.ToInfo(), nil
}

// SetPluginEnabled persists user preference independently from activation.
// Failed writes are reconciled against the persisted preference before cleanup.
//
//nolint:gocognit,funlen // Preference reconciliation and cleanup preserve the existing lifecycle transaction.
func (pm *pluginManager) SetPluginEnabled(id string, enabled bool) (_ plugintypes.PluginInfo, resultErr error) {
	// Take the install lock before lifecycleOp takes the plugin lock.
	installMu := pm.installOpsLock(id)
	installMu.Lock()
	defer installMu.Unlock()
	// What runs window code with no backend is noted before it is turned off: its script can stay in a window. It is read in turn with what turns it on.
	pm.HasUnbackedUI()
	end := pm.lifecycleOp("plugin.SetEnabled", id, attribute.Bool("enabled", enabled))
	defer func() { end(resultErr) }()

	if err := pm.guardUninstallRecovery(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	if err := pm.guardArchiveRecovery(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	pm.recordsMu.RLock()
	record := pm.records[id]
	if record != nil {
		snapshot := *record
		record = &snapshot
	}
	pm.recordsMu.RUnlock()
	if record == nil {
		return plugintypes.PluginInfo{}, fmt.Errorf("plugin %q not found", id)
	}
	stateMu.Lock()
	states := pm.pluginStateSnapshot("")
	previous := slices.Clone(states)
	for index := range states {
		if states[index].ID == id {
			states[index].Enabled = enabled
		}
	}
	persistErr := pm.writePluginStateRecords(states)
	if persistErr != nil {
		// Rename may have succeeded before directory sync failed. Restore the
		// prior preference without changing or stopping the running lifetime.
		persistErr = errors.Join(persistErr, pm.writePluginStateRecords(previous))
	}
	if persistErr != nil {
		persisted, readErr := pm.readPluginStateJSONLocked()
		if readErr != nil {
			stateMu.Unlock()
			return record.ToInfo(), errors.Join(persistErr, fmt.Errorf("cannot determine persisted enablement: %w", readErr))
		}
		found := false
		for _, state := range persisted {
			if state.ID == id {
				enabled, found = state.Enabled, true
				break
			}
		}
		if !found {
			stateMu.Unlock()
			return record.ToInfo(), errors.Join(persistErr, fmt.Errorf("persisted enablement missing for plugin %q", id))
		}
	}
	record.Enabled = enabled
	if record.Durable != nil {
		durable := *record.Durable
		durable.Enabled = enabled
		record.Durable = &durable
	}
	visible := *record
	var themesChanged themeCatalogChange
	pm.recordsMu.Lock()
	if !enabled {
		// Cancel reads before observers or provider teardown can block.
		pm.retireExtensionLocked(id)
		themesChanged = pm.retireThemeFamiliesLocked(id)
	}
	pm.records[id] = &visible
	pm.recordsMu.Unlock()
	stateMu.Unlock()
	if !enabled {
		// Withdraw before announcing disablement or waiting for provider revocations.
		pm.retireDeclared(id, record.StateMachine)
	}
	pm.emitThemesChanged(id, themesChanged)
	if !enabled {
		// Fence pending frontend activation before waiting for provider teardown.
		pm.emitter.Emit("plugin/enablement_changed", map[string]interface{}{"pluginID": id, "enabled": false})
		emitUnloaded(pm.emitter, id, UnloadDisabled)
	}
	if !enabled {
		pm.noteTurnedOff(id)
	}
	var cleanupErr error
	if !enabled && (record.Phase == lifecycle.PhaseRunning || record.Backend != nil) {
		// What the plugin's issuer is owed to revoke is asked before it stops.
		pm.settleRevocations(id, false)
		cleanupErr = errors.Join(pm.stopPlugin(record), pm.shutdownPlugin(id, record))
	}
	if cleanupErr != nil {
		record.Phase = lifecycle.PhaseFailed
		record.LastError = cleanupErr.Error()
	} else if record.IDRefused == nil && record.Backend == nil && (!enabled || record.Phase != lifecycle.PhaseRunning) {
		record.Phase = lifecycle.PhaseInstalled
		record.LastError = ""
	}
	if _, builtin := pm.builtin(id); builtin {
		if collisionErr := pm.builtinCollision(id); collisionErr != nil {
			record.Phase = lifecycle.PhaseFailed
			record.LastError = collisionErr.Error()
		}
	}
	if record.StateMachine != nil {
		record.StateMachine.ForcePhase(record.Phase, "enablement changed")
	}
	info := record.ToInfo()
	pm.recordsMu.Lock()
	pm.records[id] = record
	pm.recordsMu.Unlock()
	if enabled {
		pm.emitter.Emit("plugin/enablement_changed", map[string]interface{}{"pluginID": id, "enabled": true})
	}
	return info, errors.Join(persistErr, cleanupErr)
}

func cloneGrants(grants []config.RequirementGrant) []config.RequirementGrant {
	grants = slices.Clone(grants)
	for at := range grants {
		grant := &grants[at]
		grant.Operations, grant.ResourceTypes = slices.Clone(grant.Operations), slices.Clone(grant.ResourceTypes)
	}
	return grants
}
