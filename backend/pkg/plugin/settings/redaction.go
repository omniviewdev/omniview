package settings

import (
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// RedactSettingValues projects provider values for control/inspect output. A
// value is public only when its schema explicitly identifies it as nonsecret.
// Unknown or unavailable plugin schemas therefore fail closed. Provider-owned
// maps and values are not modified; the projection is for read-only encoding.
func RedactSettingValues(values map[string]any, schema map[string]pkgsettings.Setting) map[string]any {
	result := make(map[string]any, len(values))
	for id, value := range values {
		if settingIsSecret(schema, id) {
			result[id] = "[REDACTED]"
		} else {
			result[id] = value
		}
	}
	return result
}

// settingIsSecret reports whether the value stored under id is credential-class:
// its schema declares it Sensitive or a Password, or declares nothing for it.
// Unknown or unavailable plugin schemas fail closed.
func settingIsSecret(schema map[string]pkgsettings.Setting, id string) bool {
	setting, known := schema[id]
	return !known || setting.Sensitive || setting.Type == pkgsettings.Password
}

// ordinarySettingIDs lists the declared settings whose values are ordinary
// preferences: neither Sensitive nor a Password. It is what the host remembers
// of a plugin's schema once the plugin stops; every other stored value is
// credential-class (see settingIsSecret).
func ordinarySettingIDs(schema map[string]pkgsettings.Setting) []string {
	ids := make([]string, 0, len(schema))
	for id := range schema {
		if !settingIsSecret(schema, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// RedactSettingsSchema keeps schema metadata while excluding every value-bearing
// field of sensitive settings. Do not serialize an unredacted schema alongside
// RedactSettingValues: defaults and select options can also contain credentials.
func RedactSettingsSchema(schema map[string]pkgsettings.Setting) map[string]pkgsettings.Setting {
	return redactSettings(schema, func(id string) bool { return settingIsSecret(schema, id) })
}

// redactSettings is RedactSettingsSchema with the secret test supplied, so a page can be redacted against the
// settings of the whole plugin. Conditions compare to values, so any condition that names a secret setting is
// dropped from every setting; a secret setting also loses its placeholder, which may hold the value itself.
// Metadata owned by the provider is deep-copied, never aliased.
func redactSettings(schema map[string]pkgsettings.Setting, secret func(id string) bool) map[string]pkgsettings.Setting {
	result := pkgsettings.Category{Settings: schema}.Clone().Settings //nolint:exhaustruct // optional fields stay at their zero value
	if result == nil {
		result = make(map[string]pkgsettings.Setting)
	}
	for id, setting := range result {
		setting.VisibleWhen = settingsservice.WithoutSecretConditions(setting.VisibleWhen, secret)
		setting.EnabledWhen = settingsservice.WithoutSecretConditions(setting.EnabledWhen, secret)
		if setting.Sensitive || setting.Type == pkgsettings.Password {
			setting.Sensitive = true
			setting.Value = "[REDACTED]"
			setting.Default = "[REDACTED]"
			setting.Options = nil
			setting.FileSelection = nil
			setting.Placeholder = ""
		}
		result[id] = setting
	}
	return result
}

// redactGroups drops the group conditions that name a secret setting.
func redactGroups(groups []pkgsettings.Group, secret func(id string) bool) []pkgsettings.Group {
	if groups == nil {
		return nil
	}
	out := pkgsettings.Category{Groups: groups}.Clone().Groups //nolint:exhaustruct // optional fields stay at their zero value
	for i := range out {
		out[i].VisibleWhen = settingsservice.WithoutSecretConditions(out[i].VisibleWhen, secret)
	}
	return out
}
