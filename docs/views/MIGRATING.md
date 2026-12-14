# Migrate views

Each entry names what was removed, why, and what replaces it.

## Resource component descriptors removed from the host

Removed:

- Wails service `backend/pkg/plugin/ui` (`ServiceWrapper`) and its three bound methods: `GetPluginComponents`, `GetResourceComponents` and `GetResourceAreaComponent`.
- Host types `ResourceComponentStore` and `ResourceComponent`, and the `ui` plugin manager that filled them from a plugin's `components.resource` metadata.
- `@omniviewdev/runtime` exports `UIClient` (`@omniviewdev/runtime/api`), `useResourceAreaComponent`, the `ui` models namespace, and the flat models `GetPluginComponentsInput`, `GetResourceComponentsInput`, `GetResourceAreaComponentInput`, `ResourceComponent` and `ResourceComponentArea`.

Why: nothing reached them. `ui-next`, the old `ui/` and the first-party plugins never called the service, the hook or the models.

Replacement: none. A plugin that imported any of these removes the import.

`@omniviewdev/providers` drops the same surface: the `ui` export (`GetPluginComponents`, `GetResourceComponents`, `GetResourceAreaComponent`) and the `ui` model classes. There is no replacement.
