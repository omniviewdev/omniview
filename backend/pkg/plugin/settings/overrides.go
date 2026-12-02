package settings

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync/atomic"

	"golang.org/x/sync/semaphore"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdksettings "github.com/omniviewdev/plugin-sdk/pkg/v1/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// maxRefusalRounds bounds the sends of one delivery after the plugin names stored entries it refuses (it names at most 16 each time).
const maxRefusalRounds = 8

// ConnectionSetting is a setting a connection may override: Inherited is the plugin-level value, Value the connection's own (in effect when set).
type ConnectionSetting struct {
	ID, Label        string
	Type             pkgsettings.SettingType
	Inherited, Value any
}

// OverrideChange is one connection's change: Patch sets a setting or, with nil, clears it; Clear drops every override of the connection instead.
type OverrideChange struct {
	Connection string
	Patch      map[string]any
	Clear      bool
}

// ConnectionView is a connection's settings as stored, not as read from the plugin: a Value is in effect only while Running and InSync. InSync is true only once the plugin has
// acknowledged the stored table: not from a start until it is sent, nor from the store of a change until it is acknowledged, nor after a send that may not have arrived, until the
// next change or start. Withheld counts the stored entries, of any connection, that the plugin does not hold (not overridable now, or refused): kept until cleared or edited.
type ConnectionView struct {
	Settings        []ConnectionSetting
	Running, InSync bool
	Withheld        int
}

type overridesSlot struct {
	lock     *semaphore.Weighted // held from the read of the stored table to the store of the plugin's echo
	unsynced atomic.Bool         // the plugin may not hold the stored table
	refused  atomic.Value        // the map[string]bool of the fields the plugin refused at the last delivery
}

// ChangeOverrides changes one connection's overrides of a running plugin: the stored table with the change applied is sent whole, and the plugin's echo stored.
// Nothing is stored when it refuses (*pkgsettings.ValidationError), is not running (apperror.PluginNotFound), holds no table (ErrOverridesUnsupported) or the table is unreadable.
func (c *controller) ChangeOverrides(ctx context.Context, pluginID string, change OverrideChange) (ConnectionView, error) {
	slot := c.slot(pluginID)
	if err := slot.lock.Acquire(ctx, 1); err != nil {
		return ConnectionView{}, err
	}
	defer slot.lock.Release(1)
	client, schema, err := c.running(pluginID) // after the lock: the plugin may have been reloaded while this change waited
	if err != nil {
		return ConnectionView{}, err
	}
	committer, ok := client.(sdksettings.OverridesCommitter)
	if !ok || !declares(schema) {
		return ConnectionView{}, sdksettings.ErrOverridesUnsupported
	}
	table, err := c.store.LoadOverrides(pluginID)
	if err != nil {
		return ConnectionView{}, err
	}
	if change.Clear {
		delete(table, change.Connection)
	} else if table, err = settingsstore.ApplyOverridePatch(table, schema, change.Connection, change.Patch); err != nil {
		return ConnectionView{}, err
	}
	if err = c.deliver(ctx, pluginID, committer, schema, table, change); err != nil {
		return ConnectionView{}, err
	}
	return c.ConnectionSettings(pluginID, change.Connection)
}

// ConnectionSettings is the view of one connection of a plugin that has hydrated in this session, running or not; an error comes with no view.
func (c *controller) ConnectionSettings(pluginID, connection string) (ConnectionView, error) {
	c.mu.RLock()
	schema, known := c.schemaCache[pluginID]
	_, running := c.clients[pluginID]
	c.mu.RUnlock()
	if !known {
		return ConnectionView{}, apperror.PluginNotFound(pluginID)
	}
	table, err := c.store.LoadOverrides(pluginID)
	if err != nil {
		return ConnectionView{}, err
	}
	saved, err := c.store.LoadPluginSettingsExact(pluginID)
	if err != nil {
		return ConnectionView{}, err
	}
	refused, _ := c.slot(pluginID).refused.Load().(map[string]bool)
	held, stored := accepted(schema, refused), len(entries(table))
	table = without(table, func(conn, id string) bool { return !held(conn, id) }) // what the plugin holds
	view := ConnectionView{Settings: nil, Running: running, InSync: running && !c.slot(pluginID).unsynced.Load(), Withheld: stored - len(entries(table))}
	for _, id := range slices.Sorted(maps.Keys(schema)) {
		if setting := schema[id]; setting.Overridable() {
			view.Settings = append(view.Settings, ConnectionSetting{ID: id, Label: setting.Label, Type: setting.Type, Inherited: cmp.Or(saved[id], setting.Value, setting.Default), Value: table[connection][id]})
		}
	}
	return view, nil
}

// ResetOverrides empties a plugin's stored table, the one way out of an unreadable one, and the running plugin's with it.
func (c *controller) ResetOverrides(ctx context.Context, pluginID string) error {
	slot := c.slot(pluginID)
	if err := slot.lock.Acquire(ctx, 1); err != nil {
		return err
	}
	defer slot.lock.Release(1)
	client, schema, err := c.running(pluginID)
	committer, ok := client.(sdksettings.OverridesCommitter)
	live := err == nil && ok && declares(schema)
	slot.unsynced.Store(live) // until a running plugin holds the empty table; set before the table is replaced, so that no read sees it empty and in sync
	if _, err = c.store.ReplaceOverrides(pluginID, nil); err != nil {
		return err
	}
	if !live {
		return nil
	}
	return c.deliver(ctx, pluginID, committer, schema, nil, OverrideChange{Connection: "", Patch: nil, Clear: false})
}

// resendOverrides gives a plugin that has just hydrated its stored table, which a restart emptied; one that declares nothing overridable gets no call and is not out of sync.
// A send that fails (an error comes with an empty view, which is not in sync) loses nothing: the entries stay stored and go with the next change or start.
func (c *controller) resendOverrides(ctx context.Context, pluginID string, schema map[string]pkgsettings.Setting, logger logging.Logger) {
	if c.store == nil || !declares(schema) {
		c.slot(pluginID).unsynced.Store(false) // OnPluginStart marked the start as not in sync: with nothing to send, nothing is out of it
		return
	}
	if view, err := c.ChangeOverrides(ctx, pluginID, OverrideChange{Connection: "", Patch: nil, Clear: false}); !view.InSync {
		logger.Warnw(ctx, "connection settings are not in the plugin; they stay stored and go with the next change or start", "plugin", pluginID, "error", err)
	}
}

// deliver sends table as the plugin's whole table, less the entries it is not to be given (settings not overridable now, entries the plugin refuses that the change
// did not ask for), and stores what the plugin echoes with those: they are kept, never dropped. A refusal of what the change asked for is a *pkgsettings.ValidationError.
func (c *controller) deliver(ctx context.Context, pluginID string, committer sdksettings.OverridesCommitter, schema map[string]pkgsettings.Setting, table pkgsettings.Overrides, change OverrideChange) error {
	refused := map[string]bool{}
	held := accepted(schema, refused)
	for round := 0; ; round++ {
		send := without(table, func(connection, id string) bool { return !held(connection, id) })
		persist := func(echo pkgsettings.Overrides) error {
			if !slices.Equal(entries(echo), entries(send)) {
				return errors.New("the plugin's table does not hold the entries it was sent") // both keep the table they had
			}
			stored := without(table, func(string, string) bool { return false }) // every entry, the ones sent as the plugin normalized them
			for connection, values := range echo {
				maps.Copy(stored[connection], values)
			}
			c.slot(pluginID).unsynced.Store(true) // the plugin holds the old table until it acknowledges this one
			_, err := c.store.ReplaceOverrides(pluginID, stored)
			return err
		}
		result, err := committer.CommitOverrides(ctx, send, persist)
		if err == nil {
			if result.Uncertain { // the stream broke after the echo was stored: the plugin may not hold it, so send it once more
				result, err = committer.CommitOverrides(ctx, send, persist)
			}
			c.slot(pluginID).refused.Store(refused)
			c.slot(pluginID).unsynced.Store(!synced(result, err))
			return nil
		}
		named, refusal := refusalOf(err, change)
		if refusal != nil {
			return refusal
		}
		if len(named) == 0 {
			return err
		}
		if round == maxRefusalRounds {
			return errors.New("the plugin still refuses stored connection settings")
		}
		maps.Copy(refused, named)
	}
}

func synced(result pkgsettings.CommitResult, err error) bool {
	return err == nil && result.Applied && !result.Uncertain
}

// refusalOf reads a refused table: the fields it names, and an error for the ones the change asked for alone (what the plugin says of other entries is not the caller's).
func refusalOf(err error, change OverrideChange) (map[string]bool, error) {
	asked := map[string]string{pkgsettings.ConnectionField(change.Connection): ""}
	for id := range change.Patch {
		asked[pkgsettings.OverrideField(change.Connection, id)] = id
	}
	named, own := map[string]bool{}, []pkgsettings.FieldViolation{}
	for _, detail := range status.Convert(err).Details() {
		bad, _ := detail.(*errdetails.BadRequest)
		for _, violation := range bad.GetFieldViolations() {
			named[violation.GetField()] = true
			if id, ours := asked[violation.GetField()]; ours {
				own = append(own, pkgsettings.FieldViolation{Field: id, Description: violation.GetDescription()})
			}
		}
	}
	if len(own) == 0 {
		return named, nil
	}
	slices.SortFunc(own, func(a, b pkgsettings.FieldViolation) int { return cmp.Compare(a.Field, b.Field) })
	return named, &pkgsettings.ValidationError{Err: fmt.Errorf("connection settings refused: %v", own), Violations: own}
}

// accepted tells whether a plugin may be given, and holds, a stored entry: its setting is overridable now and the plugin did not refuse it or its connection.
func accepted(schema map[string]pkgsettings.Setting, refused map[string]bool) func(connection, setting string) bool {
	return func(connection, id string) bool {
		return schema[id].Overridable() && !refused[pkgsettings.OverrideField(connection, id)] && !refused[pkgsettings.ConnectionField(connection)]
	}
}

// without is a copy of table less the entries that drop accepts, and the connections left with none.
func without(table pkgsettings.Overrides, drop func(connection, setting string) bool) pkgsettings.Overrides {
	kept := pkgsettings.Overrides{}
	for connection, values := range table {
		own := maps.Clone(values)
		maps.DeleteFunc(own, func(id string, _ any) bool { return drop(connection, id) })
		if len(own) > 0 {
			kept[connection] = own
		}
	}
	return kept
}

// entries lists a table's entries, by connection and setting.
func entries(table pkgsettings.Overrides) []string {
	var list []string
	for connection, values := range table {
		for id := range values {
			list = append(list, connection+"\x00"+id) // a connection ID holds no control character
		}
	}
	slices.Sort(list)
	return list
}

// declares tells whether a plugin declares a setting that connections may override.
func declares(schema map[string]pkgsettings.Setting) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(schema)), pkgsettings.Setting.Overridable)
}

// running is a running plugin's client and the settings it declared when it hydrated; a plugin is not running while it starts, nor after it stops.
func (c *controller) running(pluginID string) (Provider, map[string]pkgsettings.Setting, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if client := c.clients[pluginID]; client != nil && c.hydrated[pluginID] {
		return client, c.schemaCache[pluginID], nil
	}
	return nil, nil, apperror.PluginNotFound(pluginID)
}

func (c *controller) slot(pluginID string) *overridesSlot {
	found, _ := c.slots.LoadOrStore(pluginID, &overridesSlot{lock: semaphore.NewWeighted(1), unsynced: atomic.Bool{}, refused: atomic.Value{}})
	slot, _ := found.(*overridesSlot)
	return slot
}
