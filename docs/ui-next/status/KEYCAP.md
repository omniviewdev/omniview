# Keycaps for shortcuts

Replace the plain muted text each part drew for a keyboard shortcut with JetBrains/VS Code-style keycaps: one `kbd` box per key, joined by a thin `+` where the platform writes one.
The row of tools in the strip's end stops drawing any chord: the Search key is said by its tip.

- Workspace: `/Users/joshuapare/Repos/omniviewdev/worktrees/kit-keycap`
- Branch: `feat/kit-keycap` from `main`

## Deviations from the mock

The mock writes shortcuts as plain muted text (`design-lab/shell-menu.css` line 6: "H.keyHint, H.keyHints: plain muted text, never a keycap (ch 15:313, A5)"), and `#topbar-search` carries a `⌘K` hint (58 px wide).
The owner directed otherwise on 2026-12-19: every keyboard shortcut gets keycap treatment, and the Search button shows only the magnifying-glass icon.
So the shell differs from the mock in three ways, each named where the probe measures it:

1. **The Search control draws no chord.** It is the square of its neighbours (30 px), icon only; the key is said by the tip (`data-ov-tip-shortcut`) and by `aria-keyshortcuts`.
2. **The keys of the palette footer, the chords at the end of a row, and the shortcut line of a tooltip are caps.** Their height stays 16 px (the cap's line box minus its border, so pairs, rows and baselines do not move); their widths grow by the cap's padding and border. `palette-probe.mjs` keeps comparing heights, edges and gaps at 1 px and reports the widths instead.
3. **`KeyHint` grows a visible form.** `{ keys, label?, platform? }`: without `label` it is the caps alone, with one it is the cap pair the footer already had. Speech is read from the DOM (a hidden span of spoken words), not from a `spokenKeys` prop — the prop is gone, which is an API change for parts that passed it.

The mock chapter conflict (never a keycap) goes to the lead with this file; the owner ruling is dated above.

## Dev tools

```bash
pnpm exec vitest run packages/kit/src/shared/keys.test.ts packages/kit/src/components/KeyHint packages/kit/src/components/TooltipHost
pnpm exec vitest run ui-next/shell/palette ui-next/shell/settings
pnpm --filter @omniviewdev/kit run verify   # rebuilds the kit; ui-next imports the build
node ui-next/shell/probes/palette-probe.mjs
```

## Progress

- 2026-12-19: `packages/kit/src/shared/keys.ts` carries the chord grammar (`keyCaps`, `chordGlyphs`, `chordName`, `chordKeys`, `keyJoiner`, `keyboardPlatform`); the shell's `core/keymap/glyphs.ts` is gone, the shell keeps only the `shortcutText` cache (`core/keymap/shortcuts.ts`). `KeyHint` draws caps with a hidden span of spoken words; `TooltipHost` writes a shortcut line as caps; Search, `Foot`, `Row`, the keyboard window, the terminal parts and `kit-docs` all draw through them.
- 2026-12-19: kit api report updated (`spokenKeys` out, the keys module out); kit verify, `tsc` (app and test projects), `lint:ui-policy`, `lint:css` and the ui-next suite (662 files, 16005 tests) green; palette probe and targets updated for the ruler-less Search control.
- 2026-12-19: the palette probe found and the fix closed a real mix: a command whose chord arrives already written for another platform (`Ctrl+Alt+O` in the fixture on a Mac) was half-remapped by the caps (`Ctrl+⌥+O`), which put text in the row that its own name did not hold (axe `label-content-name-mismatch`). Words another platform wrote now pass through unremapped (`keys.ts`, `WRITTEN_WORDS`), while keys the grammar lacks (`F5`) stay plain keys without a Mac plus.
- 2026-12-19: `TooltipHost.examples` gains `WithShortcut`, so the parts page shows a tip whose shortcut line is caps; kit verify green again (7313 tests). The remaining probe failures on this machine (`frame boxShadow` colour serialisation, Button secondary borders, shell/strip/settings drift) all reproduce unchanged on a pristine `origin/main` checkout: they are this Chromium's serialisation of the committed colour-mix tokens and theme drift, not this change; the PR's CI runs are the verdict.
- 2026-12-19: PR #1389 review (CodeRabbit) fixes: Apple phones and tablets (`iPhone`, `iPad`; the word `iPod` is plugin vocabulary — `pod` — and may not stand in the kit) keep Command labels; a literal Plus key survives being written into a chord (`Alt++`, `⌥+` read back as two caps, `keyJoiner` splits only a plus between two keys); a glyph carried in written text speaks its word (`Ctrl+↑` says Control Up Arrow); the keyboard rows pass the component's `platform` to `KeyHint`; the two e2e locators match the exact name `Search`. Kit verify 7316, ui-next 16005, eslint clean.
- 2026-12-19: local probe remnant: `frame boxShadow` compares `rgba(0, 0, 0, 0.25)` (mock) against `color(srgb 0 0 0 / 0.25098)` (the committed `--ov-shadow-popup` color-mix token) on this machine's Chromium. Unrelated to this change: the token is unchanged from `origin/main`, whose CI runs pass.
