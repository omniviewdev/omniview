---
"@omniviewdev/runtime": minor
"@omniviewdev/vite-plugin": minor
---

Follow plugin-sdk v0.59.0: `@omniviewdev/runtime/models` gains `AgentSpec` (the manifest's `agent:` key) and `PluginCapability.Agent` and `PluginCapability.Signals`, and loses `PluginComponents`, `PluginComponentArea`, `PluginResourceComponent` and `PluginCapability.Tools`, with the retired `PluginMeta` members `dependencies`, `components`, `schema_version` and `sdk_protocol_version`. The Vite plugin's development shims export the same names.
