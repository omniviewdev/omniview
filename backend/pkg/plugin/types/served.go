package types

import "github.com/omniviewdev/plugin-sdk/pkg/types/capability"

// HostServes reports whether this host serves anything for a capability on the SDK's list. A plugin may declare and report
// one the host knows and does not serve yet: its start goes on, nothing is started for it, it is never active, and nothing
// that waits for a plugin's capabilities waits for it. The host serves no signals lane and reads no agent content yet.
func HostServes(c capability.Capability) bool {
	switch c {
	case capability.Agent, capability.Signals:
		return false
	case capability.Resource, capability.Exec, capability.Networker, capability.Log, capability.LogV2, capability.Metric,
		capability.Settings, capability.Credential, capability.UI, capability.Visuals, capability.Themes, capability.Checks:
		return true
	}
	return false
}
