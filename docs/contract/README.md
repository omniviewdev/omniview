# The Omniview contract

What a plugin may depend on, how each dependency is numbered, and how a break is made. The rule is **one major per contract, no shims**: the host offers exactly one major of each surface it owns, a break is a new major with the old one deleted, and a plugin that does not fit is refused with the exact reason.

**Status.** K0, K1 and K2 landed. K0 lays down the model, the migration log, the support list and the three format schemas. K1 and K2 are in the plugin SDK: one manifest type and one id rule, and `plugin-sdk/pkg/contract` with the table of wire versions, the SDK's contract index and snapshots, the change-control test and the tier 1 checker. The host's index holds its TypeScript entries, the kit, the React modules, the extension manifest, the kit's CSS tokens and what a contributor's role modules may import (`backend/internal/contractindex/`). The modules the host shares with a bundle are written once, in the generator's table; `ui-next/plugins/loader/specifiers.ts` and the vite plugin's list are generated from it. The host accepts a plugin's `contract.json` in every archive, leaves it in the installed package and reads it nowhere; the `ov plugin pack`, `verify` and `describe` commands that write and check it are the SDK's part of K4. The install and load gates arrive in later phases (K5 to K10). Until they land, the host refuses no plugin because of this folder.

Files:

- [`MIGRATING.md`](MIGRATING.md): one entry per breaking change, with an entry template.
- [`extensions.md`](extensions.md): what a later version may add to `extensions.v2.json`, and what needs a new document.
- [`support.yaml`](support.yaml): the supported host builds and the first-party plugins, with their pins.
- JSON Schemas for the three formats, in the plugin SDK repository under `schema/contract/` beside `schema/theme/`: `index/v1.json`, `facts/v1.json`, `verify-report/v1.json`, each with `examples/`.

## What "stable" means here

A stable contract is one whose changes are always visible, numbered and checked, not one that never changes. Compatibility comes from proving, before anything runs, that a plugin's facts fit the host's index. No adapter, version switch or dual decoder is written to keep an old plugin alive.

## The model

Everything a plugin can depend on is a **surface** with an id `owner/name@major`, a **revision**, and a list of **items**, each tagged with the revision that introduced it. A plugin is compatible with a host when, for every surface it uses, the majors are equal and the host's revision is at least the plugin's required revision.

| Term | Meaning |
| --- | --- |
| Surface | One versioned thing: a gRPC service, a wire format inside `bytes`, a TypeScript entry point, a shared module, a data-file format, an extension protocol, a manifest schema. |
| Owner | `host`, `sdk`, or a plugin id. Only the owner may change a surface. Plugin-owned surfaces (a protocol one plugin offers to others) follow the same rules. |
| Major | Changes only on a break. Native spellings map to it: `tools.v3` is `sdk/tools@3`, `omniview.view/v1` is `host/view-document@1`. Plans spell versions `.vN`, `/vN`, `@N` and npm semver; they keep their spelling and the index maps each to one surface id. |
| Revision | A counter per major, starting at 0, bumped by the snapshot generator when items are added. Never typed by hand. A telemetry frame `major.minor` maps to major and revision. |
| Item | The unit a plugin can use: an RPC, a message field, a JSON property, a TypeScript export or member, a trait, a capability, a protocol method. Each item has a key such as `op:ancillary.describe` or `export:DataTable`, and a `since` revision. |
| Direction | `provided` (host or SDK supplies, the plugin consumes, such as a kit export) or `produced` (the plugin supplies, the host consumes, such as a contribution object). Direction decides which changes break. |
| Required revision | For each surface, the highest `since` over the items the plugin's facts list. Computed, never declared. |

Not surfaces: the Wails bindings and `@omniviewdev/runtime/api` are host-internal and may change freely. Nothing of the old UI or its theme engine is indexed or checked.

## How changes work

1. **One major per host-owned surface.** The host offers `host/ui-contribution@1` or `@2`, never both. The same holds for SDK wire surfaces the host consumes (`sdk/resource@4`). There is no support window.
2. **Additive change is a new revision.** Adding an optional field, method, export or trait bumps the revision. Old plugins keep working because they never use the new item. A plugin that uses it records the revision it needs, so an older host refuses it with an exact reason instead of failing later. The one exception is what a host reads of `extensions.v2.json` and its role modules: there a later addition is left out by the part it is in, and a new import path of a role module needs a new document ([`extensions.md`](extensions.md)). A view file is read the same way: a section with a kind, member, cell, unit or role that the host does not know is left out, the plugin's page says so and the rest is drawn. The conditions and the identity are never left out, and an unknown member of the view itself, or a view with no section left, refuses the file: the host draws its own Overview. `ov view check` calls each of these an error.
3. **A break is a new major in the same release, with the old one deleted.** The change lands with the major bump, the deletion of the old major's code, every first-party plugin updated in the same release train, and one entry in [`MIGRATING.md`](MIGRATING.md). The contract test, an ordinary Go test in each repo's existing test run, refuses a break that lacks the bump.
4. **Outside plugins get a precise refusal, not a shim.** An old plugin is refused at listing, install and load with the surface, its major, the host's major and the migration entry's link. The author rebuilds against the new SDK; the checker names the items to change.
5. **Facts, not declarations.** What a plugin needs is computed from what it imports and calls at build time. Nobody types a version range, so ranges cannot be wrong. This replaces `min_ide_version` and `max_ide_version`.
   One declaration is in force beside the facts, for what they cannot say (a change in what the host does, with no new item): a plugin author may write `min_ide_version: 0.37.0` in `plugin.yaml`. The host refuses to install or start that plugin where it is older, with `<plugin> needs Omniview 0.37 or newer`. A build that is not a stable release is compared as the release its source holds (`internal/version`). An archive without the key is never refused for it, and Omniview 0.36 and older ignore it. The plugin's SDK has to know the key: up to v0.69.0 the SDK in the plugin's process ends it at a key that it does not know, which `ov plugin pack` refuses to package. From the SDK that has the key, the process leaves an unknown key out; the host and `ov plugin pack` stay strict.
6. **Refuse only on proof.** A gate refuses when the facts prove a mismatch. A plugin published without facts is reported as unverified, never as incompatible.
   The app refuses on the report's `fit` (too new, too old, missing), not on its verdict. Its fit is unknown, and the plugin is taken as before, where `contract.json` is absent, cannot be read, or is of another plugin, version or `plugin.yaml`, and where all that is wrong is a surface that another plugin owns. A package that does not fit is refused after it is unpacked and before anything of the installed version is stopped; a file is refused before the install question (`contractindex.Judge`). An installed plugin is judged the same way from the `contract.json` in its folder before its process starts, after the app was updated or taken back; a plugin linked from a folder is not judged, and one that reads through a refused plugin waits for it.
7. **Generated, never hand-kept.** The index, the facts, the snapshots, the TypeScript and Go declarations, the specifier list and the compatibility tables are generated, each with a drift test in a test run that already exists.
8. **One checker at every gate.** The CLI, the matrix script, publish, host listing, install, load and auto-update all call `pkg/contract`, so there is one wording set for every reason.

What counts as a break is decided by direction. For **provided** items, removing an item, narrowing a return type, adding a required parameter or making an optional input required breaks; adding does not. For **produced** items, adding a required field the host demands breaks; removing an optional field the host reads, or widening what the host accepts, does not.

Kit sits at npm 0.7.x and so starts at `host/kit@0`. Under semver a 0.x minor may break; here it may not. A break in kit is a move to `@omniviewdev/kit` 1.0.0 and `host/kit@1`.

## The three formats

Each format has a JSON Schema in the plugin SDK repository (`schema/contract/<name>/v1.json`) and generated examples next to it. Writers are generators; no file is edited by hand.

| Format | Id | What it is | Where it lives |
| --- | --- | --- | --- |
| Contract index | `omniview.contract-index/v1` | Every surface one host or SDK build offers, each with a major, a revision, a kind, a direction and its items. | Committed and embedded in each build (`backend/internal/contractindex/index.json` in the host, `pkg/contract/index.json` in the SDK), so the file at a release tag is that release's index. |
| Plugin facts | `omniview.plugin-facts/v1` | `contract.json` in each plugin archive: the surfaces the plugin uses (major, required revision, exact items) and offers, plus its build record. Written by `ov plugin pack`. | Inside the plugin archive, covered by the archive checksum and signature. |
| Verify report | `omniview.verify-report/v1` | The checker's result: subject, target build, tier, verdict (`pass`, `fail`, `unverified`) and findings. One shape for the CLI, the matrix script, install dialogs and the registry. | Printed by `ov plugin verify --format json`; one per matrix cell. |

Field notes:

- **Index `build.commit`** is optional. A commit cannot contain its own hash, so the committed index has no `commit`; the build stamps it. A verify report's `target.commit` is present when the index that was used carried one.
- **Index `kind`** is a non-empty list of unique kinds, because one surface can be several things at once (for example `wire-json` and `proto`, or `proto` and `traits`).
- **Facts `built.sdk`** is the SDK module version from Go build info, or `(devel)` for a development build such as devsdk workspace mode.
- **Facts `uses[].required`** equals the highest `since` of the listed items in the index. The schema tests check this over the examples.
- **Facts `uses[].digest`** is optional and **reserved for permissions Z2**, which adds the access scopes to the facts as a `host/access@1` entry in `uses`: the requested scopes are its `scope:` items and `digest` is the digest of that scope set. Nothing writes it before Z2.

The committed snapshots live next to the index: `pkg/contract/snapshots/` in the SDK and `backend/internal/contractindex/snapshots/` in the host, one file per surface (`host__kit@0.json`). A reviewer sees every contract change as a diff of these files, and a test fails when the generated file differs from the committed one. The host's files hold its own surfaces only; `contractindex.Index()` adds the SDK's rows. To regenerate them, run `api:update` for the package whose API changed, then `pnpm --filter @omniviewdev/runtime run contract:update`. The generator refuses a removed item, and a new required member of a shape that a plugin supplies (the types the host supplies are named in the surface table, `scripts/contract-index.ts`; an unnamed type counts as a plugin's). It also refuses a revision that `origin/main` already has with other content: rebase onto the change that landed, take its snapshot unchanged, run `api:update` then `contract:update`, and the result has the next revision. An owner-approved removal (`approvedRemovals`) names an export, a type, or one member (`Row.label`).

**The package says which app it is.** `@omniviewdev/runtime` carries the host's index as `dist/contract/{index.json,snapshots/}`. A published package has its version as the build's; a build from a checkout says `dev`. Beside it, `dist/contract/app.json` holds that `version`, `comparesAs` (the release that the app compares itself as with `min_ide_version`, from `internal/version`) and `sdk` (the plugin SDK that `go.mod` names), and `dist/contract/sdk/pkg/contract/` holds that SDK's index and snapshots. So a plugin can be checked against the app of its runtime without a checkout and without Go: `ov plugin verify <archive> --host <dist/contract> --host-sdk <dist/contract/sdk>`. The build asks Go for the last two (`packages/omniviewdev-runtime/scripts/copy-contract.ts`); with no Go it leaves them out, and the npm publish workflow refuses such a package.

**The shared revision.** The check in `contract:update` is the only guard against two changes claiming one revision, and no CI job runs it. It compares with the `origin/main` that the checkout last fetched, and is skipped where there is none. It cannot see another open branch, or a change that landed after the last fetch: two branches regenerated side by side both pass, and merging them can combine their items under one revision. So it is a rule of landing: after another contract change lands, the next one fetches, rebases and runs `contract:update` again before it merges.

**Tier 2: what the snapshots do not see.** Items are names, so the generator passes these changes, and only the tier 2 type check finds them: a changed type, `readonly`, a default, a value added to or removed from a literal union, an index signature, an optional member that becomes required, a member that one overload or one branch of a union without a discriminant loses while another keeps the name, and the members of a type imported from a package other than the host's own entries.

### Where facts come from

| Source | Yields |
| --- | --- |
| Go binary in describe mode (`OMNIVIEW_DESCRIBE=1`, package time only) | Which backend surfaces and items the plugin registered. |
| Go build info of each arch binary | SDK module version, which keys the SDK release's published index, so a plugin cannot claim a version its SDK does not serve. |
| The UI bundle (`omniviewBundleV1()`) | Shared specifiers and named imports, and member accesses on contract types. |
| Data files (placements, views, check packs, theme, extension manifest) | Data-file surfaces and the revision each file needs. |

A data-only or UI-only plugin has no binary: its facts have no `built.sdk` and list only the surfaces it uses.

## The checker

`plugin-sdk/pkg/contract`, with three tiers sharing one report format. Tier 1 compares facts with an index and runs at every gate. Tiers 2 (type-check the UI against the target host's published declarations) and 3 (run the real plugin in a headless host) run in the hand-run matrix script and in `ov plugin verify` on the author's machine.

| Rule | Severity | Fires when |
| --- | --- | --- |
| `K001` surface-missing | error | The plugin uses a surface the host does not offer. |
| `K002` major-mismatch | error | Majors differ. |
| `K003` revision-too-old | error | The host's revision is below the required one. |
| `K004` item-missing | error | An item in the facts is absent from the index at that major. |
| `K005` facts-mismatch | error | Build info or `GetInfo` disagree with the facts. |
| `K006` capability-mismatch | error | The manifest, facts and `GetInfo` capability sets differ. |
| `K007` facts-absent | info | The archive has no `contract.json`. Never a refusal. |
| `K008` owner-waiting | error | A plugin-owned surface the plugin uses is not installed, or is at another major. |
| `K009` manifest-invalid | error | `plugin.yaml` fails `schema/plugin/v1.json`. |
| `K010` data-file-invalid | error | A declared data file fails its schema. |
| `K011` type-error | error (tier 2) | `tsc` against the target declarations fails. |
| `K012` probe-failed | error (tier 3) | A conformance probe fails. |

The plan writes K007 as "notice", a word that is not on the one severity scale (`error`, `warning`, `info`, the scale the theme lint report uses), so K007 is `info` here (see the decisions below).

## Where the gates run

Plugin build (`ov plugin pack`), publish, registry listing, install (every path, no bypass flag), load (build info before start, `GetInfo` after), auto-update, and host upgrade (every installed plugin is checked once against the new index). All call the same tier 1 check.

## Supported builds

[`support.yaml`](support.yaml) defines "supported" once: the latest stable and previous stable host, the feature channel head and `main`, and the first-party plugins (Kubernetes, Vault, workspace-probe, testbench) at their latest published version and their branch head. The hand-run matrix script (`scripts/compat-matrix.sh`, K7) checks every plugin row against every host column; a red cell in a release column blocks that release, and a red cell under the previous stable column only reports.

## Decisions and proposed answers

Answers to the plan's open questions as of Dec 14, 2026. **Decided** means Joshua decided it; **Settled** means the cross-plan linking pass (Dec 13) settled it; **Proposed** is the plan's proposed answer, used until Joshua overrules it.

| # | Question | Answer | Status | Blocks |
| --- | --- | --- | --- | --- |
| Q1 | Is "one major per host-owned surface, no support window" the rule even once outside plugins exist? | Yes. Outside authors get exact refusals, migration entries, the published index for their CI and a release-day verdict from the registry. A window would need adapter code. | Proposed | K0 |
| Q2 | Where does `pkg/contract` live? | The SDK, `plugin-sdk/pkg/contract`: the host already imports the SDK, plugins already have it, and the checker must match the SDK version a plugin was built with. | Proposed | K2 |
| Q3 | Revision numbers: generated counters or release versions? | Generated counters per major. A counter moves only when that surface grows. | Proposed | K2 |
| Q4 | Trait spelling: resource traits are camelCase, credential traits dotted. | Dotted everywhere, since trait keys become item keys. A breaking rename done once in K2 with first-party plugins in lockstep, and a migration entry. | Proposed | K2 |
| Q5 | Kit and runtime sit at npm 0.7.x. | Move kit and runtime to 1.0.0 at K3 so npm tooling sees breaks as majors. Major 0 in the index until then. | Proposed | K3 |
| Q6 | UI placements C6 renames `ui/v2` to `ui/v1`. | No. `ui/v2` stays and C6 is deleted; the loader refuses `ui/v1` as the old runtime, so old bundles fail loudly. Docs that say `ui/v1` are fixed instead. | Settled (D12) | |
| Q7 | Theme decision 10 and the retired `theme:` key. | The key was renamed to `accent` in SDK v0.39.0 and is refused, never accepted. A plugin that still has it fails with K009. One migration line. | Settled (D11) | |
| Q8 | Checks `requires.engine` and `requires.plugins` version ranges. | Computed `uses` entries (K8). No ranges anywhere. | Settled (D7) | |
| Q9 | The registry server stores and filters on `min_ide_version`. | The server stores `contract.json` per version and returns it in listings; the host never relies on its filtering. Needs whoever owns the server. | Proposed | K6 |
| Q10 | Published plugin versions without facts. | Mark them unverified (K007) at listing; the registry runs tier 3 once against current hosts and, where it fails, delists the version from "compatible" with the reason. No code path keeps them working. | Proposed | K6 |
| Q11 | Should describe mode exist at all? | Yes, only in `ov plugin pack` and the tier 3 harness, never on a user's machine. | Proposed | K4 |
| Q12 | Which hosts are "supported" in the matrix? | Latest stable, previous stable, feature channel head, `main`. Plugin releases are blocked only by red cells under the latest stable and feature channel; the previous stable column reports. | Proposed (recorded in `support.yaml`) | K7 |
| Q13 | Does the old SDK plan `20-sdk-protocol-versioning.md` go away? | Mark it superseded in K0 and keep its support-window analysis as background only. The plan also proposes deleting its unimplemented adapter design; K0 marks it as not built and does not delete sections. | Proposed | K0 |
| Q14 | Should unsigned local-file and dev-link installs be checked? | Yes: tier 1 on every path with no bypass flag. Every host build embeds its own generated index and the dev loop regenerates the plugin's facts on each rebuild. | Proposed | K5 |
| Q15 | The access scopes surface: `omniview/access@1` or `host/access@1`? | `host/access@1`, so the owner part of a surface id keeps meaning host, SDK or a plugin id. | Decided Dec 14 (Joshua) | |
| Q16 | One `ov` CLI replaces `ov-theme` and `omniview-dev theme`? | Yes: one binary `plugin-sdk/cmd/ov` with `ov theme`, `ov agent` and `ov plugin` groups; this plan's commands are `ov plugin pack`, `ov plugin verify` and `ov plugin describe`. | Decided Dec 14 (Joshua) | |
| Q17 | Tool catalog TC1 deletes `pkg/v1/tools`. | Yes: `sdk/tools@3` leaves the index in TC1 and no surface replaces it. | Decided Dec 14 (Joshua) | |

Other decisions this model relies on, all decided Dec 14: host ids take the form `omniview/<area>.<verb>.v1`; one severity scale across checks, signals and actions; the Marketplace names become registry names with no alias.

Severity in the report schema is `error`, `warning` or `info`, the scale the theme lint report already uses and the checks plan proposes. The signals plan owns the single cross-area scale (decided Dec 14); if it differs, the schema changes once in the same change that moves the other reports. This is **Proposed**.

The shape of `subject` (plugin id and version) and `target` (the build record of the index that was used) in the verify report, and the item key prefixes in the index, are **Proposed** in K0; the plan names the report's fields but not their inner shape.
