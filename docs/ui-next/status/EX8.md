# EX8 · The `command` menu action

PR #863, merge `19fc3c621`. What an author writes and gets: [author guide, "Commands"](../slices/extension-api-v1.md#commands); the run's host side: [host reference, "Menus"](../slices/extension-runtime-v1.md#menus).

Worktree `~/Repos/omniviewdev/worktrees/ex8-commands`, branch `ext/ex8-commands`, one commit on `origin/main` `e7edb56ca` (EX7c), after rebases onto EX5a, EX10 and EX7c. PR: <https://github.com/omniviewdev/omniview/pull/863>.

A menu offer may declare `{ kind: 'command', confirm? }` on every surface that serves `extensionMenu.ts` (page headers, list headers and rows, custom pages, a landing included, terminal sessions). The host asks first, in its own `ConfirmDialog`, when the offer declares a question; offers the item disabled while it runs; refuses a second concurrent run of the same item; gives up after 60 s; tells the result as a text-gated notice in the contributor's name; and records a failure against `<plugin>/<offer>`. Host (TypeScript) and two packages (`runtime`, `vite-plugin`); no Go, no SDK tag; additive, and a plugin must re-vendor the host packages to use it. Two review rounds found and fixed the defects the table of tests below guards.

## The fence set (the lead's ruling, 2026-11-29)

A first version fenced a started run by the page, the tab, the facts and the menu, so a command that flipped the very fact that gates its own offer lost its result and the item could be run twice. The ruling:

- **Until it starts** (the question is showing, the code is loading, a terminal's native side is verifying the facts) the choice depends on its demand: contributor, offer, requested facts, and the page, tab, connection and window it was chosen in. If they do not stand, nothing runs, nothing is told, nothing is recorded.
- **From the start** (`ExtensionAuthority.beginRun`, just before the code is given the facts) the demand ends with its lease and the run depends on none of that. Four things stop it: **(a)** its contributor's load ending, **(b)** its offer or every offer turned off, **(c)** the window's connection to the host lost and regained (`onEventsReconnect`: the window can no longer vouch that the contributor is still there), **(d)** the 60 s deadline. (a) to (c) are silent; (d) is told and recorded.
- **The item stays busy** until the run ends (`commandsOf`, keyed by the contributor's load, offer, subject, connection and scope key, not by the page's opening), in every menu; the same item for another subject runs beside it. `release` runs in the `finally` of `carryOutCommand`, so every path releases it once.
- **The runtime copy is fenced per load, not per run:** a copy cannot tell which run a call comes from (the platform has no async context) and a per-run fence would be a second copy of every export. A command that wants to stop must watch `signal` (documented at the accessor in `extensionRuntime.ts`).
- **A terminal** asks, verifies the facts and starts inside its one menu opening, so a menu opened there before the run has started ends it silently; once started nothing ends it but the four, and a window blur never does.

## Decisions

- `confirm` has an optional `destructive: true` (the kit's `tone="danger"`, focus on Cancel); the kit's type-to-confirm tier is not used because the host knows no name of the subject.
- The commands record is found through the authority (`commandsOf`, a `WeakMap`), not a React context: every surface has the authority and a contribution has neither. A command takes no place on the foreground lane and, after its start, is not a demand at all.
- The busy state is the item's `disabled: 'Running…'` (a `MenuSource` update, drawn live in an open menu). A command is not a notice operation: the result is a plain notice.
- `openPage` opens only a page of the contributor's own plugin (taken from the binding, never from the call), in a background tab; `copyText` goes through the host's one `copyToClipboard`, only while the run stands, and the host always says that it changed the clipboard; WebKit may refuse a late call ("The clipboard isn't available here.").
- `listConnections` is the imperative accessor of EX9's copy, for code that is not a component.
- A question's subject is the item, `From <plugin>` and what it was chosen for. EX8's first form said the row's, card's or object's **scope key**; EX13 replaced that with names and a key is never said.

## Limits

- A command has no entry in the activity centre: a long command's progress is the item's `Running…`.
- The per-load fence of the runtime copy, and a terminal's single outlet, are limits of the design, not defects of this stage.
- **INV1 residue.** A WebKit control run failed once on three 422s (`activity.FrontendService` Attach, Heartbeat and Unsubscribe: "activity session unavailable"): after an events-socket reconnect in server mode the host refuses the window's activity session (`backend/pkg/activity/frontend.go:104-105`, `status/INV1.md`). It showed at a high load average and its rerun passed; EX14 saw it once more. The seam's allow-list is not widened.

## Held by

`extensionCommand.test.ts` (every guard mutated), `ExtensionCommandQuestion.test.tsx`, `extensionMenu.test.tsx`, `PluginHost.detailOutlets.test.tsx`, `PluginHost.pageMenus.test.tsx`, `terminalExtensionMenu.test.tsx`, `extensionCatalogue.test.ts`, `wire.test.ts`, the packager test, and seam step 7b of scenario x with 14 controls (`command-menus`, `-busy`, `-result`, `-free`, `-header`, `-flipped`, `-tab-switch`, `-failure`, `-dialog`, `-danger`, `-cancel`, `-confirm`, `-withdrawn`, `-gone`), driven by the pair's held `probe`, `refuse` and `purge` and the owner's tasks list (`window.__commandGate`, `window.__commandSeen`, `window.__fixtureTaskKind`).

## Not verified

The native window (WKWebView), Windows and Linux; the Kubernetes plugin; a contributor installed from the registry; a command that copies after a long wait in WebKit (the platform rule is documented, not exercised: the seam does not copy and the unit tests mock the clipboard); the terminal surface on the real host (unit harness only); the connection-lost fence (c) on the real host (unit-tested through a mocked `onEventsReconnect`).

## Log

- 2026-11-29 done: `extensionCommand.ts` (`runExtensionCommand`, `carryOutCommand`, `commandsOf`), `beginRun` and `ExtensionRun` in the authority, `ExtensionCommandQuestion.tsx`, the command act of every menu surface, `listConnections` in the runtime copy, `command` and `confirm` in the wire, SDK and packager.
- 2026-11-29 fixture and seam: the owner's tasks list and the contributor's `probe`, `refuse` and `purge`; seam step 7b with 14 controls.
- 2026-11-29 review rounds (two): a started run was fenced by the page, tab, facts and menu, so a command that flipped its own gating fact lost its result; the lead ruled the fence set (until it starts / from the start); the dialog named the contributor and not the item or the subject; two results with the same words folded into "2 times".
- 2026-11-29 finished: PR #863 merged `19fc3c621`. Exit test: `pnpm lint` 0 errors; `pnpm test` 527 files, 12,397 tests (the runtime package's one failing file needs CI's `C02_ERROR_CORPUS`); packager 78 passed; the seam exits 0 in both engines; 28 of 28 control removals as they must be. Next: EX5b draws what a command does.
