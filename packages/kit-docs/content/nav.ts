import type { NavConfig } from '../scripts/nav.ts';

/**
 * The one hand-edited navigation file. A part's category comes from `@category` in the JSDoc of its main
 * export (`<Part>`, else `<Part>Host`, else `use<Part>`); `components` overrides it and `rules` is the safety net
 * for an untagged new part. Run `node scripts/generate.ts --explain-nav` to see where each part landed and why.
 *
 * `layout` says how a category's previews sit in their frames: `centered` (the default), `padded`, or `fill` (no padding, a frame
 * of its own height that the person can drag). A part (`components.<Part>.layout`) or an example (`@layout` in its JSDoc) may differ.
 *
 * A section lists pages (the ones `scripts/pages.ts` defines: every one must be listed once) and categories of components, in the
 * order the sidebar shows them. The header's links follow the sections: Components, Foundations and Guides (`start`).
 */
export const nav = {
  sections: [
    { id: 'start', label: 'Get started', pages: ['overview'] },
    { id: 'foundations', label: 'Foundations', pages: ['tokens', 'colors', 'typography', 'icons', 'themes'], categories: ['Theming'] },
    {
      id: 'components',
      label: 'Components',
      categories: [
        'Layout', 'Page structure', 'Text', 'Actions', 'Inputs', 'Pickers', 'Filters', 'Tables & lists',
        'Logs & history', 'Charts & metrics', 'Status & feedback', 'Chips & badges', 'Icons & identity',
        'Navigation', 'Overlays', 'Editors', 'Behaviors',
      ],
    },
    { id: 'reference', label: 'Reference', pages: ['props', 'api'] },
  ],
  // Relabel or describe a category without touching its members.
  categories: {
    Layout: { description: 'Stacks, grids and cards that arrange other parts.' },
    'Page structure': { description: 'Headers, frames and panels that give a view its shape.', layout: 'fill' },
    Text: { description: 'Text, markdown and the small parts that print a value.' },
    Actions: { description: 'Buttons and the rows that hold them.' },
    Inputs: { description: 'Fields and the controls inside them.' },
    Pickers: { description: 'Choose one value, a scope or a range.' },
    Filters: { description: 'Narrow a collection and say what is applied.' },
    'Tables & lists': { description: 'Records in rows: tables, lists, cards and their footers.', layout: 'fill' },
    'Logs & history': { description: 'Streams, changes and diffs over time.', layout: 'fill' },
    'Charts & metrics': { description: 'Numbers drawn: values, series, distributions and graphs.' },
    'Status & feedback': { description: 'State, progress and messages that say what is happening.' },
    'Chips & badges': { description: 'Small labels, counts and tags.' },
    'Icons & identity': { description: 'Glyphs and marks that stand for an object.' },
    Navigation: { description: 'Move between views and steps.' },
    Overlays: { description: 'Dialogs, popovers, menus and tips above the page.' },
    Editors: { description: 'Code editing and diffing.', layout: 'fill' },
    Behaviors: { label: 'Behaviors & hooks', description: 'Interaction behavior without a visual of its own.' },
    Theming: { description: 'Theme, density and text size, seen in one place.' },
  },
  // Fallback for parts without @category. First match wins.
  rules: [
    [/Button$|Actions$/, 'Actions'],
    [/Picker$|Select$/, 'Pickers'],
    [/Input$|Field$/, 'Inputs'],
    [/Chart$|Meter$/, 'Charts & metrics'],
    [/Dialog$|Tooltip/, 'Overlays'],
    [/Filter/, 'Filters'],
    [/Editor(Workspace)?$/, 'Editors'],
    [/Table$|View$|Rows$|Tree$|Cell$|Card$|Footer$/, 'Tables & lists'],
    [/^Status|Loading|Progress/, 'Status & feedback'],
    [/Chip|Label$/, 'Chips & badges'],
    [/Glyph$|Tile$|Mark$|Icon$/, 'Icons & identity'],
    [/Header$|Panel$|Toolbar$/, 'Page structure'],
    [/Grid$/, 'Layout'],
  ],
  // Editorial overrides: `category`, `label`, `order` inside the category, `hidden: 'nav' | 'all'`, `layout`.
  components: {
    Sortable: { label: 'useSortable' },
    // A part that is a line or two tall (measured: 48 to 205 px) is not shown in a frame of 480 px: its examples sit at the top of a frame as tall as they are.
    PageHeader: { layout: 'padded' },
    ToolHeader: { layout: 'padded' },
    WorkspaceToolbar: { layout: 'padded' },
    CollectionFooter: { layout: 'padded' },
    IdentityCell: { layout: 'padded' },
    KeyValue: { layout: 'padded' },
    ListRows: { layout: 'padded' },
    Matrix: { layout: 'padded' },
    ResourceCard: { layout: 'padded' },
    ProblemList: { layout: 'padded' },
  },
} satisfies NavConfig;
