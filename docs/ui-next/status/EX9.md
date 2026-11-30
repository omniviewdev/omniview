# EX9 · A contribution reaches its own plugin's backend (rule 36)

- Goal: a contributed view (and later a command) reads its own plugin's data through `@omniviewdev/runtime/ui/v1`. The host hands each contribution a copy of that entry in which every plugin ID is the CONTRIBUTOR's: whatever ID a contribution passes or omits, every call is made as the contributor. It never names the owner's plugin or any other, and never receives the owner's runtime, credentials or connection object. Calls are fenced to the contributor's load and end with it; a contributor with no backend gets a sentence, attributed in the diagnostics (EX4). Decision A29 (`decisions.md`).
- Worktree: `~/Repos/omniviewdev/worktrees/ex9-own-backend`. Branch: `ext/ex9-own-backend`, cut from `origin/main` 90e6c5190 and rebased onto EX7b (e5f9b26a6, #858).
- Plan: EX9 of the extension fix plan (`~/Notes/omniview/ext-fix-plan.md`, not in the repo). Track file: `status/EX.md`. Rule 36: an independent review followed the first commit; its findings are in "Review round".
- Repos: host only (TypeScript, one fixture Go file). No SDK tag. A plugin must re-vendor the host packages to import the entry in a view (the packager now allows it).

## Log

- 2026-11-29 Host: `extensionRuntime.ts` (`contributorRuntime`), the role loader links the entry to it (views: React, JSX runtime, compiler runtime, kit and the entry; features: the entry only), `ExtensionAuthority.contributorOf` and a per-load `life` signal, `ExtensionSource.backend` from the inventory's capabilities, `ExtensionView` keeps the window's query cache and provides no plugin context.
- 2026-11-29 Packager: `module.ts` allows `@omniviewdev/runtime/ui/v1` in `views.tsx` and `features.ts`, no other path of the runtime.
- 2026-11-29 Fixture and seam: the contributor `fixture-y-peer` has a backend (the connections fixture's program, installed as it, serving one connection `tarn` from a file `connections`); its Edges tab lists its own connections, lists them again naming the owner, and asks the owner's plugin for the owner's connection; a `bare` archive (no process) shows the sentence. Four controls: `own-backend`, `owner-named`, `owner-connection`, `no-backend`.
- 2026-11-29 Docs: author reference (`extension-api-v1.md`: the two role rows, the asset table, the allowlist and a section "Read your own plugin's data (A29)") and runtime reference (the ambient-capability paragraph).
- 2026-11-29 Review round (Main's reviewer): the binding held in every probe (every forced export, both key spellings, under an owner's plugin context, thirty reloads with a stream open each time). Six findings, all fixed, below.
- 2026-11-29 Rebased onto EX7b (#858), the two commits of the stage squashed first so that each conflict was resolved once. Three files: `status/EX.md` and the plugins README (both stages' lines kept) and `seam.check.mjs` in three hunks: the table of controls (both stages' kept, 34 in all), the scenario's comment (one text for both) and the steps. EX7b's step 7 (the list and the board) runs as it was and ends with the contributor uninstalled; this stage's step, now 8, installs the build with no backend after it (a fresh install where it was an update, so its wording says so). No other file conflicted.

## How each export of `runtime/ui/v1` is bound, and why a contribution cannot escape it

The entry has 13 values (`ui/v1.test.ts` writes them out). `contributorRuntime(contributor, runtime, scope)` returns one **frozen object with no prototype** holding exactly the names below. The type `Bound = Exclude<keyof typeof Runtime, Passed | Copied | Withheld>` is a mapped `satisfies`, so a name added to the entry does not build in the host until it is classified, and `extensionRuntime.test.ts` writes the 13 names out and compares the copy's keys with them at run time.

| Export | Takes a plugin ID as | Binding | Why a contribution cannot name another plugin through it |
|---|---|---|---|
| `useConnectionReadiness` | `options.pluginID` | `{ ...options, pluginID: contributor }`; the result is fenced (below): `connect`, `retry` | The forced member comes last in a NEW object: the caller's object (a getter, a proxy, a frozen object, another ID, none) is read once by the spread and never handed on. The hook's module state is keyed `[pluginID, connectionID]`. |
| `useConnectionMetadata` | `options.pluginID` | the same; `refresh` | The `ui` wrapper passes the ID on to the root hook, which prefers a plugin context to it: the view has none (below). Its caches are keyed by plugin ID. |
| `useConnections` | **`options.plugin`** (not `pluginID`) | `{ ...options, plugin: contributor }`; `connections.refetch` | Query key `[plugin, 'connection', 'list']` and the event `<plugin>/connection/sync` start with the forced ID. |
| `useResourceTypes` | `options.pluginID` | forced; `resourceTypes.refetch` | Catalog query key `[pluginID, 'resource-v2', 'catalog', …]`. |
| `useResolvedResourceTarget` | `options.pluginID` (the rest of the options is the request, passed as given) | forced; `refetch` | Key `[pluginID, 'resource-v2', 'resolve-target', …]`; the call is `ResolveTarget(pluginID, request)`; the request holds no plugin member (`AccessRoute` is `{ connection }`). |
| `useResources` | `options.pluginID` | forced; `resources.refetch`, `refreshAcquiredPage` | Query key, source-view key and `Enumerate(pluginID, …)` all carry it. |
| `openLogStream` | `request.plugin` | `{ ...request, plugin: contributor }`; the stream is registered by a `WeakRef` and closed when the load ends | `CreateSession(plugin, …)` uses the value read once from the fresh copy. The stream is handed back as the runtime made it. |
| `extensionRootOf` | – | **withheld**: not a member of the copy | The copy has no prototype, so `copy.extensionRootOf`, `Reflect.get`, `in` and a spread find nothing. The packager refuses the import by name. |
| `ErrorTypes` | – | a frozen copy | The entry's own object is shared by every plugin and the host and is not frozen: a contributor that changed it would change `isCancelledError` for all. |
| `isCancelledError`, `jsonToValue`, `parseAppError`, `valueToJSON` | – | passed as they are | Pure: they take no plugin, read nothing of one and call no backend. |

**Every bound function first calls `ready(call)`**: it counts the call, and a withdrawn load throws "Its load was withdrawn, so it can read nothing more." and a plugin with no process throws "It has no backend, so it has no data to read.". The sentence is attributed by the boundary that already names the binding (`<plugin> › <offer> failed in <owner> › <point>: <message>`), so no new diagnostics stage exists.

**The result of a hook is fenced** (`fence`): a plain object is wrapped in a `Proxy` as far as its members' members, and every function in it is replaced by a twin that calls `ready(...)` and then the original, with the caller's `this`. A twin is the same function for as long as its original is, and a wrapper the same object for as long as its original is (a `WeakMap`), so identities a view puts in a dependency list stay stable. A member is read when the contributor reads it, so React Query still tracks only the properties a component uses. Arrays, class instances, errors, dates, maps and whatever lies deeper are handed back as they are: none of the six hooks puts a function there (read from their sources; `refetch` is the only function of React Query 5.105's result type).

## Escape routes and their tests

Each guard was removed in turn (18 mutants over the two rounds) and a named test failed each time; the mutants are not committed. Files are in `ui-next/plugins/host/` unless named.

| Route | What closes it | Test |
|---|---|---|
| Argument override: the call names the owner, another plugin, the other spelling, or nothing | the forced member comes last in a new object | `ExtensionView.runtime.test.tsx` "addresses every call of every forced export to the contributor, whether it names the owner (in either spelling) or no plugin, and under an owner's plugin context": the six hooks and `openLogStream`, the REAL ones, with only `@wailsio/runtime`'s `Call` and `Events.On` replaced, so what each call is addressed to is read from the wire; "reads the contributor's own data through the window's one query cache" |
| The caller's options object changed or handed on; a getter, a proxy, a frozen object | a new object, read once | `extensionRuntime.test.ts` "never hands on the caller's own options" |
| A second import of the shared specifier resolving to the unbound entry (a module, a second module of the contributor, a feature) | `runtimeOf` makes the copy; the loader never links `SHARED_V1[RUNTIME]()` to a module | "is never the entry the owners' pages share, by any name its module gives it"; the feature test |
| An import the loader does not list: the barrel, the registry's id `shared://…`, the entry twice (and in `ExtensionView.test.tsx` the raw API, the dev runtime, a relative path, a URL, `react-dom`) | `IMPORTS[role]` and the duplicate check, before any code of the module runs | "refuses a module that imports %s, before any code of it runs" (`__seen` stays empty) |
| A feature importing React or the kit | `features: new Set([RUNTIME])` | "is the contributor's copy too, and a feature may import that and nothing else" |
| The registry or SystemJS | the module's `System` is the lexical shim that only registers; `declare` gets no context, so no `context.import`; the packager refuses the identifier `System`, dynamic imports and `require` | "cannot be reached through the registry". Not mutated: supplying a `System.import` or a context would change what the module prints [INFERENCE]; the global `System` itself stays reachable (R10, below) |
| Prototype tricks: the copy inheriting the entry; replacing a member | `Object.create(null)` and `Object.freeze` | `extensionRuntime.test.ts` "leads nowhere from the copy to the entry", "holds exactly the entry's own names…", "cannot be changed" |
| Closure tricks | JS has no closure reflection; a wrapper ignores `this`, `call`, `apply` and the properties of its own function object | the wire matrix |
| A view rendered inside the owner's React tree reading owner context | `LiveBody` nulls the authority, menu navigation, panel, tabs, palette, settings and notices, replaces the links, and provides **no plugin context** | `ExtensionView.test.tsx` probe (the query client present, the rest absent); the wire matrix runs under an owner's `PluginContext` |
| Code or a kept callback of a replaced load | the load's `life` signal, ended by the authority after every demand bound to it is fenced; the copy and every twin check it | "refuses a function a hook handed back, and every hook of the copy, once its load is withdrawn" (real hooks: the kept `connect`, `retry`, `refetch` throw, the wire stays empty); `extensionAuthority.contributor.test.ts`; `extensionRuntime.test.ts` "answers nothing once its load is withdrawn" |
| In-flight resources of a withdrawn load | log streams closed at the end of the load | "closes every log stream with its load and gives each load a copy of its own, across eight reloads" (`CreateSession` and `CloseSession` counted on the wire); the unit test of a stream that cannot be closed |
| A plugin with no process | `ExtensionSource.backend` from the inventory's capabilities (any but `ui`), `ready()` | "says that a plugin with no backend has none…" (nothing on the wire); `extensionRuntime.test.ts`; `extensionWindow.test.ts` |
| The packager lets a module import more of the runtime, or the withheld name | `allowed` per role; a named import or re-export of `extensionRootOf` is refused | the packager's "a view and a feature may import the curated runtime entry, and no other path of the runtime" |

**What this does not close (R10, stated, not claimed):** a contributor is trusted code in the host's realm. A script can reach `globalThis.System` (the registry holds the shared entry as `shared://@omniviewdev/runtime/ui/v1`), `window._wails`, `Function('return this')()` and the Wails bindings, and can then call any plugin; no wrapper can prevent that. What the host links, and what is reachable from the copy, cannot name another plugin.

## What is recorded of a contributor's calls

Exactly this, for each load of a contributor (`RuntimeCalls`, `ExtensionAuthority.backendCalls(id)`; a new load starts at none): `calls` (a hook counts once for each render that calls it; a function a hook handed back, and `openLogStream`, once for each call; the pure helpers none), `failed` (a call the copy refused, and a failed read that the runtime told the window's activity centre of for the contributor's views), and `last` (the latest call by name, such as `useConnectionReadiness.connect`, and when). No duration, no outcome per call, no view. The count is live and published to nobody, as a time is; the Extensions page (EX5b) reads it when it draws.

The activity centre's notice of a failed read is told under the contributor's name (`<plugin> › <title>`): `Attributed` in `ExtensionView.tsx` gives the view an activity context whose `notify` counts the failure and prefixes the title. Today the only such failure is the failed list of `useConnections`, which the hook turns into an empty list. A failure that a hook hands back as state (`error`, a `phase` of `error`) is the view's to show and is not counted. The runtime's frontend spans (`frontend.resource.call`) carry the plugin ID, but ui-next installs no recorder for them, so nothing is recorded there.

## Sharing the QueryClient and the ambient contexts

`LiveBody` no longer nulls `QueryClientContext`; the view reads the window's one cache. No export of the copy takes a query key, a client or a context: each hook builds its own key and every key of the six hooks starts with the forced plugin ID. The test fills the cache with an owner entry under `['workspace','connection','list']`; a view that names the owner reads `['peer', …]`, and the owner's entry is the same object afterwards. The contexts the six hooks read besides the cache are the activity context (above) and the plugin context, which is nulled.

## Review round (Main's reviewer)

| # | Finding | Change | Test that fails without it |
|---|---|---|---|
| 1 | Functions a hook handed back (`connect`, `retry`, `refresh`, `refetch`, `refreshAcquiredPage`) were not fenced: a kept one still called the backend as the contributor after its load was replaced | `fence` and its twins (about 30 lines of `extensionRuntime.ts`) | the real-hook test above; three unit tests (one twin for each original, the wrapping depth and plain-object rule, no member read early). Fence removed: 4 tests fail; depth cut to one level: 2 fail |
| 2 | "Attributed" was overstated: nothing recorded a copy's calls | the counter and the attributed notice above, about 33 lines of code (47 with comments) in `extensionRuntime.ts`, `extensionAuthority.ts` and `ExtensionView.tsx`; the author and runtime references say what is recorded and what is not | "counts what the contributor asks of its runtime, and tells the activity centre of a read that failed under the contributor's name"; the authority's count test; the unit count test. Failure not counted: that test fails |
| 3 | The spy-based forcing checks were weaker than a read of the wire | the view test replaces only the transport (above); the superseded tests are gone (the table of forced IDs, the forced log stream, the `this` binding, the owner-context test), and the cache test now reads the wire | the matrix and the reload test |
| 4 | `import { extensionRootOf }` failed at run time with a TypeError | the packager refuses it by name (import, aliased import, re-export; a type-only import passes); every refusal of an import names the specifier ("`'x'` is neither", "a readable local module for `'x'`", "another extension or page entry (`'x'`)") | the packager test. Refusal removed: it fails |
| 5 | Trim | this file (the mutation table, temporary paths); three refusal rows of the view test (the raw API, a deeper path, the query library: the same guard as the rows kept and as `ExtensionView.test.tsx`'s) | – |
| 6 | The host binary predated two edits | the server was rebuilt after the last edit, and the phase and the controls ran on it | – |

## Differences from the plan, and why

1. **No `record(call, ms, ok)`.** A copy serves every binding of its contributor, and a hook has no duration or outcome at its call site. The parameter is a scope `{ signal, backend, calls }`; the counter is above.
2. **`useConnections` takes `plugin`**, where the plan's probe says `pluginID`: the wrapper forces the member the hook reads.
3. **Added, not in the plan:** `ExtensionAuthority.contributorOf`, `Source.life`, `backendCalls` and `countFailure`; `ExtensionSource.backend` and `InstalledPlugin.capabilities`; the nulled `PluginContext` (`useResolvedPluginId` prefers an ancestor's ID over the explicit one, and nothing in `ui-next` provides one today); the frozen `ErrorTypes`; the result fence; `Attributed`.
4. **`ExtensionView` imports the activity context by the runtime's source path**, the one the build resolves `@omniviewdev/runtime` to (`vite.config.ts`, `resolve.alias`, not gated on tests): the package's entry does not export it and an export would change the package's shims for every old plugin. `useInstalledPlugins.ts` does the same for `eventsReconnect`.
5. **A feature may import the entry only.** The plan says "features ≤1"; the loader's sets say which one.
6. **The contributor's backend is the connections fixture's program** with an optional file `connections` (a JSON list) that replaces north and south. The Edges tab carries the data (the contributor already offers three tabs, the per-contributor limit); `tarGz` gained a mode and level 1 (the 29 MB program is in three archives); a `bare` archive has none.
7. **The seam's allow-list** names the one deliberate `422` (`CheckConnection` of the contributor for the owner's connection, `not-found`).

## Verification (2026-11-29, macOS arm64, worktree root, on the rebased tree, after the last edit)

- `tsc -p tsconfig.app.json`, `-p tsconfig.test.json` and the kit's `typecheck`: no errors. `eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`: clean. Kit `verify`: ok (the kit is unchanged). `node --test scripts/react-compiler.test.mjs`: 13 of 13.
- Root `pnpm test`, on the rebased tree: 523 files passed, 1 skipped; 12,148 tests passed, 3 skipped. A first run failed one test of `xtermEngine.test.ts` (file links under a resting pointer, which `status/EX2.md` met under load too), under a load average of 11 to 13; the file passes alone (217 tests) and the whole suite passed on the rerun. The runtime package is unchanged: its tests 1,086 passed, 4 skipped, and `resourceErrorTransport.test.ts` does not run without the `C02_ERROR_CORPUS` that CI generates from Go (as in `status/EX6.md`); `api:check` ok.
- Packager (`pnpm --filter @omniviewdev/vite-plugin run test`): 52 passed, 1 skipped, 0 failed (`extensions-v1.test.ts` 12 of 12).
- `node scripts/ci/seam-shards.mjs check`: ok (32 phases, 296 controls, 27 units); the CI scripts' tests: 83 of 83.
- Go (a fixture file): `go build` and `go vet` of `./ui-next/plugins/fixture/...`, `GOOS=windows go vet` of `connections-process`, `gofmt -l`: clean. Changed-lines lint (golangci-lint v2.15.0, the recipe of `status/N24-L2.md`): `0 issues.`
- Real host (`OMNIVIEW_UI=next task build:server` after the last edit, then `env -i PATH HOME ENGINES=webkit,chromium SEAM_PHASES=extensions`, load average 4 to 13, rule 27): the phase passes in WebKit (17.4 s) and Chromium (13.6 s). `SEAM_CONTROL=extensions`: 68 of 68 controls detected (34 in each engine: EX7b's 30 and this stage's four), exit 0. This round changed no assertion of the seam. The four controls of this stage were run with their assertion removed in the first round, and `no-backend`, whose step moved after EX7b's, again on the rebased tree (`NOT DETECTED … as it must be`, both engines). The phase also runs every hook result of the contributor's views through the result fence in the real React, React Query and host.
- The binding broken in the real host, first round: `useConnections` and `useConnectionReadiness` made to let the caller's plugin win, the server rebuilt, the phase run in Chromium: it fails at the `own-backend` wait (`timed out after 30000 ms waiting for the tab to read the connections of the contributor's own backend, and the owner's connection to be answered`; what the tab showed instead was not read). Restored, rebuilt, and the phase passes.
- What the real host showed (screenshots with `SEAM_SHOTS=<dir>`): the contributor's Edges tab lists `tarn`, `tarn` (naming the owner) and `not-found` (the owner's connection asked of the owner's plugin, which the host answered as the contributor: `CheckConnection ["fixture-y-peer","north-57a082bd74"]`, a 422 `Connection was not loaded`); the owner's process lists north and south. The build with no process says `Seam Extension Peer › Edges failed in Seam Extension Owner › Detail tabs: It has no backend, so it has no data to read.` in the tab and in Problems.

## Open items

- **Extensions page (EX5b):** shows `backendCalls(id)` (calls, failed, last); nothing times a call.
- **A command (EX8)** gets the same copy from the features role, but the entry has no imperative accessor, so a command can only use the pure helpers and `openLogStream` until the entry grows one.
- **A hook result that is frozen** would throw on a wrapped member (a proxy may not report another value for a frozen member). None of the six hooks returns one (read from the sources of `hooks/connection`, `hooks/resource` and `resource/v2/sourceView.ts`); a test of the runtime that freezes a result would show it.
- **A read a hook hands back as state** (`error`, `phase`) is not counted as failed; only the activity centre's notice is, and today that is `useConnections` alone.
- **Per-demand abort of a log stream** is not possible at the copy (it serves every demand of the load); a view closes its own stream. `ListConnections` takes no signal and is not cancelled: its answer lands, unobserved, in the contributor's own partition.

## Not verified

- The native window (WKWebView), Windows and Linux; a registry-installed contributor; the Kubernetes plugin; the review of this round.

## Dev tools

- The mutation procedure: one edit, the named test files, restore from a copy; nothing is committed.
- `SEAM_SHOTS=<dir>` makes the phase write `extensions-own-backend-<engine>.png` and `extensions-no-backend-<engine>.png`.
