# WS3: tab context metadata

Worktree `worktrees/ws3-tab-context`, branch `feat/ws3-tab-context`. Obsidian note: Work Streams / WS3 Tab context metadata.

## Goal

Every tab says where it belongs: the plugin, the connection and the resource. The host's registration makes that descriptor; the shell and the kit draw it. A rich card (the kit's `TabTooltip`) replaces the plain-text tab tooltip, and a host setting chooses how much of a tab's name the tab draws (full, short, icon only). The shape is ready for grouping and colouring by connection and for several windows.

## What is built

- **Descriptor.** `TabContext` (`shell/core/tabs/types.ts`): plugin `{ id, name, icon? }`, connection `{ id, name, visual? }`, resource `{ kind, name }`. Bounded and normalised in `core/tabs/context.ts`; `connectionGroup` is the key tabs of one connection share. It rides on `Face.context` (saved with the tab, so it travels with an adopted tab) and on `Session.context` (saved with the panel). `StripItem.context` and `SessionItem.context` are always an object.
- **Producers (host only).** `plugins/host/tabContext.ts`: `tabContextOf` for a page (`contributions.describe`: detail, overview, custom, generic and the loading and failed stand-ins; host pages carry none) and `contextResolver` for a session a plugin opens (`panelHost.ts` Logs targets, `resourceShells.ts` resource shells; the terminal target takes a `context` too). A restored face gets its connection's name refreshed (`connectionName.ts`, `restoredContext`).
- **Card.** Kit `TabTooltip` (`packages/kit/src/components/TabTooltip`): glyph and title, the plugin with its icon, the connection by its name, rows, a path, status words with a glyph. The strip's tab (`shell/tabs/TabCard.tsx`) and the session tab (`shell/panel/SessionCard.tsx`) are built on it; `shell/Cards.tsx` is the window's one hover host for both. `Identity.tip` is gone: `Identity.place` is the breadcrumb without the plugin's and the connection's crumbs.
- **Setting.** `appearance.tabLabels` (`full`, `short`, `icon`; the next shell's host only: `internal/settings/appearance_next.go`) reaches the shell as `ShellProps.tabLabels` (`appearance.tsx`, `shell/labels.tsx`) and both strips read it.

## Log

- Descriptor, model, persistence and tests: `core/tabs/context.test.ts`, `core/panel/context.test.ts`.
- Kit card, examples, tests and API report.
- Host producers and the session wiring, with `contributions.test.ts` and `panelHost.test.ts`.
- Strip and session tab label modes: `tabs/Tab.context.test.tsx`, `panel/SessionCard.context.test.tsx`.
- Go setting, schema test, bindings regenerated with `task bindings`.

## Dev tools

None new. The kit's examples page (`TabTooltip`) is the place to look at the card.

## Backend catalog

Things the backend or a plugin could give the descriptor later; none is needed for this stream.

- TANGENTIAL: the plugin's icon as an image. `plugin.icon` is the rail's glyph and accent today; WS1's asset URL can extend `ContextIcon` and the kit card draws it where it draws the glyph.
- TANGENTIAL: a session's connection name is the name at the time it opened. A rename does not reach an open session (a tab's name is refreshed when the face is restored).
- TANGENTIAL: the connection's live status (connected, degraded) in the card. The card has no row for it; `TabTooltip` takes `rows`.

## Not done

- Grouping or colouring tabs by connection: only the shape (`connectionGroup`, `connection.visual`).
- Live connection status in the card.
- Following a connection's rename in an open session.
