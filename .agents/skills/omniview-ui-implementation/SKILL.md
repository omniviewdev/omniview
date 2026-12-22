---
name: omniview-ui-implementation
description: Preserve Omniview UI/UX when building, fixing, migrating, or reviewing host/plugin views, forms, tables, charts, controls, CSS, themes, and component-library integrations. Use for every UI-affecting change, even an import-only library migration or data-layer cutover with visible consumers. Detect approved-composition drift, missing information, unsuitable density, native-control loopholes, and shared-library gaps before declaring completion.
---

# Implement UI without losing the approved experience

A library import proves provenance, not fidelity. A working query, green test, opened screenshot, or attractive story does not prove that the actual consumer preserves the approved UI.

## Before editing

1. Resolve the actual checkout, installed UI package versions, and affected consumers. Source stories from a newer checkout are not proof that an installed API exists.
2. Read component documentation, existing approved compositions, and the owning view. Extract a short **parity contract** covering appearance, interactions, information, density, and responsive behavior. Preserve the user's baseline images; never replace them to make a regression pass.
3. Classify work as preservation or explicitly approved redesign. A migration does not authorize a redesign. Record each intentional difference and its user approval. Do not infer permission from implementation convenience.
4. Check actual exported components and supported props/slots before inventing controls. Prefer existing components, then their composition, then an owner-reviewed shared capability. Keep domain decisions in the owning view; generic controls must not branch on plugin/resource IDs.

Use [the metrics incident](references/metrics-regression-case.md) as a regression example, not a universal chart specification.

## During implementation

- Use the kit (`@omniviewdev/kit`, `packages/kit`) where its parts fit. Keep shared control chrome, typography/density, icon sizing/gaps, theme tokens, card rhythm, and temporal interactions in the kit. Do not patch missing shared behavior with local resets, CSS overrides, copied story CSS, or a parallel custom component.
- Inspect composition, not component names. A caller can select the wrong variant, omit metadata, introduce unsolicited actions, or recreate layout while importing only approved components. Story-only layout needed by multiple consumers signals a missing shared composition contract.
- No application-native interactive substitutes. An approved wrapper forwarding `type="datetime-local"` still exposes browser-native temporal interaction; it does not become the themed date/time picker. Reuse existing date/time primitives before proposing another calendar. Semantic main/section/form markup and legitimate domain renderers remain valid.
- Preserve information categories independently: resource identity, series dimensions, owner/provider/datasource presentation, Current/History provenance, freshness, and advanced diagnostics. Do not replace identity with dimensions, parse opaque identity strings, invent labels, fabricate samples, or invent expiry times. Query only supported shapes; native-only metrics may correctly have no History.
- Fit fields to expected content within responsive bounds. Short counts/ports should not occupy a whole screen. URLs and queries can fill a bounded column. Use existing grouping/grid primitives where appropriate; do not blanket-ban full width or structural HTML.
- Verify density in the real context. `size="sm"` can still be card-stat typography; a compact component may still be too tall for a dense table. Scalar capacity bars and temporal sample bars are different primitives. Unknown bounds remain unknown; never use arbitrary constants or observed maxima as capacity.
- Preserve async loading, empty, error, permission, refresh, focus, and keyboard behavior. Reuse the established notification/error-history path rather than creating another feedback system.

## Layout and focus rings

- **Scroll regions draw no ring.** An element that scrolls and is a Tab stop of its own (a view body, a table, the page host) carries the kit's contract: `data-ov-scroll-region=""`, `role="region"` (or `tabpanel`), a label, `tabIndex={0}`. It stays keyboard-reachable and keyboard-scrollable; the kit's `base.css` draws no outline on it (as VS Code and JetBrains panes draw none). Never write a `:focus-visible` outline on it. Rings are for controls and rows only.
- **Focusable tooltip targets.** Text or a mark that is no control but is a Tab stop so that the keyboard reads its tip carries `data-ov-tip-target=""` beside `tabIndex={0}` and its tip (`data-ov-tip` or `{...tip()}`), and keeps a control's ring.
- **Ring contract.** `outline: 2px solid var(--ov-focus-ring)` (form controls: `var(--_ring)`), offset `-2px` (inside) or `0`, `1px`, `2px` (outside). Status colour goes through `outline-color` (`--ov-error-control`, `--ov-warning-control`).
- **Focus gutter.** An outward ring reaches 4 px past its control. The layout parts keep `var(--ov-spacing-4)` inside their clip: `ViewFrame` (body padding 4 at the top, 12 at the sides and bottom), `DataView`'s body region, the page host's `.content`. A box that must keep its place takes the gutter back with `margin: calc(-1 * var(--ov-spacing-4)); padding: var(--ov-spacing-4)`. No static rule judges clipping; the ring-clip probe (below) does.
- **Place pages with parts.** Use `ViewFrame` (header, tabs, one scroll region), `DataView` (collections), `Stack` (`gap`, `pad`) and the page host's layouts (`document`, `frame`, `pane`). No negative margins, no `calc(100% - Npx)` sizes, no literal px paddings in `ui-next/**`: the part owns the inset. Missing a layout capability is a library gap (next section).
- **Lint (errors).** stylelint (`packages/kit/stylelint/layout.mjs`): `ov/scroll-region-no-ring`, `ov/page-layout` (`ui-next/**`), `ov/focus-ring`; run `pnpm lint:css`. oxlint (`scripts/ui-audit/layout.mjs`, on in `.oxlintrc.json` for `ui-next/**` and `packages/kit/src/**`, off in tests, examples and probes): `layout/focusable-host` (a Tab stop on a non-control), `layout/region-tab-stop` (a region/tabpanel Tab stop outside the contract); run `pnpm lint:native`. Rule tests: `node --test scripts/ui-audit/*.test.mjs`.
- **Clipping.** The ring-clip probe judges it: `node packages/kit/probes/ring-clip-probe.mjs` (or `BASE_URL=<origin>` against a running instance) focuses every control and fails on a ring that is cut, covered, drawn on a scroll region or larger than 60% of the viewport. CI unit: `scripts/ci/probe-units/ring-clip.mjs`; runs locally and nightly. Design: `docs/ui-next/status/ux-layout.md`.

## When the library cannot satisfy a common need

Stop the substitution and record a **library gap** before accepting a workaround: owning package/component, requested capability, existing APIs inspected and why insufficient, affected consumers, reproduction/baseline evidence, and acceptance criteria. Fix the shared capability or obtain an explicit, narrowly scoped exception with owner, tracking reference, and removal condition. A ticket alone does not authorize a workaround. Do not expand scope beyond what the approved experience needs.

## Verify before completion

Exercise the actual consumer using the existing workspace and instance-verification workflow. Use real components and CSS, matched fixture/provider/resource/time range, theme, density, viewport, and pane width. Test relevant keyboard/pointer flows, overlays, error/empty states, long labels, units, and narrow layouts. Inspect actual pixels; DOM dumps and component stories cannot substitute for integrated screenshots or native rendering proof.

Check library compliance, composition parity, information/interaction preservation, and visual result separately. Finish reachable checks when runtime is unavailable, but do not claim a visual pass. Run `pnpm lint:ui-policy` for the deterministic static checks.
