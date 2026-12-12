# @omniviewdev/kit

The new UI library of Omniview (`docs/ui-next/AGENTS.md` is the steering document; read it first). This file is the rule for part authors.

## Depending on the kit from a plugin

The kit is published to npm as `@omniviewdev/kit`, by the same workflow, with the same version and the same dist-tag as `@omniviewdev/runtime` and `@omniviewdev/vite-plugin` (`latest` for a stable release, `nightly`, `feature-<slug>`). Depend on it by version, or by dist-tag while the new UI is on its channel:

```sh
pnpm add @omniviewdev/kit@feature-ui-next
```

Pin the same version as the plugin's `@omniviewdev/runtime`. React and React DOM (`^19.3.1`) are peer dependencies. Import the parts from `@omniviewdev/kit` and the stylesheet from `@omniviewdev/kit/styles.css`.

The package ships the root entry, the stylesheet and `@omniviewdev/kit/theme` for authoring tools. `@omniviewdev/kit/examples` is for the parts page, the kit's tests and the workshop; it is not in the tarball, and it is never on the plugin shared-module list. The workflow publishes the kit only when the repository variable `NPM_PUBLISH_KIT` is `true`, which waits for the licensing of `LICENSING.md` (tracker row N16).

## Adding a part: add a directory, never edit the root barrel

Parallel pull requests each add a part, so no file may list every part by hand. The public entry and the examples registry are **generated from the part directories**:

```
src/components/<Part>/
  <Part>.tsx               the part
  <Part>.module.css        its styles
  <Part>.examples.tsx      its typed examples (one component without props per state; imported from "@omniviewdev/kit", never a relative path)
  <Part>.test.tsx          its tests
  index.ts                 its public exports, written by hand: the part's own surface, named, with `export type` for types
```

1. Create the directory with an `index.ts` (what plugins may import) and a `<Part>.examples.tsx`.
2. Run `pnpm --filter @omniviewdev/kit run refresh`. It writes `src/index.ts` (the public entry: one `export *` per directory, sorted), `src/generated/examples.ts` (the examples registry: one import per `*.examples.tsx`, sorted, keyed by the file name: `DataTable.parity.examples.tsx` is `DataTableParity`), and rebuilds the API reports (`api/kit.api.md`, `api/kit-examples.api.md`).
3. Commit the part and everything `refresh` changed.

Never edit `src/index.ts`, `src/generated/*` or `src/examples.ts` by hand: they are generated or hold only types, and CI (`generate:check`, `api:check`) fails when a generated file is stale. A directory without an `index.ts` is internal to its neighbours (`TableFit`): nothing of it is public. Foundation modules that are not parts (`src/theme`, `src/shared`) are the two fixed directories listed in `scripts/registry.ts`.

### A merge conflict in a generated file

Never merge a generated file by hand. Resolve the conflicts in your part's files, then run `pnpm --filter @omniviewdev/kit run refresh` and commit the result: both registries and both API reports are rebuilt from the merged directories.

## Action menus

`ui-next` provides one `MenuHost` per window. Register a local definition with `useMenu` **once per owning view**, not once per row. Give each trigger a stable record key. The resolver runs when a trigger opens, not when the table renders.

```tsx
const menu = useMenu(key => {
  const record = key === undefined ? undefined : records.get(key);
  if (!record) return [];
  return [{ kind: 'action', id: 'inspect', label: 'Inspect', onSelect: () => inspect(record.id) }];
});

// Inside the row renderer:
<button {...menuTrigger(menu, record.id)} aria-label={`Actions for ${record.name}`}>…</button>
```

Use `menuTrigger(menu, record.id, 'context')` on a keyboard-reachable element for secondary click, Shift+F10 and the Menu key. The same definition serves both invocations. Keep commands in the owning view; use `Select` for a form value and a palette for searchable commands.

The **Menu** section of `/?screen=parts` demonstrates toolbar overflow, grouped launch targets, nested commands, tab context actions, checked settings, and a virtualized 20,000-record table.

## Large views: one scroll region

A view that can be longer than the window (a detail page with tabs, a settings page, a plugin's page of sections) has **fixed chrome** and **one scroll region**. The chrome is the title, the actions, the tabs and any toolbar; it never scrolls away and its layout does not change when the tab changes or the content grows. The scroll region is the active tab's content. Never let the page scroll the chrome with it, and never nest a second scroller around a section.

Build it with `ViewFrame`, not with your own CSS: the min-height chain, the bottom inset, the scrollbar lane (on platforms with classic scrollbars) and the edge under the chrome are the part's.

```tsx
<ViewFrame
  label="Item content"
  header={<PageHeader title={name} commands={commands} />}
  tabs={<Tabs id={id} label="Item sections" tabs={tabs} selected={selected} onSelect={select} />}
  resetKey={selected}
>
  <TabPanel id={id} selected={selected}>{section}</TabPanel>
</ViewFrame>
```

- `label` names the scroll region; give it a name of its own, not the tablist's. With no tabs the region is a Tab stop, so the keyboard scrolls it; with tabs the tab panel is the stop.
- A section that is a virtualized table, an editor or a log owns its scrolling: set `fill`, and the frame adds no scrollbar of its own.
- A collection page (rows, quick filters, toolbar, footer) is `DataView`, which already keeps its chrome fixed and scrolls the table.
- The frame fills its parent and owns its 12 px inline inset and the scrollbar's 8 px lane (the shell's one slim scrollbar, always on): the chrome reserves the same lane as the body, so their content ends at the same edge. In the host, a page whose root is a frame declares `layout: 'frame'` (the host adds no padding around it); a page that does not is a `document` and scrolls whole, or a `pane` that owns its scrolling.
- `resetKey` names the selected tab. The frame keeps one offset for each: a tab it has not shown opens at its start, and one it has shown opens where it was left, so a tab never opens at the offset of the one before it. It is also written on the region as `data-ov-view`, so a host that remembers offsets keeps one for each tab.
- While the body is scrolled a 1 px rule shows at the chrome's bottom edge. It is drawn over the chrome's own air, so nothing changes size or moves.

## Theme family schema

`schema/theme/v1.json` checks the structure of a `*.theme.json` authoring file. The kit's color roles and built-in bases supply its closed vocabulary. `ThemeFamilyInput` from `@omniviewdev/kit/theme` describes authoring input, not the resolved palette sent to a window.

Use contract 3 for new families. Contract 2 accepts only the original 85 roles. Both contracts accept `chart-purple` and `chart-teal` from older families; they become `data-purple` and `data-cyan` when loaded. A contract 3 variant may use either spelling for a role, but not both. A child can use a different spelling than its parent.

The host and registry still validate each file. JSON Schema cannot check duplicate keys in raw JSON, unique variant IDs, references to declared palette keys or siblings, or sibling scheme agreement, cycles, and chain depth. They also enforce the combined limit of 2,048 palette entries and declared overrides, the file size limit, and the length of the owner-qualified theme ID. The schema does check scheme agreement with a built-in base.

Make schema changes in `tokens/familySchema.ts` or the source manifest, not in the JSON. From the host checkout root:

```sh
pnpm --filter @omniviewdev/kit run generate
pnpm --filter @omniviewdev/kit run generate:check
pnpm --filter @omniviewdev/kit run test tokens/familySchema.test.ts
```

Sync the generated schema, role vocabulary, and Go admission code when a theme contract changes:

```sh
node packages/kit/scripts/sync-theme-contract.mjs "$SDK_CHECKOUT" "$MARKETPLACE_CHECKOUT" "$REGISTRY_CLI_CHECKOUT"
node packages/kit/scripts/sync-theme-contract.mjs "$SDK_CHECKOUT" "$MARKETPLACE_CHECKOUT" "$REGISTRY_CLI_CHECKOUT" --check
```

Set the three variables to the corresponding checkout paths. The kit owns the generated schema and vocabulary. `pkg/theme` in the plugin SDK owns the Go decoder and manifest validator. The host's current public SDK pin predates those APIs, so the host, marketplace worker, and registry CLI use checked-in copies and build without adjacent checkouts.

## Compile a theme from a script

Import `compileThemeVariant` from `@omniviewdev/kit/theme`, not the UI entry. It runs in Node without a document, React, or styles. First check file size, reject duplicate JSON keys, validate against the SDK's JSON Schema, and check the combined 2,048-entry limit. Then pass the original parsed family and the plugin's unescaped ID:

```ts
import { compileThemeVariant, type ThemeFamilyInput } from '@omniviewdev/kit/theme';

function compileDark(family: ThemeFamilyInput, pluginId: string) {
  return compileThemeVariant(family, 'dark', { owner: pluginId });
}
```

On success, `definition` contains the complete palette, style settings and owner-qualified ID. `definition.pluginColors` retains overrides under their `owner.role` keys. `report.roles` shows the source of each color, including inherited declarations and computed colors. Both success and failure return warnings and informational findings; failures also return `errors` with stable codes. Errors include unmet contrast requirements. Apply no built-in baseline exceptions to authored themes.

Use `checkContrast` and `contrastPairs` from the same entry if a tool already has a resolved palette. After file validation, compile every variant to check its resolved palette.

## Commands

```sh
pnpm --filter @omniviewdev/kit run generate   # tokens, theme family schema, public entry and examples registry
pnpm --filter @omniviewdev/kit run refresh    # generate, build, and rewrite the API reports
pnpm --filter @omniviewdev/kit run verify     # generate:check, tsc, stylelint, tests, build, API reports
```
