# Settings redesign H1: host plugin-settings snapshot carries pages and groups

Worktree: `../worktrees/settings-h1` (branch `wip/settings-h1`, from `origin/main` `ddadd2c3e`).

2026-12-20: **Temporary `replace` in `go.mod`.** `github.com/omniviewdev/plugin-sdk => /Users/joshuapare/Repos/omniviewdev/worktrees/wip-settings-s1b` (SDK commit `4f65971` on v0.53.0, which adds `CategoryLister`/`ListCategories`). The SDK release v0.54.0 (S2) is not tagged. **To be swapped for v0.54.0:** delete the `replace` and run `go get github.com/omniviewdev/plugin-sdk@v0.54.0`. Do not merge with the replace in place.

2026-12-20: Goal: a plugin's settings snapshot returns the pages, groups and order the plugin declared, instead of one `plugin` page.

- `Plugins.Snapshot` (`backend/pkg/settings/service.go`) returns `[]pkgsettings.Category`, the plugin's pages in declared order; the first is the root page, id `plugin`. `GetSnapshot` for a plugin scope keys each page by its id in `Categories`, so a reader of `categories.plugin` still finds the root. Sorting is the reader's (`order`, then label), as pages sit in a map.
- The controller (`backend/pkg/plugin/settings/controller.go`) asserts the provider to `sdksettings.CategoryLister` once, at hydration, and keeps the declared pages (metadata and setting ids, no values) in `pageCache`, with the same life as `schemaCache`: a stopped plugin's pages still render grouped; a destroyed or restarted plugin's are dropped. A provider without `CategoryLister`, one whose `ListCategories` fails, or one that declares no page gets one `plugin` page ("Plugin") holding every setting, as before. `ListSettings` stays the authority for each setting's metadata; a page contributes only membership. A setting two pages declare belongs to the first. A stored value no page declares (it is credential-class) goes to the root page, redacted.
- Redaction (`redaction.go`): every new field is deep-copied through the SDK's `Category.Clone` (no aliasing of `min`/`max`/`step`, keywords, conditions, groups). A condition (on a setting or a group) that names a secret setting anywhere in its tree is dropped whole, because it carries the compared value (`settingsservice.WithoutSecretConditions`); "secret" is judged against every setting of the plugin, not the page. A secret setting also loses its `placeholder`. The same drop applies to host-scope snapshots.
- Host scope (`GetSnapshot`) now copies `parent`, `order`, `keywords`, `groups`, `page`, `pageOnly` from the declared category.
- Bindings regenerated with `task bindings` (`plugin-sdk/settings` models). `ui-next/shell/settings/model/types.ts`: wire types only (`HostSetting`, `HostOption`, `HostCategory`, new `HostGroup`, `HostCondition`). The adapter is H2.

2026-12-20: Divergences from the plan.
- The plan names `plugin_schema.go` for persisting category metadata. Not done: the remembered schema in `internal/settings/store/plugin_schema.go` is deliberately only the ids of ordinary settings, never a label, and after a host restart a stopped plugin has no labels or settings to group. The in-memory page cache is what "a stopped plugin keeps its groups" means here. A plugin that has not started in the session still shows the stub page of its stored values.
- `RedactSettingsSchema` has no logger, so a dropped condition is not logged.
- The plan sketch has `Snapshot` return one category; it returns the page list, the smallest change that carries several pages. Every existing test now reads the root page through `rootSnapshot`.
