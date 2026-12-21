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

## The plugin development guide

`docs/plugin-development.md` is deleted. Start at the SDK [quickstart](https://github.com/omniviewdev/plugin-sdk/blob/main/docs/quickstart.md); [plugin layout and entry](https://github.com/omniviewdev/plugin-sdk/blob/main/docs/plugins/layout.md) carries the backend material that still holds. The host keeps one page for each part of a plugin that it draws or offers: [settings](settings.md), [graph hints](graph-hints.md) and [actions](../actions/AUTHORING.md).
