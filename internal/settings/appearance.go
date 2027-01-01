package categories

import (
	"math"
	"regexp"

	"github.com/omniviewdev/plugin-sdk/settings"
)

// Setting IDs and values shared by several categories.
const (
	settingTheme     = "theme"
	settingFontSize  = "fontSize"
	themeApplication = "application"
)

var themeIDPattern = regexp.MustCompile(`^[A-Za-z0-9._~%:/-]+$`)

//nolint:gochecknoglobals // we're providing this as a package level variable
var Appearance = settings.Category{
	ID:          pageAppearance,
	Label:       labelAppearance,
	Description: "",
	Icon:        "LuPaintbrush",
	Order:       orderAppearance,
	Groups:      appearanceGroups(),
	Settings: arrange(withWindowAppearance(map[string]settings.Setting{
		settingTheme: {
			ID:          settingTheme,
			Type:        settings.Text,
			Label:       "Color theme",
			Default:     "system-dark",
			Description: "",
			Validator:   validateThemeID,
		},
		"density": {
			ID:          "density",
			Type:        settings.Text,
			Label:       "Density",
			Default:     "comfortable",
			Description: "",
			Options: []settings.SettingOption{
				{Value: "comfortable", Label: "Comfortable"},
				{Value: "compact", Label: "Compact"},
			},
			Validator: validateAppearanceChoice("comfortable", "compact"),
		},
		"textSize": {
			ID:          "textSize",
			Type:        settings.Text,
			Label:       "Text size",
			Default:     "100",
			Description: "Scale interface text independently of density. Terminal and code editor fonts stay unchanged.",
			Options: []settings.SettingOption{
				{Value: "80", Label: "80%"},
				{Value: "90", Label: "90%"},
				{Value: "100", Label: "100%"},
				{Value: "110", Label: "110%"},
				{Value: "125", Label: "125%"},
			},
			Validator: validateAppearanceChoice("80", "90", "100", "110", "125"),
		},
		"motion": {
			ID:          "motion",
			Type:        settings.Text,
			Label:       "Motion",
			Default:     choiceSystem,
			Description: "",
			Keywords:    []string{"animation"},
			Options: []settings.SettingOption{
				{Value: choiceSystem, Label: "Follow system"},
				{Value: "normal", Label: "Normal"},
				{Value: "reduced", Label: "Reduced"},
			},
			Validator: validateAppearanceChoice(choiceSystem, "normal", "reduced"),
		},
	}), appearanceRows()...),
}

func validateAppearanceChoice(choices ...string) func(any) settings.ValidationResult {
	return func(value any) settings.ValidationResult {
		text, ok := value.(string)
		if ok {
			for _, choice := range choices {
				if text == choice {
					return settings.ValidationResult{Valid: true}
				}
			}
		}
		return settings.ValidationResult{Code: "appearance_choice", Message: "Choose one of the available appearance options."}
	}
}

func validateThemeID(value any) settings.ValidationResult {
	id, ok := value.(string)
	if !ok {
		return settings.ValidationResult{Code: "theme_type", Message: "Choose a theme using a text ID."}
	}
	if id == "" || len(id) > 256 || !themeIDPattern.MatchString(id) {
		return settings.ValidationResult{Code: "theme_id", Message: "Use a theme ID of 1–256 characters containing only letters, numbers, or . _ ~ % : / -."}
	}
	return settings.ValidationResult{Valid: true, Code: "theme_id", Message: "Theme ID is valid."}
}

// MigrateAppearanceValues upgrades known legacy theme IDs without changing extension-provided or otherwise unknown IDs, and
// gives a person who chose a material, or the switch that came after it, the nearest Transparency. What was stored before
// stays as it is: an earlier version reads it again when a person goes back to it.
func MigrateAppearanceValues(values map[string]any) (map[string]any, bool) {
	migrated := make(map[string]any, len(values))
	for key, value := range values {
		migrated[key] = value
	}

	changed := false
	if chosen, held := migrated[transparency]; !held {
		if share, said := formerTransparency(migrated); said {
			migrated[transparency] = share
			changed = true
		}
	} else if share, whole := wholeNumber(chosen); whole && share >= 0 && share <= maxPercent && share%transparencyStep != 0 {
		// A file or an agent can hold a value that the slider has no place for.
		migrated[transparency] = nearestStep(float64(share))
		changed = true
	}
	// The mode was a fixed theme until the system's became the default: a theme that a person chose stays on screen.
	if _, chosen := migrated[settingTheme]; chosen {
		if _, ok := migrated[themeMode]; !ok {
			migrated[themeMode] = "fixed"
			changed = true
		}
	}
	if theme, ok := map[any]string{"default": "void", "solarized": "solarized-dark"}[migrated[settingTheme]]; ok {
		migrated[settingTheme] = theme
		changed = true
	}
	return migrated, changed
}

// The former choices of the window: the switch, and before it the material with its style and the cover of its frame in percent.
const (
	formerSwitch       = "glass"
	formerMaterial     = "windowMaterial"
	formerStyle        = "glassStyle"
	formerCover        = "chromeOpacity"
	formerCoverDefault = 62
	transparencyStep   = 5
)

func nearestStep(share float64) int {
	return int(math.Round(share/transparencyStep)) * transparencyStep
}

// formerTransparency is the Transparency that shows as much of the desktop as the window of an earlier version did, where a person
// had set how much that was. Who only asked for a see-through window has the default, as it was the default then. The switch came
// after the material, so its Off is the later word.
func formerTransparency(values map[string]any) (int, bool) {
	on, switched := values[formerSwitch].(bool)
	if switched && !on {
		return 0, true
	}
	var clearness float64 // what a percent less cover showed, in percents of Transparency: measured over a black and a white desktop
	switch values[formerMaterial] {
	case "opaque":
		return 0, !switched
	case "translucent":
		clearness = 0.4
	case "glass":
		clearness = 1.2
		if values[formerStyle] == "clear" {
			clearness = 2.6
		}
	default:
		return 0, false
	}
	cover, ok := wholeNumber(values[formerCover])
	if !ok {
		cover = formerCoverDefault
	}
	if cover == formerCoverDefault && values[formerStyle] != "clear" {
		return 0, false
	}
	shown := min(max(maxPercent-float64(cover), 0), maxPercent)
	if shown == 0 {
		return 0, true
	}
	// What was see-through does not become solid.
	return max(nearestStep(min(shown*clearness, maxPercent)), transparencyStep), true
}
