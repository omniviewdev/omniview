package types

import "github.com/omniviewdev/plugin-sdk/pkg/types/capability"

// HostServes reports whether this host serves anything for a capability on the SDK's list. A plugin may declare and report
// one the host knows and does not serve: its start goes on, nothing is started for it, it is never active, nothing that
// waits for a plugin's capabilities waits for it, and the window says so. The host reads no agent content yet, and reads
// logs through signals alone.
func HostServes(c capability.Capability) bool {
	switch c {
	case capability.Agent, capability.Log, capability.LogV2:
		return false
	case capability.Resource, capability.Exec, capability.Networker, capability.Metric,
		capability.Settings, capability.Credential, capability.UI, capability.Visuals, capability.Themes, capability.Checks,
		capability.Signals, capability.Views:
		return true
	}
	return false
}
