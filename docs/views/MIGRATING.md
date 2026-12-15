# Migrate views

Each entry names what was removed, why, and what replaces it.

## One cell vocabulary for lists, sections and documents

Added:

- `@omniviewdev/kit`: `CellView` and the cell types, which are the vocabulary `omniview.cell/v1`: `Cell` and one type for each of its 16 kinds (`text`, `status`, `age`, `elapsed`, `time`, `ref`, `none`, `number`, `quantity`, `ratio`, `tags`, `bool`, `finding`, `mark`, `sparkline`, `stackbar`). The kit also exports `isChipTone`.
- `@omniviewdev/runtime/ui/testing`: `admitCell`, `CELL_VOCABULARY`, `CELL_LIMITS` and the type `CellRefusal`. `admitCell` returns the cell, or the code of its first fault (`kind`, `field`, `cap`, `unit` or `role`), and never echoes what the plugin sent.
- The golden corpus, `packages/omniviewdev-runtime/src/ui/contract/cell-corpus/`: one JSON file for each valid cell and for each refused value. The Go projection of cells is written against these files.

Why: a list, a section and a document each drew the values of a plugin's own types (a cell with its text already formatted, four age formatters, three state cells). A cell is now data of one closed set, with amounts in the units of the signal vocabulary and no colour, function or node in it. The kit draws every kind, so the same cell is the same pixels everywhere, and the host can check what a plugin hands over.

Replacement: nothing is removed by this change, so a plugin changes nothing yet. A plugin that draws a cell in its own React code can use `CellView`; one that hands cells to the host as data can check them with `admitCell` in its tests. The first-party plugins' lists move to the vocabulary next, and the section contract of a detail page takes cells in a later change, with its own entry here.

## Resource component descriptors removed from the host

Removed:

- Wails service `backend/pkg/plugin/ui` (`ServiceWrapper`) and its three bound methods: `GetPluginComponents`, `GetResourceComponents` and `GetResourceAreaComponent`.
- Host types `ResourceComponentStore` and `ResourceComponent`, and the `ui` plugin manager that filled them from a plugin's `components.resource` metadata.
- `@omniviewdev/runtime` exports `UIClient` (`@omniviewdev/runtime/api`), `useResourceAreaComponent`, the `ui` models namespace, and the flat models `GetPluginComponentsInput`, `GetResourceComponentsInput`, `GetResourceAreaComponentInput`, `ResourceComponent` and `ResourceComponentArea`.

Why: nothing reached them. `ui-next`, the old `ui/` and the first-party plugins never called the service, the hook or the models.

Replacement: none. A plugin that imported any of these removes the import.

`@omniviewdev/providers` drops the same surface: the `ui` export (`GetPluginComponents`, `GetResourceComponents`, `GetResourceAreaComponent`) and the `ui` model classes. There is no replacement.
