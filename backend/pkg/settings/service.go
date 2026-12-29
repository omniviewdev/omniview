// Package settings owns durable host and plugin settings transactions.
package settings

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"

	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

const hostScopeKind = "host"
const pluginScopeKind = "plugin"

type Scope struct {
	Kind     string `json:"kind"`
	PluginID string `json:"pluginId,omitempty"`
}

// Change is the payload of the settings/changed event: whose settings changed and, for the host's, the ids of the
// categories the commit changed, so that a window asks again only for the categories it reads. It carries no value:
// setting values can contain credentials. A plugin's setting ids are its own, not a host category's: a change of a
// plugin's settings, or of a connection's, names no category.
type Change struct {
	Scope
	Categories []string `json:"categories,omitempty"`
}
type Snapshot struct {
	Scope      Scope             `json:"scope"`
	Categories pkgsettings.Store `json:"categories"`
	// Stored says, for every sensitive host setting, whether it holds a value now.
	// Keys are the ids a commit takes ("category.setting"). The value itself is
	// never carried; the plugin scope leaves the map empty.
	Stored map[string]bool `json:"stored,omitempty"`
}
type CommitResult struct {
	Snapshot  Snapshot `json:"snapshot"`
	Applied   bool     `json:"applied"`
	Uncertain bool     `json:"uncertain"`
	Message   string   `json:"message"`
}

// ConnectionSetting is a setting that each connection of a plugin may hold its own value of: Inherited is what a connection without one uses, Value its own (nil when none). A number is a json.Number until ConnectionResult says it.
type ConnectionSetting struct {
	ID        string                  `json:"id"`
	Label     string                  `json:"label"`
	Type      pkgsettings.SettingType `json:"type"`
	Inherited any                     `json:"inherited"`
	Value     any                     `json:"value,omitempty"`
}

// ConnectionResult answers a read or a write of one connection's settings: what is stored (a Value is in effect only while Running and InSync; Withheld counts the stored values the plugin does not use),
// or Refusal: invalid (Fields has the plugin's own words for each value), notRunning, unsupported, corrupt or failed. An integer or a float is its digits, a string: a page's JSON.parse rounds 9007199254740993. A reset of every connection's settings answers Refusal alone.
type ConnectionResult struct {
	Settings []ConnectionSetting `json:"settings"`
	Running  bool                `json:"running"`
	InSync   bool                `json:"inSync"`
	Withheld int                 `json:"withheld"`
	Refusal  string              `json:"refusal,omitempty"`
	Fields   map[string]string   `json:"fields,omitempty"`
}

// CommitError distinguishes invalid proposals from storage or transport failures.
// Error text is safe for public transports; trusted callers may unwrap the cause.
type CommitError struct {
	Validation bool
	cause      error
}

func (e *CommitError) Error() string {
	return "Settings could not be saved. Check the values and try again."
}
func (e *CommitError) Unwrap() error { return e.cause }

type Migration func(map[string]any) (map[string]any, bool)

// Guard checks a proposed host setting value against the one in effect. It runs
// under the host commit lock, before the durable write, so a guard can refuse a
// stale editor (codes.Aborted) or a value only valid relative to the current one.
type Guard func(current, proposed any) error
type Options struct {
	Store      *settingsstore.Store
	Categories []pkgsettings.Category
	Migrations map[string]Migration
	// Guards are keyed by commit id ("category.setting").
	Guards map[string]Guard
	Logger *zap.SugaredLogger
}
type Diagnostic struct {
	CategoryID string
	SettingID  string
	Message    string
}
type Plugins interface {
	// Snapshot returns the plugin's pages in declared order; the first is its root page, "plugin".
	Snapshot(string) ([]pkgsettings.Category, error)
	ValidateSetting(string, string, any) (pkgsettings.ValidationResult, error)
	CommitSettings(context.Context, string, map[string]any, pkgsettings.PersistFunc) (pkgsettings.CommitResult, error)
	ReadConnection(pluginID, connection string) ConnectionResult
	WriteConnection(ctx context.Context, pluginID, connection string, set map[string]any, unset []string, clearAll bool) ConnectionResult
	ResetConnections(ctx context.Context, pluginID string) ConnectionResult
}

type Service struct {
	provider    pkgsettings.Provider
	store       *settingsstore.Store
	metadata    map[string]pkgsettings.Category
	baseline    map[string]any
	diagnostics []Diagnostic
	rejected    []string
	// replaced are the rejected settings that were saved since.
	replaced map[string]bool
	mu       sync.RWMutex
	// hostCommitMu preserves durable publication and live-effect order together.
	// Apply and change handlers may read settings, but must not commit recursively.
	hostCommitMu sync.Mutex
	plugins      Plugins
	apply        func(string, map[string]any) error
	changed      func(Change)
	appearance   *appearanceProjection
	guards       map[string]Guard
}

func prepareCategories(sourceCategories []pkgsettings.Category) ([]pkgsettings.Category, error) {
	categories := make([]pkgsettings.Category, 0, len(sourceCategories))
	seen := make(map[string]bool)
	for _, cat := range sourceCategories {
		if cat.ID == "" || strings.Contains(cat.ID, ".") || seen[cat.ID] {
			return nil, fmt.Errorf("invalid or duplicate core settings category %q", cat.ID)
		}
		seen[cat.ID] = true
		source := cat.Settings
		cat.Settings = make(map[string]pkgsettings.Setting, len(source))
		for id, setting := range source {
			if id == "" || strings.Contains(id, ".") || setting.ID != id || setting.Default == nil {
				return nil, fmt.Errorf("invalid core setting definition %q", cat.ID+"."+id)
			}
			setting.Value = pkgsettings.CloneValue(setting.Default)
			if err := setting.SetValue(pkgsettings.CloneValue(setting.Default)); err != nil {
				return nil, fmt.Errorf("invalid default for setting %q", cat.ID+"."+id)
			}
			setting.Default = pkgsettings.CloneValue(setting.Value)
			setting.Value = pkgsettings.CloneValue(setting.Value)
			cat.Settings[id] = setting
		}
		categories = append(categories, cat)
	}
	return categories, nil
}

func Initialize(opts Options) (*Service, error) {
	categories, err := prepareCategories(opts.Categories)
	if err != nil {
		return nil, err
	}
	var service Service
	s := &service
	s.provider = pkgsettings.NewProvider(pkgsettings.ProviderOpts{
		Logger: opts.Logger, PluginSettings: categories, PluginID: "",
	})
	s.guards = opts.Guards
	s.store = opts.Store
	s.metadata = make(map[string]pkgsettings.Category)
	s.baseline = make(map[string]any)
	s.replaced = make(map[string]bool)
	if opts.Store == nil {
		s.diagnostics = append(s.diagnostics, Diagnostic{
			CategoryID: "", SettingID: "",
			Message: "Settings persistence is unavailable; using validated defaults. Changes cannot be saved.",
		})
	}
	for _, cat := range categories {
		s.metadata[cat.ID] = cat
		if opts.Store != nil {
			s.hydrate(cat, opts.Migrations[cat.ID])
		}
	}
	for catID, cat := range s.provider.ListSettings() {
		for id, setting := range cat.Settings {
			if setting.RequiresRestart {
				s.baseline[catID+"."+id] = pkgsettings.CloneValue(setting.Value)
			}
		}
	}
	sort.Strings(s.rejected)
	return s, nil
}

func (s *Service) hydrate(cat pkgsettings.Category, migrate Migration) {
	values, err := s.store.LoadCategory(cat.ID)
	if err != nil {
		s.diagnostics = append(s.diagnostics, Diagnostic{
			CategoryID: cat.ID, SettingID: "",
			Message: "Could not read persisted settings; using validated defaults.",
		})
		for id := range cat.Settings {
			s.rejected = append(s.rejected, cat.ID+"."+id)
		}
		return
	}
	if migrate != nil {
		var changed bool
		values, changed = migrate(values)
		if changed {
			if saveErr := s.store.SaveCategory(cat.ID, values); saveErr != nil {
				s.diagnostics = append(s.diagnostics, Diagnostic{
					CategoryID: cat.ID, SettingID: "",
					Message: "Could not persist migrated settings; this migration will be retried at next startup.",
				})
			}
		}
	}
	keys := make([]string, 0, len(values))
	for id := range values {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	for _, id := range keys {
		if _, ok := cat.Settings[id]; !ok {
			s.diagnostics = append(s.diagnostics, Diagnostic{
				CategoryID: cat.ID, SettingID: id, Message: "Ignoring an unknown persisted setting.",
			})
			continue
		}
		_, commitErr := s.provider.CommitSettings(
			context.Background(), map[string]any{cat.ID + "." + id: values[id]}, nil,
		)
		if commitErr != nil {
			s.rejected = append(s.rejected, cat.ID+"."+id)
			s.diagnostics = append(s.diagnostics, Diagnostic{
				CategoryID: cat.ID, SettingID: id,
				Message: "Rejected an invalid persisted setting; using its validated default.",
			})
		}
	}
}

func (s *Service) Provider() pkgsettings.Provider { return s.provider }
func (s *Service) CategoryValues(id string) map[string]any {
	values, _ := s.provider.GetCategoryValues(id)
	return values
}
func (s *Service) Diagnostics() []Diagnostic    { return append([]Diagnostic(nil), s.diagnostics...) }
func (s *Service) RejectedSettingIDs() []string { return append([]string(nil), s.rejected...) }

// Unread reports whether the saved value of one of the settings could not be read and still stands: its default is in effect, and is not what the person has.
func (s *Service) Unread(ids ...string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.store == nil || slices.ContainsFunc(ids, func(id string) bool { return slices.Contains(s.rejected, id) && !s.replaced[id] })
}
func (s *Service) AttachPlugins(p Plugins) { s.mu.Lock(); s.plugins = p; s.mu.Unlock() }
func (s *Service) SetApplyHandler(fn func(string, map[string]any) error) {
	s.mu.Lock()
	s.apply = fn
	s.mu.Unlock()
}
func (s *Service) SetChangeHandler(fn func(Change)) { s.mu.Lock(); s.changed = fn; s.mu.Unlock() }

// ConnectionChanged tells every window that a plugin's connection settings may have changed.
func (s *Service) ConnectionChanged(pluginID string) {
	s.mu.RLock()
	changed := s.changed
	s.mu.RUnlock()
	if changed != nil {
		changed(Change{Scope: Scope{Kind: "connection", PluginID: pluginID}, Categories: nil})
	}
}

// connection is a call of the plugin side for a page, `failed` before one is attached; a call that changes settings is told to every window after it, a refusal too.
func (s *Service) connection(pluginID string, changes bool, call func(Plugins) ConnectionResult) ConnectionResult {
	s.mu.RLock()
	plugins := s.plugins
	s.mu.RUnlock()
	if plugins == nil {
		return ConnectionResult{Settings: nil, Running: false, InSync: false, Withheld: 0, Refusal: "failed", Fields: nil}
	}
	if changes {
		defer s.ConnectionChanged(pluginID)
	}
	return call(plugins)
}
func validScope(scope Scope) error {
	if scope.Kind == hostScopeKind && scope.PluginID == "" || scope.Kind == pluginScopeKind && scope.PluginID != "" {
		return nil
	}
	return errors.New("invalid settings scope")
}
func (s *Service) GetSnapshot(scope Scope) (Snapshot, error) {
	result := Snapshot{Scope: scope, Categories: make(pkgsettings.Store)}
	if err := validScope(scope); err != nil {
		return result, err
	}
	if scope.Kind == pluginScopeKind {
		s.mu.RLock()
		p := s.plugins
		s.mu.RUnlock()
		if p == nil {
			return result, errors.New("plugin settings unavailable")
		}
		pages, err := p.Snapshot(scope.PluginID)
		if err != nil {
			return result, err
		}
		for _, page := range pages {
			result.Categories[page.ID] = page
		}
		return result, nil
	}
	for catID, cat := range s.provider.ListSettings() {
		meta := s.metadata[catID]
		cat.Label = meta.Label
		cat.Description = meta.Description
		cat.Icon = meta.Icon
		cat.Parent = meta.Parent
		cat.Order = meta.Order
		cat.Keywords = slices.Clone(meta.Keywords)
		cat.Groups = cloneGroups(meta.Groups)
		cat.Page = meta.Page
		cat.PageOnly = meta.PageOnly
		secret := func(id string) bool {
			setting, known := cat.Settings[id]
			return !known || setting.Sensitive || setting.Type == pkgsettings.Password
		}
		for i := range cat.Groups {
			cat.Groups[i].VisibleWhen = WithoutSecretConditions(cat.Groups[i].VisibleWhen, secret)
		}
		for id, setting := range cat.Settings {
			setting.VisibleWhen = WithoutSecretConditions(setting.VisibleWhen, secret)
			setting.EnabledWhen = WithoutSecretConditions(setting.EnabledWhen, secret)
			baseline, ok := s.baseline[catID+"."+id]
			setting.PendingRestart = ok && !reflect.DeepEqual(baseline, setting.Value)
			if setting.Sensitive || setting.Type == pkgsettings.Password {
				if result.Stored == nil {
					result.Stored = make(map[string]bool)
				}
				result.Stored[catID+"."+id] = holdsValue(setting)
				setting.Sensitive = true
				setting.Value = nil
				setting.Default = nil
				setting.Options = nil
				setting.FileSelection = nil
				setting.Placeholder = ""
			}
			cat.Settings[id] = setting
		}
		result.Categories[catID] = cat
	}
	return result, nil
}
func (s *Service) Validate(scope Scope, id string, value any) (pkgsettings.ValidationResult, error) {
	if err := validScope(scope); err != nil {
		return pkgsettings.ValidationResult{}, err
	}
	if scope.Kind == pluginScopeKind {
		s.mu.RLock()
		p := s.plugins
		s.mu.RUnlock()
		if p == nil {
			return pkgsettings.ValidationResult{}, errors.New("plugin settings unavailable")
		}
		return p.ValidateSetting(scope.PluginID, id, value)
	}
	setting, err := s.provider.GetSetting(id)
	if err != nil {
		return pkgsettings.ValidationResult{}, err
	}
	return setting.Validation(value), nil
}
func (s *Service) Commit(scope Scope, values map[string]any) (CommitResult, error) {
	var result CommitResult
	if err := validScope(scope); err != nil {
		return result, err
	}
	if s.store == nil {
		return result, settingsstore.ErrUnavailable
	}
	if scope.Kind == hostScopeKind {
		s.hostCommitMu.Lock()
		defer s.hostCommitMu.Unlock()
		if err := s.guard(values); err != nil {
			return result, err
		}
	}
	s.mu.RLock()
	p, apply, changed := s.plugins, s.apply, s.changed
	s.mu.RUnlock()
	categories := commitCategories(scope, values)
	var committed pkgsettings.CommitResult
	var err error
	if scope.Kind == pluginScopeKind {
		if p == nil {
			return result, errors.New("plugin settings unavailable")
		}
		committed, err = p.CommitSettings(
			context.Background(), scope.PluginID, values,
			func(normalized map[string]any) error {
				return s.store.PatchPluginSettings(scope.PluginID, normalized)
			},
		)
	} else {
		committed, err = s.provider.CommitSettings(context.Background(), values, s.store.PatchSettings)
	}
	if err != nil {
		var validation *pkgsettings.ValidationError
		return result, &CommitError{
			Validation: errors.As(err, &validation) || status.Code(err) == codes.InvalidArgument,
			cause:      err,
		}
	}
	result.Applied = committed.Applied
	result.Uncertain = committed.Uncertain
	if scope.Kind == hostScopeKind && committed.Committed {
		s.mu.Lock()
		for id := range values {
			s.replaced[id] = true
		}
		s.mu.Unlock()
	}
	if scope.Kind == hostScopeKind && committed.Committed && apply != nil {
		if !s.applyHostChanges(categories, apply) {
			result.Applied = false
		}
	}
	if !result.Applied {
		result.Message = "Settings were saved but could not be applied. Restart Omniview to load the saved configuration."
	}
	result.Snapshot, err = s.GetSnapshot(scope)
	if err != nil {
		result.Snapshot = Snapshot{Scope: scope, Categories: make(pkgsettings.Store)}
		result.Message = "Settings were saved, but the current settings view is unavailable."
	}
	if changed != nil {
		changed(Change{Scope: scope, Categories: categories})
	}
	return result, nil
}

// commitCategories lists the categories a host commit wrote to, each once and sorted: the part of each id before its first
// dot. A plugin's setting ids are its own, so a plugin's commit lists none.
func commitCategories(scope Scope, values map[string]any) []string {
	if scope.Kind != hostScopeKind {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	for id := range values {
		category, _, _ := strings.Cut(id, ".")
		seen[category] = struct{}{}
	}
	categories := make([]string, 0, len(seen))
	for category := range seen {
		categories = append(categories, category)
	}
	sort.Strings(categories)
	return categories
}

// refusal is why a commit of the host's settings would be refused as it stands, or nil: a setting that is not one, a
// value it does not take, or what a guard says. It writes nothing.
func (s *Service) refusal(values map[string]any) error {
	for id, value := range values {
		setting, err := s.provider.GetSetting(id)
		if err != nil {
			return &CommitError{Validation: true, cause: err}
		}
		if result := setting.Validation(value); !result.Valid {
			return &CommitError{Validation: true, cause: errors.New(result.Message)}
		}
	}
	s.hostCommitMu.Lock()
	defer s.hostCommitMu.Unlock()
	return s.guard(values)
}

// guard runs the guard of every proposed host setting that has one, in commit id order.
func (s *Service) guard(values map[string]any) error {
	ids := make([]string, 0, len(values))
	for id := range values {
		if s.guards[id] != nil {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		setting, err := s.provider.GetSetting(id)
		if err != nil {
			return err
		}
		if err = s.guards[id](setting.Value, values[id]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) applyHostChanges(categories []string, apply func(string, map[string]any) error) bool {
	applied := true
	for _, cat := range categories {
		if applyErr := apply(cat, s.CategoryValues(cat)); applyErr != nil {
			applied = false
		}
	}
	return applied
}

// holdsValue reports whether the setting's value in effect is a value: nil, an
// empty string, and an empty slice or map are none; anything else, including a
// non-empty default, is a value. It is read before the snapshot blanks the
// setting and is the only function of the value the snapshot carries.
func holdsValue(setting pkgsettings.Setting) bool {
	value := setting.Value
	if value == nil {
		value = setting.Default
	}
	if value == nil {
		return false
	}
	if v := reflect.ValueOf(value); v.Kind() == reflect.String || v.Kind() == reflect.Slice || v.Kind() == reflect.Map {
		return v.Len() > 0
	}
	return true
}

func cloneGroups(groups []pkgsettings.Group) []pkgsettings.Group {
	if groups == nil {
		return nil
	}
	return pkgsettings.Category{Groups: groups}.Clone().Groups
}
