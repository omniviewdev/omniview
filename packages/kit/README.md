# @omniviewdev/kit

The new UI library of Omniview (`docs/ui-next/AGENTS.md` is the steering document; read it first). This file is the rule for part authors.

## Depending on the kit from a plugin

The kit is published to npm as `@omniviewdev/kit`, by the same workflow, with the same version and the same dist-tag as `@omniviewdev/runtime` and `@omniviewdev/vite-plugin` (`latest` for a stable release, `nightly`, `feature-<slug>`). Depend on it by version, or by dist-tag while the new UI is on its channel:

```sh
pnpm add @omniviewdev/kit@feature-ui-next
```

Pin the same version as the plugin's `@omniviewdev/runtime`. React and React DOM (`^19.3.1`) are peer dependencies. Import the parts from `@omniviewdev/kit` and the stylesheet from `@omniviewdev/kit/styles.css`.

The package ships the root entry, the stylesheet and `@omniviewdev/kit/theme` for authoring tools and `@omniviewdev/kit/tree`, the framework-free tree model (rows, keys, open state, filter, type-ahead). `@omniviewdev/kit/splitter` is the resize engine of a separator (one style a frame, one commit on release, Escape, the keys), which the shell and `PaneStack` use. `@omniviewdev/kit/examples` is for the parts page, the kit's tests and the workshop; it is not in the tarball, and it is never on the plugin shared-module list. The workflow publishes the kit only when the repository variable `NPM_PUBLISH_KIT` is `true` (`LICENSING.md`).

## Extending the editor from a plugin

Use the host's `CodeEditor` from `@omniviewdev/kit`. Give it a parent with a definite height (for a detail tab, use `fill: true`). The plugin owns the draft, permissions, parsing and actions. The kit owns rendering, keyboard navigation, undo and worker lifetime. Do not bundle Monaco or register providers on a global editor.

| Goal                                   | Public API                                       | What the plugin supplies                                                                                                                            |
| -------------------------------------- | ------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| Collapse generated sections by default | `presentation.initialFolds`                      | Stable IDs and complete line ranges. Users can expand them.                                                                                         |
| Show an ownership or change lens       | `presentation.marks`                             | Gutter ranges, plain-text labels and `exclusive` or `shared` variants. `localChange` adds a change indicator.                                       |
| Report errors and warnings             | `markers`, `diagnostics`                         | A new array for the checked text. Clear stale results on edits; don't apply late results to a different revision.                                   |
| Offer YAML or JSON assistance          | `schema`                                         | An immutable local JSON Schema. Use fragment-only references (`#…`), not external URLs. Diagnostics do not authorize a write.                       |
| Add a query language                   | `language`, `completion`                         | `EditorLanguageDefinition` with a line tokenizer, theme roles and optional triggers. Offer completions from memory; `glyph` supplies a `VisualRef`. |
| Run a command or navigate to text      | `onRun`, `onDismiss`, `select`                   | Command/Ctrl+Enter, Escape outside popups, or a fresh selection object. `select` takes focus; omit it and `autoFocus` for passive views.            |
| Add a lens toggle or review mode       | `EditorWorkspace.actions`, `views`, `DiffEditor` | Plugin-owned controls and view state. Keep source mounted but hidden during review. Share `uri`, draft and `onChange` for editable review.          |

### Fold a section and annotate a line

This read-only example uses a fixed document so the boundaries are known. `generated` stays visible, its two children collapse, and `replicas` keeps its gutter annotation. The annotation is available from the gutter and the current line's annotation command.

```tsx
import { CodeEditor, type CodeEditorPresentation } from '@omniviewdev/kit';

const value = 'service: reports\ngenerated:\n  build: 17\n  revision: abc\nreplicas: 2\n';
const presentation = {
  documentKey: 'reports/config',
  value,
  initialFolds: [{ id: 'generated', startLineNumber: 2, endLineNumber: 4, verified: true }],
  marks: [{ startLineNumber: 5, variant: 'shared', label: 'Release team and autoscaler' }],
} satisfies CodeEditorPresentation;

export function ConfigPreview() {
  return (
    <CodeEditor
      uri="reports/config/17.yaml"
      language="yaml"
      readOnly
      accessibleLabel="Reports configuration"
      value={value}
      presentation={presentation}
    />
  );
}
```

For an editable document, pass `value` and `onChange` from the same draft. Derive presentation from an immutable snapshot of that draft. Reuse your existing parse; do not parse on every render. If a slow analysis finishes after an edit, discard it. Never relabel stale coordinates with the new text.

- **Identity:** `uri` identifies a model in a workspace. Change it to replace a draft and its undo history. `documentKey` identifies a logical visit: keep it across clean refreshes, change it for another document. A fold's `id` identifies the same region even when lines move.
- **Coordinates:** fold and gutter lines are one-based and inclusive. The fold header stays visible. Marker lines and columns are one-based; the end column is exclusive. Selection, completion and token offsets are zero-based UTF-16 code units with exclusive ends. Token offsets are relative to one line; selection and completion offsets are relative to the document.
- **Trust:** omit `verified` for inferred ranges. The editor then waits for an exact language-region match. For a first-paint fold, supply the range with the initial text and set `verified: true` only after verifying the entire region, including its last line. Skip partial, ambiguous or single-line ranges. Do not hide a neighboring key or a parent's delimiter. Find, selections and user edits take precedence over defaults. Removing a default is not an unfold command.
- **Privacy:** folds do not remove data. Find, copy and expansion can reveal it. Redact sensitive data before passing text to the editor.
- **Languages:** use a stable plugin-prefixed ID matching `^[a-z][a-z0-9-]*$`, excluding `text`, `plaintext`, `yaml` and `json`. The first definition wins for the window. Keep tokenizer state immutable; emit ordered, non-overlapping tokens. Custom completions replace a single-line range containing the caret. They do not augment built-in YAML or JSON.
- **Limits:** gutter annotations are not clickable inline code lenses. There is no public API for arbitrary inline HTML, custom hover widgets, persistent hidden text or raw engine options. Use workspace actions for interactive controls. `DiffEditor` does not take source presentations or custom language definitions.

### Warm an editor without opening it

`CodeEditor.preload()` returns `Promise<void>`. It loads shared code, styles and theme for this window, not a model, language worker, schema or plugin data. It does real main-thread work. Schedule it during idle time only after a readable, editor-capable view becomes likely to need it. Cancel a pending callback on departure. Do not block navigation on it or call it at plugin registration. Loading a plugin's own lazy editor component is separate.

On hosts with different kit versions, check `typeof CodeEditor?.preload === 'function'` before calling it and handle rejection. Mounting normally still works without preloading. Check `CodeEditor?.supportsPresentation === true` before doing expensive annotation work; this flag does not guarantee first-paint folding on older hosts. Check `CodeEditor?.supportsChosenSuggestions === true` before offering completions in an editor with `suggestions="chosen"`: an older host ignores the prop, and Enter then writes the first row.

In the repository, `src/components/CodeEditor/CodeEditor.examples.tsx` demonstrates tokenization, completions, markers and schemas. `src/components/EditorWorkspace/EditorWorkspace.examples.tsx` demonstrates shared undo with editable review. These are source examples, not plugin imports.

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
const menu = useMenu((key) => {
  const record = key === undefined ? undefined : records.get(key);
  if (!record) return [];
  return [{ kind: 'action', id: 'inspect', label: 'Inspect', onSelect: () => inspect(record.id) }];
});

// Inside the row renderer:
<button {...menuTrigger(menu, record.id)} aria-label={`Actions for ${record.name}`}>
  …
</button>;
```

Use `menuTrigger(menu, record.id, 'context')` on a keyboard-reachable element for secondary click, Shift+F10 and the Menu key. The same definition serves both invocations. Keep commands in the owning view; use `Select` for a form value and a palette for searchable commands.

The **Menu** section of `/?screen=parts` demonstrates toolbar overflow, grouped launch targets, nested commands, tab context actions, checked settings, and a virtualized 20,000-record table.

## Indentation

One scale for every hierarchical row (trees, settings nav, keymap tree, `PathTree`, `PipelineTree`, nested groups and menus). Tokens: `--ov-row-inset` (8), `--ov-indent-step` (20), `--ov-disclosure-size` (16), `--ov-indent-gap` (4), `--ov-glyph-size` (16).

A row starts at `--ov-row-inset + depth × --ov-indent-step`, then lays out `[disclosure 16][gap 4][glyph 16][gap 4][label]`. The disclosure slot is reserved on every row and empty on leaves, so a leaf's label aligns with its siblings' labels and a child's chevron sits under its parent's glyph. `--ov-indent-step` is the disclosure slot plus `--ov-indent-gap`.

Write the depth as a private custom property (`--_depth`, from `aria-level - 1`) and multiply it by the token: `calc(var(--ov-row-inset) + var(--_depth) * var(--ov-indent-step))`. A literal such as `calc(var(--_depth) * 16px)` fails `pnpm run lint:css` in every `*.module.css` outside the `Tree` internals. A part that is not hierarchical (the inspector's identity tile) keeps its own measure and says why.

The settings page measures are tokens too: `--ov-settings-label-col` (200), `--ov-settings-control-max` (420), `--ov-page-pad` (24).

## Tree, settings and keymap parts

Parts that a settings or keymap screen is built from. All have closed props (no `className`, `style`); each has examples on the parts page.

| Part                                           | Use                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| ---------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Tree`                                         | Selectable `role="tree"`: roving focus, arrows, Home/End, `*`, type-ahead, Enter, Shift+F10 menu, a fixed-height windower (about 60 DOM rows at 10,000 nodes). Nodes: `id`, `label`, `children`, `visual`, `emphasis`, `detail`, `count`, `status`, `modified`, `disabled`, `spoken`. Props: controlled `open`/`onOpenChange`, `selected`, `onSelect`, `onActivate`, `matcher`, `trailing`, `contextMenu`, `surface`, `handle`. The chevron slot is held on every row, so depth follows the indentation scale. |
| `GroupHeader`                                  | Titled separator: title (Title Case, at most four words), a line to the pane's right edge, optional fold with the chevron in the disclosure slot, `depth` 0 to 2, `count` while folded, `aside`.                                                                                                                                                                                                                                                                                                               |
| `Divider`                                      | `hr` or vertical separator. `bleed` (`none`, `end`, `both`) cancels `--ov-page-pad`, so the container must pad by it; `inset` 0 to 2 steps.                                                                                                                                                                                                                                                                                                                                                                    |
| `SettingsRow`                                  | One setting: `aligned` (label column `--ov-settings-label-col`, control up to `--ov-settings-control-max`; switches stand in the control column) or `stacked`; `depth`, `modified` start bar, `onReset` slot, one message lane, `restart`, `disabledReason`, `matcher`, `flash`, `divider`. Help and message are not reserved: a bare row is 32 px.                                                                                                                                                            |
| `Toolbar`, `ToolbarToggle`, `ToolbarSeparator` | `role="toolbar"`; every button stays a Tab stop and arrows, Home and End also move; toggles are `aria-pressed` with a count or dot badge.                                                                                                                                                                                                                                                                                                                                                                      |
| `SearchField` modes                            | `modes`, `onModesChange`, `modeOptions` add three toggles (match case, whole word, regex) inside the field. An invalid regex marks the field `invalid` on its own.                                                                                                                                                                                                                                                                                                                                             |
| `Highlight`, `createMatcher`                   | `createMatcher(query, mode)` compiles once and returns a `Matcher` or `{ error }`; never throws. `Highlight` marks its ranges and allocates nothing when there is no match.                                                                                                                                                                                                                                                                                                                                    |
| `KeyHint`                                      | `variant="caps"` draws one outlined keycap per key; `keys` takes a chord or a list of chords.                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `ShortcutRecorder`                             | Captures a chord. `record` mode applies the modifier rule and the caller's `validate`; `find` mode commits every chord with no rule. Tab leaves, bare Escape cancels.                                                                                                                                                                                                                                                                                                                                          |
| `Select`                                       | `SelectOption.group` draws runs of one group as an `optgroup`.                                                                                                                                                                                                                                                                                                                                                                                                                                                 |

### The tree model

`@omniviewdev/kit/tree` is the DOM-free model under `Tree` and the shell sidebar: `flatten`, `visibleRows`, `allGroupIds`, `filterTree` (keeps the ancestors of a hit and opens them), `typeahead`, `press` (keys to a result), `toggled`, `revealed`, `startingOpen`, `stopOf` and `createTreeMemory`. It imports nothing from React; the `check-dist` script fails the build if it does.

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
  <TabPanel id={id} selected={selected}>
    {section}
  </TabPanel>
</ViewFrame>
```

- `label` names the scroll region; give it a name of its own, not the tablist's. With no tabs the region is a Tab stop, so the keyboard scrolls it; with tabs the tab panel is the stop.
- A section that is a virtualized table, an editor or a log owns its scrolling: set `fill`, and the frame adds no scrollbar of its own.
- A collection page (rows, toolbar, footer) is `DataView`, which already keeps its chrome fixed and scrolls the table.
- The frame fills its parent and owns its 12 px inline inset and the scrollbar's 8 px lane (the shell's one slim scrollbar, always on): the chrome reserves the same lane as the body, so their content ends at the same edge. In the host, a page whose root is a frame declares `layout: 'frame'` (the host adds no padding around it); a page that does not is a `document` and scrolls whole, or a `pane` that owns its scrolling.
- `resetKey` names the selected tab. The frame keeps one offset for each: a tab it has not shown opens at its start, and one it has shown opens where it was left, so a tab never opens at the offset of the one before it. It is also written on the region as `data-ov-view`, so a host that remembers offsets keeps one for each tab.
- While the body is scrolled a 1 px rule shows at the chrome's bottom edge. It is drawn over the chrome's own air, so nothing changes size or moves.

## Theme family schema

`schema/theme/v1.json` checks the structure of a `*.theme.json` authoring file. The kit's color roles and built-in bases supply its closed vocabulary. `ThemeFamilyInput` from `@omniviewdev/kit/theme` describes authoring input, not the resolved palette sent to a window.

Use contract 3. Other contracts and unknown role names are rejected. Built-ins retain calibrated colors; provenance identifies a hand-set color as inherited rather than derived.

The host and registry still validate each file. JSON Schema cannot check duplicate keys in raw JSON, unique variant IDs, references to declared palette keys or siblings, or sibling scheme agreement, cycles, and chain depth. They also enforce the combined limit of 2,048 palette entries and declared overrides, the file size limit, and the length of the owner-qualified theme ID. The schema does check scheme agreement with a built-in base.

Make schema changes in `tokens/familySchema.ts` or the source manifest, not in the JSON. From the host checkout root:

```sh
pnpm --filter @omniviewdev/kit run generate
pnpm --filter @omniviewdev/kit run generate:check
pnpm --filter @omniviewdev/kit run test tokens/familySchema.test.ts
```

The kit defines the public schema and role vocabulary; [plugin-sdk v0.39.0](https://github.com/omniviewdev/plugin-sdk/releases/tag/v0.39.0) publishes these authoring artifacts and owns the Go decoder and CLI. Downstream Go consumers import the released packages. When changing the contract, publish the matching SDK before bumping the host dependency. Do not copy SDK Go sources into the host.

From the host root, `node packages/kit/scripts/generate.ts --check-sdk` compares generated assets to the pinned Go module. Use `--sdk-assets "$OUTPUT_DIR"` to prepare those assets for an SDK release. Neither command copies Go sources.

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
