# Migrate host names from marketplace to registry

The host now says "registry" where it said "marketplace". Every caller moved in the same change and no alias is kept. Wails bindings were regenerated with `task bindings`.

| Before | After |
| --- | --- |
| `backend/pkg/plugin/marketplace_registries.go`, `marketplace_registry_service.go` and their tests | `registries.go`, `registry_service.go` and `registries_test.go`, `registry_overlap_test.go`, `registry_selection_test.go` |
| `plugin.MarketplaceRegistry`, `MarketplaceRegistryList` | `plugin.Registry`, `RegistryList` |
| `plugin.MarketplaceRegistryService`, `NewMarketplaceRegistryService`, `EventMarketplaceRegistriesChanged` | `plugin.RegistryService`, `NewRegistryService`, `EventRegistriesChanged` |
| `MarketplaceRegistryService.GetMarketplaceThemePresentation`, `GetMarketplaceThemeImage` | `RegistryService.GetRegistryThemePresentation`, `GetRegistryThemeImage` |
| `plugin.MarketplaceRelease`, `MarketplaceReleaseHistory` | `plugin.RegistryRelease`, `RegistryReleaseHistory` |
| `ServiceWrapper.InstallMarketplaceRelease` | `ServiceWrapper.InstallRegistryRelease` |
| `ServiceWrapper.GetMarketplaceReleaseHistory`, `Manager.GetMarketplaceReleaseHistory` and the binding `PluginManager.GetMarketplaceReleaseHistory` | `ServiceWrapper.GetBuiltinRegistryReleaseHistory`, `Manager.GetBuiltinRegistryReleaseHistory` and `PluginManager.GetBuiltinRegistryReleaseHistory`. It reads the built-in registry; `RegistryService.GetRegistryReleaseHistory` is the separate call that reads any configured source. |
| `ServiceWrapper.AuthorizePrivateMarketplace` | `ServiceWrapper.AuthorizePrivateRegistry` |
| `registry.ErrMarketplaceChanged`, `ErrInvalidMarketplaceKey`, `ErrMarketplaceThemeUnsupported`, `ErrMarketplaceThemeImageInvalid` | `registry.ErrRegistryChanged`, `ErrInvalidRegistryKey`, `ErrRegistryThemeUnsupported`, `ErrRegistryThemeImageInvalid` |
| `coresettings.DefaultMarketplaceURL` | `coresettings.DefaultRegistryURL` |
| `internal/auditgate/policy.json` rows for the names above | The same rows under the new names |
| Bindings `marketplaceregistryservice.ts` and the models `MarketplaceRegistry`, `MarketplaceRegistryList`, `MarketplaceRelease`, `MarketplaceReleaseHistory` | `registryservice.ts` and `Registry`, `RegistryList`, `RegistryRelease`, `RegistryReleaseHistory` |
| `ui-next/shell/plugins-page/marketplace.ts` and its exports (`useMarketplace`, `marketplaceKey`, `marketplaceReadOptions`, `watchMarketplaceCache`) | `registry.ts`, `useRegistryCatalog`, `registryKey`, `registryReadOptions`, `watchRegistryCache` |
| `PluginsPageDeps.marketplace` (`host.ts` key `marketplace`), the `Marketplace` and `MarketplaceRegistryRef` types, `openThemeMarketplace` | `PluginsPageDeps.registry`, `RegistryClient`, `RegistryRef`, `openThemeRegistry` |
| The Plugins page source `'marketplace'` and the label "Marketplace" | The source `'registry'` and the label "Registry" |
| `List` props `marketChoice` and `onMarketChoice` (`ui-next/shell/plugins-page/List.tsx`) | `listingChoice` and `onListingChoice`: the listing chosen in the Registry list, not the registry chosen in its picker |
| The settings labels "Marketplace URL" and "Marketplace Signing Key" | "Registry URL" and "Registry Signing Key" |
| The setting `developer.marketplace_url` | `developer.registry_url` (`internal/settings/developer.go`). Nothing reads the old key; see below. |
| The built-in registry's id `marketplace` and its name "Omniview Marketplace" | The id `registry` (`primaryRegistryID` in `backend/pkg/plugin/registries.go`, `DEFAULT_REGISTRY_ID` in `ui-next/shell/registryDirectory.ts`) and the name "Omniview Registry". Nothing reads the old id; see below. |

## Stored values that are not carried over

Two values that the host stored under the old names are not migrated and not read under the old names.

A saved custom registry URL is not carried over and must be set again. The host ignores the persisted `developer.marketplace_url` and uses the default registry URL until the person sets "Registry URL" (`developer.registry_url`) again, so a staging or self-hosted registry needs that setting after the upgrade.

A plugin installed from the built-in registry before this change keeps `registryID` `marketplace` and the registry name "Omniview Marketplace" in its install receipt. The host does not read that id as the built-in registry. It treats it as a registry that is not configured, as it does for a private registry that was removed. The plugin still loads and runs, but it shows no updates and cannot be updated, switched or reinstalled in place until it is uninstalled and installed again:

- Installed offers it no update and no release list, and its source reads "Omniview Marketplace" with the registry URL. In the Registry list it reads as installed from another registry, and Install, Update and Switch channel stay off with "This plugin is installed from Omniview Marketplace. Manage that installation in Installed."
- The host refuses `InstallRegistryRelease` with "Installed plugin belongs to another registry", and `InstallPluginVersion` and `InstallPluginChannelVersion` with "Registry changed". Both answer `omniview:plugin/selection-changed` (HTTP 409). It never installs from the built-in registry in its place.
- On a feature-channel build the startup channel sync logs "failed to sync plugin release channel" for the plugin and tries again at the next start.
- Uninstall the plugin and install it again. The new receipt holds `registry`, and updates work as before.

## Plugin ids follow one rule

The host checks the `id` of `plugin.yaml` with `ident.CheckPluginID` (plugin SDK `pkg/ident`) wherever an id comes in: an archive, a registry install or update, a local file or folder, a development link, a built-in, and the load of an installed plugin. `omniview-dev plugin verify` applies the same rule.

The rule:

- lower case letters, digits, hyphens and dots, with no two dots in a row;
- starts and ends with a letter or a digit;
- at most 63 bytes;
- no underscore;
- not `omniview`.

| Id | Result |
| --- | --- |
| `kubernetes`, `acme-widgets`, `acme.widgets`, `acme-widgets.v2`, `w1` | accepted |
| `acme_widgets`, `omniview_dev` | refused: an id has no underscore (the host tool `omniview_dev_plugins` and the tools `<plugin>_<tool>` are told apart by that) |
| `Acme` | refused: lower case only |
| `-acme`, `acme-`, `acme..widgets` | refused: the form |
| 64 bytes or more | refused: length |
| `omniview` | refused: "This plugin ID is reserved for the host." (the only id that keeps this sentence) |

Each refusal is one fixed sentence of the rule that never holds the id.

### What happens to a plugin that is installed under a refused id

It is not removed and nothing of it is changed.

- It is listed on the Plugins page as failed, with the sentence "This plugin's id is not valid for this version of Omniview" and the rule. No Retry is offered; Uninstall is.
- It does not start, and a development link does not start its dev server.
- Its files, its data, its settings, its stored credentials and its record in the plugin state file are left as they were. Turning it off and on again changes only whether it is enabled.
- It can still be uninstalled. Uninstalling it erases its data as for any plugin. The host first records the refused id in `refused_plugin_ids.json` in its state folder; if it cannot, the plugin stays installed and the uninstall says so ("Plugin was not uninstalled").
- Its assets are not served and its interface is not loaded. A request for the assets of an id that differs from it only in letter case gets nothing from its folder either.
- The MCP relay's saved grants for a tool named `<plugin>_<tool>` that such a plugin could have owned (a global override or a tool of a saved preset saved before this change) are kept in the relay's settings file, applied to nothing, and listed as "Saved for a plugin that can no longer be loaded". A plugin whose id follows the rule and has a tool of the same name does not inherit them. Denials and required confirmations of those tools stay in force. The AI tools settings page offers to remove them; the removal is asked of the person in the app window. The refused id is kept until the relay has saved this in its settings file, also after the plugin is uninstalled.
- If the host cannot read `refused_plugin_ids.json` (it is damaged, or larger than 256 ids or 384 KiB), the relay applies no saved grant that does not record its plugin (every grant saved before this change) until it can, and the AI tools settings page says so. Grants that record their plugin are applied as usual.

A release of the plugin with an id that follows the rule is a new plugin: it is installed as a separate installation, and no data is moved from the old one. An id that differs from an installed plugin's id only in letter case is refused before any file is touched ("Another installed plugin uses this folder name. Uninstall it first."), because on some file systems the two would share one folder.

None of the plugins that Omniview ships (`kubernetes`, `aws`, `containers`, `vault`) has an id that is refused.

### Names an agent sees

Tool names are `<plugin>_<tool>` as before. Prompt names are now `<plugin>_<name>` with no doubling of underscores (an id has none), and the host's own prompts are `omniview_<name>`. A provider of resources or prompts names its plugin: `ident.HostPlugin` for the host's own, never an empty string.

## The plugin development guide

`docs/plugin-development.md` is deleted. Start at the SDK [quickstart](https://github.com/omniviewdev/plugin-sdk/blob/main/docs/quickstart.md); [plugin layout and entry](https://github.com/omniviewdev/plugin-sdk/blob/main/docs/plugins/layout.md) carries the backend material that still holds. The host keeps one page for each part of a plugin that it draws or offers: [settings](settings.md), [graph hints](graph-hints.md) and [actions](../actions/AUTHORING.md).
