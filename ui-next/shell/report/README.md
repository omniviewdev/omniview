# Report a problem

The Report a problem window (Help › Report a Problem… and Report Slowness…, and the same two commands in the palette). Plan: `omniview-telemetry-handoff/plans-and-docs/plans/05-crash-and-issue-reporting.md` section 2.8, work item E8.

## A window of its own, with no plugin code

Kind `report` (`backend/window/report.go`): one window, made when first asked (`WindowClient.OpenReport`), focused when it is open already, destroyed when closed, never saved with the session and never a tab drag source or target. `ui-next/main.tsx` renders `WindowKindScreen`; kind `report` draws the lazy chunk `window.tsx` and no shell.

The chunk imports no module under `ui-next/plugins` and not the runtime's root entry (`window.imports.test.ts` walks every module it reaches). A plugin runs in the main window's realm and could read the preview, which holds the logs a person is about to share. The report service's binding is imported from `hostReportClient.ts`, not exported from the runtime package that plugins import.

Not done: server mode (a browser has no native window; the plan's sheet with a "page extensions are loaded" warning is a later slice). The palette commands are offered in a native window only.

## What it holds

- `useReport.ts`: the state. The host (`internal/telemetry/hub/report`) holds the draft bundle; the form lives here and goes with each action. A change that needs the items collected again (category, plugin, a text to hide) asks for a rebuild and keeps only the newest answer.
- `view/IncludeList.tsx`: each item with its size, a Preview and a switch. `view/PreviewSheet.tsx`: logs and events as a table, traces as a tree, everything else as JSON; replacement markers (`<user>`, `<home>`, `<redacted>`) are highlighted.
- Destinations: Open a GitHub issue (the text holds the description, versions, plugins, a crash fingerprint and top frames, and a few performance numbers; at most 6 KiB, never logs; at most 8000 bytes of address) and Save bundle… (native save dialog). "Send privately" and the contact e-mail field are not drawn: they need the gateway path, which is not approved yet.
- A machine policy `reportIssueUrl` is not read: the host has no policy loader yet.

## Slow reports

Category Slow takes the "It was slow just now" capture (`TakeSlownessRetro`) before the draft is collected, and offers Record 10 seconds (`StartSlownessRecording` with the launch plugin, polled until it ends, or `StopSlownessRecording`) and Record again. When a capture changes, the draft is collected again, and the perf, profiles and flight items appear on. A profile preview lists its top 20 functions (`hub/report/profile.go`). The host calls `ReportCreated` once per report id when a bundle is saved or the issue is opened; a preview or a rebuild does not.

No default shortcut: the palette command `host.report.slowness` is bindable in Keyboard settings, but a default chord lives in `shell/core/keymap/defaults.ts`, outside this window.

## Checks

`pnpm exec vitest run ui-next/shell/report` and `go test ./internal/telemetry/hub/report ./backend/window`.
