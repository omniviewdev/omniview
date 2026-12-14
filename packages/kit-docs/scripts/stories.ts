import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { storyTitle, type NavFile } from './nav.ts';

interface Catalog {
  parts: Record<string, { examples: { group: string; name: string }[] }>;
}

/** Materialize static CSF exports before Storybook indexes the workshop. */
export function writeStories(docs: URL) {
  const nav: NavFile = JSON.parse(readFileSync(new URL('public/nav.json', docs), 'utf8'));
  // Every example, parity cases and those the page hides included: the page shows a part's own, Storybook shows them all.
  const catalog: Catalog = JSON.parse(readFileSync(new URL(`public/revisions/${nav.revision}/catalog.json`, docs), 'utf8'));
  const placed = new Map(nav.sections.flatMap(({ categories }) => categories.flatMap(
    ({ label, parts }) => parts.map((entry) => [entry.part, { category: label, label: entry.label }] as const),
  )));
  // Storybook reads storySort from preview.tsx statically, so the category order is written there by hand.
  const preview = readFileSync(new URL('.storybook/preview.tsx', docs), 'utf8');
  const unsorted = nav.sections.flatMap(({ categories }) => categories).filter(({ label }) => !preview.includes(`'${label}'`));
  if (unsorted.length) {
    throw new Error(`Add ${unsorted.map(({ label }) => `'${label}'`).join(', ')} to storySort.order in .storybook/preview.tsx`);
  }
  const groups = new Map<string, { title: string; names: string[] }>();
  for (const [part, { examples }] of Object.entries(catalog.parts)) {
    const location = placed.get(part);
    if (!location) throw new Error(`public/nav.json has no entry for ${part}`);
    for (const { group, name } of examples) {
      const entry = groups.get(group) ?? { title: storyTitle(location.category, location.label, group !== part), names: [] };
      entry.names.push(name);
      groups.set(group, entry);
    }
  }

  const output = new URL('stories/generated/', docs);
  rmSync(output, { recursive: true, force: true });
  mkdirSync(output, { recursive: true });
  for (const [group, { title, names }] of groups) {
    const exports = names.map((name) => (
      `export const ${name} = { render: groups[${JSON.stringify(group)}][${JSON.stringify(name)}] } satisfies Story;`
    ));
    const layout = group === 'Button' ? ', parameters: { layout: "centered" }' : '';
    writeFileSync(new URL(`${group}.stories.ts`, output), [
      '// Generated from the pinned catalog.json and public/nav.json. Do not edit.',
      "import type { Meta, StoryObj } from '@storybook/react-vite';",
      "import { groups } from '../../content/registry.ts';",
      '',
      `const meta = { title: ${JSON.stringify(title)}${layout} } satisfies Meta;`,
      'export default meta;',
      'type Story = StoryObj<typeof meta>;',
      '',
      ...exports,
      '',
    ].join('\n'));
  }
}
