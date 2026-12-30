# Report a problem

The Report a problem window (Help › Report a Problem… and Report Slowness…, and the same two commands in the palette). Plan: `omniview-telemetry-handoff/plans-and-docs/plans/05-crash-and-issue-reporting.md` section 2.8, work item E8.

## A window of its own, with no plugin code

Kind `report` (`backend/window/report.go`): one window, made when first asked (`WindowClient.OpenReport`), focused when it is open already, destroyed when closed, never saved with the session and never a tab drag source or target. `ui-next/main.tsx` renders `WindowKindScreen`; kind `report` draws the lazy chunk `window.tsx` and no shell.

The chunk imports no module under `ui-next/plugins` and not the runtime's root entry (`window.imports.test.ts` walks every module it reaches). A plugin runs in the main window's realm and could read the preview, which holds the logs a person is about to share. The report service's binding is imported from `hostReportClient.ts`, not exported from the runtime package that plugins import.

Not done: server mode (a browser has no native window; the plan's sheet with a "page extensions are loaded" warning is a later slice). The palette commands are offered in a native window only.

## What it holds

- `useReport.ts`: the state. The host (`internal/telemetry/hub/report`) holds the draft bundle; the form lives here and goes with each action. A change that needs the items collected again (category, plugin, a text to hide) asks for a rebuild and keeps only the newest answer.
- `view/IncludeList.tsx`: each item with its size, a Preview and a switch. `view/PreviewSheet.tsx`: all of an item, as the person sends it. Records, spans (indented) and lines of JSON are rows of a `DataTable`, which mounts those in view; a row opens whole. Replacement markers (`<user>`, `<home>`, `<redacted>`) are highlighted.
- Destinations: **Send** (private upload through the host: `prepare` freezes one reviewed revision, `submit` uploads exactly that revision, `cancel` stops it) and **Save bundle…** (native save dialog). The window shows Preparing, then Uploading, then the receipt (`ovr_…` and a deletion code with Copy and Save). A failure after the upload began says "We couldn't confirm delivery", never "Not sent"; Retry sends the same revision, and any edit makes it stale so that the next Send prepares again. Nothing opens a browser or an external tracker. `Draft.unavailable` (policy, no endpoint) disables Send with its reason and leaves Save available; the flight recording is save-only and holds Send back while it is on.
- Form: what went wrong (required, 8 KiB), expected result and steps (4 KiB each), frequency, impact, plugin, an earlier `ovr_` reference, a reply e-mail sent only when the person ticks permission, and a separate off-by-default consent to share the description with approved AI tools. "Included in this report" shows the required envelope the host names (`Draft.environment`), the person's words and images with sizes, then the switchable items.
- Screenshots (`images/`, `view/Attachments.tsx`, `view/ImageEditor.tsx`): up to three PNG or JPEG images, from the picker, the paste keys with focus in the section, or the Paste image button; the clipboard is read only on those acts. `inspect.ts` checks type, animation, 10 MiB and 16 megapixels from the header before `codec.ts` decodes one file at a time with its orientation applied, caps the long edge at 2560 px, and writes a still PNG or JPEG from a canvas (no EXIF, GPS or file name); the original bytes are dropped. The editor draws by drag or by four typed numbers and applies crop and opaque cover rectangles to the pixels, Undo, Done. Above 2 MiB an image is flagged and Send waits until it is made smaller (explicit, 75%) or removed. The sent form is `Support.images`, final data URLs.
- A machine policy `reportIssueUrl` is not read: upload policy (`Draft.unavailable`) is the host's.

## Slow reports

Category Slow takes the "It was slow just now" capture (`TakeSlownessRetro`) before the draft is collected, and offers Record 10 seconds (`StartSlownessRecording` with the launch plugin, polled until it ends, or `StopSlownessRecording`) and Record again. When a capture changes, the draft is collected again, and the perf, profiles and flight items appear on. A profile preview lists its functions by their own cost (`hub/report/profile.go`). The host calls `ReportCreated` once per report id when a bundle is saved or the report is acknowledged; a preview or a rebuild does not.

No default shortcut: the palette command `host.report.slowness` is bindable in Keyboard settings, but a default chord lives in `shell/core/keymap/defaults.ts`, outside this window.

## Checks

`pnpm exec vitest run ui-next/shell/report` and `go test ./internal/telemetry/hub/report ./backend/window`.
