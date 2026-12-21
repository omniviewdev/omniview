---
"@omniviewdev/runtime": minor
---

Follow plugin-sdk v0.56.0: the generated `PluginCapability` enum moves to the SDK's `pkg/types/capability` package and its members lose the `Capability` prefix.

Breaking: `PluginCapability.CapabilityResource`, `CapabilityExec`, `CapabilityNetworker`, `CapabilityLog`, `CapabilityLogV2`, `CapabilityMetric`, `CapabilitySettings`, `CapabilityTools`, `CapabilityCredential`, `CapabilityUI`, `CapabilityVisuals`, `CapabilityThemes` and `CapabilityChecks` are now `PluginCapability.Resource`, `Exec`, `Networker`, `Log`, `LogV2`, `Metric`, `Settings`, `Tools`, `Credential`, `UI`, `Visuals`, `Themes` and `Checks`. The values (`"resource"`, `"log.v2"`, and so on) and the `PluginCapability` export from `@omniviewdev/runtime/models` are unchanged.
