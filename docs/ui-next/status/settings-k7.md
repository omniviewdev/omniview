# settings K7: SearchField match modes

- Worktree: `~/Repos/omniviewdev/worktrees/settings-k7`, branch `wip/settings-k7` (from `wip/settings-k8`).
- 2026-12-20: tests first, then the props, the joined mode button, examples (`MatchModes`, `InvalidRegex`), API report.
- Props (all optional, existing callers unchanged): `modes?: Partial<MatchMode>`, `onModesChange?(modes: MatchMode)`, `modeOptions?: ('caseSensitive'|'wholeWord'|'regex')[]`. `onModesChange` draws the button; without it the field is what it was.
- Rework (lead decision): the menu button crashed the parts page without a MenuHost and opened off its trigger. Replaced by three inline toggle buttons (Aa, ab, .*) inside the field's end: `aria-pressed`, each a Tab stop, no MenuHost.
- Layout: with `onModesChange` the root is the flex box (edge, radius, fill); the input flexes and the count lane shrinks first, so no padding step is needed and no stylelint disable.
- Decision: `invalid` is worked out by the field (`regex` on and `createMatcher` returns `{ error }`); a caller's explicit `invalid` overrides. The count lane stays the caller's ("Invalid pattern").
- Not run: real host check (no consumer yet; M3 uses it).
- Screenshots: /tmp/settings-evidence/k7-{void,light}-{MatchModes,InvalidRegex}.png (Chromium, parts page, no page errors).
