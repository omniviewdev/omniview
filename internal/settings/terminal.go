package categories

import (
	"math"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/internal/nativeapps"
	"github.com/omniviewdev/omniview/internal/shellenv"

	"github.com/omniviewdev/plugin-sdk/settings"
)

// settingShellIntegration is the id of the opt-out of the shell integration in the terminal category: on by default.
const settingShellIntegration = "shellIntegration"

// settingRemoteShells is the id of the list of shells that a terminal inside a resource tries (shellenv.RemoteShells).
const settingRemoteShells = "remoteShells"

// defaultTerminalFontSize is the default terminal font size in pixels.
const defaultTerminalFontSize = 12

// The producer's bounds of the terminal's appearance and behaviour (issue #697 step 1). The page reads a value it was given
// as one inside them, and a value outside them is refused at the commit, never stored.
const (
	minTerminalFontSize   = 6
	maxTerminalFontSize   = 72
	minTerminalLineHeight = 1.0
	maxTerminalLineHeight = 2.0
	// defaultTerminalLineHeight is the row the theme's mock draws: 18 px at 12 px.
	defaultTerminalLineHeight = 1.5
	maxTerminalScrollback     = 100_000
	defaultTerminalScrollback = 5_000
	// maxTerminalFontFamily is the longest font list accepted: it is a list of names, not a stylesheet.
	maxTerminalFontFamily = 256
)

// defaultWordSeparators is the emulator's own default: a double click selects up to the first of these characters.
const defaultWordSeparators = " ()[]{}',\"`"

// maxWordSeparators is the longest list of word separators accepted.
const maxWordSeparators = 64

// Ids of the terminal settings that decide what closing a session asks and where a double click stops.
const (
	settingConfirmOnExit  = "confirmOnExit"
	settingWordSeparators = "wordSeparators"
)

// settingCursorBlinkNext is the new Terminal tool's own cursor blink. The key "cursorBlink" is the legacy UI's and its
// declared default (true) stays: the new tool's rule is that an idle terminal holds zero timers, and a blinking cursor is a
// timer for as long as the terminal has focus, so it reads this key, which is off by default.
const settingCursorBlinkNext = "blinkingCursor"

// The words the closed choices of the terminal's settings share.
const (
	settingLineHeight = "lineHeight"
	choiceAuto        = "auto"
	choiceOn          = "on"
	choiceOff         = "off"
	labelAutomatic    = "Automatic"
	labelOff          = "Off"
)

func invalidTerminalValue(code, message string) settings.ValidationResult {
	return settings.ValidationResult{Valid: false, Code: code, Message: message}
}

func validTerminalValue() settings.ValidationResult {
	return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
}

// terminalNumber reads a JSON or Go number without truncating it: NaN and the infinities are not numbers a setting has.
func terminalNumber(value any) (float64, bool) {
	var number float64
	switch v := value.(type) {
	case int:
		number = float64(v)
	case int64:
		number = float64(v)
	case float64:
		number = v
	default:
		return 0, false
	}

	return number, !math.IsNaN(number) && !math.IsInf(number, 0)
}

// terminalWholeNumber validates a whole number from min to max.
func terminalWholeNumber(code, message string, minimum, maximum int) func(any) settings.ValidationResult {
	return func(value any) settings.ValidationResult {
		number, ok := terminalNumber(value)
		if !ok || math.Trunc(number) != number || number < float64(minimum) || number > float64(maximum) {
			return invalidTerminalValue(code, message)
		}

		return validTerminalValue()
	}
}

// terminalChoice validates one of a closed list of words.
func terminalChoice(code, message string, words ...string) func(any) settings.ValidationResult {
	return func(value any) settings.ValidationResult {
		word, ok := value.(string)
		if ok {
			for _, allowed := range words {
				if word == allowed {
					return validTerminalValue()
				}
			}
		}

		return invalidTerminalValue(code, message)
	}
}

// reservedFontWords are the words CSS reserves in a font list: unquoted they are no family (`inherit` makes the whole declaration invalid, so the page's canvas keeps the old font), and the page refuses them too.
//
// legacyDefaultWord is the theme sentinel the application once stored, and also a word CSS reserves in a font list.
const legacyDefaultWord = "default"

//nolint:gochecknoglobals // a constant table
var reservedFontWords = []string{"inherit", "initial", "unset", "revert", "revert-layer", legacyDefaultWord}

// validateTerminalFontFamily accepts a comma-separated list of font names, each a run of letters, digits, spaces, dots,
// hyphens and underscores, optionally in one pair of quotes ("Fira Code", monospace). The value reaches a font string of the
// page's canvas, so it is a list of names and nothing else: no semicolon, no function (url(...)), no brace, no backslash, no
// line break. Empty means the theme's own monospace face.
func validateTerminalFontFamily(value any) settings.ValidationResult {
	const message = "Enter font names separated by commas, such as \"JetBrains Mono\", Menlo, monospace."
	text, ok := value.(string)
	if !ok || len(text) > maxTerminalFontFamily {
		return invalidTerminalValue("font_family", message)
	}
	if strings.TrimSpace(text) == "" {
		if text == "" {
			return validTerminalValue()
		}

		return invalidTerminalValue("font_family", message)
	}

	for _, name := range strings.Split(text, ",") {
		name = strings.TrimSpace(name)
		if len(name) >= 2 && (name[0] == '"' || name[0] == '\'') && name[len(name)-1] == name[0] {
			name = name[1 : len(name)-1]
		}
		if strings.TrimSpace(name) == "" || slices.Contains(reservedFontWords, strings.ToLower(strings.TrimSpace(name))) {
			return invalidTerminalValue("font_family", message)
		}
		for _, r := range name {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && r != '.' && r != '-' && r != '_' {
				return invalidTerminalValue("font_family", message)
			}
		}
	}

	return validTerminalValue()
}

//nolint:gochecknoglobals // we're providing this as a package level variable
var Terminal = settings.Category{
	ID:          "terminal",
	Label:       "Terminal",
	Description: "Customize the behavior of the terminal",
	Icon:        "LuSquareTerminal",
	Order:       orderTerminal,
	Groups:      terminalGroups(),
	Settings: arrange(map[string]settings.Setting{
		"nativeApplication": {
			ID:          "nativeApplication",
			Type:        settings.Text,
			Label:       "External terminal app",
			Default:     "terminal",
			Description: "macOS application for a fresh external resource shell. Built-in terminals are unchanged.",
			Validator: func(value interface{}) settings.ValidationResult {
				app, ok := value.(string)
				if !ok {
					return settings.ValidationResult{Code: "native_application", Message: "Choose an installed supported application."}
				}
				if _, supported := nativeapps.BundleID(app); !supported {
					return settings.ValidationResult{Code: "native_application", Message: "Choose an installed supported application."}
				}
				return settings.ValidationResult{Valid: true}
			},
		},
		"defaultShell": {
			ID:          "defaultShell",
			Type:        settings.Text,
			Label:       "Startup shell",
			Default:     defaultShell(),
			Description: "The default shell to use when opening a terminal",
			Validator: func(value interface{}) settings.ValidationResult {
				val, ok := value.(string)
				if !ok {
					return settings.ValidationResult{Code: "shell_type", Message: "Enter a shell executable name or path."}
				}
				path, err := shellenv.Check(val)
				if err != nil {
					return settings.ValidationResult{Code: "shell_executable", Message: "Choose an executable shell installed on this system."}
				}
				// make sure the shell exists on the users system
				if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
					return settings.ValidationResult{Code: "shell_missing", Message: "The selected shell no longer exists. Choose an installed shell."}
				}

				return settings.ValidationResult{Valid: true, Code: "shell_executable", Message: "Shell executable is available."}
			},
		},

		settingRemoteShells: {
			ID:          settingRemoteShells,
			Type:        settings.Text,
			Label:       "Remote shells",
			Default:     shellenv.DefaultRemoteShells,
			Description: "The shells to try, in order, when a terminal opens inside a resource such as a container. The first one the resource has starts, and sh is tried last. Names or absolute paths, separated by spaces.",
			Validator: func(value interface{}) settings.ValidationResult {
				list, ok := value.(string)
				if !ok {
					return settings.ValidationResult{Valid: false, Code: "remote_shells_type", Message: "Enter shell names or absolute paths, separated by spaces."}
				}
				if _, err := shellenv.RemoteShells(list); err != nil {
					return settings.ValidationResult{Valid: false, Code: "remote_shells", Message: "Enter one to eight shell names or absolute paths, separated by spaces."}
				}
				return settings.ValidationResult{Valid: true, Code: "", Message: ""}
			},
		},

		settingShellIntegration: {
			ID:          settingShellIntegration,
			Type:        settings.Toggle,
			Label:       "Shell integration",
			Default:     true,
			Description: "Let the shell tell the terminal where each command starts and ends, and in which directory. Applies to terminals opened after the change; the shell's startup files are never edited.",
		},

		settingTheme: {
			ID:          settingTheme,
			Type:        settings.Text,
			Label:       "Color scheme",
			Default:     themeApplication,
			Description: "The color theme for the terminal",
			Options: []settings.SettingOption{
				{Value: themeApplication, Label: "Application", Description: ""},
				{Value: "dracula", Label: "Dracula", Description: ""},
				{Value: "solarized-dark", Label: "Solarized Dark", Description: ""},
				{Value: "solarized-light", Label: "Solarized Light", Description: ""},
				{Value: "one-dark-pro", Label: "One Dark Pro", Description: ""},
				{Value: "monokai", Label: "Monokai", Description: ""},
				{Value: "nord", Label: "Nord", Description: ""},
				{Value: "gruvbox-dark", Label: "Gruvbox Dark", Description: ""},
				{Value: "tokyo-night", Label: "Tokyo Night", Description: ""},
				{Value: "catppuccin-mocha", Label: "Catppuccin Mocha", Description: ""},
				{Value: "github-dark", Label: "GitHub Dark", Description: ""},
				{Value: "github-light", Label: "GitHub Light", Description: ""},
				{Value: "material-dark", Label: "Material Dark", Description: ""},
				{Value: "cobalt2", Label: "Cobalt2", Description: ""},
				{Value: "ayu-dark", Label: "Ayu Dark", Description: ""},
				{Value: "synthwave-84", Label: "Synthwave '84", Description: ""},
				{Value: "rose-pine", Label: "Rose Pine", Description: ""},
				{Value: "kanagawa", Label: "Kanagawa", Description: ""},
				{Value: "everforest-dark", Label: "Everforest Dark", Description: ""},
				{Value: "one-light", Label: "One Light", Description: ""},
			},
		},
		settingFontSize: {
			ID:          settingFontSize,
			Type:        settings.Integer,
			Label:       "Font size",
			Default:     defaultTerminalFontSize,
			Description: "The size of the font in the terminal, in pixels, from 6 to 72.",
			Validator:   terminalWholeNumber("font_size", "Enter a whole number of pixels from 6 to 72.", minTerminalFontSize, maxTerminalFontSize),
		},
		"fontFamily": {
			ID:          "fontFamily",
			Type:        settings.Text,
			Label:       "Font",
			Default:     "",
			Description: "Font names for the terminal, separated by commas, tried in order before the theme's monospace face. Empty uses the theme's face.",
			Validator:   validateTerminalFontFamily,
		},
		settingLineHeight: {
			ID:          settingLineHeight,
			Type:        settings.Float,
			Label:       "Line height",
			Default:     defaultTerminalLineHeight,
			Description: "The height of a row as a multiple of the font size, from 1 to 2. A row is never shorter than the font's own line height.",
			Validator: func(value any) settings.ValidationResult {
				number, ok := terminalNumber(value)
				if !ok || number < minTerminalLineHeight || number > maxTerminalLineHeight {
					return invalidTerminalValue("line_height", "Enter a number from 1 to 2.")
				}

				return validTerminalValue()
			},
		},
		"scrollback": {
			ID:          "scrollback",
			Type:        settings.Integer,
			Label:       "Scrollback lines",
			Default:     defaultTerminalScrollback,
			Description: "Lines the terminal keeps above the screen, from 0 to 100000. A larger value uses more memory for each terminal.",
			Validator:   terminalWholeNumber("scrollback", "Enter a whole number of lines from 0 to 100000.", 0, maxTerminalScrollback),
		},
		"cursorStyle": {
			ID:          "cursorStyle",
			Type:        settings.Text,
			Label:       "Cursor style",
			Default:     "block",
			Description: "The style of the cursor in the terminal",
			Validator:   terminalChoice("cursor_style", "Choose block, underline or bar.", "block", "underline", "bar"),
			Options: []settings.SettingOption{
				{Value: "block", Label: "Block", Description: ""},
				{Value: "underline", Label: "Underline", Description: ""},
				{Value: "bar", Label: "Bar", Description: ""},
			},
		},
		"cursorBlink": {
			ID:          "cursorBlink",
			Type:        settings.Toggle,
			Label:       "Cursor blink",
			Default:     true,
			Description: "Whether the cursor should blink in the terminal",
		},
		settingCursorBlinkNext: {
			ID:          settingCursorBlinkNext,
			Type:        settings.Toggle,
			Label:       "Blinking cursor",
			Default:     false,
			Description: "Whether the cursor blinks in the new terminal. A blinking cursor keeps a timer running while the terminal has the focus, so it is off unless you turn it on.",
		},
		"macOptionIsMeta": {
			ID:          "macOptionIsMeta",
			Type:        settings.Text,
			Label:       "Use Option as Meta",
			Default:     choiceAuto,
			Description: "Whether the Option key acts as Meta (Alt+B moves back a word) instead of typing a character. Automatic turns it on for the US and US International layouts.",
			Validator:   terminalChoice("option_as_meta", "Choose auto, on or off.", choiceAuto, choiceOn, choiceOff),
			Options: []settings.SettingOption{
				{Value: choiceAuto, Label: labelAutomatic, Description: ""},
				{Value: choiceOn, Label: "On", Description: ""},
				{Value: choiceOff, Label: labelOff, Description: ""},
			},
		},
		"bell": {
			ID:          "bell",
			Type:        settings.Text,
			Label:       "Bell",
			Default:     "visual",
			Description: "What the terminal does when a program rings the bell. The terminal never makes a sound.",
			Validator:   terminalChoice("bell", "Choose off or visual.", "off", "visual"),
			Options: []settings.SettingOption{
				{Value: choiceOff, Label: labelOff, Description: ""},
				{Value: "visual", Label: "Visual", Description: ""},
			},
		},
		"gpuAcceleration": {
			ID:          "gpuAcceleration",
			Type:        settings.Text,
			Label:       "GPU rendering",
			Default:     choiceAuto,
			Description: "Whether the terminal draws with the GPU. Automatic uses it while the terminal is shown and falls back to the slower renderer if it fails.",
			Validator:   terminalChoice("gpu_acceleration", "Choose auto, on or off.", choiceAuto, choiceOn, choiceOff),
			Options: []settings.SettingOption{
				{Value: choiceAuto, Label: labelAutomatic, Description: ""},
				{Value: choiceOn, Label: "On", Description: ""},
				{Value: choiceOff, Label: labelOff, Description: ""},
			},
		},
		"copyOnSelect": {
			ID:          "copyOnSelect",
			Type:        settings.Toggle,
			Label:       "Copy on select",
			Default:     false,
			Description: "Copy the selected text to the clipboard when you finish selecting it with the mouse.",
		},
		"multiLinePasteWarning": {
			ID:          "multiLinePasteWarning",
			Type:        settings.Text,
			Label:       "Warn on multi-line paste",
			Default:     choiceAuto,
			Description: "Ask before pasting text of more than one line. Automatic asks only when the program has not asked for bracketed paste.",
			Validator:   terminalChoice("multi_line_paste", "Choose auto, always or never.", "auto", "always", "never"),
			Options: []settings.SettingOption{
				{Value: choiceAuto, Label: labelAutomatic, Description: ""},
				{Value: "always", Label: "Always ask", Description: ""},
				{Value: "never", Label: "Never ask", Description: ""},
			},
		},
		settingConfirmOnExit: {
			ID:          settingConfirmOnExit,
			Type:        settings.Toggle,
			Label:       "Confirm closing running sessions",
			Default:     true,
			Description: "Ask before closing a terminal that has a program running in it. When off, closing a terminal ends its program at once.",
		},
		settingWordSeparators: {
			ID:          settingWordSeparators,
			Type:        settings.Text,
			Label:       "Word separators",
			Default:     defaultWordSeparators,
			Description: "The characters that end a word when you double-click in the terminal to select it.",
			Validator:   validateWordSeparators,
		},
	}, terminalRows()...),
}

// validateWordSeparators accepts a short run of printable characters: they reach the emulator as the set a double click stops at.
func validateWordSeparators(value any) settings.ValidationResult {
	const message = "Enter up to 64 characters that end a word."
	text, ok := value.(string)
	if !ok || utf8.RuneCountInString(text) > maxWordSeparators {
		return invalidTerminalValue("word_separators", message)
	}
	for _, r := range text {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return invalidTerminalValue("word_separators", message)
		}
	}
	return validTerminalValue()
}

// MigrateTerminalValues upgrades the legacy application-theme sentinel.
func MigrateTerminalValues(values map[string]any) (map[string]any, bool) {
	migrated := make(map[string]any, len(values))
	for key, value := range values {
		migrated[key] = value
	}

	if migrated[settingTheme] == legacyDefaultWord {
		migrated[settingTheme] = themeApplication
		return migrated, true
	}

	return migrated, false
}

// defaultShell also consults the account database before package-init defaults
// are registered, so Finder launches do not bake in an arbitrary fallback.
func defaultShell() string {
	return shellenv.Default()
}
