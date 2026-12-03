# Rich source and diff editor: Pods integration

Workspace: `../worktrees/rich-editor-collection/workspaces/rich-editor/{omniview,kubernetes}` relative to the owner's host checkout. Both branches: `feature/rich-editor-efa26e7d`. Host base `93a79160`; Kubernetes base `e3f8710c`. Goal: one plugin-neutral editing surface, first consumed by the real Pods page.

2026-12-03: Opened the native reference app. Traced decisions C2, MNR-E1–E5 and the mock's chapter 12 ET1–ET10. These are requirements, not verification results.

## Requirements and ownership

| Owner | Contract | Observable acceptance |
|---|---|---|
| Kit | Trimmed Monaco behind an engine-independent public API. No arbitrary Monaco options, editor instance, plugin ID, or cluster calls. | Another plugin can open a read-only JSON document or compare two strings without importing Kubernetes or Monaco. |
| Kit | Schema-aware YAML/JSON. Local completion, hover, field descriptions, validation and exact-document diagnostics. No automatic external schema downloads. | A known enum completes; invalid types are marked; unrelated documents do not acquire the schema. Untrusted descriptions cannot execute commands. |
| Kit | One 40px command lane; 28px icon buttons; accessible names, focus tooltips, keyboard reachability. Container-aware overflow. No repeated resource identity. | Find, Symbols, applicable change navigation, and More work at full width and in the narrow inspector. Read-only documents do not expose Replace. |
| Kit | More contains supported go-to-line, folding, wrapping and editor commands. Wrap affects both diff panes. Format is not a synonym for YAML mode. | No enabled dead actions. Do not advertise a formatter or permanent outline tree. Editor widgets consume Escape before their parent. |
| Consumer and kit | YAML first. Review compares a named baseline to the draft. Optional form, sheet, or recovery commands require actual backing capabilities. | Switching review and source preserves draft, Undo, selection, and scroll. One authority for the mutation, never one button per surface. |
| Plugin | Own resource identity, schema request, baseline version, permission, operation errors, conflict handling and acknowledgment. Local diagnostics are not API-server admission. | A watch refresh cannot overwrite a dirty draft. A late reply cannot change a different Pod. Never retry a rejected update by dropping its resourceVersion. |
| Host and kit | No Monaco in initial dependency closure, no startup workers, no CDN/blob workers. Start only the required language services. | Inspect production module graph and network/worker traces before and after first editor mount. |
| Schema owner | No schema calls on list navigation. Coalesce simultaneous registrations. Release exact owner on unmount. | Count calls for list, first editor, second editor, close and reopen. Ensure closed owners leave no associations. |
| Model owner | One live model per URI, detach before disposal. No per-keystroke editor recreation, theme rebuilding or full schema re-registration. | Forty open/close cycles leave zero models. Check undo after source/review toggles. |

References: `docs/ui-next/optimisations.md` §6 and MNR-E1–E5; `docs/ui-next/decisions.md` C2; design lab `frontend/mock/research/int-ui/12-workspace-components.md` ET1–ET10 and `k8s-editor-toolbar-research.md`. Comparison dimensions: 1440×900, 1280×800, and approximately 730px editor width. Record both code viewport and command target geometry.

## Dev tools

`omniview-dev workspace init` and `workspace create` created isolated worktrees and state. Native mock launched with macOS `open`. Use targeted unit tests, a real host surface and a bounded two-CPU performance run; distinguish measured, source-confirmed and unverified behavior.

## Scope decision and kit evidence

2026-12-03: The owner selected local drafts and diff only. No Save, mutation capability, server dry-run, or admission claim. A new live write would require a separate acquisition-bound authority contract.

The [mock catalog](rich-editor-mock-catalog.md) separates working controls from decorative settings and simulated cluster behavior. It records source paths for each feature.

Kit revision `1c691f5089`: Chromium and WebKit each completed 40 open/close cycles with zero remaining models. Reopening did not restore discarded edits through Redo. A 291,700-byte YAML document required 80 full-text reads for 80 edits. This measures buffer access, not end-to-end typing latency. The production entry contained no editor modules; the eager-import negative control failed as intended. Native WKWebView was not exercised in these measurements.
