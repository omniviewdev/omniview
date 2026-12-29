# Status: connection-gone (F1: a tab of a removed connection shows another account)

- Goal: a page is read in the connection its route names, or in none. No plugin can fall back on another.
- Worktree `~/Repos/omniviewdev/worktrees/connection-gone`, branch `fix/connection-gone`; AWS plugin: worktree `aws-named-connection`, branch `fix/named-connection-or-nothing`.

## Cause

The host knew that a connection was gone and drew it on its own schema pages only; a plugin's page was called with the key all the same, and the AWS plugin read `list[0]`. The window could not tell "the plugin lists none" from "the host has not read the list": the host answered an empty list for both.

## Done (2026-12-27)

- `resolveConnection` (`context/connection.ts`): `reading`, `listed`, `gone`, `unchosen`, `none`. Rules in `ui-next/shell/core/context/README.md`, "A connection that is gone".
- `GetAllConnectionStates` leaves out a plugin of which no list is read and no connection known, also while a failed start is taken back. After a failed load it says the connections that the host knows, each with `listUnread`: those started since as they are, the others as UNKNOWN. A start that lists none is told to the windows.
- A tab that names no connection is given the plugin's only one when the window knows it (`nameTabs`, `connections/naming.ts`; `complete` and `restore` for one that opens or comes back), once, with its history, what was typed there and the closed tabs: no visit, nothing drawn again, nothing typed lost. From then on it is `gone` when that one goes. A tab that was there while there were several waits for the person, also when one is left. Before, it was resolved again at each read, and moved to another account with its text. A hook is told what the route names; the AWS plugin resolves none itself.
- `watchDraftConnections` is deleted: it dropped kept drafts, unasked, when a connection left the list.
- Unlisted connections in Go: the MCP relay refuses them by itself (`call_function_test.go`); the resource service passes the key on and the plugin's SDK controller refuses it (`connection_unlisted_test.go`). `GetConnection` alone answers `omniview:connection/not-found`.

## Open

- Accepted: a session that an earlier build saved can hold a tab or a history entry that names none. Nothing says which connection it was read in, so it is given the only one there is when it comes back. A tab that waited for a choice waits again after a restart only if the plugin still has several.
- Not known: a kubeconfig that cannot be read. The plugin answers an empty list and no error, so the host says that its connections are not in the list any more. The Kubernetes plugin has to answer an error.
- AWS: on a host that does not name the only connection (v0.36.0 and before) a tab that names none says "Loading…" for ever. Its release needs the first host release that has this branch as its minimum.
- Joined on `fix/tab-is-the-place` and attacked there, by reading and on the real app in a browser. The probes and the seam's units of it ran on the joined branch. Not run: the native window.
