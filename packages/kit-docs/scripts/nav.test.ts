import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { nav as content } from '../content/nav.ts';
import { readGlyphs } from './foundations.ts';
import {
  resolveNav as resolve,
  slugify,
  storyPrefix,
  storyTitle,
  UNCATEGORIZED_ICON,
  type NavConfig,
  type PartFacts,
  type ResolvedNav,
} from './nav.ts';
import { PAGE_IDS } from './pages.ts';

const base: NavConfig = {
  sections: [
    { id: 'foundations', label: 'Foundations', pages: PAGE_IDS, categories: ['Theming'] },
    {
      id: 'components',
      label: 'Components',
      categories: ['Actions', 'Charts', 'Overlays', 'Behaviors'],
    },
  ],
  categories: {
    Actions: { icon: 'mouse-pointer-click' },
    Charts: { icon: 'chart-column', label: 'Charts & metrics', description: 'Numbers drawn.' },
    Overlays: { icon: 'layers' },
    Behaviors: { icon: 'webhook' },
    Theming: { icon: 'circle-half' },
  },
  rules: [
    [/Button$/, 'Actions'],
    [/Chart$/, 'Charts'],
  ],
};

// The glyphs Kit has, as far as these tests are concerned.
const icons = new Set([
  'mouse-pointer-click',
  'chart-column',
  'layers',
  'webhook',
  'circle-half',
  'gauge',
  'plus',
  UNCATEGORIZED_ICON,
]);
const resolveNav = (
  parts: readonly PartFacts[],
  config: NavConfig,
  known: ReadonlySet<string> = icons,
) => resolve(parts, config, known);
const part = (name: string, extra: Partial<PartFacts> = {}): PartFacts => ({
  part: name,
  exports: [name],
  ...extra,
});
const find = (nav: ResolvedNav, name: string) => nav.parts.find((entry) => entry.part === name);

test('an override beats a tag, a tag beats the export shape and the export shape beats a rule', () => {
  const nav = resolveNav(
    [
      part('FooButton', { category: 'Charts' }),
      part('BarButton', { category: 'Charts' }),
      part('Menu', { exports: ['MenuHost', 'useMenu'] }),
      part('Sortable', { exports: ['sortableItem', 'useSortable'] }),
      part('LineChart'),
    ],
    { ...base, components: { FooButton: { category: 'Overlays' } } },
  );
  assert.deepEqual(nav.errors, []);
  assert.equal(find(nav, 'FooButton')?.category, 'Overlays');
  assert.equal(find(nav, 'FooButton')?.source, 'override');
  assert.equal(find(nav, 'BarButton')?.category, 'Charts');
  assert.equal(find(nav, 'BarButton')?.source, 'tag');
  assert.equal(find(nav, 'Menu')?.category, 'Overlays');
  assert.equal(find(nav, 'Menu')?.source, 'export');
  assert.equal(find(nav, 'Sortable')?.category, 'Behaviors');
  assert.equal(find(nav, 'LineChart')?.source, 'rule');
});

test('a part with no signal is Uncategorized, listed last, and warns', () => {
  const nav = resolveNav([part('Widget'), part('GoButton', { category: 'Actions' })], base);
  assert.equal(find(nav, 'Widget')?.category, 'Uncategorized');
  assert.equal(nav.sections.at(-1)?.label, 'Uncategorized');
  assert.deepEqual(
    nav.sections.at(-1)?.categories[0]?.parts.map(({ part: name }) => name),
    ['Widget'],
  );
  assert.ok(nav.warnings.some((warning) => warning.startsWith('Widget has no category')));
  assert.deepEqual(nav.errors, []);
});

test('a rule placement warns so that --check asks for a tag', () => {
  const nav = resolveNav([part('LineChart')], base);
  assert.ok(nav.warnings.some((warning) => warning.startsWith('LineChart is placed by rule')));
});

test('an unknown override key, an unlisted category and a duplicate slug are errors', () => {
  const nav = resolveNav(
    [part('DataTable', { category: 'Tables' }), part('DataTable2'), part('Data-Table')],
    { ...base, components: { Missing: { order: 1 } } },
  );
  assert.ok(nav.errors.some((error) => error.includes('"Missing"')));
  assert.ok(nav.errors.some((error) => error.includes('"Tables"') && error.includes('DataTable')));
  const clash = resolveNav(
    [part('DataTable', { category: 'Actions' }), part('Data-Table', { category: 'Actions' })],
    base,
  );
  assert.ok(clash.errors.some((error) => error.includes('share the slug "data-table"')));
});

test('a category listed in two sections is an error', () => {
  const nav = resolveNav([], {
    ...base,
    sections: [...base.sections, { id: 'again', label: 'Again', categories: ['Actions'] }],
  });
  assert.ok(nav.errors.some((error) => error.includes('"Actions" is listed in sections')));
});

test('every page is listed in one section: one that no section lists and one that two list are errors', () => {
  const some = (pages: NavConfig['sections'][number]['pages']) =>
    resolveNav([], {
      ...base,
      sections: [{ id: 'start', label: 'Start', pages }, base.sections[1]!],
    });
  assert.ok(
    some(['overview']).errors.some(
      (error) => error === 'Page "tokens" is in no section of content/nav.ts',
    ),
  );
  assert.deepEqual(some(PAGE_IDS).errors, []);
  const twice = resolveNav([], {
    ...base,
    sections: [...base.sections, { id: 'again', label: 'Again', pages: ['tokens'] }],
  });
  assert.ok(
    twice.errors.some((error) =>
      error.includes('Page "tokens" is listed in sections "foundations" and "again"'),
    ),
  );
});

test('a section carries its pages, in the order it lists them, beside its categories', () => {
  const nav = resolveNav([], {
    ...base,
    sections: [
      { id: 'start', label: 'Start', pages: ['overview'] },
      {
        id: 'rest',
        label: 'Rest',
        pages: ['icons', 'tokens', 'colors', 'typography', 'themes', 'props', 'api'],
        categories: ['Theming'],
      },
    ],
  });
  assert.deepEqual(nav.errors, []);
  assert.deepEqual(
    nav.sections.map(({ id, pages }) => [id, pages.length]),
    [
      ['start', 1],
      ['rest', 7],
    ],
  );
  assert.deepEqual(nav.sections[1]?.pages.slice(0, 3), ['icons', 'tokens', 'colors']);
  assert.deepEqual(nav.sections[0]?.categories, []);
});

test('parts follow order first, then name without regard to case; a label changes the sort key', () => {
  const nav = resolveNav(
    [
      part('beta', { category: 'Actions' }),
      part('Alpha', { category: 'Actions' }),
      part('Gamma', { category: 'Actions' }),
      part('Delta', { category: 'Actions' }),
    ],
    {
      ...base,
      components: {
        Gamma: { order: 0 },
        Delta: { order: 1, label: 'Zed' },
        Alpha: { label: 'Omega' },
      },
    },
  );
  const actions = nav.sections[1]?.categories[0];
  assert.deepEqual(
    actions?.parts.map(({ part: name }) => name),
    ['Gamma', 'Delta', 'beta', 'Alpha'],
  );
  assert.equal(actions?.parts[1]?.label, 'Zed');
});

test('a repeated order warns and an empty listed category warns', () => {
  const nav = resolveNav([part('A', { category: 'Actions' }), part('B', { category: 'Actions' })], {
    ...base,
    components: { A: { order: 1 }, B: { order: 1 } },
  });
  assert.ok(nav.warnings.some((warning) => warning.includes('A and B share order 1')));
  assert.ok(
    nav.warnings.some((warning) => warning === 'Category "Charts" is listed but has no parts'),
  );
});

test('categories carry their label, description and slug; hidden carries through', () => {
  const nav = resolveNav([part('Spark', { category: 'Charts' })], {
    ...base,
    components: { Spark: { hidden: 'nav' } },
  });
  const charts = nav.sections[1]?.categories[1];
  assert.deepEqual(
    { id: charts?.id, label: charts?.label, description: charts?.description },
    { id: 'charts', label: 'Charts & metrics', description: 'Numbers drawn.' },
  );
  assert.equal(charts?.parts[0]?.hidden, 'nav');
});

test('previews sit as the part says, else as its category says, else centered', () => {
  const nav = resolveNav(
    [
      part('Spark', { category: 'Charts' }),
      part('PageHeader', { category: 'Charts' }),
      part('OkButton', { category: 'Actions' }),
    ],
    {
      ...base,
      categories: { ...base.categories, Charts: { ...base.categories?.Charts, layout: 'fill' } },
      components: { PageHeader: { layout: 'padded' } },
    },
  );
  assert.deepEqual(
    nav.parts.map(({ part: name, layout }) => [name, layout]),
    [
      ['Spark', 'fill'],
      ['PageHeader', 'padded'],
      ['OkButton', 'centered'],
    ],
  );
});

test('slugs split camel case and keep acronyms together', () => {
  assert.equal(slugify('DataTable'), 'data-table');
  assert.equal(slugify('KeyHint'), 'key-hint');
  assert.equal(slugify('SVGIcon'), 'svg-icon');
  assert.equal(slugify('Tables & lists'), 'tables-and-lists');
});

test('story titles file reference examples under their category and parity examples under QA', () => {
  assert.equal(storyTitle('Tables & lists', 'DataTable', false), 'Kit/Tables & lists/DataTable');
  assert.equal(storyTitle('Tables & lists', 'DataTable', true), 'QA/DataTable parity');
  assert.equal(storyPrefix('Kit/Tables & lists/DataTable'), 'kit-tables-lists-datatable');
  assert.equal(storyPrefix('QA/DataTable parity'), 'qa-datatable-parity');
});

const withCategories = (categories: Record<string, unknown>): NavConfig => ({
  ...base,
  categories: categories as NavConfig['categories'],
});

test('a category with no icon, and one whose icon Kit does not have, fail the build', () => {
  assert.deepEqual(resolveNav([], base).errors, []);
  const none = resolveNav(
    [],
    withCategories({ ...base.categories, Actions: { label: 'Actions' } }),
  );
  assert.deepEqual(none.errors, [
    'Category "Actions" has no icon: give it one in the categories of content/nav.ts',
  ]);
  const unknown = resolveNav(
    [],
    withCategories({ ...base.categories, Charts: { icon: 'not-a-glyph' } }),
  );
  assert.deepEqual(unknown.errors, [
    'Category "Charts" names the icon "not-a-glyph", which Kit does not have',
  ]);
  // A category that has no entry at all has no icon either.
  const { Overlays: _, ...rest } = base.categories;
  assert.deepEqual(resolveNav([], withCategories(rest)).errors, [
    'Category "Overlays" has no icon: give it one in the categories of content/nav.ts',
  ]);
});

test('a part is drawn with the glyph of its @icon, else with the glyph of the category it ended up in', () => {
  const nav = resolveNav(
    [
      part('OkButton', { category: 'Actions', icon: 'plus' }),
      part('GoButton', { category: 'Actions' }),
      part('Moved', { category: 'Charts' }),
      part('Spark', { category: 'Charts', icon: 'gauge' }),
    ],
    { ...base, components: { Moved: { category: 'Overlays' } } },
  );
  assert.deepEqual(nav.errors, []);
  assert.deepEqual(
    nav.parts.map(({ part: name, icon, iconSource }) => [name, icon, iconSource]),
    [
      ['OkButton', 'plus', 'tag'],
      ['GoButton', 'mouse-pointer-click', 'category'],
      ['Moved', 'layers', 'category'],
      ['Spark', 'gauge', 'tag'],
    ],
  );
  assert.deepEqual(
    nav.sections[1]?.categories.map(({ name, icon }) => [name, icon]),
    [
      ['Actions', 'mouse-pointer-click'],
      ['Charts', 'chart-column'],
      ['Overlays', 'layers'],
      ['Behaviors', 'webhook'],
    ],
  );
});

test('an @icon that is no glyph of Kit, and one with no name, fail the build', () => {
  const nav = resolveNav(
    [
      part('OkButton', { category: 'Actions', icon: 'not-a-glyph' }),
      part('GoButton', { category: 'Actions', icon: '' }),
      part('FineButton', { category: 'Actions', icon: 'plus' }),
    ],
    base,
  );
  assert.deepEqual(nav.errors, [
    'OkButton has @icon "not-a-glyph", which Kit does not have',
    'GoButton has an @icon tag with no icon name',
  ]);
});

test('the parts that no layer placed sit in a section with a glyph of its own, and take it', () => {
  const nav = resolveNav([part('Widget')], base);
  assert.equal(nav.sections.at(-1)?.categories[0]?.icon, UNCATEGORIZED_ICON);
  assert.equal(find(nav, 'Widget')?.icon, UNCATEGORIZED_ICON);
  assert.equal(find(nav, 'Widget')?.iconSource, 'category');
});

test('every category of content/nav.ts has an icon that Kit has, and so has the section of the parts nothing placed', () => {
  const glyphs = new Set(
    readGlyphs(
      readFileSync(new URL('../../kit/src/components/Icon/glyphs.ts', import.meta.url), 'utf8'),
    ).map(({ name }) => name),
  );
  // No part facts: the check is of the file's own categories and pages. Its overrides name parts that this call does not have.
  assert.deepEqual(resolve([], { ...content, components: {} }, glyphs).errors, []);
  assert.ok(glyphs.has(UNCATEGORIZED_ICON));
});
