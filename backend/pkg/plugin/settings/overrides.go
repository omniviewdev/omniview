package settings

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync/atomic"

	"golang.org/x/sync/semaphore"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdksettings "github.com/omniviewdev/plugin-sdk/pkg/v1/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// maxRefusalRounds bounds the sends of one delivery after the plugin names stored entries it refuses (it names at most 16 each time).
const maxRefusalRounds = 8

const maxFields, maxMessage = 16, 256 // what a page is told of a refusal: at most this many settings, each in at most this many characters

// OverrideChange is one connection's change: Patch sets a setting or, with nil, clears it; Clear drops every override of the connection instead.
type OverrideChange struct {
	Connection string
	Patch      map[string]any
	Clear      bool
	// Current, when supplied by a native operation, must be a nonblocking
	// lifetime check. A delayed picker cannot persist a retired selection.
	Current func() bool `json:"-"`
	// NativeOnly restricts a native connector to its class of setting.
	NativeOnly bool `json:"-"`
	// Selection and ExpectedSelectionRevision belong to the same native
	// commit as Patch. A nil selection disconnects.
	Selection                 *AuditSelection `json:"-"`
	ExpectedSelectionRevision string          `json:"-"`
}

// AuditSelection is the host's private approval for one connection.
type AuditSelection = settingsstore.AuditSelection

// ErrAuditSelectionChanged means the approval changed before a native commit.
var ErrAuditSelectionChanged = settingsstore.ErrAuditSelectionChanged

// ConnectionView is a connection's settings as stored, not as read from the plugin: a Value is in effect only while Running and InSync. InSync is true only once the plugin has
// acknowledged the stored table: not from a start until it is sent, nor from the store of a change until it is acknowledged, nor after a send that may not have arrived, until the
// next change or start. Withheld counts the stored entries, of any connection, that the plugin does not hold (not overridable now, or refused): kept until cleared or edited.
type ConnectionView struct {
	Settings        []settingsservice.ConnectionSetting
	Running, InSync bool
	Withheld        int
	Selection       AuditSelection `json:"-"`
}

type overridesSlot struct {
	lock     *semaphore.Weighted // held from the read of the stored table to the store of the plugin's echo
	unsynced atomic.Bool         // the plugin may not hold the stored table
	refused  atomic.Value        // the map[string]bool of the fields the plugin refused at the last delivery
}

// ChangeOverrides changes one connection's overrides of a running plugin: the stored table with the change applied is sent whole, and the plugin's echo stored.
// Nothing is stored when it refuses (*pkgsettings.ValidationError), is not running (apperror.PluginNotFound), holds no table (ErrOverridesUnsupported) or the table is unreadable.
func (c *controller) ChangeOverrides(ctx context.Context, pluginID string, change OverrideChange) (ConnectionView, error) {
	return c.changeOverrides(ctx, pluginID, change, nil)
}

func (c *controller) changeOverrides(ctx context.Context, pluginID string, change OverrideChange, public *publicOverridePatch) (ConnectionView, error) {
	slot := c.slot(pluginID)
	if err := slot.lock.Acquire(ctx, 1); err != nil {
		return ConnectionView{}, err
	}
	defer slot.lock.Release(1)
	if change.Current != nil && !change.Current() {
		return ConnectionView{}, context.Canceled
	}
	client, schema, err := c.running(pluginID) // after the lock: the plugin may have been reloaded while this change waited
	if err != nil {
		return ConnectionView{}, err
	}
	if err = change.checkNative(schema); err != nil {
		return ConnectionView{}, err
	}
	committer, ok := client.(sdksettings.OverridesCommitter)
	if !ok || !declares(schema) {
		return ConnectionView{}, sdksettings.ErrOverridesUnsupported
	}
	if public != nil && !change.Clear {
		change.Patch, err = public.validate(ctx, client, schema)
		if err != nil {
			return ConnectionView{}, err
		}
	}
	table, err := c.loadOverridesForChange(pluginID, change)
	if err != nil {
		return ConnectionView{}, err
	}
	if change.Clear {
		if public != nil {
			clearPublicOverrides(table, change.Connection, schema)
		} else {
			delete(table, change.Connection)
		}
	} else if table, err = settingsstore.ApplyOverridePatch(table, schema, change.Connection, change.Patch); err != nil {
		return ConnectionView{}, err
	}
	if err = c.deliver(ctx, pluginID, committer, schema, table, change); err != nil {
		return ConnectionView{}, err
	}
	return c.connectionSettings(pluginID, change.Connection, public != nil)
}

func (change OverrideChange) checkNative(schema map[string]pkgsettings.Setting) error {
	if !change.NativeOnly {
		return nil
	}
	if change.Clear {
		return settingsstore.ErrNotOverridable
	}
	for id := range change.Patch {
		setting := schema[id]
		if !setting.NativeManaged || !setting.Overridable() {
			return settingsstore.ErrNotOverridable
		}
	}
	return nil
}

func (c *controller) loadOverridesForChange(pluginID string, change OverrideChange) (pkgsettings.Overrides, error) {
	if !change.NativeOnly {
		return c.store.LoadOverrides(pluginID)
	}
	table, selected, err := c.store.LoadOverridesWithAuditSelection(pluginID, change.Connection)
	if err == nil && selected.Revision != change.ExpectedSelectionRevision {
		return nil, ErrAuditSelectionChanged
	}
	return table, err
}

// AuditSelection returns the private approval or the connection's off-state revision.
func (c *controller) AuditSelection(pluginID, connection string) (AuditSelection, error) {
	return c.store.AuditSelection(pluginID, connection)
}

// ConnectionSettings is the view of one connection of a plugin that has hydrated in this session, running or not; an error comes with no view.
func (c *controller) ConnectionSettings(pluginID, connection string) (ConnectionView, error) {
	return c.connectionSettings(pluginID, connection, false)
}

func (c *controller) connectionSettings(pluginID, connection string, public bool) (ConnectionView, error) {
	c.mu.RLock()
	// Keep the classification stable until the values have been read. A
	// replacement plugin may mark a once-public setting as native-managed.
	defer c.mu.RUnlock()
	schema, known := c.schemaCache[pluginID]
	_, running := c.clients[pluginID]
	if !known {
		return ConnectionView{}, apperror.PluginNotFound(pluginID)
	}
	var table pkgsettings.Overrides
	var selection AuditSelection
	var err error
	if public {
		table, err = c.store.LoadOverrides(pluginID)
	} else {
		table, selection, err = c.store.LoadOverridesWithAuditSelection(pluginID, connection)
	}
	if err != nil {
		return ConnectionView{}, err
	}
	saved, err := c.store.LoadPluginSettingsExact(pluginID)
	if err != nil {
		return ConnectionView{}, err
	}
	slot := c.slot(pluginID)
	refused, _ := slot.refused.Load().(map[string]bool)
	held := accepted(schema, refused)
	view := ConnectionView{
		Settings: nil, Running: running, InSync: running && !slot.unsynced.Load(),
		Selection: selection, Withheld: withheldOverrides(table, schema, held, public),
	}
	for _, id := range slices.Sorted(maps.Keys(schema)) {
		setting := schema[id]
		if !setting.Overridable() || (public && setting.NativeManaged) {
			continue
		}
		var value any
		if held(connection, id) {
			value = table[connection][id]
		}
		view.Settings = append(view.Settings, settingsservice.ConnectionSetting{ID: id, Label: setting.Label, Type: setting.Type, Inherited: cmp.Or(saved[id], setting.Value, setting.Default), Value: value})
	}
	return view, nil
}

func withheldOverrides(table pkgsettings.Overrides, schema map[string]pkgsettings.Setting, held func(connection, id string) bool, public bool) int {
	count := 0
	for conn, values := range table {
		for id := range values {
			if (!public || !schema[id].NativeManaged) && !held(conn, id) {
				count++
			}
		}
	}
	return count
}

// ResetOverrides empties a plugin's stored table, the one way out of an unreadable one, and the running plugin's with it. A plugin that has not run in this session and has nothing stored is not found, and nothing is written for it.
func (c *controller) ResetOverrides(ctx context.Context, pluginID string) error {
	return c.resetOverrides(ctx, pluginID, false)
}

func (c *controller) resetOverrides(ctx context.Context, pluginID string, public bool) error {
	slot := c.slot(pluginID)
	if err := slot.lock.Acquire(ctx, 1); err != nil {
		return err
	}
	defer slot.lock.Release(1)
	c.mu.RLock()
	schema, known := c.schemaCache[pluginID]
	committer, supported := c.clients[pluginID].(sdksettings.OverridesCommitter)
	hydrated := c.hydrated[pluginID]
	c.mu.RUnlock()
	if !known {
		// Without a schema a generic caller cannot tell which entries it owns.
		if public {
			return apperror.PluginNotFound(pluginID)
		}
		if table, err := c.store.LoadOverrides(pluginID); err == nil && len(table) == 0 {
			return apperror.PluginNotFound(pluginID)
		}
	}
	var table pkgsettings.Overrides
	if public && hasNativeSettings(schema) {
		var err error
		table, err = c.store.LoadOverrides(pluginID)
		if err != nil {
			return err
		}
		for conn := range table {
			clearPublicOverrides(table, conn, schema)
		}
	}
	live := hydrated && supported && declares(schema)
	c.markSync(pluginID, live) // the running plugin must acknowledge the replacement table
	var err error
	if public {
		_, err = c.store.ReplaceOverrides(pluginID, table)
	} else {
		err = c.store.ResetOverrides(pluginID)
	}
	if err != nil {
		return err
	}
	if !live {
		return nil
	}
	var change OverrideChange
	return c.deliver(ctx, pluginID, committer, schema, table, change)
}

// resendOverrides gives a plugin that has just hydrated its stored table, which a restart emptied; one that declares nothing overridable gets no call and is not out of sync.
// A send that fails (an error comes with an empty view, which is not in sync) loses nothing: the entries stay stored and go with the next change or start.
func (c *controller) resendOverrides(ctx context.Context, pluginID string, schema map[string]pkgsettings.Setting, logger logging.Logger) {
	if c.store == nil || !declares(schema) {
		c.markSync(pluginID, false) // OnPluginStart marked the start as not in sync: with nothing to send, nothing is out of it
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
	persisted := false
	for round := 0; ; round++ {
		send := without(table, func(connection, id string) bool { return !held(connection, id) })
		persist := func(echo pkgsettings.Overrides) error {
			if !persisted && change.Current != nil && !change.Current() {
				return context.Canceled
			}
			if !slices.Equal(entries(echo), entries(send)) {
				return errors.New("the plugin's table does not hold the entries it was sent") // both keep the table they had
			}
			stored := without(table, func(string, string) bool { return false }) // every entry, the ones sent as the plugin normalized them
			for connection, values := range echo {
				maps.Copy(stored[connection], values)
			}
			c.markSync(pluginID, true) // the plugin holds the old table until it acknowledges this one
			var err error
			if change.NativeOnly {
				_, err = c.store.ReplaceOverridesWithAuditSelection(pluginID, stored, change.Connection, change.ExpectedSelectionRevision, change.Selection)
			} else {
				_, err = c.store.ReplaceOverrides(pluginID, stored)
			}
			persisted = err == nil
			return err
		}
		result, err := committer.CommitOverrides(ctx, send, persist)
		if err == nil {
			// A native approval has one CAS and one revision. On an uncertain
			// ACK it stays durable, but out of sync until the table is replayed.
			if result.Uncertain && !change.NativeOnly {
				result, err = committer.CommitOverrides(ctx, send, persist)
			}
			c.slot(pluginID).refused.Store(refused)
			c.markSync(pluginID, !synced(result, err))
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

func (c *controller) ReadConnection(pluginID, connection string) settingsservice.ConnectionResult {
	return resultOf(c.connectionSettings(pluginID, connection, true))
}

func (c *controller) WriteConnection(ctx context.Context, pluginID, connection string, set map[string]any, unset []string, clearAll bool) settingsservice.ConnectionResult {
	change := OverrideChange{
		Connection: connection, Patch: nil, Clear: clearAll,
		Current: nil, NativeOnly: false, Selection: nil, ExpectedSelectionRevision: "",
	}
	return resultOf(c.changeOverrides(ctx, pluginID, change, &publicOverridePatch{set: set, unset: unset}))
}

type publicOverridePatch struct {
	set   map[string]any
	unset []string
}

// validate runs against the same schema and plugin as the transaction. Numbers
// arrive as digits because a page would otherwise round them before we see them.
func (p publicOverridePatch) validate(ctx context.Context, client Provider, schema map[string]pkgsettings.Setting) (map[string]any, error) {
	if err := p.authorize(schema); err != nil {
		return nil, err
	}
	patch := make(map[string]any, len(p.set)+len(p.unset))
	var bad []pkgsettings.FieldViolation
	for _, id := range slices.Sorted(maps.Keys(p.set)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		value := p.set[id]
		if text, ok := value.(string); ok && (schema[id].Type == pkgsettings.Integer || schema[id].Type == pkgsettings.Float) {
			if _, err := json.Marshal(json.Number(text)); text != "" && err == nil { // a text that is not a JSON number stays text, which the plugin refuses; json.Number("") would be 0
				value = json.Number(text)
			}
		}
		if check, err := client.ValidateSetting(id, value); err == nil && !check.Valid {
			bad = append(bad, pkgsettings.FieldViolation{Field: id, Description: check.Message})
		}
		patch[id] = value
	}
	if len(bad) > 0 {
		return nil, &pkgsettings.ValidationError{Err: errors.New("connection settings refused"), Violations: bad}
	}
	for _, id := range p.unset {
		patch[id] = nil
	}
	return patch, nil
}

func (p publicOverridePatch) authorize(schema map[string]pkgsettings.Setting) error {
	for id := range p.set {
		setting := schema[id]
		if !setting.Overridable() || setting.NativeManaged {
			return settingsstore.ErrNotOverridable
		}
	}
	for _, id := range p.unset {
		if schema[id].NativeManaged {
			return settingsstore.ErrNotOverridable
		}
	}
	return nil
}

func clearPublicOverrides(table pkgsettings.Overrides, connection string, schema map[string]pkgsettings.Setting) {
	values := table[connection]
	maps.DeleteFunc(values, func(id string, _ any) bool { return !schema[id].NativeManaged })
	if len(values) == 0 {
		delete(table, connection)
	}
}

func hasNativeSettings(schema map[string]pkgsettings.Setting) bool {
	for _, setting := range schema {
		if setting.NativeManaged {
			return true
		}
	}
	return false
}

func (c *controller) ResetConnections(ctx context.Context, pluginID string) settingsservice.ConnectionResult {
	var view ConnectionView
	return resultOf(view, c.resetOverrides(ctx, pluginID, true))
}

// digits is a number as the text a page reads exactly (its JSON.parse rounds 9007199254740993); a value that is no number, such as a text stored before its setting became one, is left as it is.
func digits(value any) any {
	if text, err := json.Marshal(value); err == nil && (text[0] == '-' || '0' <= text[0] && text[0] <= '9') {
		return string(text)
	}
	return value
}

// resultOf is a view, or why there is none, as the page is told: numbers as digits, a refusal as a word, and nothing of err, which may name a value.
func resultOf(view ConnectionView, err error) settingsservice.ConnectionResult {
	for i, setting := range view.Settings {
		if setting.Type == pkgsettings.Integer || setting.Type == pkgsettings.Float {
			view.Settings[i].Inherited, view.Settings[i].Value = digits(setting.Inherited), digits(setting.Value)
		}
	}
	result := settingsservice.ConnectionResult{Settings: view.Settings, Running: view.Running, InSync: view.InSync, Withheld: view.Withheld, Refusal: "", Fields: nil}
	var invalid *pkgsettings.ValidationError
	var app *apperror.AppError
	switch {
	case err == nil:
	case errors.As(err, &invalid):
		result.Refusal, result.Fields = "invalid", make(map[string]string, min(len(invalid.Violations), maxFields))
		for _, violation := range invalid.Violations[:min(len(invalid.Violations), maxFields)] {
			words := []rune(violation.Description)
			result.Fields[violation.Field] = string(words[:min(len(words), maxMessage)])
		}
	case errors.As(err, &app) && app.Type == apperror.TypePluginNotFound, status.Code(err) == codes.Unavailable:
		result.Refusal = "notRunning"
	case errors.Is(err, sdksettings.ErrOverridesUnsupported), errors.Is(err, settingsstore.ErrNotOverridable):
		result.Refusal = "unsupported"
	case errors.Is(err, settingsstore.ErrOverridesCorrupt):
		result.Refusal = "corrupt"
	default:
		result.Refusal = "failed"
	}
	return result
}

// OnConnectionSettingsChange sets who is told when a plugin's connection settings view may have moved: it started or stopped, or its sync state flipped.
func (c *controller) OnConnectionSettingsChange(told func(pluginID string)) { c.changed = told }

func (c *controller) notify(pluginID string) {
	if c.changed != nil {
		c.changed(pluginID)
	}
}

// markSync records whether the plugin may not hold the stored table, and tells the windows when that moves.
func (c *controller) markSync(pluginID string, unsynced bool) {
	if c.slot(pluginID).unsynced.Swap(unsynced) != unsynced {
		c.notify(pluginID)
	}
}
