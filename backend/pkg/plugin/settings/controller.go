package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	internaltypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdksettings "github.com/omniviewdev/plugin-sdk/pkg/v1/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

const (
	PluginName = "settings"
)

// Controller owns settings capability discovery, connections, and hydration.
// Scoped operations implement the canonical settings service's plugin contract.
type Controller interface {
	internaltypes.Controller
	settingsservice.Plugins
	Reactive
	ChangeOverrides(ctx context.Context, pluginID string, change OverrideChange) (ConnectionView, error)
	ConnectionSettings(pluginID, connection string) (ConnectionView, error)
	ResetOverrides(ctx context.Context, pluginID string) error
	OnConnectionSettingsChange(told func(pluginID string))
}

// runtime assertion to make sure we satisfy both internal and external interfaces.
var _ Controller = (*controller)(nil)

// pendingChangeTimeout bounds how long a queued settings change waits for the plugin to hydrate.
const pendingChangeTimeout = 30 * time.Second

// pendingChange represents a queued settings change for a plugin that is not yet hydrated.
type pendingChange struct {
	ctx      context.Context
	settings map[string]any
	persist  pkgsettings.PersistFunc
	done     chan commitOutcome
}

type commitOutcome struct {
	result pkgsettings.CommitResult
	err    error
}
type controller struct {
	logger         logging.Logger
	store          *settingsstore.Store
	mu             sync.RWMutex
	clients        map[string]Provider
	hydrated       map[string]bool
	schemaCache    map[string]map[string]pkgsettings.Setting
	pageCache      map[string][]declaredPage // the pages each plugin declared, kept with schemaCache
	baseline       map[string]map[string]any
	pendingMu      sync.Mutex
	pendingChanges map[string][]pendingChange
	hydratingMu    sync.Mutex
	hydrating      map[string]bool
	slots          sync.Map // plugin ID to its *overridesSlot: the lock and the state of its connection settings table
	changed        func(pluginID string)
	react          reactor // subscriptions to committed changes, and the values last in effect
}

// NewController returns a new Controller instance.
func NewController(logger logging.Logger, store *settingsstore.Store) Controller {
	return &controller{
		logger:         logger.Named("SettingsController"),
		store:          store,
		mu:             sync.RWMutex{},
		clients:        make(map[string]Provider),
		hydrated:       make(map[string]bool),
		schemaCache:    make(map[string]map[string]pkgsettings.Setting),
		pageCache:      make(map[string][]declaredPage),
		baseline:       make(map[string]map[string]any),
		pendingMu:      sync.Mutex{},
		pendingChanges: make(map[string][]pendingChange),
		hydratingMu:    sync.Mutex{},
		hydrating:      make(map[string]bool),
	}
}

func (c *controller) OnPluginInit(pluginID string, _ config.PluginMeta) {
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(context.Background(), "OnPluginInit")

	c.mu.Lock()
	if c.clients == nil {
		c.clients = make(map[string]Provider)
	}
	c.mu.Unlock()
}

// dispenseProvider extracts the negotiated settings provider directly.
func dispenseProvider(pluginID string, backend internaltypes.PluginBackend) (Provider, error) {
	raw, err := backend.Dispense(PluginName)
	if err != nil {
		return nil, err
	}

	version := backend.NegotiatedVersion()
	switch version {
	case 1:
		v1, ok := raw.(sdksettings.Provider)
		if !ok {
			return nil, apperror.New(
				apperror.TypePluginLoadFailed, http.StatusInternalServerError,
				"Plugin type mismatch",
				fmt.Sprintf("Expected settings.Provider for v1, got %T", raw),
			)
		}
		return v1, nil
	default:
		return nil, apperror.New(
			apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			"Unsupported SDK protocol version",
			fmt.Sprintf("Plugin '%s' negotiated v%d for settings, engine supports v1", pluginID, version),
		)
	}
}

func (c *controller) OnPluginStart(
	pluginID string,
	_ config.PluginMeta,
	backend internaltypes.PluginBackend,
) error {
	ctx := context.Background()
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginStart")

	provider, err := dispenseProvider(pluginID, backend)
	if err != nil {
		telemetryutil.LogError(ctx, logger, logging.LevelError, "error", err)
		return err
	}

	// Mark as hydrating before publishing the client so that concurrent
	// readers calling tryHydrate will see the guard and skip.
	c.hydratingMu.Lock()
	c.hydrating[pluginID] = true
	c.hydratingMu.Unlock()

	c.slot(pluginID).unsynced.Store(true) // the new instance holds no table until its hydration ends, and no schema of it is published before this
	c.mu.Lock()
	c.clients[pluginID] = provider
	// A replacement connection's values must never be classified by old schema.
	delete(c.schemaCache, pluginID)
	delete(c.pageCache, pluginID)
	delete(c.baseline, pluginID)
	c.hydrated[pluginID] = false
	c.mu.Unlock()

	// Hydrate the plugin from bbolt (hydratePlugin clears the hydrating flag via its callers).
	c.hydratePlugin(ctx, pluginID, provider, logger)

	c.hydratingMu.Lock()
	delete(c.hydrating, pluginID)
	c.hydratingMu.Unlock()

	return nil
}

// hydratePlugin reads the plugin's declared schema, merges with persisted values from bbolt,
// pushes the merged values to the plugin, and persists the result.
func (c *controller) hydratePlugin(
	ctx context.Context,
	pluginID string,
	client Provider,
	logger logging.Logger,
) {
	// 1. Get the plugin's declared schema
	schema := client.ListSettings()
	if schema == nil {
		logger.Warnw(ctx, "plugin returned nil schema, skipping hydration", "plugin", pluginID)
		c.mu.Lock()
		c.hydrated[pluginID] = false
		c.mu.Unlock()
		c.failPendingChanges(pluginID, errors.New("plugin returned nil schema"))
		return
	}

	// 1b. Remember which declared settings are ordinary, before any value is
	// stored for this schema, so that an uninstall can tell credentials from
	// preferences even when the plugin does not run again.
	c.rememberSchema(ctx, pluginID, schema, logger)
	pages := declaredPages(ctx, client, schema, logger)

	// 2. Load persisted values from bbolt
	var persisted map[string]any
	if c.store != nil {
		var err error
		persisted, err = c.store.LoadPluginSettings(pluginID)
		if err != nil {
			telemetryutil.LogError(ctx, logger, logging.LevelWarn, "failed to load persisted settings", err, "plugin", pluginID)
			c.failPendingChanges(pluginID, err)
			return
		}
	} else {
		persisted = make(map[string]any)
	}

	// 3. Merge: for each setting in schema, prefer persisted value, otherwise use default
	merged := make(map[string]any, len(schema))
	for key, setting := range schema {
		if val, ok := persisted[key]; ok {
			merged[key] = val
		} else if setting.Value != nil {
			merged[key] = setting.Value
		} else {
			merged[key] = setting.Default
		}
	}

	// Persist normalized hydration values before publishing them remotely.
	var persist pkgsettings.PersistFunc
	if c.store != nil {
		persist = func(values map[string]any) error {
			for id, value := range values {
				merged[id] = pkgsettings.CloneValue(value)
			}
			return c.store.SavePluginSettings(pluginID, merged)
		}
	}
	result, err := client.CommitSettings(pkgsettings.WithBaseline(ctx), merged, persist)
	if err != nil || !result.Applied {
		if err == nil {
			err = errors.New("hydration application uncertain")
		}
		telemetryutil.LogError(ctx, logger, logging.LevelError, "failed to push hydrated settings to plugin", err, "plugin", pluginID)
		c.mu.Lock()
		c.hydrated[pluginID] = false
		c.mu.Unlock()
		c.failPendingChanges(pluginID, fmt.Errorf("hydration failed: %w", err))
		return
	}

	// 6. The values in effect are the reactor's baseline before anything can commit, then the plugin is hydrated
	// and its schema cached for fallback use.
	c.react.baseline(pluginID, merged)
	c.mu.Lock()
	c.hydrated[pluginID] = true
	c.schemaCache[pluginID] = schema
	if c.pageCache == nil {
		c.pageCache = make(map[string][]declaredPage)
	}
	c.pageCache[pluginID] = pages
	if c.baseline == nil {
		c.baseline = make(map[string]map[string]any)
	}
	baseline := make(map[string]any, len(merged))
	for id, value := range merged {
		baseline[id] = pkgsettings.CloneValue(value)
	}
	c.baseline[pluginID] = baseline
	c.mu.Unlock()
	c.notify(pluginID) // for a page that read the plugin as not running while it started

	// 7. Drain pending changes
	c.drainPendingChanges(pluginID, client)
	c.resendOverrides(ctx, pluginID, schema, logger)
}

// rememberSchema stores which of the plugin's declared settings are ordinary
// preferences, so that uninstalling the plugin erases its credentials and keeps
// its preferences even when it has not started in that session: it was
// disabled, it failed to start, or the host restarted. It runs before the
// persisted values are loaded and before anything can be stored for this schema:
// no value is ever stored without a schema to classify it, and a crash between
// the two writes is harmless. A schema that cannot be remembered must not leave
// an earlier one that may be more permissive, so it is forgotten; an uninstall
// then erases every value of the plugin.
func (c *controller) rememberSchema(
	ctx context.Context,
	pluginID string,
	schema map[string]pkgsettings.Setting,
	logger logging.Logger,
) {
	if c.store == nil {
		return
	}
	err := c.store.RememberPluginSchema(pluginID, ordinarySettingIDs(schema))
	if err == nil {
		return
	}
	telemetryutil.LogError(ctx, logger, logging.LevelWarn, "failed to remember plugin settings schema; uninstalling the plugin erases every value it stored", err,
		"plugin", pluginID)
	if errors.Is(err, settingsstore.ErrSchemaTooLarge) {
		return // The store dropped the earlier schema itself.
	}
	if forgetErr := c.store.ForgetPluginSchema(pluginID); forgetErr != nil {
		telemetryutil.LogError(ctx, logger, logging.LevelWarn, "failed to forget plugin settings schema", forgetErr, "plugin", pluginID)
	}
}

// failPendingChanges removes and rejects queued transactions for a plugin.
func (c *controller) failPendingChanges(pluginID string, err error) {
	c.pendingMu.Lock()
	pending := c.pendingChanges[pluginID]
	delete(c.pendingChanges, pluginID)
	c.pendingMu.Unlock()

	for _, p := range pending {
		if p.done != nil {
			p.done <- commitOutcome{
				result: pkgsettings.CommitResult{Committed: false, Applied: false, Uncertain: false},
				err:    err,
			}
		}
	}
}

// drainPendingChanges applies any queued settings changes for a plugin.
func (c *controller) drainPendingChanges(
	pluginID string,
	client Provider,
) {
	c.pendingMu.Lock()
	pending := c.pendingChanges[pluginID]
	delete(c.pendingChanges, pluginID)
	c.pendingMu.Unlock()

	for _, p := range pending {
		result, err := c.commit(p.ctx, pluginID, client, p.settings, p.persist)
		if p.done != nil {
			p.done <- commitOutcome{result: result, err: err}
		}
	}
}

// tryHydrate attempts hydration if the plugin is not yet hydrated.
// It guards against concurrent hydration of the same plugin.
func (c *controller) tryHydrate(ctx context.Context, pluginID string) {
	c.mu.RLock()
	isHydrated := c.hydrated[pluginID]
	client, hasClient := c.clients[pluginID]
	c.mu.RUnlock()

	if isHydrated || !hasClient {
		return
	}

	// Prevent redundant concurrent hydrations for the same plugin.
	c.hydratingMu.Lock()
	if c.hydrating[pluginID] {
		c.hydratingMu.Unlock()
		return
	}
	c.hydrating[pluginID] = true
	c.hydratingMu.Unlock()

	defer func() {
		c.hydratingMu.Lock()
		delete(c.hydrating, pluginID)
		c.hydratingMu.Unlock()
	}()

	logger := c.logger.With(logging.Any("pluginID", pluginID))
	c.hydratePlugin(ctx, pluginID, client, logger)
}

func (c *controller) OnPluginStop(pluginID string, _ config.PluginMeta) error {
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(context.Background(), "OnPluginStop")

	c.mu.Lock()
	delete(c.clients, pluginID)
	c.hydrated[pluginID] = false
	c.mu.Unlock()
	c.notify(pluginID)
	// No handler runs for a plugin that stopped: running ones are released and awaited.
	c.react.retire(pluginID)

	// Discard any pending changes (plugin is no longer running).
	c.failPendingChanges(pluginID, errors.New("plugin stopped"))

	return nil
}

func (c *controller) OnPluginShutdown(pluginID string, meta config.PluginMeta) error {
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(context.Background(), "OnPluginShutdown")

	return c.OnPluginStop(pluginID, meta)
}

func (c *controller) OnPluginDestroy(pluginID string, _ config.PluginMeta) error {
	ctx := context.Background()
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginDestroy")

	// Delete persisted settings from bbolt
	if c.store != nil {
		if err := c.store.DeletePluginSettings(pluginID); err != nil {
			telemetryutil.LogError(ctx, logger, logging.LevelWarn, "failed to delete plugin settings from store", err, "plugin", pluginID)
		}
	}

	// Discard any pending changes
	c.failPendingChanges(pluginID, errors.New("plugin destroyed"))
	c.react.retire(pluginID)

	c.mu.Lock()
	delete(c.hydrated, pluginID)
	delete(c.clients, pluginID)
	delete(c.schemaCache, pluginID)
	delete(c.pageCache, pluginID)
	delete(c.baseline, pluginID)
	c.mu.Unlock()

	return nil
}

func (c *controller) ListPlugins() ([]string, error) {
	c.logger.Debugw(context.Background(), "ListPlugins")

	c.mu.RLock()
	defer c.mu.RUnlock()
	plugins := make([]string, 0, len(c.clients))
	for k := range c.clients {
		plugins = append(plugins, k)
	}

	return plugins, nil
}

func (c *controller) HasPlugin(pluginID string) bool {
	c.logger.Debugw(context.Background(), "HasPlugin")

	c.mu.RLock()
	defer c.mu.RUnlock()
	_, hasClient := c.clients[pluginID]
	return hasClient
}

// ValidateSetting requires a live plugin; persisted schema cannot execute callbacks.
func (c *controller) ValidateSetting(plugin, id string, value any) (pkgsettings.ValidationResult, error) {
	c.mu.RLock()
	client, ok := c.clients[plugin]
	c.mu.RUnlock()
	if !ok {
		return pkgsettings.ValidationResult{}, apperror.PluginNotFound(plugin)
	}
	return client.ValidateSetting(id, value)
}

// CommitSettings queues writes until hydration completes and persists through the
// plugin's prepared transaction. IDs remain opaque within the plugin scope.
func (c *controller) CommitSettings(
	ctx context.Context,
	plugin string,
	values map[string]any,
	persist pkgsettings.PersistFunc,
) (pkgsettings.CommitResult, error) {
	c.mu.RLock()
	client, ok := c.clients[plugin]
	c.mu.RUnlock()
	if !ok {
		return pkgsettings.CommitResult{}, apperror.PluginNotFound(plugin)
	}
	c.pendingMu.Lock()
	c.mu.RLock()
	hydrated := c.hydrated[plugin]
	c.mu.RUnlock()
	if hydrated {
		c.pendingMu.Unlock()
		return c.commit(ctx, plugin, client, values, persist)
	}
	cloned := make(map[string]any, len(values))
	for id, value := range values {
		cloned[id] = pkgsettings.CloneValue(value)
	}
	queuedCtx, cancel := context.WithTimeout(ctx, pendingChangeTimeout)
	defer cancel()
	done := make(chan commitOutcome, 1)
	c.pendingChanges[plugin] = append(c.pendingChanges[plugin], pendingChange{
		ctx:      queuedCtx,
		settings: cloned,
		persist:  persist,
		done:     done,
	})
	c.pendingMu.Unlock()
	select {
	case outcome := <-done:
		return outcome.result, outcome.err
	case <-queuedCtx.Done():
		c.pendingMu.Lock()
		for i, change := range c.pendingChanges[plugin] {
			if change.done == done {
				pending := c.pendingChanges[plugin]
				c.pendingChanges[plugin] = append(pending[:i], pending[i+1:]...)
				c.pendingMu.Unlock()
				return pkgsettings.CommitResult{}, queuedCtx.Err()
			}
		}
		c.pendingMu.Unlock()
		// A drained transaction may already be durable. Never return a false rejection.
		outcome := <-done
		return outcome.result, outcome.err
	}
}

func (c *controller) commit(
	ctx context.Context,
	pluginID string,
	client Provider,
	values map[string]any,
	persist pkgsettings.PersistFunc,
) (pkgsettings.CommitResult, error) {
	if err := ctx.Err(); err != nil {
		return pkgsettings.CommitResult{}, err
	}
	if persist == nil {
		return pkgsettings.CommitResult{}, errors.New("settings persistence unavailable")
	}
	// The change is what the persisted values differ by from the ones subscribers were last told. Persistence runs inside
	// the plugin's own commit, so values are recorded in the order the plugin applies them.
	generation := c.react.generation(pluginID)
	recorded := func(normalized map[string]any) error {
		if err := persist(normalized); err != nil {
			return err
		}
		c.react.record(pluginID, generation, normalized)
		return nil
	}
	result, err := client.CommitSettings(ctx, values, recorded)
	c.react.publish(pluginID, generation)
	return result, err
}

// declaredPage is a page a plugin declared: its metadata, without values, and the IDs of the settings on it.
type declaredPage struct {
	meta pkgsettings.Category
	ids  []string
}

// rootPage is the page of a plugin that declares none: only an id.
func rootPage() declaredPage {
	return declaredPage{meta: pkgsettings.Category{ID: rootPageID}, ids: nil}
}

// rootPageID is the plugin's first page, and the only page of a plugin that declares none.
const rootPageID = "plugin"

// declaredPages asks a plugin that implements sdksettings.CategoryLister for its pages. A plugin that does not, or
// whose answer fails or declares nothing, has one page holding every setting: the layout before pages existed.
func declaredPages(
	ctx context.Context,
	client Provider,
	schema map[string]pkgsettings.Setting,
	logger logging.Logger,
) []declaredPage {
	lister, ok := client.(sdksettings.CategoryLister)
	if !ok {
		return nil
	}
	categories, err := lister.ListCategories()
	if err != nil {
		telemetryutil.LogError(ctx, logger, logging.LevelWarn, "failed to list plugin settings pages; showing one page", err)
		return nil
	}
	pages := make([]declaredPage, 0, len(categories)+1)
	seen := make(map[string]bool, len(categories))
	for _, category := range categories {
		if category.ID == "" || seen[category.ID] {
			logger.Warnw(ctx, "skipping a plugin settings page with an empty or duplicate id", "page", category.ID)
			continue
		}
		seen[category.ID] = true
		ids := make([]string, 0, len(category.Settings))
		for id := range category.Settings {
			if _, declared := schema[id]; declared {
				ids = append(ids, id)
			}
		}
		category.Settings = nil
		page := declaredPage{meta: category.Clone(), ids: ids}
		if category.ID == rootPageID {
			pages = append([]declaredPage{page}, pages...)
		} else {
			pages = append(pages, page)
		}
	}
	if len(pages) == 0 {
		return nil
	}
	if pages[0].meta.ID != rootPageID {
		pages = append([]declaredPage{rootPage()}, pages...)
	}
	return pages
}

// Snapshot projects saved values through authoritative plugin schema onto the plugin's pages, in declared order.
// Unknown persisted values remain secret, including when no plugin connection exists, and sit on the root page.
func (c *controller) Snapshot(pluginID string) ([]pkgsettings.Category, error) {
	c.tryHydrate(context.Background(), pluginID)
	c.mu.RLock()
	defer c.mu.RUnlock()
	projected, err := c.projectSettings(pluginID)
	if err != nil {
		return nil, err
	}
	return placeOnPages(c.pageCache[pluginID], projected), nil
}

// projectSettings joins the plugin's authoritative schema with its saved values and marks what restarts or stays secret.
// The caller holds the read lock.
func (c *controller) projectSettings(pluginID string) (map[string]pkgsettings.Setting, error) {
	schema := c.schemaCache[pluginID]
	baseline := c.baseline[pluginID]
	projected := make(map[string]pkgsettings.Setting, len(schema))
	for id, setting := range schema {
		projected[id] = setting
	}
	if c.store != nil {
		saved, err := c.store.LoadPluginSettings(pluginID)
		if err != nil {
			return nil, err
		}
		for id, value := range saved {
			setting, known := projected[id]
			if !known {
				setting = pkgsettings.Setting{ID: id}
			}
			setting.Value = pkgsettings.CloneValue(value)
			projected[id] = setting
		}
	}
	if len(projected) == 0 && schema == nil {
		return nil, apperror.PluginNotFound(pluginID)
	}
	for id, setting := range projected {
		authoritative, known := schema[id]
		setting.RequiresRestart = known && authoritative.RequiresRestart
		initial, hasBaseline := baseline[id]
		setting.PendingRestart = setting.RequiresRestart && hasBaseline && !sameValue(initial, setting.Value)
		setting.Value = pkgsettings.CloneValue(setting.Value)
		setting.Default = pkgsettings.CloneValue(setting.Default)
		if !known || authoritative.Sensitive || authoritative.Type == pkgsettings.Password {
			setting.Sensitive = true
		}
		projected[id] = setting
	}
	return projected, nil
}

// placeOnPages sets the projected settings on the declared pages, redacted. A stored value that no page declares goes to
// the first page, which is the root page when the plugin declares none.
func placeOnPages(declared []declaredPage, projected map[string]pkgsettings.Setting) []pkgsettings.Category {
	if len(declared) == 0 {
		declared = []declaredPage{rootPage()}
	}
	pageOf := make(map[string]int, len(projected))
	for index := len(declared) - 1; index >= 0; index-- {
		for _, id := range declared[index].ids {
			pageOf[id] = index // the first page to declare a setting owns it
		}
	}
	onPage := make([]map[string]pkgsettings.Setting, len(declared))
	for index := range onPage {
		onPage[index] = make(map[string]pkgsettings.Setting)
	}
	for id, setting := range projected {
		onPage[pageOf[id]][id] = setting // a stored value no page declares goes to page 0
	}
	// Conditions are judged against every setting of the plugin: a page may not name a sibling elsewhere, but
	// the redaction must not depend on that.
	secret := func(id string) bool { return settingIsSecret(projected, id) }
	pages := make([]pkgsettings.Category, len(declared))
	for index, page := range declared {
		meta := page.meta.Clone()
		if index == 0 && meta.Label == "" {
			meta.Label = "Plugin"
		}
		meta.Groups = redactGroups(meta.Groups, secret)
		meta.Settings = redactSettings(onPage[index], secret)
		pages[index] = meta
	}
	return pages
}

func sameValue(left, right any) bool {
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}
