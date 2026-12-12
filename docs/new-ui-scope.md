# Theme plugin implementation boundary

The new UI is `packages/kit/`, `ui-next/`, the curated runtime entry (`ui/v1` in the original plan, now `ui/v2`), `internal/settings/appearance_next.go`, `backend/pkg/plugin/`, and `plugin-sdk`. No other UI is read from, extended or migrated. A theme supplies data, not a runtime import, JavaScript contribution or Go binary. The T5 editor changes only user-owned families and exports portable packs.

## Integration outside that boundary

- Workspace packaging and registry validation must agree on the archive file graph. Distribution uses a platform-neutral archive and existing signing and install mechanisms.
- Native boot/window code applies the selected palette before showing the window. Lifecycle and cache changes prevent stale owners from repainting it.
- Private registry access uses the system credential store. Host caller checks keep local paths, installed provenance and credential-backed actions inside their intended trust boundary. A remote browser is not the native window's local filesystem principal. Opaque plugin documents must not gain the shell's authority through a frame.

These are host integration changes, not a broader UI migration. See the [requirements ledger](ui-next/status/theme-packs-requirements.md) for remaining release and evidence gaps.
