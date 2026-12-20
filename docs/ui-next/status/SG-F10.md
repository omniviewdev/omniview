# Smart Graph F10 — Motion, off by default

Goal: play the changes of a live flow as one short sequence (exit, move, enter, status and one pulse), behind the host setting `graph.liveStatus` (off by default) and both reduced-motion gates.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/join10` · `wip/smart-graph-join10` · started from `a2db06315` (main with F0 to F7, F9 and F12).

## Progress

- 2026-12-20 — Ported the old F10 (`1d73f8d34`) onto main's steady drawing. The pure plan (`motion.ts`), the sequence (`useGraphMotion.ts`, `graphAnimations.ts`) and the glyph controller (`useProgressMotion.ts`) keep their design; `Drawing.intent` folds the commands of a batch (Tidy, Re-arrange, closing and opening) and the canvas hands the sequence the scene it drew before and after. `placementFrames` finds the one transfer that earns a travelling copy.
- 2026-12-20 — The plan said the canvas read the system preference only. #1310 already made it read both gates, so F10 moved that check into `motionGate.ts` (one truth table for the glide, the sequence and the glyph) and made the duration tokens follow it. In that table `normal` in the window overrides the system, as every part's CSS and the existing glide test already say; this replaces the old F10 stance that neither gate can opt back in (recorded in `docs/graph/DECISIONS.md`).
- 2026-12-20 — A flow's progress glyph no longer turns by CSS; only the bounded controller turns it (in view, 30 s after its last change, at most 60, none during a sequence). Rings keep their arcs and the list view is unchanged.
- 2026-12-20 — Duration tokens `--ov-duration-exit`, `--ov-duration-move` and `--ov-duration-pulse` beside `--ov-duration-short`, zeroed under either gate; `DURATIONS` and `EASINGS` are generated for the scripted sequence. The API report gained the three names in `TokenName`.
- 2026-12-20 — The Live changes example plays each event of the motion table (created, deleted, replaced, rescheduled, migrated, ready, unready, joins and leaves a stack, closes and opens a frame, Tidy, Re-arrange) and has Migrate and Animate buttons. There is no public `replacements` prop: the ghost needs the same id between two placement frames, which Migrate does and Reschedule (a new id) does not.
- 2026-12-20 — Host: `GraphSnapshot.animate` is the setting on, a flow page, and time not fixed; the Centre passes it to the canvas. The Centre still draws rings until F8, so no page animates end to end yet.
- 2026-12-20 — Dropped frames, 20 changes at 250 nodes: 0 in Chromium with motion on or off; 5 and 10 in Playwright WebKit with motion on against 3 and 4 with it off (the long frame is the update itself). The numbers, the load and the decision (off by default until a native WKWebView trace on the reference desktop) are in `docs/graph/DECISIONS.md`.

## Dev tools

- Throwaway Playwright scripts played the Live changes example in a Chromium window and scrubbed each event frame by frame through the Web Animations API (`currentTime`), checked that `document.getAnimations()` is 0 at rest and with Animate off, and read the spinner and ghost lifetimes in real time. The scripts, a contact sheet per event in dark theme, three events in light, and the performance page, result and Chromium trace are in the artifacts folder of this phase (`artifacts/f10-join`).

## Gates

- Kit `verify` ran three times. Stylelint refused `border-radius: inherit` on the pulse ring and the vocabulary guard refused `namespaceURI` in `graphAnimations.ts`; both are fixed (`var(--ov-radius-popup)`, `instanceof SVGElement`). The last run passed 7942 of 7943 tests; the one failure is the wall-clock bound `src/log/regexSafety.test.ts` "judges a pattern in one pass" (71 ms against 50 ms with a load average of 50 to 60), which passes alone (96 tests). As `test` stopped the chain, `build` (dist check, 188 tokens) and `api:check` were run by hand: the report changed only in `TokenName`, was updated with `api:update`, and `api:check` then passes.
- ESLint on `packages/kit/src/components/GraphCanvas`, `packages/kit/tokens`, `bench/render`, the Centre and `model.status.test.ts`: clean, with no React Compiler skip note. `ui-next/graph` as a whole reports errors (nullish coalescing, exhaustive switch) in files and lines this change does not touch.
- `node --test scripts/react-compiler.test.mjs`: 14 pass.
- `vitest run ui-next/graph ui-next/plugins/host/relationships`: 45 files, 1210 tests pass, including `GraphSnapshot.animate` in `model.status.test.ts`.
- `pnpm --filter @omniviewdev/kit-docs build`: passes (116 script tests, 238 thumbnails); `foundations.test.ts` pinned 185 tokens and now says 188.
- Acceptance: `motion.test.ts` (the plan is a pure function of two scenes, the 600 ms cap, the 60, 150 and 151 limits); `GraphCanvas.motion.test.tsx` (each gate from the start and during playback gives zero animations, `normal` overrides the system, no animation one second after the last change by `document.getAnimations()`, a batch of 20 changes within 600 ms and 60 elements, Re-arrange, frame closing and opening, dots, and the Live changes example playing each event); `progressMotion.test.tsx`; `tokens/render.test.ts` (the truth table of the two gates for the durations).

## Not verified

- The native WKWebView (`wkperf`) trace on the reference desktop, and the Kit's WebKit probes (`kit-probe.mjs`); Chromium and Playwright's WebKit were the only engines.
- The host's `tsc -p tsconfig.app.json` and `tsconfig.test.json`: they fail in this worktree on `Cannot find module '@omniviewdev/runtime…'` (the runtime package has no types built here), with no error that names this change.
- Known visual limits, kept from the old design: the exit art has no text, lines snap during Tidy and Re-arrange, the summary card scales its text while a frame closes or opens, and the destination card of a ghost is visible from the first frame.
