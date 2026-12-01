# Page header commands that act on one of several targets

Branch: `feat/action-target-menus` (from `origin/main` c660ab475). Worktree: `/Users/joshuapare/Repos/omniviewdev/worktrees/action-target-menus`.

Goal: a header command (kit `PageHeader`) that acts on one of several targets offers the targets itself. The labelled button becomes a menu button with a dropdown of targets (icons, state text, disabled entries with a reason), replacing flat entries in the overflow menu and a button that is disabled with a "choose a target" reason. The same pattern works nested inside the overflow ("More actions") menu as a submenu.

Contract (additive, minor), in `packages/kit/src/components/PageHeader`:

- `PageHeaderCommand.menu?: readonly MenuItem[]`: non-empty and no `disabledReason`, the button is a menu button (label, trailing chevron-down, `aria-haspopup="menu"`, `useMenu` + `menuTrigger`); a press opens the menu and `onSelect` is not called. With `disabledReason` the button is unchanged and disabled (chevron still drawn). Empty or absent: today's behaviour. Applies to `primary`, `secondary`, `danger`. A secondary beyond the two drawn that has `menu` becomes a `kind: 'submenu'` item of the overflow menu.
- `PageHeaderMenuItem` (`OverflowEntry`) gains a submenu form: an entry with `items: readonly MenuItem[]` and no `onSelect`.
- An open menu is dismissed when what it draws changes: nested items are part of the revision of the overflow menu and of each command menu.
- `laneMode` counts the chevron's width for a menu button.

## Log

2026-12-01: Read `AGENTS.md`, `docs/ui-next/AGENTS.md` and the PageHeader, Button, Menu sources. Status file written. Next: read the mock for a button that opens a menu, then the failing tests.
2026-12-01: Worktree set up (`pnpm install --frozen-lockfile`, `task packages`, shim restored). Read the mock at `spec-baseline-2026-11-16` (see "The mock and the chevron"). Next: red tests (PageHeader, overflow, lane, Button, command stylesheet, host `guardCommands`), commit them, then the fix.

## The mock and the chevron

Searched the mock (`app/OmniviewNativeLab/frontend/mock`) for a button that opens a menu. The mock draws NO labelled page-header command with a menu chevron: `shell-page-kit.js` `commandOf` forwards only `disabled`, `tip` and `id` to `H.btn`, so the `haspopup`, `controls` and `expanded` that `k8s-resource.js` `menuOptions` adds to a command are dropped. `k8s-resource.js` `LAYOUT`/`sessionCommand` shows the intent: a Shell on a Pod with several containers is a plain header button whose press opens the `session-menu` (items from `sessionChoices`: the session glyph, the container name, `disabled` = the reason), named "Shell in <name>". Its face has no chevron and no `aria-haspopup` in the mock's DOM.

The nearest drawn control is the scope widget (`shell-kubernetes.js` `scopeLane`, `core.js` AWS lane): a ghost button, `aria-haspopup="menu"`, a 16 px glyph, the label, then `LuChevronDown` at 12 px; `core.css` `.scope-account` gives `gap: 4px`; the chevron keeps the artwork's pinned stroke (`base.css` `.ic > svg [stroke='#B4B8BF' i] { stroke: var(--int-icon-chevron) }`), the chevron role. The source-editor view button uses a 16 px chevron (a form-control convention, like the mock's select) and the session `+` is a split pair; neither is a labelled command.

Erratum note for the owner (not chosen silently): the mock has no header command with targets drawn as a menu button. The kit follows the scope widget: 12 px `chevron-down` after the label, `--ov-spacing-4` between them (the button's own gap), the chevron role of the artwork (unchanged for the neutral variants). Two paints that the mock never draws are decided here for legibility, as the kit's Select and ValuePicker do for the disabled role: a filled (primary) command draws the chevron in its text colour (the chevron role on the accent fill measures 1.0 to 2.4:1 over the nine themes, computed from the token values, the text colour 4.55 or more), and an unavailable command draws it in the disabled icon role.
2026-12-01: Process note: my first red-test edits went to the owner's checkout by a relative path (the editing tool's working directory is the owner's checkout, not the worktree). Reverted there with `git apply -R` (its `git status` is clean again, 0 changes) and applied here; every file tool call now uses the worktree's absolute path.
2026-12-01: Red tests written (Button chevron, command stylesheet, lane, overflow submenu entries, PageHeader command and overflow target menus, host `guardCommands`). Next: run them red, commit, then the fix.
2026-12-01: Red run: kit 40 failed of 235 in the six files it touches (each for the missing feature: no chevron, no menu, no submenu form, lane budget, stylesheet rule), host guard 4 failed of 14, the end-to-end target-failure test fails at the missing target menu. Red commit next.
