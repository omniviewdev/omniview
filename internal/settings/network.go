package categories

import (
	"github.com/omniviewdev/omniview/internal/netconfig"
	"github.com/omniviewdev/plugin-sdk/settings"
)

// Ids of the settings of the network category.
const (
	settingProxyMode = "proxyMode"
	settingProxyURL  = "proxyUrl"
	settingNoProxy   = "noProxy"
	settingCAFiles   = "caFiles"
)

const (
	pageGeneral        = "general"
	groupProxy         = "proxy"
	orderNetwork int32 = 20
)

// Network holds how the host reaches the network: the proxy its own requests go through (marketplace, updates, telemetry export) and the extra certificate authorities it trusts. Plugins are separate programs and make their own
// connections; these settings do not reach them.
//
//nolint:gochecknoglobals,exhaustruct // host setting declaration
var Network = settings.Category{
	ID:          "network",
	Label:       "Network & Proxy",
	Description: "How the app reaches the network",
	Icon:        "LuNetwork",
	Parent:      pageGeneral,
	Order:       orderNetwork,
	Groups:      networkGroups,
	Settings: arrange(map[string]settings.Setting{
		settingProxyMode: {
			ID:    settingProxyMode,
			Type:  settings.Text,
			Label: "Proxy",
			Description: "The proxy the app's own requests go through (marketplace, updates, telemetry export). Chart icons use their own connection and are not affected. System follows the HTTP_PROXY, HTTPS_PROXY and NO_PROXY " +
				"variables the app was started with. Plugins make their own connections and are not affected. Connections already open keep their route until they close.",
			Default: netconfig.ModeSystem,
			Options: []settings.SettingOption{
				{Value: netconfig.ModeNone, Label: "None", Description: "Connect directly"},
				{Value: netconfig.ModeSystem, Label: "System", Description: "Use the proxy environment variables"},
				{Value: netconfig.ModeManual, Label: "Manual", Description: "Use the proxy entered below"},
			},
			Validator: validateProxyMode,
		},
		settingProxyURL: {
			ID:    settingProxyURL,
			Type:  settings.Text,
			Label: "Proxy URL",
			Description: "The address of the proxy, such as http://proxy.example.com:3128. http, https, socks5 and socks5h are " +
				"accepted. A proxy that asks for a password needs the System setting; no password is kept here. Requests fail " +
				"while this is empty or not valid.",
			Default:   "",
			Validator: validateProxyURL,
		},
		settingNoProxy: {
			ID:    settingNoProxy,
			Type:  settings.Text,
			Label: "Bypass proxy for",
			Description: "Host names, domains, addresses and networks, separated by commas, that are reached directly, such as " +
				"internal.example.com, .corp.example.com, 10.0.0.0/8. Local addresses are always reached directly.",
			Default:   "",
			Validator: validateNoProxy,
		},
		settingCAFiles: {
			ID:    settingCAFiles,
			Type:  settings.Text,
			Label: "Extra CA certificates",
			Description: "PEM files of certificate authorities to trust in addition to the system's. " +
				"Certificates are always checked; this only adds authorities, such as your company's.",
			Default:         []string{},
			RequiresRestart: true,
			Validator:       validateCAFiles,
			FileSelection: &settings.SettingFileSelection{
				Enabled: true, AllowFolders: false, Multiple: true, Extensions: []string{"pem", "crt", "cer"}, Relative: false, DefaultPath: "",
			},
		},
	}, networkRows...),
}

func validateProxyMode(value any) settings.ValidationResult {
	switch value {
	case netconfig.ModeNone, netconfig.ModeSystem, netconfig.ModeManual:
		return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
	}
	return settings.ValidationResult{Valid: false, Code: "proxy_mode", Message: "Choose None, System or Manual."}
}

func validateProxyURL(value any) settings.ValidationResult {
	text, ok := value.(string)
	if !ok {
		return settings.ValidationResult{Valid: false, Code: "proxy_url_type", Message: "Enter a proxy address."}
	}
	if text == "" {
		return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
	}
	if _, err := netconfig.ParseProxyURL(text); err != nil {
		return settings.ValidationResult{Valid: false, Code: "proxy_url", Message: "Enter an address like http://proxy:3128, with no password or path."}
	}
	return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
}

func validateNoProxy(value any) settings.ValidationResult {
	text, ok := value.(string)
	if !ok || netconfig.CheckNoProxy(text) != nil {
		return settings.ValidationResult{Valid: false, Code: "no_proxy", Message: "Enter host names, domains or networks separated by commas."}
	}
	return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
}

func validateCAFiles(value any) settings.ValidationResult {
	paths, err := netconfig.ParseCAFiles(value)
	if err != nil {
		return settings.ValidationResult{Valid: false, Code: "ca_files", Message: "Add the full path of each certificate file, and no more than 16."}
	}
	for _, path := range paths {
		if fileErr := netconfig.CheckCAFile(path); fileErr != nil {
			return settings.ValidationResult{Valid: false, Code: "ca_file", Message: "A certificate file cannot be used: " + fileErr.Error() + "."}
		}
	}
	return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
}
