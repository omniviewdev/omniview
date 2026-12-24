//go:build devcontrol

package devcontrol

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

const settingNotFoundExit = 3
const hostSettingsScope = "host"

type settingsAdapter struct{ service *settingsservice.Service }

func NewSettingsAdapter(service *settingsservice.Service) Settings {
	return &settingsAdapter{service: service}
}

func settingsScope(p SettingsParams) settingsservice.Scope {
	return settingsservice.Scope{Kind: p.Scope, PluginID: p.PluginID}
}

func (a *settingsAdapter) Schema(p SettingsParams) (map[string]pkgsettings.Setting, error) {
	if a.service == nil {
		return nil, invalidParams()
	}
	snapshot, err := a.service.GetSnapshot(settingsScope(p))
	if err != nil {
		return nil, err
	}
	result := make(map[string]pkgsettings.Setting)
	for categoryID, category := range snapshot.Categories {
		for id, setting := range category.Settings {
			if p.Scope == hostSettingsScope {
				id = categoryID + "." + id
			}
			result[id] = setting
		}
	}
	return result, nil
}

func (a *settingsAdapter) Get(p SettingsParams) (any, error) {
	schema, err := a.Schema(p)
	if err != nil {
		return nil, err
	}
	if p.ID != "" {
		setting, ok := schema[p.ID]
		if !ok {
			return nil, new(rejectedSettings).add(p.ID)
		}
		return setting.Value, nil
	}
	result := make(map[string]any, len(schema))
	for id, setting := range schema {
		result[id] = setting.Value
	}
	return result, nil
}

func (a *settingsAdapter) Set(p SettingsParams) (settingsservice.CommitResult, error) {
	if p.ID == "" || len(p.Value) == 0 || p.Values != nil {
		return settingsservice.CommitResult{}, invalidParams()
	}
	return a.write(p, map[string]json.RawMessage{p.ID: p.Value})
}

func (a *settingsAdapter) Bulk(p SettingsParams) (settingsservice.CommitResult, error) {
	if p.ID != "" || len(p.Value) != 0 || len(p.Values) == 0 {
		return settingsservice.CommitResult{}, invalidParams()
	}
	return a.write(p, p.Values)
}

func (a *settingsAdapter) write(
	p SettingsParams, raw map[string]json.RawMessage,
) (settingsservice.CommitResult, error) {
	schema, err := a.Schema(p)
	if err != nil {
		return settingsservice.CommitResult{}, err
	}
	var rejected rejectedSettings
	for id := range raw {
		if _, ok := schema[id]; !ok {
			rejected.add(id)
		}
	}
	if rejected.count != 0 {
		return settingsservice.CommitResult{}, &rejected
	}
	values := make(map[string]any, len(raw))
	for id, data := range raw {
		var value any
		if decodeErr := json.Unmarshal(data, &value); decodeErr != nil {
			return settingsservice.CommitResult{}, invalidParams()
		}
		values[id] = value
	}
	return a.service.Commit(settingsScope(p), values)
}

// Keep only the first few public identifiers in lexical order. Never retain
// malformed keys or user values, even in the operation's private diagnostic.
type rejectedSettings struct {
	count int
	ids   []string
}

var publicIdentifier = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)*$`)

func (r *rejectedSettings) add(id string) *rejectedSettings {
	const limit = 12
	r.count++
	if len(id) <= 64 && publicIdentifier.MatchString(id) {
		i, _ := slices.BinarySearch(r.ids, id)
		if i < limit {
			if len(r.ids) == limit {
				r.ids = r.ids[:limit-1]
			}
			r.ids = slices.Insert(r.ids, i, id)
		}
	}
	return r
}

func (r *rejectedSettings) Error() string {
	message := fmt.Sprintf("unregistered settings: %d", r.count)
	if len(r.ids) != 0 {
		message += " (" + strings.Join(r.ids, ", ") + ")"
	}
	return message + "; check settings schema for this scope"
}
