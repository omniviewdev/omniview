# Smart Graph F9 — Live status on nodes and lines, off by default

Goal: the status word and role of a resource on its card, stack, summary and line, behind the host setting `graph.liveStatus` (off by default).

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/join9` · `wip/smart-graph-join9` · started from `33ddd08fc`.

## Progress

- 2026-12-20 — Ported the Kit paint (`a89683d3c`), the host and runtime projection (`d0f531a02`, only its F9 parts) and the gallery (`f8e91ed57`) onto main's steady drawing: `Drawing.paint` repaints cards and lines from the originals and reuses the layout and every route; the setting, the store, the scene options and the page's reads are new on main's F7 projection. Open question 4: the suggested answer is taken (`docs/graph/DECISIONS.md`).
- 2026-12-20 — Bench `live status batch through paint (50 status words and roles)` in `bench/render/graph-canvas.bench.tsx` (250 cards, 500 links, Chromium, one run of that case with `-t`): mean 2.30 ms, p99 5.59 ms, max 9.20 ms over 654 samples, within the plan's 8 ms to re-render. The machine was loaded (1 minute load average 60 to 66), so read it as an upper bound. The setup waits for `data-ov-status="attention"` on 50 cards: cards outside the view keep their attributes and draw no marks.
- 2026-12-20 — The screenshots showed a dot's status glyph drawn as a nested `<svg>` icon, 487 px wide in a browser. It is now drawn into the scene with the other glyphs of a dot, and a test checks that no `<svg>` nests in the dot's status mark.
- 2026-12-20 — Rebased onto main with F6 (`5be06a089`): `flowRows` and `buildRows` take the frames' `RowDecoration` and then the status, the LiveStatus gallery keeps F6's frame; the contract snapshot stays at revision 3 (F6 and V3 changed nothing of it). Review of #1407: a page that draws rings asks for no status, whatever the setting says (`graphVisuals.ts`, the Centre has no flow until F8); a roll-up counts only `attention` and `error` members; a pill and a docked leaf show the glyph of the status and not its word; the failure pip sits on the corner of the card (a dot's pip has the glyph of its role); the store of the setting says nothing until the host has answered and the page keeps what it held until then (`followLiveStatus`); a comparison mark keeps the border of an `error` card; `DECISIONS.md` and the Go comment say that a word that changes alone is seen only when another change records the member.

## Dev tools

- A throwaway Playwright script took the `LiveStatus` gallery in light and dark, and a throwaway page of the Kit docs server drew the forms the gallery has no data for (a dot with failures below it, a card with a comparison mark and an `error`, a pill with a word and no role) and read their computed styles (see the artifacts folder in the report).
