# settings-h3: settings navigation on the kit Tree

Branch `wip/settings-h3` (on `wip/settings-int`). `ui-next/shell/settings/view/Nav.tsx` draws the navigation with the kit `Tree`; `Nav.module.css` keeps only the search lane, the Plugins caption and the search results.

- No Core node. Core pages are top-level rows in semibold (`emphasis: 'strong'`); a page whose `parent` names another core page nests under it (indent, chevron and selection are the Tree's).
- A flat, non-collapsible "Plugins" caption (`h2`) sits between two trees (`Settings pages`, `Plugin settings`). Plugin roots sort by title; a plugin's declared child pages nest under it by `PageView.parent`.
- Browsing follows focus (a page row that takes focus selects its page). Groups are open unless closed; a newly selected page opens the groups above it once.
- Modified dot: a page with a visible field that differs from its default or has a draft.
- Search covers page titles and keywords, group labels, setting labels and setting keywords; matches are marked with `Highlight`; each result says where it is (`Editor › Minimap › Group`). An unusable query (never with the default mode) says so.
- `FieldSpecView.keywords` added (`core/fields`) so a search reaches setting keywords.
- Body selectors moved from `[aria-current="page"]` / `data-settings-page` to the Tree's `[role=treeitem][aria-selected=true]` / `data-ov-id` (H4 owns Body; same lines).

Deviations: no page/plugin glyphs in the nav (the Tree has no image slot; JetBrains has none): the three tests of plugin image/brand marks and the glyph-column test are removed. A row's accessible name is its title plus ", Modified" while the dot shows. Plugin child pages need Body (H4) to hand every declared page to the Nav with `parent` set; the Nav side is done and tested.

Checks: `pnpm vitest run ui-next/shell/settings`, `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json`. Evidence: `/tmp/settings-evidence/H3-*.png`.
