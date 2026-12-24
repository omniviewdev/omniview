# KIT-CONTRAST-001: built-in contrast deficits

**Resolved locally in `worktrees/theme-packs-plan`.** Across nine built-ins, 177 policies produce 1,512 applicable theme/policy combinations. None report errors or warnings. The audit also reports zero advisories from the three color-vision simulations. The 21 informational findings are policy exemptions, not failures. No threshold or severity was lowered.

The error pass removed 69 errors and left 49 warnings. The warning pass corrected secondary and disabled text, syntax, terminal ink, selection edges and status separation. It also cleared the 113 separate color-vision advisories reported for the previous palettes. Status glyphs and labels retain their original meanings.

The updated palettes separate control borders from their backdrops and improve text, status, syntax and terminal ink on their actual fills. Selected rail glyphs and image silhouettes use `fg-over-accent` on the accent fill; pinned filter icons still use `icon-active` on the inactive selection. High-contrast selections retain separate fill and stripe checks.

**Gate:** `pnpm --filter @omniviewdev/kit run contrast:audit --json` lists raw `findings` and separate `simulationWarnings`. The kit's `tokens/builtinContrast.test.ts` rejects any built-in error or warning in either set. There is no per-theme exception inventory. Personal and portable themes use the same measurements, but their warnings remain advisory. Round-tripping every built-in through DTCG passes strict plugin lint.

### Informational exemption review

Retain all 21 findings: seven standard palettes × three inactive-control surfaces. [WCAG 2.2 SC 1.4.3](https://www.w3.org/TR/WCAG22/#contrast-minimum) sets no minimum text contrast for an inactive UI component. That exception does **not** extend to a read-only field, a status message, or a separate explanation of why an action is unavailable.

| Disabled ink on | Reviewed use | Standard palette range |
|---|---|---|
| `bg-inline` | NumberInput value when unavailable for editing | 1.49–1.92:1 |
| `bg-island` | Disabled form control; read-only has a separate selector | 1.59–2.12:1 |
| `bg-popup` | Unavailable menu item | 1.40–1.80:1 |

These ratios are observations, **not passing text-contrast scores**. Both high-contrast palettes retain the project's 4.5:1 target on the same three surfaces; all six combinations exceed 4.60:1. The policy test injects identical foreground and background colors and verifies that only these three normal-mode pairs receive an informational exemption.

**Scope:** the audited surfaces include documented alpha compositing on nominal opaque backdrops. This does not certify translucent windows over arbitrary desktops, every third-party palette, or WCAG conformance for the application.
