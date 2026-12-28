package devworkspace

import (
	"os"
	"time"
)

// LaunchPreferences are creation defaults, not a saved launch or protocol proof.
// In particular these cannot authorize restart or edit --apply.
type LaunchPreferences struct {
	Mode               string        `json:"mode"`
	MCP                bool          `json:"mcp"`
	Watch              bool          `json:"watch"`
	LiveFrontend       bool          `json:"liveFrontend"`
	PluginRuntime      string        `json:"pluginRuntime"`
	IsolatedPluginHome bool          `json:"isolatedPluginHome,omitempty"`
	BaselineSource     string        `json:"baselineSource,omitempty"`
	BaselineVersion    string        `json:"baselineVersion,omitempty"`
	Timeout            time.Duration `json:"timeout"`
	RetiredUI          retiredMember `json:"ui,omitzero"`
}

func (o LaunchOptions) Preferences() *LaunchPreferences {
	return &LaunchPreferences{
		Mode: o.Mode, MCP: o.MCP, Watch: o.Watch, LiveFrontend: o.LiveFrontend,
		PluginRuntime: o.PluginRuntime, BaselineSource: o.BaselineSource,
		IsolatedPluginHome: o.IsolatedPluginHome,
		BaselineVersion:    o.BaselineVersion, Timeout: o.Timeout,
	}
}

func (p LaunchPreferences) options() LaunchOptions {
	var evidence LinkProtocolEvidence
	return LaunchOptions{
		Mode: p.Mode, MCP: p.MCP, Watch: p.Watch, LiveFrontend: p.LiveFrontend,
		PluginRuntime: p.PluginRuntime, BaselineSource: p.BaselineSource,
		IsolatedPluginHome: p.IsolatedPluginHome, LinkEvidence: evidence,
		BaselineVersion: p.BaselineVersion, Timeout: p.Timeout,
	}
}

const preferencesFile = "launch-preferences.json"

func writeLaunchPreferences(w Workspace, p *LaunchPreferences) error {
	if p == nil {
		return nil
	}
	if err := p.options().Validate(); err != nil {
		return err
	}
	return saveLaunchJSON(launchPath(w, preferencesFile), p)
}

// LaunchDefaults prefers a real launch; never fall back on an unreadable record.
func LaunchDefaults(w Workspace) (LaunchOptions, error) {
	o, err := LoadLaunchOptions(w)
	if !os.IsNotExist(err) {
		return o, err
	}
	var p LaunchPreferences
	if err = readLaunchJSON(launchPath(w, preferencesFile), &p); err != nil {
		return o, err
	}
	return p.options(), nil
}

// ValidateProof checks explicit evidence before any mutation or implicit lookup.
func (o LaunchOptions) ValidateProof() error { return o.LinkEvidence.validate() }
