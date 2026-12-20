//nolint:exhaustruct,goconst,mnd // declaration tables: a row names only the fields it sets, and the page ids repeat as they are declared
package categories

import "github.com/omniviewdev/plugin-sdk/settings"

// row places one setting on its page: the group it sits in, and how its control is drawn. Rows are listed in the order
// the page shows them; a row's position is its Order. A row that names a setting the build does not declare is skipped,
// because the current shell declares fewer appearance settings than the next one.
type row struct {
	id          string
	group       string
	display     settings.DisplayHint
	editor      string
	unit        string
	min, max    *float64
	visibleWhen *settings.Condition
	enabledWhen *settings.Condition
	disabled    string
	advanced    bool
	deprecated  string
}

// arrange applies rows to fields in place and returns them. A condition that reads a setting the build does not declare is dropped.
func arrange(fields map[string]settings.Setting, rows ...row) map[string]settings.Setting {
	for i, r := range rows {
		s, ok := fields[r.id]
		if !ok {
			continue
		}
		s.Group = r.group
		s.Order = int32(i + 1)
		s.Display = r.display
		s.Editor = r.editor
		s.Unit = r.unit
		s.Min, s.Max = r.min, r.max
		s.VisibleWhen, s.EnabledWhen = nil, nil
		if declared(fields, r.visibleWhen) {
			s.VisibleWhen = r.visibleWhen
		}
		if declared(fields, r.enabledWhen) {
			s.EnabledWhen = r.enabledWhen
		}
		s.DisabledReason = r.disabled
		s.Advanced = r.advanced
		s.Deprecated = r.deprecated
		fields[r.id] = s
	}
	return fields
}

func equals(id string, value any) *settings.Condition {
	return &settings.Condition{Setting: id, Equals: value}
}

func truthy(id string) *settings.Condition { return &settings.Condition{Setting: id} }

func oneOf(id string, values ...any) *settings.Condition {
	return &settings.Condition{Setting: id, In: values}
}

func anyOf(conditions ...settings.Condition) *settings.Condition {
	return &settings.Condition{Any: conditions}
}

// Pages of the settings navigation, ascending. Children sort among their own siblings.
const (
	orderAppearance int32 = (iota + 1) * 10
	orderKeymap
	orderGeneral
	orderEditor
	orderTerminal
	orderGraphHistory
	orderExtensions
	orderTelemetry
	orderDeveloper
)

var appearanceGroups = []settings.Group{ //nolint:gochecknoglobals // static page declaration
	{ID: "theme", Label: "Theme", Order: 1},
	{ID: "layout-text", Label: "Layout & Text", Order: 2},
	{ID: "window-material", Label: "Window Material", Order: 3},
	{ID: "opacity", Label: "Opacity", Parent: "window-material", Order: 1},
	{ID: "accessibility", Label: "Accessibility", Order: 4},
}

//nolint:gochecknoglobals,exhaustruct // static page declaration
var appearanceRows = []row{
	{id: "themeMode", group: "theme", display: settings.DisplaySegmented},
	{id: settingTheme, group: "theme", editor: "host:theme-picker", visibleWhen: &settings.Condition{Setting: "themeMode", NotEquals: "system"}},
	{id: "themeDark", group: "theme", editor: "host:theme-picker", visibleWhen: equals("themeMode", "system")},
	{id: "themeLight", group: "theme", editor: "host:theme-picker", visibleWhen: equals("themeMode", "system")},
	{id: "density", group: "layout-text", display: settings.DisplaySegmented},
	{id: "textSize", group: "layout-text", display: settings.DisplaySegmented},
	{id: "tabLabels", group: "layout-text", display: settings.DisplaySegmented},
	{id: "windowMaterial", group: "window-material"},
	{id: "glassStyle", group: "window-material", display: settings.DisplaySegmented, visibleWhen: equals("windowMaterial", "glass")},
	{id: "chromeOpacity", group: "opacity", display: settings.DisplaySlider, unit: "%", min: new(0.0), max: new(100.0),
		enabledWhen: oneOf("windowMaterial", "translucent", "glass"), disabled: "Requires a translucent material."},
	{id: "contentOpacity", group: "opacity", display: settings.DisplaySlider, unit: "%", min: new(0.0), max: new(100.0),
		enabledWhen: oneOf("windowMaterial", "translucent", "glass"), disabled: "Requires a translucent material."},
	{id: "menuOpacity", group: "opacity", display: settings.DisplaySlider, unit: "%", min: new(0.0), max: new(100.0),
		enabledWhen: oneOf("windowMaterial", "translucent", "glass"), disabled: "Requires a translucent material."},
	{id: "sheetOpacity", group: "opacity", display: settings.DisplaySlider, unit: "%", min: new(0.0), max: new(100.0),
		enabledWhen: oneOf("windowMaterial", "translucent", "glass"), disabled: "Requires a translucent material."},
	{id: "motion", group: "accessibility"},
	{id: "reduceTransparency", group: "accessibility"},
}

var layoutRows = []row{{id: "document", editor: "host:layout"}} //nolint:gochecknoglobals // static page declaration

var keymapRows = []row{{id: "bindings", editor: "host:keymap"}} //nolint:gochecknoglobals // static page declaration

//nolint:gochecknoglobals,exhaustruct,mnd // static page declaration
var generalGroups = []settings.Group{
	{ID: "language-region", Label: "Language & Region", Order: 1},
	{ID: "startup", Label: "Startup", Order: 2},
	{ID: groupUpdates, Label: "Updates", Order: 3},
}

//nolint:gochecknoglobals,exhaustruct,mnd // static page declaration
var generalRows = []row{
	{id: "language", group: "language-region"},
	{id: settingRestoreSession, group: "startup"},
	{id: settingUpdateMode, group: groupUpdates, display: settings.DisplayRadio},
	{id: settingCheckInterval, group: groupUpdates, unit: "h", min: new(1.0), max: new(168.0),
		enabledWhen: &settings.Condition{Setting: settingUpdateMode, NotEquals: UpdateModeManual}, disabled: "Choose Automatic or Check only to check in the background."},
}

//nolint:gochecknoglobals,exhaustruct,mnd // static page declaration
var networkGroups = []settings.Group{
	{ID: groupProxy, Label: "HTTP Proxy", Order: 1},
	{ID: "certificates", Label: "Certificates", Order: 2},
}

//nolint:gochecknoglobals,exhaustruct // static page declaration
var networkRows = []row{
	{id: settingProxyMode, group: groupProxy, display: settings.DisplayRadio},
	{id: settingProxyURL, group: groupProxy, display: settings.DisplayMono, visibleWhen: equals(settingProxyMode, "manual")},
	{id: settingNoProxy, group: groupProxy, display: settings.DisplayMono, visibleWhen: equals(settingProxyMode, "manual")},
	{id: settingCAFiles, group: "certificates"},
}

//nolint:gochecknoglobals,exhaustruct // static page declaration
var notificationsRows = []row{{id: settingToastDuration, group: "toasts", unit: "s", min: new(float64(MinToastSeconds)), max: new(float64(MaxToastSeconds))}}

var editorGroups = []settings.Group{ //nolint:gochecknoglobals // static page declaration
	{ID: "appearance", Label: "Appearance", Order: 1},
	{ID: "font", Label: "Font", Order: 2},
	{ID: "code-editing", Label: "Code Editing", Order: 3},
	{ID: "gutter", Label: "Gutter", Order: 4},
	{ID: "minimap", Label: "Minimap", Order: 5},
}

var editorRows = []row{ //nolint:gochecknoglobals // static page declaration
	{id: settingTheme, group: "appearance"},
	{id: settingFontSize, group: "font", unit: "px"},
	{id: "fontWeight", group: "font"},
	{id: "lineHeight", group: "font"},
	{id: "formatOnPaste", group: "code-editing"},
	{id: "formatOnType", group: "code-editing"},
	{id: "lineNumbers", group: "gutter"},
	{id: "lineNumbersMinChars", group: "gutter"},
	{id: "folding", group: "gutter"},
	{id: "foldingHighlight", group: "gutter", enabledWhen: truthy("folding")},
	{id: "minimapEnabled", group: "minimap"},
	{id: "minimapSide", group: "minimap", display: settings.DisplaySegmented, enabledWhen: truthy("minimapEnabled")},
	{id: "minimapSize", group: "minimap", enabledWhen: truthy("minimapEnabled")},
	{id: "minimapScale", group: "minimap", enabledWhen: truthy("minimapEnabled")},
	{id: "minimapShowSlider", group: "minimap", display: settings.DisplaySegmented, enabledWhen: truthy("minimapEnabled")},
}

var terminalGroups = []settings.Group{ //nolint:gochecknoglobals // static page declaration
	{ID: "shell", Label: "Shell", Order: 1},
	{ID: "appearance", Label: "Appearance", Order: 2},
	{ID: "cursor", Label: "Cursor", Order: 3},
	{ID: "behavior", Label: "Behavior", Order: 4},
	{ID: "performance", Label: "Performance", Order: 5},
}

//nolint:gochecknoglobals,exhaustruct // static page declaration
var terminalRows = []row{
	{id: "defaultShell", group: "shell"},
	{id: settingRemoteShells, group: "shell"},
	{id: settingShellIntegration, group: "shell"},
	{id: "nativeApplication", group: "shell", editor: "host:native-terminal"},
	{id: settingTheme, group: "appearance"},
	{id: "fontFamily", group: "appearance", display: settings.DisplayMono},
	{id: settingFontSize, group: "appearance", unit: "px"},
	{id: settingLineHeight, group: "appearance"},
	{id: "cursorStyle", group: "cursor", display: settings.DisplaySegmented},
	{id: settingCursorBlinkNext, group: "cursor"},
	{id: "cursorBlink", group: "cursor", deprecated: "Superseded by Blinking cursor."},
	{id: "scrollback", group: "behavior"},
	{id: "copyOnSelect", group: "behavior"},
	{id: "multiLinePasteWarning", group: "behavior"},
	{id: "macOptionIsMeta", group: "behavior"},
	{id: "bell", group: "behavior"},
	{id: settingConfirmOnExit, group: "behavior"},
	{id: settingWordSeparators, group: "behavior", display: settings.DisplayMono},
	{id: "gpuAcceleration", group: "performance"},
}

var graphHistoryGroups = []settings.Group{ //nolint:gochecknoglobals // static page declaration
	{ID: "recording", Label: "Recording", Order: 1},
	{ID: "storage", Label: "Storage", Order: 2},
}

var graphHistoryRows = []row{ //nolint:gochecknoglobals // static page declaration
	{id: settingGraphHistoryEnabled, group: "recording"},
	{id: settingGraphHistoryRecord, editor: "host:recorded-connections"},
	{id: settingGraphHistoryExcluded, editor: "host:recorded-connections"},
	{id: settingGraphHistoryConnections, group: "recording", editor: "host:recorded-connections"},
	{id: settingGraphHistoryNoticed, editor: "host:recorded-connections"},
	{id: settingGraphHistoryPromptness, group: "recording", display: settings.DisplaySegmented},
	{id: settingGraphHistoryDepth, group: "recording"},
	{id: settingGraphHistoryRetention, group: "storage", unit: "days"},
	{id: settingGraphHistorySize, group: "storage", unit: "MiB"},
}

var extensionsGroups = []settings.Group{{ID: "extensions", Label: "Extensions", Order: 1}} //nolint:gochecknoglobals // static page declaration

var extensionsRows = []row{ //nolint:gochecknoglobals // static page declaration
	{id: settingExtensionsEnabled, group: "extensions"},
	{id: settingExtensionsDisabled, group: "extensions", editor: "host:extensions-disabled", enabledWhen: truthy(settingExtensionsEnabled)},
}

var resourceVisualsGroups = []settings.Group{ //nolint:gochecknoglobals // static page declaration
	{ID: "artwork", Label: "Artwork", Order: 1},
	{ID: "rules", Label: "Rules", Order: 2},
}

var resourceVisualsRows = []row{ //nolint:gochecknoglobals // static page declaration
	{id: "remoteArtwork", group: "artwork"},
	{id: "configuration", group: "rules", editor: "host:resource-visuals"},
}

var telemetryGroups = []settings.Group{ //nolint:gochecknoglobals // static page declaration
	{ID: "sharing", Label: "Data Sharing", Order: 1},
	{ID: "export", Label: "Export Endpoint", Order: 2, Collapsed: true},
}

var telemetryRows = []row{ //nolint:gochecknoglobals // static page declaration
	{id: telemetryLevel, group: "sharing"},
	{id: telemetryCrashAutoSend, group: "sharing", advanced: true,
		enabledWhen: oneOf(telemetryLevel, "crash", "error", "all"), disabled: "Share crash reports to send them automatically."},
	{id: telemetryProfiling, group: "sharing", advanced: true,
		enabledWhen: equals(telemetryLevel, "all"), disabled: "Share performance data to allow profiling."},
	{id: telemetryEndpoint, group: "export", advanced: true},
	{id: telemetryEndpointHeader, group: "export", advanced: true},
	{id: telemetryDeploymentTag, group: "export", advanced: true},
}

var developerGroups = []settings.Group{ //nolint:gochecknoglobals // static page declaration
	{ID: "general", Label: "General", Order: 1},
	{ID: "diagnostics", Label: "Diagnostics", Order: 2},
	{ID: "profiling", Label: "Profiling", Order: 3},
	{ID: "marketplace", Label: "Marketplace", Order: 4},
	{ID: "toolchain", Label: "Toolchain Paths", Order: 5},
}

var developerRows = []row{ //nolint:gochecknoglobals // static page declaration
	{id: "show_feature_channels", group: "general"},
	{id: "ui_inspection_enabled", group: "diagnostics"},
	{id: "pprof_enabled", group: "profiling"},
	{id: "plugin_pprof_enabled", group: "profiling"},
	{id: "pprof_port", group: "profiling", enabledWhen: anyOf(*truthy("pprof_enabled"), *truthy("plugin_pprof_enabled")),
		disabled: "Turn on host or plugin profiling to set a port."},
	{id: "registry_url", group: "marketplace"},
	{id: "registry_public_key", group: "marketplace", display: settings.DisplayMono, advanced: true},
	{id: "gopath", group: "toolchain"},
	{id: "pnpmpath", group: "toolchain"},
	{id: "nodepath", group: "toolchain"},
}

// declared reports whether every setting a condition reads is in fields.
func declared(fields map[string]settings.Setting, c *settings.Condition) bool {
	if c == nil {
		return false
	}
	if c.Setting != "" {
		_, ok := fields[c.Setting]
		return ok
	}
	for i := range c.All {
		if !declared(fields, &c.All[i]) {
			return false
		}
	}
	for i := range c.Any {
		if !declared(fields, &c.Any[i]) {
			return false
		}
	}
	return true
}
