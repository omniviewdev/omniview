# Status: BM1 (brand marks for credential kinds)

- Agent: CredentialBrandMarks
- Goal: a short, reviewed list of real brand marks (kit `BrandMark`), each under the brand's published guideline, with a NOTICE entry and a note; the Credentials page maps a kind to its mark (`core/brands.ts`).
- Worktree: `~/Repos/omniviewdev/worktrees/brand-marks`
- Branch: `feat/credential-brand-marks`
- PR: see the PR for the branch (ready, base `main`; not merged)

## Log

- 2026-12-09: read the guideline of twelve brands (docs/ui-next/brand-marks/README.md has each decision with its quote and URL). One mark is allowed: PostgreSQL. Eleven are not (Kubernetes: allowed by its guideline but the vocabulary guard of decision A13 refuses the word in the kit and the host; GitHub and MongoDB and Redis: unclear; the rest: approval, agreement or text only).
- 2026-12-09: `BrandMark` and the PostgreSQL artwork built; kit `verify` green; probe `brand-mark-probe.mjs` green in WebKit and Chromium at both viewports in all nine themes (800 checks); both controls detected and NOT DETECTED with their assertion off, in both engines.
- 2026-12-09: `uptime` before the probe runs: load averages 9.45 12.32 12.49 (other agents on the machine).

## Dev tools

- `packages/kit-docs/content/collections.ts`: the part's guidance (the docs build needs one for every public part).
- `packages/kit/probes/brand-mark-probe.mjs` (units `brand-mark` and `brand-mark-controls` in `scripts/ci/probe-units/brand-mark.mjs`): the part on the parts page, all themes, both engines; `SHOTS=<dir>` writes the screenshots; controls `light-shows-dark-version`, `image-stretched`.

## NOT verified

- Not run in the real host with real data: the page has no PostgreSQL kind yet (the kinds catalog is another row), so the mark is seen on the parts page only. `core/brands.ts` keys the kind id `db.postgres`; the kinds catalog must use that id or change the line.
- The legal reading is an engineering one; the owner signs off (see the open points in `docs/ui-next/brand-marks/postgresql.md`).
