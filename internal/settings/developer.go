package categories

import "github.com/omniviewdev/plugin-sdk/settings"

// DefaultRegistryURL is the public registry API used without an explicit override.
const DefaultRegistryURL = "https://mkt.omniview.dev"

const defaultPprofPort = 6060

//nolint:gochecknoglobals // we're providing this as a package level variable
var Developer = settings.Category{
	ID:          "developer",
	Label:       "Advanced",
	Description: "Settings for developing or writing plugins within Omniview",
	Icon:        "LuBeaker",
	Order:       orderDeveloper,
	Groups:      developerGroups(),
	Settings: arrange(map[string]settings.Setting{
		"show_feature_channels": {
			ID:          "show_feature_channels",
			Label:       "Show feature channels",
			Description: "List feature branch release channels for the app and plugins.",
			Type:        settings.Toggle,
			Default:     false,
		},
		"ui_inspection_enabled": {
			ID:              "ui_inspection_enabled",
			Label:           "Web inspector",
			Description:     "Inspect this app from Safari Develop after restarting. Captures can expose sensitive application data.",
			Type:            settings.Toggle,
			Default:         false,
			RequiresRestart: true,
		},
		"pprof_enabled": {
			ID:    "pprof_enabled",
			Label: "Host profiling",
			Description: "Enable unauthenticated profiling on 127.0.0.1 after restarting Omniview. " +
				"Captures can expose sensitive process data. Do not forward this endpoint.",
			Type:            settings.Toggle,
			Default:         false,
			RequiresRestart: true,
		},
		"plugin_pprof_enabled": {
			ID:    "plugin_pprof_enabled",
			Label: "Plugin profiling",
			Description: "Enable unauthenticated plugin profiling on 127.0.0.1 after restarting Omniview. " +
				"Captures can expose sensitive process data. Do not forward these endpoints.",
			Type:            settings.Toggle,
			Default:         false,
			RequiresRestart: true,
		},
		"pprof_port": {
			ID:              "pprof_port",
			Label:           "Profiling port",
			Description:     "Local pprof port after restarting Omniview. Use 0 to select an available port.",
			Type:            settings.Integer,
			Default:         defaultPprofPort,
			Validator:       validatePprofPort,
			RequiresRestart: true,
		},
		"registry_url": {
			ID:          "registry_url",
			Label:       "Registry URL",
			Description: "Base URL for the plugin registry API. Change this to point to a staging or self-hosted instance.",
			Type:        settings.Text,
			Default:     DefaultRegistryURL,
		},
		"registry_public_key": {
			ID:    "registry_public_key",
			Label: "Signing key",
			Description: "Hex-encoded Ed25519 public key used to verify plugin artifacts. Leave empty to use " +
				"the built-in key; set it when the registry URL points to a staging or self-hosted instance " +
				"that signs with its own key.",
			Type:    settings.Text,
			Default: "",
		},
		"gopath": {
			ID:          "gopath",
			Label:       "Go",
			Description: "Path to the Go executable.",
			Type:        settings.Text,
			Default:     "",
			Validator:   validateGoExecutable,
			FileSelection: &settings.SettingFileSelection{
				Enabled:      true,
				AllowFolders: false,
				Multiple:     false,
				Extensions:   nil,
				Relative:     false,
				DefaultPath:  "",
			},
		},
		"pnpmpath": {
			ID:          "pnpmpath",
			Label:       "pnpm",
			Description: "PNPM binary for standalone plugin development. Named workspaces require their owned launcher; select native pnpm with OMNIVIEW_PNPM_EXECUTABLE when starting the workspace instead.",
			Type:        settings.Text,
			Default:     "",
			FileSelection: &settings.SettingFileSelection{
				Enabled:      true,
				AllowFolders: false,
				Multiple:     false,
				Extensions:   nil,
				Relative:     false,
				DefaultPath:  "",
			},
		},
		"nodepath": {
			ID:          "nodepath",
			Label:       "Node",
			Description: "Path to the Node executable.",
			Type:        settings.Text,
			Default:     "",
			FileSelection: &settings.SettingFileSelection{
				Enabled:      true,
				AllowFolders: false,
				Multiple:     false,
				Extensions:   nil,
				Relative:     false,
				DefaultPath:  "",
			},
		},
	}, developerRows()...),
}
