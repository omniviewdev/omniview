package categories

import "github.com/omniviewdev/plugin-sdk/settings"

// row places one setting on its page: the group it sits in, and how its control is drawn. Rows are listed in the order
// the page shows them; a row's position is its Order. A row that names a setting that is not declared is skipped.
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

// newRow starts a row with every other field at its zero value; the methods below set the ones a row uses.
func newRow(id, group string) row {
	return row{
		id:          id,
		group:       group,
		display:     "",
		editor:      "",
		unit:        "",
		min:         nil,
		max:         nil,
		visibleWhen: nil,
		enabledWhen: nil,
		disabled:    "",
		advanced:    false,
		deprecated:  "",
	}
}

func (r row) asDisplay(hint settings.DisplayHint) row { r.display = hint; return r }

func (r row) withEditor(editor string) row { r.editor = editor; return r }

func (r row) withUnit(unit string) row { r.unit = unit; return r }

func (r row) withRange(lo, hi float64) row { r.min, r.max = &lo, &hi; return r }

func (r row) visibleIf(c *settings.Condition) row { r.visibleWhen = c; return r }

func (r row) enabledIf(c *settings.Condition) row { r.enabledWhen = c; return r }

func (r row) disabledBecause(reason string) row { r.disabled = reason; return r }

func (r row) asAdvanced() row { r.advanced = true; return r }

func (r row) deprecatedBy(note string) row { r.deprecated = note; return r }

// numbered sets each group's Order to its place among the groups that share its parent, from 1.
func numbered(groups []settings.Group) []settings.Group {
	next := make(map[string]int32, len(groups))
	for i := range groups {
		next[groups[i].Parent]++
		groups[i].Order = next[groups[i].Parent]
	}
	return groups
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
	// The Agent access page stands between Extensions and Privacy, without moving either.
	orderAgentAccess = orderExtensions + 5
)

// Values the page declarations share.
const (
	choiceSystem    = "system"
	labelAppearance = "Appearance"
	maxPercent      = 100.0
)

// Sub-pages of the appearance page: layout, then resource visuals.
const (
	pageAppearance       = "appearance"
	orderLayout    int32 = 10
	orderVisuals   int32 = 20
)

// Ids of the groups, settings and editors the pages place; each repeats across the pages.
const (
	editorRecordedConnections    = "host:recorded-connections"
	editorThemePicker            = "host:theme-picker"
	groupAccessibility           = "accessibility"
	groupAppearance              = "appearance"
	groupBehavior                = "behavior"
	groupCodeEditing             = "code-editing"
	groupCursor                  = "cursor"
	groupExport                  = "export"
	groupExtensions              = "extensions"
	groupFont                    = "font"
	groupGutter                  = "gutter"
	groupLayoutText              = "layout-text"
	groupLinks                   = "links"
	groupMarketplace             = "marketplace"
	groupMinimap                 = "minimap"
	groupOpacity                 = "opacity"
	groupProfiling               = "profiling"
	groupRecording               = "recording"
	groupRules                   = "rules"
	groupSharing                 = "sharing"
	groupShell                   = "shell"
	groupStorage                 = "storage"
	groupTheme                   = "theme"
	groupToolchain               = "toolchain"
	groupWindowMaterial          = "window-material"
	settingBell                  = "bell"
	settingBindings              = "bindings"
	settingConfiguration         = "configuration"
	settingOverrides             = "overrides"
	settingCopyOnSelect          = "copyOnSelect"
	settingCursorBlink           = "cursorBlink"
	settingCursorStyle           = "cursorStyle"
	settingDefaultShell          = "defaultShell"
	settingDensity               = "density"
	settingDocument              = "document"
	settingFolding               = "folding"
	settingFoldingHighlight      = "foldingHighlight"
	settingFontFamily            = "fontFamily"
	settingFontWeight            = "fontWeight"
	settingFormatOnPaste         = "formatOnPaste"
	settingFormatOnType          = "formatOnType"
	settingGopath                = "gopath"
	settingGpuAcceleration       = "gpuAcceleration"
	settingLanguage              = "language"
	settingLineNumbers           = "lineNumbers"
	settingLineNumbersMinChars   = "lineNumbersMinChars"
	settingMacOptionIsMeta       = "macOptionIsMeta"
	settingMinimapEnabled        = "minimapEnabled"
	settingMinimapScale          = "minimapScale"
	settingMinimapShowSlider     = "minimapShowSlider"
	settingMinimapSide           = "minimapSide"
	settingMinimapSize           = "minimapSize"
	settingMotion                = "motion"
	settingMultiLinePasteWarning = "multiLinePasteWarning"
	settingNativeApplication     = "nativeApplication"
	settingNodepath              = "nodepath"
	settingPluginPprofEnabled    = "plugin_pprof_enabled"
	settingPnpmpath              = "pnpmpath"
	settingPprofEnabled          = "pprof_enabled"
	settingPprofPort             = "pprof_port"
	settingRegistryPublicKey     = "registry_public_key"
	settingRegistryURL           = "registry_url"
	settingRemoteArtwork         = "remoteArtwork"
	settingScrollback            = "scrollback"
	settingShowFeatureChannels   = "show_feature_channels"
	settingTextSize              = "textSize"
	settingThemeMode             = "themeMode"
	settingUIInspectionEnabled   = "ui_inspection_enabled"
	settingWindowMaterial        = "windowMaterial"
)

func appearanceGroups() []settings.Group {
	return numbered([]settings.Group{
		{ID: groupTheme, Label: "Theme"},
		{ID: groupLayoutText, Label: "Layout & Text"},
		{ID: groupWindowMaterial, Label: "Window Material"},
		{ID: groupOpacity, Label: "Opacity", Parent: groupWindowMaterial},
		{ID: groupAccessibility, Label: "Accessibility"},
	})
}

func appearanceRows() []row {
	return []row{
		newRow(settingThemeMode, groupTheme).asDisplay(settings.DisplaySegmented),
		newRow(settingTheme, groupTheme).withEditor(editorThemePicker).visibleIf(&settings.Condition{Setting: settingThemeMode, NotEquals: choiceSystem}),
		newRow("themeDark", groupTheme).withEditor(editorThemePicker).visibleIf(equals(settingThemeMode, choiceSystem)),
		newRow("themeLight", groupTheme).withEditor(editorThemePicker).visibleIf(equals(settingThemeMode, choiceSystem)),
		newRow(settingDensity, groupLayoutText).asDisplay(settings.DisplaySegmented),
		newRow(settingTextSize, groupLayoutText).asDisplay(settings.DisplaySegmented),
		newRow("tabLabels", groupLayoutText).asDisplay(settings.DisplaySegmented),
		newRow(settingWindowMaterial, groupWindowMaterial),
		newRow("glassStyle", groupWindowMaterial).asDisplay(settings.DisplaySegmented).visibleIf(equals(settingWindowMaterial, "glass")),
		newRow("chromeOpacity", groupOpacity).asDisplay(settings.DisplaySlider).withUnit("%").withRange(0.0, maxPercent).enabledIf(oneOf(settingWindowMaterial, "translucent", "glass")).disabledBecause("Requires a translucent material."),
		newRow("contentOpacity", groupOpacity).asDisplay(settings.DisplaySlider).withUnit("%").withRange(0.0, maxPercent).enabledIf(oneOf(settingWindowMaterial, "translucent", "glass")).disabledBecause("Requires a translucent material."),
		newRow("menuOpacity", groupOpacity).asDisplay(settings.DisplaySlider).withUnit("%").withRange(0.0, maxPercent).enabledIf(oneOf(settingWindowMaterial, "translucent", "glass")).disabledBecause("Requires a translucent material."),
		newRow("sheetOpacity", groupOpacity).asDisplay(settings.DisplaySlider).withUnit("%").withRange(0.0, maxPercent).enabledIf(oneOf(settingWindowMaterial, "translucent", "glass")).disabledBecause("Requires a translucent material."),
		newRow(settingMotion, groupAccessibility),
		newRow("reduceTransparency", groupAccessibility),
	}
}

func layoutRows() []row {
	return []row{
		newRow(settingDocument, "").withEditor("host:layout"),
	}
}

func keymapRows() []row {
	return []row{
		newRow(settingBindings, "").withEditor("host:keymap"),
	}
}

func generalGroups() []settings.Group {
	return numbered([]settings.Group{
		{ID: "language-region", Label: "Language & Region"},
		{ID: "startup", Label: "Startup"},
		{ID: groupUpdates, Label: "Updates"},
		{ID: groupMetrics, Label: "Metrics"},
	})
}

func generalRows() []row {
	return []row{
		newRow(settingLanguage, "language-region"),
		newRow(settingRestoreSession, "startup"),
		newRow(settingLiveMetrics, groupMetrics).asDisplay(settings.DisplayRadio),
		newRow(settingUpdateMode, groupUpdates).asDisplay(settings.DisplayRadio),
		newRow(settingCheckInterval, groupUpdates).withUnit("h").withRange(1.0, float64(MaxCheckIntervalHours)).enabledIf(&settings.Condition{Setting: settingUpdateMode, NotEquals: UpdateModeManual}).disabledBecause("Choose Automatic or Check only to check in the background."),
		newRow(settingWhatsNew, groupUpdates).asDisplay(settings.DisplayRadio),
	}
}

func networkGroups() []settings.Group {
	return numbered([]settings.Group{
		{ID: groupProxy, Label: "HTTP Proxy"},
		{ID: "certificates", Label: "Certificates"},
	})
}

func networkRows() []row {
	return []row{
		newRow(settingProxyMode, groupProxy).asDisplay(settings.DisplayRadio),
		newRow(settingProxyURL, groupProxy).asDisplay(settings.DisplayMono).visibleIf(equals(settingProxyMode, "manual")),
		newRow(settingNoProxy, groupProxy).asDisplay(settings.DisplayMono).visibleIf(equals(settingProxyMode, "manual")),
		newRow(settingCAFiles, "certificates"),
	}
}

func notificationsRows() []row {
	return []row{
		newRow(settingToastDuration, "toasts").withUnit("s").withRange(float64(MinToastSeconds), float64(MaxToastSeconds)),
		newRow(SettingSystemNotifications, groupActivity),
	}
}

func editorGroups() []settings.Group {
	return numbered([]settings.Group{
		{ID: groupAppearance, Label: labelAppearance},
		{ID: groupFont, Label: "Font"},
		{ID: groupCodeEditing, Label: "Code Editing"},
		{ID: groupGutter, Label: "Gutter"},
		{ID: groupMinimap, Label: "Minimap"},
	})
}

func editorRows() []row {
	return []row{
		newRow(settingTheme, groupAppearance),
		newRow(settingFontSize, groupFont).withUnit("px"),
		newRow(settingFontWeight, groupFont),
		newRow(settingLineHeight, groupFont),
		newRow(settingFormatOnPaste, groupCodeEditing),
		newRow(settingFormatOnType, groupCodeEditing),
		newRow(settingLineNumbers, groupGutter),
		newRow(settingLineNumbersMinChars, groupGutter),
		newRow(settingFolding, groupGutter),
		newRow(settingFoldingHighlight, groupGutter).enabledIf(truthy(settingFolding)),
		newRow(settingMinimapEnabled, groupMinimap),
		newRow(settingMinimapSide, groupMinimap).asDisplay(settings.DisplaySegmented).enabledIf(truthy(settingMinimapEnabled)),
		newRow(settingMinimapSize, groupMinimap).enabledIf(truthy(settingMinimapEnabled)),
		newRow(settingMinimapScale, groupMinimap).enabledIf(truthy(settingMinimapEnabled)),
		newRow(settingMinimapShowSlider, groupMinimap).asDisplay(settings.DisplaySegmented).enabledIf(truthy(settingMinimapEnabled)),
	}
}

func terminalGroups() []settings.Group {
	return numbered([]settings.Group{
		{ID: groupShell, Label: "Shell"},
		{ID: groupAppearance, Label: labelAppearance},
		{ID: groupCursor, Label: "Cursor"},
		{ID: groupBehavior, Label: "Behavior"},
		{ID: "performance", Label: "Performance"},
	})
}

func terminalRows() []row {
	return []row{
		newRow(settingDefaultShell, groupShell),
		newRow(settingRemoteShells, groupShell),
		newRow(settingShellIntegration, groupShell),
		newRow(settingNativeApplication, groupShell).withEditor("host:native-terminal"),
		newRow(settingTheme, groupAppearance),
		newRow(settingFontFamily, groupAppearance).asDisplay(settings.DisplayMono),
		newRow(settingFontSize, groupAppearance).withUnit("px"),
		newRow(settingLineHeight, groupAppearance),
		newRow(settingCursorStyle, groupCursor).asDisplay(settings.DisplaySegmented),
		newRow(settingCursorBlinkNext, groupCursor),
		newRow(settingCursorBlink, groupCursor).deprecatedBy("Superseded by Blinking cursor."),
		newRow(settingScrollback, groupBehavior),
		newRow(settingCopyOnSelect, groupBehavior),
		newRow(settingMultiLinePasteWarning, groupBehavior),
		newRow(settingMacOptionIsMeta, groupBehavior),
		newRow(settingBell, groupBehavior),
		newRow(settingConfirmOnExit, groupBehavior),
		newRow(settingWordSeparators, groupBehavior).asDisplay(settings.DisplayMono),
		newRow(settingGpuAcceleration, "performance"),
	}
}

func graphHistoryGroups() []settings.Group {
	return numbered([]settings.Group{
		{ID: groupRecording, Label: "Recording"},
		{ID: groupStorage, Label: "Storage"},
		{ID: groupLinks, Label: "Links"},
	})
}

func graphHistoryRows() []row {
	return []row{
		newRow(settingGraphHistoryEnabled, groupRecording),
		newRow(settingGraphHistoryRecord, "").withEditor(editorRecordedConnections),
		newRow(settingGraphHistoryExcluded, "").withEditor(editorRecordedConnections),
		newRow(settingGraphHistoryConnections, groupRecording).withEditor(editorRecordedConnections),
		newRow(settingGraphHistoryNoticed, "").withEditor(editorRecordedConnections),
		newRow(settingGraphHistoryPromptness, groupRecording).asDisplay(settings.DisplaySegmented),
		newRow(settingGraphHistoryDepth, groupRecording),
		newRow(settingGraphHistoryRetention, groupStorage).withUnit("days"),
		newRow(settingGraphHistorySize, groupStorage).withUnit("MiB"),
		newRow(settingGraphHistoryWeakLinks, groupLinks),
	}
}

func extensionsGroups() []settings.Group {
	return numbered([]settings.Group{
		{ID: groupExtensions, Label: "Extensions"},
	})
}

func extensionsRows() []row {
	return []row{
		newRow(settingExtensionsEnabled, groupExtensions),
		newRow(settingExtensionsDisabled, groupExtensions).withEditor("host:extensions-disabled").enabledIf(truthy(settingExtensionsEnabled)),
	}
}

func resourceVisualsGroups() []settings.Group {
	return numbered([]settings.Group{
		{ID: "artwork", Label: "Artwork"},
		{ID: groupRules, Label: "Rules"},
	})
}

func resourceVisualsRows() []row {
	return []row{
		newRow(settingRemoteArtwork, "artwork"),
		newRow(settingConfiguration, groupRules).withEditor("host:resource-visuals"),
		newRow(settingOverrides, groupRules).withEditor("host:resource-visuals"),
	}
}

func telemetryGroups() []settings.Group {
	return numbered([]settings.Group{
		{ID: groupSharing, Label: "Data Sharing"},
		{ID: groupExport, Label: "Export Endpoint", Collapsed: true},
	})
}

func telemetryRows() []row {
	return []row{
		newRow(telemetryLevel, groupSharing),
		newRow(telemetryCrashAutoSend, groupSharing).enabledIf(oneOf(telemetryLevel, "crash", "error", "all")).disabledBecause("Share crash reports to send them automatically.").asAdvanced(),
		newRow(telemetryProfiling, groupSharing).enabledIf(equals(telemetryLevel, "all")).disabledBecause("Share performance data to allow profiling.").asAdvanced(),
		newRow(telemetryEndpoint, groupExport).asAdvanced(),
		newRow(telemetryEndpointHeader, groupExport).asAdvanced(),
		newRow(telemetryDeploymentTag, groupExport).asAdvanced(),
	}
}

func developerGroups() []settings.Group {
	return numbered([]settings.Group{
		{ID: pageGeneral, Label: "General"},
		{ID: "diagnostics", Label: "Diagnostics"},
		{ID: groupProfiling, Label: "Profiling"},
		{ID: groupMarketplace, Label: "Marketplace"},
		{ID: groupToolchain, Label: "Toolchain Paths"},
	})
}

func developerRows() []row {
	return []row{
		newRow(settingShowFeatureChannels, pageGeneral),
		newRow(settingUIInspectionEnabled, "diagnostics"),
		newRow(settingPprofEnabled, groupProfiling),
		newRow(settingPluginPprofEnabled, groupProfiling),
		newRow(settingPprofPort, groupProfiling).enabledIf(anyOf(*truthy(settingPprofEnabled), *truthy(settingPluginPprofEnabled))).disabledBecause("Turn on host or plugin profiling to set a port."),
		newRow(settingRegistryURL, groupMarketplace),
		newRow(settingRegistryPublicKey, groupMarketplace).asDisplay(settings.DisplayMono).asAdvanced(),
		newRow(settingGopath, groupToolchain),
		newRow(settingPnpmpath, groupToolchain),
		newRow(settingNodepath, groupToolchain),
	}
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
