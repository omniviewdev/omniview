# settings-c1: core settings audit

Branch `wip/settings-c1` (from `wip/settings-h1`). Core settings in `internal/settings` now carry sentence-case labels, descriptions without "Defaults to" boilerplate, groups, order, page parents and page order. Placement tables live in `internal/settings/placement.go`.

- Pages: appearance(10) > layout, resourceVisuals; keymap(20, "Keymap"); general(30); editor(40); terminal(50); graphHistory(60); extensions(70); telemetry(80, "Privacy & Diagnostics"); developer(90, "Advanced").
- Setting ids unchanged. Ids in the plan that the host does not declare (new settings, old telemetry ids, `marketplace_url`) were not added; the real ids were placed.
- `textSize` uses `segmented`, not `slider`: it is a text setting with options.
- Editor slots `host:theme-picker`, `host:recorded-connections`, `host:extensions-disabled`, `host:resource-visuals` are declared; the adapter owns them.
- Terminal copy fixture `ui-next/shell/settings/model/testing.ts` follows the new terminal labels.

Checks: `GOWORK=off go test ./internal/settings/... ./backend/pkg/settings/...` with and without `-tags ui_next`.
