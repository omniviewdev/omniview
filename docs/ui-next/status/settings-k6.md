# settings K6: Toolbar

- `packages/kit/src/components/Toolbar/`: `Toolbar` (`role="toolbar"`, `start` / `end`, `size` compact | standard), `ToolbarToggle` (`aria-pressed` ghost icon button, `badge` count or `'dot'`), `ToolbarSeparator` (vertical rule; added beyond the plan's two parts because the keymap toolbar groups its controls with `|`).
- Every button stays a Tab stop; arrows, Home and End also move focus between buttons, wrapping. Keys pressed inside a field are left alone.
- A toggle takes the toolbar's size through context (`row` target in compact, 28 px in standard); a badge sits on the corner and takes no room; the badge count or "Active" is the button's description, the name stays fixed.
- `WorkspaceToolbar` is unchanged (opportunistic composition is deferred to W-K9).
- Tokens used: `--ov-control-height`, `--ov-row-target`, `--ov-glyph-size`, `--ov-spacing-*`, `--ov-border-subtle`, `--ov-accent`.
