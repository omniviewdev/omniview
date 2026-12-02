package settings

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdksettings "github.com/omniviewdev/plugin-sdk/pkg/v1/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// ConnectionSetting is a setting a connection may override, as it sees it: Inherited is the plugin-level value, Value its own (in effect when set).
type ConnectionSetting struct {
	ID               string
	Inherited, Value any
}

// OverrideChange is one connection's change: Patch sets a setting, or clears it with nil; Clear drops every override of it instead.
type OverrideChange struct {
	Connection string
	Patch      map[string]any
	Clear      bool
}

// OverrideResult is a change's outcome: the connection's settings, the plugin's result (Uncertain: stored, but the plugin may not hold it) and the stale entries dropped.
type OverrideResult struct {
	pkgsettings.CommitResult
	Settings []ConnectionSetting
	Dropped  int
}

// ChangeOverrides changes one connection's overrides of a running plugin: the stored table with the change applied is the plugin's to accept, and what
// it echoes is what is stored. Nothing is stored when it refuses (a *pkgsettings.ValidationError naming the change's settings by ID, with its reason), is
// not running (apperror.PluginNotFound: nothing could validate a value stored for later), holds no table (sdksettings.ErrOverridesUnsupported) or the store is unreadable (ErrOverridesCorrupt).
func (c *controller) ChangeOverrides(ctx context.Context, pluginID string, change OverrideChange) (OverrideResult, error) {
	c.mu.RLock()
	client, running := c.clients[pluginID]
	c.mu.RUnlock()
	if !running {
		return OverrideResult{}, apperror.PluginNotFound(pluginID)
	}
	schema := client.ListSettings()
	committer, ok := client.(sdksettings.OverridesCommitter)
	if !ok || len(connectionView(schema, nil)) == 0 { // a plugin that declares nothing to override has no table
		return OverrideResult{}, sdksettings.ErrOverridesUnsupported
	}
	lock, _ := c.overrideLocks.LoadOrStore(pluginID, new(sync.Mutex)) // from the read of the stored table to the store of the echo
	mu, _ := lock.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	table, err := c.store.LoadOverrides(pluginID)
	if err != nil {
		return OverrideResult{}, err
	}
	if change.Clear {
		prune(table, func(connection, _ string) bool { return connection == change.Connection })
	} else if table, err = settingsstore.ApplyOverridePatch(table, schema, change.Connection, change.Patch); err != nil {
		return OverrideResult{}, err
	}
	return c.deliver(ctx, pluginID, committer, schema, table, change)
}

// ConnectionSettings is the effective view of one connection of a running plugin: each setting a connection may override.
func (c *controller) ConnectionSettings(pluginID, connection string) ([]ConnectionSetting, error) {
	c.mu.RLock()
	client, running := c.clients[pluginID]
	c.mu.RUnlock()
	if !running {
		return nil, apperror.PluginNotFound(pluginID)
	}
	table, err := c.store.LoadOverrides(pluginID)
	return connectionView(client.ListSettings(), table[connection]), err
}

// resendOverrides gives a started plugin the stored table, which a restart emptied: an empty change sends it as it is. A
// plugin with nothing to override gets no call, and an unreadable store is reported and left as it is.
func (c *controller) resendOverrides(ctx context.Context, pluginID string, logger logging.Logger) {
	if table, err := c.store.LoadOverrides(pluginID); err == nil && len(table) == 0 {
		return
	}
	result, err := c.ChangeOverrides(ctx, pluginID, OverrideChange{Connection: "", Patch: nil, Clear: false})
	if err != nil && !errors.Is(err, sdksettings.ErrOverridesUnsupported) || result.Uncertain {
		logger.Warnw(ctx, "connection settings were not sent to the plugin, or it may not hold them", "plugin", pluginID, "error", err, "uncertain", result.Uncertain)
	}
}

// deliver sends table as the plugin's whole table, without settings that are no longer overridable, and stores what the
// plugin echoes. Entries it refuses that the change did not ask for are stale: they are dropped and the table is sent
// again, until it is accepted or the plugin names no more (a refusal names at most 16). A refusal of what the change
// asked for is a *pkgsettings.ValidationError. Only counts are logged.
func (c *controller) deliver(ctx context.Context, pluginID string, committer sdksettings.OverridesCommitter, schema map[string]pkgsettings.Setting, table pkgsettings.Overrides, change OverrideChange) (OverrideResult, error) {
	var stored pkgsettings.Overrides
	persist := func(echo pkgsettings.Overrides) error {
		var storeErr error
		stored, storeErr = c.store.ReplaceOverrides(pluginID, echo)
		return storeErr
	}
	dropped := prune(table, func(_, id string) bool { return !schema[id].Overridable() })
	committed, err := committer.CommitOverrides(ctx, table, persist)
	for err != nil {
		named := offenders(err)
		var mine []pkgsettings.FieldViolation
		if reason := named[pkgsettings.ConnectionField(change.Connection)]; reason != "" {
			mine = append(mine, pkgsettings.FieldViolation{Field: "", Description: reason})
		}
		for id := range change.Patch {
			if reason := named[pkgsettings.OverrideField(change.Connection, id)]; reason != "" {
				mine = append(mine, pkgsettings.FieldViolation{Field: id, Description: reason})
			}
		}
		if len(mine) > 0 {
			return OverrideResult{}, &pkgsettings.ValidationError{Err: err, Violations: mine}
		}
		stale := prune(table, func(connection, id string) bool {
			return named[pkgsettings.ConnectionField(connection)] != "" || named[pkgsettings.OverrideField(connection, id)] != ""
		})
		if stale == 0 {
			return OverrideResult{}, err
		}
		dropped += stale
		committed, err = committer.CommitOverrides(ctx, table, persist)
	}
	if dropped > 0 {
		c.logger.Warnw(ctx, "dropped stored connection settings that the plugin no longer accepts", "plugin", pluginID, "count", dropped)
	}
	return OverrideResult{CommitResult: committed, Settings: connectionView(schema, stored[change.Connection]), Dropped: dropped}, nil
}

// offenders maps the fields a refused table names to the plugin's reasons.
func offenders(err error) map[string]string {
	named := make(map[string]string)
	for _, detail := range status.Convert(err).Details() {
		bad, _ := detail.(*errdetails.BadRequest)
		for _, violation := range bad.GetFieldViolations() {
			named[violation.GetField()] = violation.GetDescription()
		}
	}
	return named
}

// prune deletes from table, in place, the entries that drop accepts, and a connection left with none; it counts them.
func prune(table pkgsettings.Overrides, drop func(connection, setting string) bool) int {
	dropped := 0
	for connection, values := range table {
		before := len(values)
		maps.DeleteFunc(values, func(id string, _ any) bool { return drop(connection, id) })
		dropped += before - len(values)
		if len(values) == 0 {
			delete(table, connection)
		}
	}
	return dropped
}

// connectionView lists, in order, the settings a connection may override with the values it sees.
func connectionView(schema map[string]pkgsettings.Setting, own map[string]any) []ConnectionSetting {
	var view []ConnectionSetting
	for _, id := range slices.Sorted(maps.Keys(schema)) {
		if schema[id].Overridable() {
			view = append(view, ConnectionSetting{ID: id, Inherited: schema[id].Value, Value: own[id]})
		}
	}
	return view
}
