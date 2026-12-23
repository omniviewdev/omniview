// Package hostactions are the changes of check settings as actions of the host: each is prepared, asked of a person in
// the consent window and only then written. Nothing else of the host writes what these write.
//
// An input names what is changed. Everything that is written of a finding is read from the live finding, never from the
// input, and the author is the host's to say. A change is checked again when the person has said yes: a connection that
// was removed meanwhile, or a finding that is gone, is written nothing of.
package hostactions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Host is what the actions ask about connections. [resource.CheckHost] implements it.
type Host interface {
	Connected(pluginID, connection string) bool
	Watched() []resource.CheckWatched
	Findings(pluginID, connection string, query checks.Query) checks.Snapshot
}

// Engine is what the actions ask of the checks engine.
type Engine interface {
	Checks() []checks.LoadedCheck
	Coverage(connection string) checks.Coverage
	Reenable(checkID, connection string)
}

// Config is what the actions stand on. Every member is required.
type Config struct {
	Store  *settings.Store
	Host   Host
	Engine Engine
	Clock  checks.Clock
}

const (
	maxNameBytes = 128
	// author is who a suppression says made it: the one person of the desktop, whom the consent window asked.
	author = "person"
	// maxShownBytes bounds a text of a plugin in what a person is shown.
	maxShownBytes = 512

	codeInvalid     = "INVALID_REQUEST"
	codeNotFound    = "NOT_FOUND"
	codeUnavailable = "UNAVAILABLE"
	codeLimit       = "RESOURCE_LIMIT"
)

func invalid() error { return actions.Refuse(codeInvalid, "The request is not valid.") }
func notConnected() error {
	return actions.Refuse(codeNotFound, "The connection is not connected.")
}
func noCheck() error { return actions.Refuse(codeNotFound, "The check is not loaded.") }

type prepare func(ctx context.Context, input []byte) (actions.HubCall, error)

// Prepare implements [actions.HubRun].
func (p prepare) Prepare(ctx context.Context, input []byte) (actions.HubCall, error) {
	return p(ctx, input)
}

// Entries are the actions, as the host's catalog registers them.
func Entries(config Config) ([]actions.HubEntry, error) {
	if config.Store == nil || config.Host == nil || config.Engine == nil || config.Clock == nil {
		return nil, errors.New("checks: the host actions need the settings, the host, the engine and a clock")
	}
	a := &runner{config: config}
	text, flag, object := property(sdkaction.SchemaString), property(sdkaction.SchemaBoolean), property(sdkaction.SchemaObject)
	const ofCheck = "check"
	return []actions.HubEntry{
		entry("suppress", "Suppress findings", a.suppress, []string{"scope"}, map[string]sdkaction.SchemaProperty{
			"finding": text, ofCheck: text, "scope": text, "dimension": text, "reason": text, "note": text, "expires": text,
		}),
		entry("unsuppress", "Remove a suppression", a.unsuppress, []string{"suppression"}, map[string]sdkaction.SchemaProperty{"suppression": text}),
		entry("set_enabled", "Turn checks on or off", a.setEnabled, []string{"enabled"}, map[string]sdkaction.SchemaProperty{"enabled": flag, ofCheck: text}),
		entry("set_params", "Change a check", a.setParams, []string{ofCheck}, map[string]sdkaction.SchemaProperty{ofCheck: text, "params": object, "severity": text}),
		entry("reenable", "Run a stopped check again", a.reenable, []string{ofCheck}, map[string]sdkaction.SchemaProperty{ofCheck: text}),
		entry("reset_settings", "Reset check settings", a.reset, nil, map[string]sdkaction.SchemaProperty{}),
	}, nil
}

// entry declares one action on the checks of a connection.
func entry(verb, label string, run prepare, required []string, properties map[string]sdkaction.SchemaProperty) actions.HubEntry {
	properties["plugin"] = property(sdkaction.SchemaString)
	properties["connection"] = property(sdkaction.SchemaString)
	//nolint:exhaustruct // What an action of the host lane does not declare is left out.
	descriptor := sdkaction.Descriptor{
		ID: ident.HostActionID{Area: "checks", Verb: verb, Major: 1}.String(), Label: label, Description: label + ".",
		Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectWrite,
		ParamsSchema: sdkaction.Schema{
			Properties: properties, Required: append([]string{"plugin", "connection"}, required...), AdditionalProperties: new(false),
		}.Ptr(),
		Presentation: &sdkaction.Presentation{Palette: new(false), Agent: new(false)},
	}
	return actions.HubEntry{Descriptor: descriptor, Run: run, NoConnection: false}
}

func property(of sdkaction.SchemaType) sdkaction.SchemaProperty {
	//nolint:exhaustruct // A member of an input declares its type alone.
	return sdkaction.SchemaProperty{Type: of}
}

type runner struct{ config Config }

// target is the connection an input names.
type target struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

func (t *target) check() error {
	if t.Plugin == "" || t.Connection == "" || len(t.Plugin) > maxNameBytes || len(t.Connection) > ident.MaxConnectionIDBytes {
		return invalid()
	}
	return nil
}

type input interface{ check() error }

// decode reads an input strictly: an unknown member is refused.
func decode(encoded []byte, out input) error {
	if err := transportjson.Decode(string(encoded), out); err != nil {
		return invalid()
	}
	return out.check()
}

// shown is a text of a plugin or of a page as a person is shown it: one line of it, bounded.
func shown(text string) string {
	if len(text) > maxShownBytes {
		text = strings.ToValidUTF8(text[:maxShownBytes], "")
	}
	return strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, text)
}

// call is what a person is asked about one change of a connection, and what a yes does. The write is made of the
// settings as they were when the change was prepared, so that nothing is written for a connection removed since.
func (a *runner) call(t target, subject, kind, title, message string, arguments any, write func(settings.Since) error) (actions.HubCall, error) {
	encoded, err := json.Marshal(arguments)
	if err != nil || len(encoded) > maxArgumentBytes {
		return actions.HubCall{}, actions.Refuse(codeLimit, "The change is too large to be shown.")
	}
	since := a.config.Store.Since(t.Plugin, t.Connection)
	return actions.HubCall{
		Plugin: t.Plugin, Connection: t.Connection, Subject: subject, Kind: kind, Title: title, Message: message, Arguments: encoded,
		Commit: func(context.Context) error {
			if !a.config.Host.Connected(t.Plugin, t.Connection) {
				return actions.ErrNothingWritten
			}
			return written(write(since))
		},
	}, nil
}

const maxArgumentBytes = 16 << 10

// written says that nothing was written when the store says so.
func written(err error) error {
	if errors.Is(err, settings.ErrRemoved) || errors.Is(err, settings.ErrInvalid) || errors.Is(err, settings.ErrDamaged) ||
		errors.Is(err, settings.ErrUnavailable) {
		return fmt.Errorf("%w: %w", actions.ErrNothingWritten, err)
	}
	return err
}

// loaded is the check of an id that the plugin ships.
func (a *runner) loaded(pluginID, id string) (checks.LoadedCheck, bool) {
	for _, one := range a.config.Engine.Checks() {
		if one.Owner == pluginID && one.Data.ID == id {
			return one, true
		}
	}
	var none checks.LoadedCheck
	return none, false
}

// finding is the live finding of an id on a connection that is served.
func (a *runner) finding(t target, id string) *checks.Finding {
	var query checks.Query
	query.ID = id
	if found := a.config.Host.Findings(t.Plugin, t.Connection, query); found.Len() != 0 {
		return found.At(0)
	}
	return nil
}

type suppressInput struct {
	target

	Finding   string                   `json:"finding"`
	Check     string                   `json:"check"`
	Scope     checks.SuppressionScope  `json:"scope"`
	Dimension string                   `json:"dimension"`
	Reason    checks.SuppressionReason `json:"reason"`
	Note      string                   `json:"note"`
	Expires   string                   `json:"expires"`
}

func (in *suppressInput) check() error {
	if err := in.target.check(); err != nil {
		return err
	}
	if len(in.Finding) > maxNameBytes || len(in.Check) > maxNameBytes || len(in.Dimension) > maxNameBytes ||
		len(in.Note) > settings.MaxNoteBytes || len(in.Expires) > len(time.RFC3339Nano) {
		return invalid()
	}
	if !utf8.ValidString(in.Note) || strings.ContainsFunc(in.Note, func(r rune) bool {
		return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
	}) {
		return actions.Refuse(codeInvalid, "A note holds text only, on one line.")
	}
	switch in.Reason {
	case "", checks.SuppressAcceptedRisk, checks.SuppressFalsePositive, checks.SuppressNotApplicable,
		checks.SuppressHandledElsewhere, checks.SuppressOther:
	default:
		return invalid()
	}
	// Each scope takes what names it and nothing else.
	var named bool
	switch in.Scope {
	case checks.SuppressByFinding, checks.SuppressBySubject:
		named = in.Finding != "" && in.Check == "" && in.Dimension == ""
	case checks.SuppressByCheckIn:
		named = in.Finding != "" && in.Check == "" && in.Dimension != ""
	case checks.SuppressByCheck:
		named = (in.Finding == "") != (in.Check == "") && in.Dimension == ""
	case checks.SuppressByConnection:
		named = in.Finding == "" && in.Check == "" && in.Dimension == ""
	}
	if !named {
		return invalid()
	}
	return nil
}

// suppressArguments is what the person is shown of a suppression.
type suppressArguments struct {
	Scope     checks.SuppressionScope  `json:"scope"`
	Check     string                   `json:"check,omitempty"`
	Title     string                   `json:"title,omitempty"`
	Finding   string                   `json:"finding,omitempty"`
	Dimension string                   `json:"dimension,omitempty"`
	Value     string                   `json:"value,omitempty"`
	Reason    checks.SuppressionReason `json:"reason,omitempty"`
	Note      string                   `json:"note,omitempty"`
	Expires   string                   `json:"expires,omitempty"`
}

// cover sets what a suppression covers from the live finding that the input names, and answers that finding.
func (a *runner) cover(in *suppressInput, one *checks.Suppression) (*checks.Finding, error) {
	if in.Finding == "" {
		if in.Scope == checks.SuppressByCheck {
			if _, ok := a.loaded(in.Plugin, in.Check); !ok {
				return nil, noCheck()
			}
			one.Check = in.Check
		}
		return nil, nil //nolint:nilnil // What names no finding has none.
	}
	f := a.finding(in.target, in.Finding)
	if f == nil {
		return nil, actions.Refuse(codeNotFound, "The finding was not found.")
	}
	switch in.Scope {
	case checks.SuppressByFinding:
		one.Finding = f.ID
	case checks.SuppressBySubject:
		one.Subject = f.Key
	case checks.SuppressByCheck:
		one.Check = f.Check
	case checks.SuppressByCheckIn:
		for _, entry := range f.Reference.Address.Scope {
			if entry.Dimension == in.Dimension {
				one.Check, one.Dimension, one.Value = f.Check, entry.Dimension, entry.Value
			}
		}
		if one.Dimension == "" {
			return nil, invalid()
		}
	case checks.SuppressByConnection:
	}
	return f, nil
}

func (a *runner) suppress(_ context.Context, encoded []byte) (actions.HubCall, error) {
	var in suppressInput
	var none actions.HubCall
	if err := decode(encoded, &in); err != nil {
		return none, err
	}
	if !a.config.Host.Connected(in.Plugin, in.Connection) {
		return none, notConnected()
	}
	now := a.config.Clock.Now()
	//nolint:exhaustruct // What the scope covers is set from the live finding.
	one := checks.Suppression{ID: uuid.NewString(), Scope: in.Scope, Reason: in.Reason}
	if in.Expires != "" {
		expires, err := time.Parse(time.RFC3339, in.Expires)
		if err != nil || !expires.After(now) {
			return none, actions.Refuse(codeInvalid, "An expiry is a time to come.")
		}
		one.Expires = expires.UTC()
	}
	f, err := a.cover(&in, &one)
	if err != nil {
		return none, err
	}
	hidden := 0
	var live checks.Query
	live.State = checks.StateOpen
	for open := range a.config.Host.Findings(in.Plugin, in.Connection, live).All() {
		if one.Covers(open) {
			hidden++
		}
	}
	noun := "findings"
	if hidden == 1 {
		noun = "finding"
	}
	arguments := suppressArguments{
		Scope: one.Scope, Check: shown(one.Check), Title: "", Finding: "", Dimension: shown(one.Dimension), Value: shown(one.Value),
		Reason: one.Reason, Note: in.Note, Expires: in.Expires,
	}
	if f != nil {
		arguments.Check, arguments.Finding = shown(f.Check), shown(f.Message)
	}
	if loaded, ok := a.loaded(in.Plugin, arguments.Check); ok {
		arguments.Title = shown(loaded.Data.Title)
	}
	stored := settings.Suppression{Suppression: one, Author: author, Note: in.Note, Created: now.UTC()}
	call, err := a.call(in.target, one.ID, "suppression", "Suppress findings?",
		fmt.Sprintf("What matches is hidden until the suppression ends. It hides %d open %s now.", hidden, noun),
		arguments, func(since settings.Since) error { return since.PutSuppression(stored) })
	if err != nil || f == nil {
		return call, err
	}
	commit := call.Commit
	call.Commit = func(ctx context.Context) error {
		// What the person approved is what is written: the finding it was read from has to hold still.
		if now := a.finding(in.target, f.ID); now == nil || now.Check != f.Check || now.Key != f.Key {
			return actions.ErrNothingWritten
		}
		return commit(ctx)
	}
	return call, nil
}

type unsuppressInput struct {
	target

	Suppression string `json:"suppression"`
}

func (in *unsuppressInput) check() error {
	if err := in.target.check(); err != nil {
		return err
	}
	if in.Suppression == "" || len(in.Suppression) > maxNameBytes {
		return invalid()
	}
	return nil
}

func (a *runner) unsuppress(_ context.Context, encoded []byte) (actions.HubCall, error) {
	var in unsuppressInput
	var none actions.HubCall
	if err := decode(encoded, &in); err != nil {
		return none, err
	}
	if !a.config.Host.Connected(in.Plugin, in.Connection) {
		return none, notConnected()
	}
	for _, held := range a.config.Store.For(in.Plugin, in.Connection).Suppressions {
		if held.ID != in.Suppression {
			continue
		}
		return a.call(in.target, held.ID, "suppression", "Remove this suppression?", "What it hid is shown again.",
			suppressArguments{
				Scope: held.Scope, Check: shown(held.Check), Title: "", Finding: "", Dimension: shown(held.Dimension),
				Value: shown(held.Value), Reason: held.Reason, Note: shown(held.Note), Expires: "",
			},
			func(since settings.Since) error { return since.RemoveSuppression(held.ID) })
	}
	return none, actions.Refuse(codeNotFound, "The suppression was not found.")
}

type checkInput struct {
	target

	Check string `json:"check"`
}

func (in *checkInput) check() error {
	if err := in.target.check(); err != nil {
		return err
	}
	if in.Check == "" || len(in.Check) > maxNameBytes {
		return invalid()
	}
	return nil
}

type enabledInput struct {
	target

	Check   string `json:"check"`
	Enabled *bool  `json:"enabled"`
}

func (in *enabledInput) check() error {
	if err := in.target.check(); err != nil {
		return err
	}
	if in.Enabled == nil || len(in.Check) > maxNameBytes {
		return invalid()
	}
	return nil
}

type changeArguments struct {
	Check    string                     `json:"check,omitempty"`
	Title    string                     `json:"title,omitempty"`
	Enabled  *bool                      `json:"enabled,omitempty"`
	Severity severity.Severity          `json:"severity,omitempty"`
	Params   map[string]json.RawMessage `json:"params,omitempty"`
}

func (a *runner) setEnabled(_ context.Context, encoded []byte) (actions.HubCall, error) {
	var in enabledInput
	var none actions.HubCall
	if err := decode(encoded, &in); err != nil {
		return none, err
	}
	if !a.config.Host.Connected(in.Plugin, in.Connection) {
		return none, notConnected()
	}
	enabled := *in.Enabled
	verb := "off"
	if enabled {
		verb = "on"
	}
	arguments := changeArguments{Check: "", Title: "", Enabled: in.Enabled, Severity: "", Params: nil}
	if in.Check == "" {
		return a.call(in.target, in.Connection, "checks of a connection", "Turn the checks of this connection "+verb+"?",
			"This is about every check on the connection.", arguments,
			func(since settings.Since) error { return since.SetOff(!enabled) })
	}
	loaded, ok := a.loaded(in.Plugin, in.Check)
	if !ok {
		return none, noCheck()
	}
	arguments.Check, arguments.Title = shown(in.Check), shown(loaded.Data.Title)
	return a.call(in.target, in.Check, "check", "Turn this check "+verb+"?", "This is about one check on the connection.", arguments,
		func(since settings.Since) error {
			choice := a.config.Store.For(in.Plugin, in.Connection).Checks[in.Check]
			choice.Enabled = &enabled
			return since.SetCheck(in.Check, choice)
		})
}

type paramsInput struct {
	target

	Check    string                     `json:"check"`
	Params   map[string]json.RawMessage `json:"params"`
	Severity severity.Severity          `json:"severity"`
}

func (in *paramsInput) check() error {
	if err := in.target.check(); err != nil {
		return err
	}
	if in.Check == "" || len(in.Check) > maxNameBytes || len(in.Params) > settings.MaxParams ||
		in.Severity != "" && !in.Severity.Valid() {
		return invalid()
	}
	for name, value := range in.Params {
		if name == "" || len(name) > maxNameBytes || len(value) > settings.MaxParamBytes {
			return invalid()
		}
	}
	return nil
}

func (a *runner) setParams(_ context.Context, encoded []byte) (actions.HubCall, error) {
	var in paramsInput
	var none actions.HubCall
	if err := decode(encoded, &in); err != nil {
		return none, err
	}
	if !a.config.Host.Connected(in.Plugin, in.Connection) {
		return none, notConnected()
	}
	loaded, ok := a.loaded(in.Plugin, in.Check)
	if !ok {
		return none, noCheck()
	}
	if !loaded.Accepts(in.Params) {
		return none, actions.Refuse(codeInvalid, "The check does not accept these values.")
	}
	arguments := changeArguments{Check: shown(in.Check), Title: shown(loaded.Data.Title), Enabled: nil, Severity: in.Severity, Params: in.Params}
	return a.call(in.target, in.Check, "check", "Change this check?",
		"The values and the severity replace what was set for the check on the connection.", arguments,
		func(since settings.Since) error {
			choice := a.config.Store.For(in.Plugin, in.Connection).Checks[in.Check]
			choice.Params, choice.Severity = in.Params, in.Severity
			return since.SetCheck(in.Check, choice)
		})
}

func (a *runner) reenable(_ context.Context, encoded []byte) (actions.HubCall, error) {
	var in checkInput
	var none actions.HubCall
	if err := decode(encoded, &in); err != nil {
		return none, err
	}
	id := a.engineID(in.target)
	if id == "" {
		return none, notConnected()
	}
	quarantined := false
	for _, held := range a.config.Engine.Coverage(id).Quarantines {
		quarantined = quarantined || held.Check == in.Check
	}
	if _, ok := a.loaded(in.Plugin, in.Check); !ok || !quarantined {
		return none, actions.Refuse(codeNotFound, "The check is not stopped on the connection.")
	}
	call, err := a.call(in.target, in.Check, "check", "Run this check again?",
		"The check was stopped because it took too much. It is run again on the connection.",
		changeArguments{Check: shown(in.Check), Title: "", Enabled: nil, Severity: "", Params: nil}, nil)
	call.Commit = func(context.Context) error {
		if a.engineID(in.target) != id {
			return actions.ErrNothingWritten
		}
		a.config.Engine.Reenable(in.Check, id)
		return nil
	}
	return call, err
}

// engineID is the id the engine knows a served connection by, or empty.
func (a *runner) engineID(t target) string {
	for _, one := range a.config.Host.Watched() {
		if one.PluginID == t.Plugin && one.Connection == t.Connection {
			return one.ID
		}
	}
	return ""
}

type resetInput struct{ target }

func (a *runner) reset(_ context.Context, encoded []byte) (actions.HubCall, error) {
	var in resetInput
	var none actions.HubCall
	if err := decode(encoded, &in); err != nil {
		return none, err
	}
	if !a.config.Host.Connected(in.Plugin, in.Connection) {
		return none, notConnected()
	}
	if !a.config.Store.Damaged(in.Plugin, in.Connection) {
		return none, actions.Refuse(codeUnavailable, "The settings of the connection can be read, so they are not reset.")
	}
	return a.call(in.target, in.Connection, "check settings of a connection", "Reset the check settings of this connection?",
		"The stored settings cannot be read. They are erased, and the checks run with their defaults.", struct{}{},
		func(since settings.Since) error {
			if !a.config.Store.Damaged(in.Plugin, in.Connection) {
				return settings.ErrInvalid
			}
			return since.Erase()
		})
}
