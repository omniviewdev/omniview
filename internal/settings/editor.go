package categories

import "github.com/omniviewdev/plugin-sdk/settings"

// Editor setting defaults.
const (
	defaultEditorFontSize      = 11
	defaultEditorFontWeight    = "normal"
	defaultLineNumbersMinChars = 5
)

//nolint:gochecknoglobals // we're providing this as a package level variable
var Editor = settings.Category{
	ID:          "editor",
	Label:       "Editor",
	Description: "Change settings within the code editor",
	Icon:        "LuCode",
	Order:       orderEditor,
	Groups:      editorGroups(),
	Settings: arrange(map[string]settings.Setting{
		settingTheme: {
			ID:          settingTheme,
			Type:        settings.Text,
			Label:       "Color scheme",
			Default:     themeApplication,
			Description: "The color scheme of the code editor.",
			Options: []settings.SettingOption{
				{Value: themeApplication, Label: "Application", Description: ""},
				{Value: "brilliance-black", Label: "Brilliance Black", Description: ""},
				{Value: "github-dark", Label: "GitHub Dark", Description: ""},
			},
		},
		"folding": {
			ID:          "folding",
			Type:        settings.Toggle,
			Label:       "Code folding",
			Default:     true,
			Description: "Collapse and expand blocks of code from the gutter.",
		},
		"foldingHighlight": {
			ID:          "foldingHighlight",
			Type:        settings.Toggle,
			Label:       "Highlight folded regions",
			Default:     true,
			Description: "Shade the lines of a collapsed block so it stands out.",
		},
		settingFontSize: {
			ID:          settingFontSize,
			Type:        settings.Integer,
			Label:       "Font size",
			Default:     defaultEditorFontSize,
			Description: "The size of the editor font, in pixels.",
		},
		"fontWeight": {
			ID:          "fontWeight",
			Type:        settings.Text,
			Label:       "Font weight",
			Default:     defaultEditorFontWeight,
			Description: "The weight of the editor font, such as normal, bold or 500.",
		},
		"formatOnPaste": {
			ID:          "formatOnPaste",
			Type:        settings.Toggle,
			Label:       "Format on paste",
			Default:     false,
			Description: "Format pasted code as it goes in.",
		},
		"formatOnType": {
			ID:          "formatOnType",
			Type:        settings.Toggle,
			Label:       "Format on type",
			Default:     false,
			Description: "Format a line as you type it.",
		},
		"lineHeight": {
			ID:          "lineHeight",
			Type:        settings.Integer,
			Label:       "Line height",
			Default:     1,
			Description: "The height of a line of code.",
		},
		"lineNumbers": {
			ID:   "lineNumbers",
			Type: settings.Text,
			Options: []settings.SettingOption{
				{Value: "on", Label: "On", Description: ""},
				{Value: "off", Label: "Off", Description: ""},
				{Value: "relative", Label: "Relative", Description: ""},
				{Value: "interval", Label: "Interval", Description: ""},
			},
			Label:       "Line numbers",
			Default:     "on",
			Description: "How line numbers are drawn in the gutter.",
		},
		"lineNumbersMinChars": {
			ID:          "lineNumbersMinChars",
			Type:        settings.Integer,
			Label:       "Line number width",
			Default:     defaultLineNumbersMinChars,
			Description: "The fewest digits the gutter reserves room for.",
		},
		"minimapEnabled": {
			ID:          "minimapEnabled",
			Type:        settings.Toggle,
			Label:       "Show minimap",
			Default:     true,
			Description: "Draw a small overview of the file beside the code.",
		},
		"minimapScale": {
			ID:          "minimapScale",
			Type:        settings.Integer,
			Label:       "Scale",
			Default:     1,
			Description: "Size of the minimap text relative to the editor.",
		},
		"minimapShowSlider": {
			ID:    "minimapShowSlider",
			Type:  settings.Text,
			Label: "Show slider",
			Options: []settings.SettingOption{
				{Value: "mouseover", Label: "Mouseover", Description: ""},
				{Value: "always", Label: "Always", Description: ""},
			},
			Default:     "mouseover",
			Description: "When the slider that marks the visible part shows.",
		},
		"minimapSide": {
			ID:      "minimapSide",
			Type:    settings.Text,
			Label:   "Side",
			Default: "right",
			Options: []settings.SettingOption{
				{Value: "right", Label: "Right", Description: ""},
				{Value: "left", Label: "Left", Description: ""},
			},
			Description: "Which side of the editor holds the minimap.",
		},
		"minimapSize": {
			ID:      "minimapSize",
			Type:    settings.Text,
			Label:   "Size",
			Default: "actual",
			Options: []settings.SettingOption{
				{Value: "actual", Label: "Actual", Description: ""},
				{Value: "proportional", Label: "Proportional", Description: ""},
				{Value: "fill", Label: "Fill", Description: ""},
				{Value: "fit", Label: "Fit", Description: ""},
			},
			Description: "How the minimap is sized against the file.",
		},
	}, editorRows()...),
}
