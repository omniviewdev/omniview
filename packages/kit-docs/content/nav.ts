import type { NavConfig } from '../scripts/nav.ts';

/**
 * The one hand-edited navigation file. A part's category comes from `@category` in the JSDoc of its main
 * export (`<Part>`, else `<Part>Host`, else `use<Part>`); `components` overrides it and `rules` is the safety net
 * for an untagged new part. Run `node scripts/generate.ts --explain-nav` to see where each part landed and why.
 */
export const nav = {
  sections: [
    { id: 'foundations', label: 'Foundations', categories: ['Theming'] },
    {
      id: 'components',
      label: 'Components',
      categories: [
        'Layout', 'Page structure', 'Text', 'Actions', 'Inputs', 'Pickers', 'Filters', 'Tables & lists',
        'Logs & history', 'Charts & metrics', 'Status & feedback', 'Chips & badges', 'Icons & identity',
        'Navigation', 'Overlays', 'Editors', 'Behaviors',
      ],
    },
  ],
  // Relabel or describe a category without touching its members.
  categories: {
    Layout: { description: 'Stacks, grids and cards that arrange other parts.' },
    'Page structure': { description: 'Headers, frames and panels that give a view its shape.' },
    Text: { description: 'Text, markdown and the small parts that print a value.' },
    Actions: { description: 'Buttons and the rows that hold them.' },
    Inputs: { description: 'Fields and the controls inside them.' },
    Pickers: { description: 'Choose one value, a scope or a range.' },
    Filters: { description: 'Narrow a collection and say what is applied.' },
    'Tables & lists': { description: 'Records in rows: tables, lists, cards and their footers.' },
    'Logs & history': { description: 'Streams, changes and diffs over time.' },
    'Charts & metrics': { description: 'Numbers drawn: values, series, distributions and graphs.' },
    'Status & feedback': { description: 'State, progress and messages that say what is happening.' },
    'Chips & badges': { description: 'Small labels, counts and tags.' },
    'Icons & identity': { description: 'Glyphs and marks that stand for an object.' },
    Navigation: { description: 'Move between views and steps.' },
    Overlays: { description: 'Dialogs, popovers, menus and tips above the page.' },
    Editors: { description: 'Code editing and diffing.' },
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
  // Editorial overrides: `category`, `label`, `order` inside the category, `hidden: 'nav' | 'all'`.
  components: {
    Sortable: { label: 'useSortable' },
  },
} satisfies NavConfig;
