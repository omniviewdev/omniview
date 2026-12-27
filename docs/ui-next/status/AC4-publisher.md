# AC4 PR 7: the window sends the page on screen

- Goal: the window of the app sends the record of the page on screen to the host while the host wants it (`ui-next/plugins/host/context/publisher.ts`).
- Worktree: `~/Repos/omniviewdev/worktrees/rm-ac4-publisher`. Branch: `roadmap/ac4-publisher`.

## Log

- 2026-12-23: publisher, its wiring and tests written. Entry bundle +613 B; the publisher is a lazy chunk of 1,138 B.
- Not verified: no run of the application, and no run in either engine.

## Backend catalog

- TANGENTIAL: the record does not name the plugin of a panel session (`ui-next/plugins/host/context.ts`, `panelOf`), so the host asks every owner of the connection id. Interim: the subject is withheld unless every owner lets it be read.

## Dev tools

None.
