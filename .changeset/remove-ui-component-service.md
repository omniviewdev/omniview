---
"@omniviewdev/runtime": minor
"@omniviewdev/providers": minor
---

Remove the host's resource component service from `@omniviewdev/runtime` and `@omniviewdev/providers`; there is no replacement.

Breaking: `UIClient` (from `@omniviewdev/runtime/api`), `useResourceAreaComponent`, the `ui` models namespace, and the models `GetPluginComponentsInput`, `GetResourceComponentsInput`, `GetResourceAreaComponentInput`, `ResourceComponent` and `ResourceComponentArea` are no longer exported from `@omniviewdev/runtime`. `@omniviewdev/providers` no longer exports `ui` (the `GetPluginComponents`, `GetResourceComponents` and `GetResourceAreaComponent` calls) or the `ui` model classes. The host no longer binds those three methods; nothing in the host or its first-party plugins called them.
