# EX9 · A contribution reaches its own plugin's backend

PR #860, merge `fba66b251`. What an author may call and what the copy withholds: [author guide, "Reading your own plugin's data"](../slices/extension-api-v1.md#reading-your-own-plugins-data); the host side: [host reference, "A contributor's own backend"](../slices/extension-runtime-v1.md#a-contributors-own-backend). Rule 36 stage; an independent review followed the first commit and found the binding sound and six smaller things, fixed before the merge.

Worktree `~/Repos/omniviewdev/worktrees/ex9-own-backend`, branch `ext/ex9-own-backend`, cut from `origin/main` `90e6c5190` and rebased onto EX7b (`e5f9b26a6`). PR: <https://github.com/omniviewdev/omniview/pull/860>.

A view (and a feature, and a command) that imports `@omniviewdev/runtime/ui/v1` gets `contributorRuntime(contributor, runtime, scope)` (`ui-next/plugins/host/extensionRuntime.ts`): a frozen null-prototype copy in which every plugin-ID parameter is the contributor's, whatever the caller passes or omits (A29). Every export of the entry is classified, and a name added to the entry does not build until it is.

## Escape routes, and what closes each

Each guard was removed in turn (18 mutants over two rounds) and a named test failed each time; the mutants are not committed.

| Route | What closes it |
|---|---|
| The call names the owner, another plugin, the other spelling, or nothing | The forced member comes last in a new object. `ExtensionView.runtime.test.tsx` runs the six hooks and `openLogStream`, the real ones, with only the transport (`Call`, `Events.On`) replaced, so what each call is addressed to is read from the wire. |
| The caller's options object (a getter, a proxy, a frozen object) | Read once into a new object; never handed on. |
| A second import resolving to the shared entry | `runtimeOf` makes the copy; the loader never links `SHARED_V1[RUNTIME]()` to a module. |
| An import the loader does not list (the barrel, `shared://…`, the entry twice, the raw API, a relative path, a URL, `react-dom`) | `IMPORTS[role]` and the duplicate check, before any code of the module runs. A feature may import the runtime entry and nothing else. |
| The registry or SystemJS | The module's `System` is a lexical shim that only registers, `declare` gets no context, and the packager refuses the identifier `System`, dynamic imports and `require`. The global `System` itself stays reachable (R10). |
| Prototype tricks | `Object.create(null)` and `Object.freeze`. |
| A function a hook handed back, kept past the load (`connect`, `retry`, `refresh`, `refetch`, `refreshAcquiredPage`) | `fence` and its twins: a result is wrapped as far as its members' members and each function has a twin that is counted and refused once the load is withdrawn. |
| `import { extensionRootOf }` | Refused by name by the packager (import, aliased import, re-export; a type-only import passes); every refusal of an import names the specifier. |

## What is recorded of a contributor's calls

Exactly this, per load (`RuntimeCalls`, `ExtensionAuthority.backendCalls(id)`; a new load starts at none): `calls`, `failed` and `last`. No duration, no outcome per call, no view. The count is live and published to nobody, so the Extensions page shows what it was when the page was built. A failed read that the runtime tells the activity centre of is told under the contributor's name (`<plugin> › <title>`; `Attributed` in `ExtensionView.tsx`); today that is the failed list of `useConnections`, which the hook turns into an empty list. The runtime's frontend spans carry the plugin ID, but ui-next installs no recorder for them.

## Decisions

- **The view shares the window's one query cache** (`LiveBody` no longer nulls `QueryClientContext`). No export takes a key, a client or a context; every key of the six hooks starts with the forced plugin ID. The plugin context is nulled, because `useResolvedPluginId` prefers an ancestor's ID over the explicit one.
- **The copy is one per load per window, not per binding**, so a call has no duration or outcome at its call site and nothing records them (no `record(call, ms, ok)`).
- **`ExtensionView` imports the activity context by the runtime's source path** (the one `vite.config.ts`'s alias resolves `@omniviewdev/runtime` to): the package entry does not export it, and an export would change the package's shims for every old plugin.
- **A plugin with no process** (`ExtensionSource.backend` from the inventory's capabilities: any but `ui`) gets "It has no backend, so it has no data to read.", attributed by the boundary that names the binding.
- The contributor's backend in the fixture is the connections fixture's program with an optional `connections` file; the Edges tab carries the data. The seam's allow-list names the one deliberate `422` (`CheckConnection` of the contributor for the owner's connection, `not-found`).

## Limits

- A hook result that is **frozen** would throw on a wrapped member (a proxy may not report another value for a frozen member). None of the six hooks returns one (read from `hooks/connection`, `hooks/resource` and `resource/v2/sourceView.ts`); a runtime test that freezes a result would show it.
- A read a hook hands back as state (`error`, `phase`) is not counted as failed; only the activity centre's notice is, and today that is `useConnections` alone.
- **Per-demand abort of a log stream** is not possible at the copy (it serves every demand of the load); a view closes its own stream. `ListConnections` takes no signal and is not cancelled: its answer lands, unobserved, in the contributor's own partition.

## Not verified

The native window (WKWebView), Windows and Linux; a registry-installed contributor; the Kubernetes plugin.

## Log

- 2026-11-29 done (host): `extensionRuntime.ts` (`contributorRuntime`); the role loader links the entry to it (views: React, the JSX and compiler runtimes, the kit and the entry; features: the entry only); `ExtensionAuthority.contributorOf` and a per-load `life` signal.
- 2026-11-29 done (packager): `module.ts` allows `@omniviewdev/runtime/ui/v1` in `views.tsx` and `features.ts` and no other path of the runtime.
- 2026-11-29 fixture and seam: `fixture-y-peer` has a backend (the connections fixture's program serving one connection, `tarn`); its Edges tab lists it; the phase has 34 controls.
- 2026-11-29 review (Main's reviewer): the binding held in every probe; six smaller findings fixed (functions a hook handed back were unfenced, the attribution was overstated, the packager now refuses `extensionRootOf` by name, and others).
- 2026-11-29 rebased onto EX7b (#858), the stage's two commits squashed first so each conflict was resolved once.
- 2026-11-29 finished: PR #860 merged `fba66b251`. Exit test: `pnpm test` 523 files, 12,148 tests; packager 52 passed; the seam passes in WebKit (17.4 s) and Chromium (13.6 s), 68 of 68 controls; 18 mutants killed. Next: EX8 gives a command the same copy.
