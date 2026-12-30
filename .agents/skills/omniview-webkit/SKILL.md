---
name: omniview-webkit
description: Use for ui-next and kit component development, WebKit or Wails performance, table scrolling, high CPU, layout and blank rows. Includes Oxlint checks and repeatable WebKit replay.
---

# WebKit component checks

Start with `docs/ui-next/AGENTS.md`. Run from the host root. Keep experiments in an isolated workspace.

- Keep row keys, columns and snapshots stable when meaning is unchanged. Reuse order only after checking membership, keys and sort values. Deliver current rows; clear withheld data immediately.
- Observe wheel input passively unless cancelling. Never delay scroll coverage behind a debounce. Measure entering cells, batch reads before writes, invalidate on resize, fonts and data changes. Disconnect observers on unmount.
- Test reversal, shrink/restore, selection, focus and pinning. Count work, not just renders. Reject wins that move cost to another process, add stale rows or harm tail latency.

```sh
pnpm exec oxlint ui-next packages/kit/src
pnpm test:ui-policy
pnpm --filter @omniviewdev/kit build  # rebuild for each revision
# Requires Playwright WebKit (pnpm exec playwright install webkit).
for speed in read mid fast paired; do node .agents/skills/omniview-webkit/run.mjs "$speed" || break; done
```

The default production fixture uses 30,000 immutable rows. For your own isolated, same-origin fixture: `node .agents/skills/omniview-webkit/run.mjs fast http://127.0.0.1:PORT/list 'Table label'`. Use a settled, visible, fixed-height kit DataTable without grouped content. No existing browser session is used.

252 scripted offsets include direction changes. Compare identical count, geometry and distance. `early` counts positions outside the mounted index range immediately after the move. `late` counts misses at the next animation frame and fails the command. `peak` counts mounted rows. Quantiles are rAF intervals in ms. Inputs are deterministic; timing and event scheduling are not. Index coverage cannot prove paint or content correctness.

For release evidence, use **omniview-performance-profiling** and **omniview-instance-verification**. Verify the pinned Wails app, not just Playwright. Alternate A/B/B/A under recorded load. Keep instrumented coverage separate from clean CPU trials. Sum CPU time across WebContent, GPU process and host; report RSS and retained heap separately. Check physical wheel/trackpad and screenshots before claiming visual smoothness.
