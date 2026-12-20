# Smart Graph F9 — Live status on nodes and lines, off by default

Goal: the status word and role of a resource on its card, stack, summary and line, behind the host setting `graph.liveStatus` (off by default).

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/join9` · `wip/smart-graph-join9` · started from `33ddd08fc`.

## Progress

- 2026-12-20 — Ported the Kit paint (`a89683d3c`), the host and runtime projection (`d0f531a02`, only its F9 parts) and the gallery (`f8e91ed57`) onto main's steady drawing: `Drawing.paint` repaints cards and lines from the originals and reuses the layout and every route; the setting, the store, the scene options and the page's reads are new on main's F7 projection. Open question 4: the suggested answer is taken (`docs/graph/DECISIONS.md`).
- 2026-12-20 — Bench `live status batch through paint (50 status words and roles)` in `bench/render/graph-canvas.bench.tsx` (250 cards, 500 links, Chromium, one run of that case with `-t`): mean 2.30 ms, p99 5.59 ms, max 9.20 ms over 654 samples, within the plan's 8 ms to re-render. The machine was loaded (1 minute load average 60 to 66), so read it as an upper bound. The setup waits for `data-ov-status="attention"` on 50 cards: cards outside the view keep their attributes and draw no marks.
- 2026-12-20 — The screenshots showed a dot's status glyph drawn as a nested `<svg>` icon, 487 px wide in a browser. It is now drawn into the scene with the other glyphs of a dot, and a test checks that no `<svg>` nests in the dot's status mark.

## Dev tools

- A throwaway Playwright script took the `LiveStatus` gallery in light and dark (see the artifacts folder in the report).
