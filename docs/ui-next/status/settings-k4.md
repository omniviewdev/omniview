# settings K4: Divider and GroupHeader

- Worktree: `~/Repos/omniviewdev/worktrees/settings-k4`, branch `wip/settings-k4` (from `wip/settings-k1-tokens`).
- 2026-12-20: red tests committed first; `Divider` (hr or vertical separator; `bleed` none/end/both, `inset` 0/1/2) and `GroupHeader` (titled separator, optional fold with chevron in the disclosure slot, nested `depth` 0/1/2, `count` while folded, `aside`, `bleed` end/none) added with examples, tests, API report, kit-docs guidance.
- `stylelint.config.mjs`: the padding/margin/gap allow-list now accepts the layout tokens (`--ov-indent-step`, `--ov-indent-gap`, `--ov-row-inset`, `--ov-page-pad`, `--ov-disclosure-size`, `--ov-glyph-size`) and `calc()` of them and `var(--_depth)` with unitless numbers only. K1 left them out; `Tree` (K3) needs the same.
- Real-browser geometry (Chromium 1440x900, parts page, throwaway script): group line right edge == pane inner right edge; bleed `both` hr 1px from each pane border; nested group title at +20px (one `--ov-indent-step`); header lane 28px; line 1px.
- Deviations: `GroupHeader.bleed` is `'end' | 'none'` (plan had `'both'`, meaningless on a header whose start is the title); `Divider` and `GroupHeader` take `data-*` only (closed props). Divider bleed reads the global `--ov-page-pad` (container must pad by it), not a per-ancestor `data-ov-pad`.
- Not verified: kit probes, real host.
