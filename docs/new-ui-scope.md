# Theme plugin implementation boundary

Theme packs target the next Omniview window: `ui-next/`, its `packages/kit/` token system, and next-only appearance settings in `internal/settings/appearance_next.go`. Use host bindings for installed data; a theme does not import the runtime, register JavaScript contributions, or ship a binary. If future plugin-facing types are needed, use the curated `ui/v1` entry.

Shared host install/lifecycle, workspace packaging, plugin SDK metadata, registry packaging and marketplace validation are in scope only to support these bundles. Keep the stable shell's UI, `ui/`, and `omniviewdev/ui` unchanged. Do not introduce a second token scale or executable theme content.

The ui-next personal theme editor is in scope under T5. It edits user-owned families and exports portable data-only packs; it never edits an installed pack.

[Milestone and requirement ledger](ui-next/status/theme-packs-requirements.md).
