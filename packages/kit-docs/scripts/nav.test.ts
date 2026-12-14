import assert from 'node:assert/strict';
import { test } from 'node:test';
import { resolveNav, slugify, storyPrefix, storyTitle, type NavConfig, type PartFacts } from './nav.ts';

const base: NavConfig = {
  sections: [
    { id: 'foundations', label: 'Foundations', categories: ['Theming'] },
    { id: 'components', label: 'Components', categories: ['Actions', 'Charts', 'Overlays', 'Behaviors'] },
  ],
  categories: { Charts: { label: 'Charts & metrics', description: 'Numbers drawn.' } },
  rules: [
    [/Button$/, 'Actions'],
    [/Chart$/, 'Charts'],
  ],
};

const part = (name: string, extra: Partial<PartFacts> = {}): PartFacts => ({ part: name, exports: [name], ...extra });
const find = (nav: ReturnType<typeof resolveNav>, name: string) => nav.parts.find((entry) => entry.part === name);

test('an override beats a tag, a tag beats the export shape and the export shape beats a rule', () => {
  const nav = resolveNav([
    part('FooButton', { tag: 'Charts' }),
    part('BarButton', { tag: 'Charts' }),
    part('Menu', { exports: ['MenuHost', 'useMenu'] }),
    part('Sortable', { exports: ['sortableItem', 'useSortable'] }),
    part('LineChart'),
  ], { ...base, components: { FooButton: { category: 'Overlays' } } });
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
  const nav = resolveNav([part('Widget'), part('GoButton', { tag: 'Actions' })], base);
  assert.equal(find(nav, 'Widget')?.category, 'Uncategorized');
  assert.equal(nav.sections.at(-1)?.label, 'Uncategorized');
  assert.deepEqual(nav.sections.at(-1)?.categories[0]?.parts.map(({ part: name }) => name), ['Widget']);
  assert.ok(nav.warnings.some((warning) => warning.startsWith('Widget has no category')));
  assert.deepEqual(nav.errors, []);
});

test('a rule placement warns so that --check asks for a tag', () => {
  const nav = resolveNav([part('LineChart')], base);
  assert.ok(nav.warnings.some((warning) => warning.startsWith('LineChart is placed by rule')));
});

test('an unknown override key, an unlisted category and a duplicate slug are errors', () => {
  const nav = resolveNav(
    [part('DataTable', { tag: 'Tables' }), part('DataTable2'), part('Data-Table')],
    { ...base, components: { Missing: { order: 1 } } },
  );
  assert.ok(nav.errors.some((error) => error.includes('"Missing"')));
  assert.ok(nav.errors.some((error) => error.includes('"Tables"') && error.includes('DataTable')));
  const clash = resolveNav([part('DataTable', { tag: 'Actions' }), part('Data-Table', { tag: 'Actions' })], base);
  assert.ok(clash.errors.some((error) => error.includes('share the slug "data-table"')));
});

test('a category listed in two sections is an error', () => {
  const nav = resolveNav([], { ...base, sections: [...base.sections, { id: 'again', label: 'Again', categories: ['Actions'] }] });
  assert.ok(nav.errors.some((error) => error.includes('"Actions" is listed in sections')));
});

test('parts follow order first, then name without regard to case; a label changes the sort key', () => {
  const nav = resolveNav([
    part('beta', { tag: 'Actions' }),
    part('Alpha', { tag: 'Actions' }),
    part('Gamma', { tag: 'Actions' }),
    part('Delta', { tag: 'Actions' }),
  ], { ...base, components: { Gamma: { order: 0 }, Delta: { order: 1, label: 'Zed' }, Alpha: { label: 'Omega' } } });
  const actions = nav.sections[1]?.categories[0];
  assert.deepEqual(actions?.parts.map(({ part: name }) => name), ['Gamma', 'Delta', 'beta', 'Alpha']);
  assert.equal(actions?.parts[1]?.label, 'Zed');
});

test('a repeated order warns and an empty listed category warns', () => {
  const nav = resolveNav([part('A', { tag: 'Actions' }), part('B', { tag: 'Actions' })], {
    ...base, components: { A: { order: 1 }, B: { order: 1 } },
  });
  assert.ok(nav.warnings.some((warning) => warning.includes('A and B share order 1')));
  assert.ok(nav.warnings.some((warning) => warning === 'Category "Charts" is listed but has no parts'));
});

test('categories carry their label, description and slug; hidden carries through', () => {
  const nav = resolveNav([part('Spark', { tag: 'Charts' })], { ...base, components: { Spark: { hidden: 'nav' } } });
  const charts = nav.sections[1]?.categories[1];
  assert.deepEqual({ id: charts?.id, label: charts?.label, description: charts?.description }, {
    id: 'charts', label: 'Charts & metrics', description: 'Numbers drawn.',
  });
  assert.equal(charts?.parts[0]?.hidden, 'nav');
});

test('previews sit as the part says, else as its category says, else centered', () => {
  const nav = resolveNav([
    part('Spark', { tag: 'Charts' }),
    part('PageHeader', { tag: 'Charts' }),
    part('OkButton', { tag: 'Actions' }),
  ], {
    ...base,
    categories: { ...base.categories, Charts: { ...base.categories?.Charts, layout: 'fill' } },
    components: { PageHeader: { layout: 'padded' } },
  });
  assert.deepEqual(nav.parts.map(({ part: name, layout }) => [name, layout]), [['Spark', 'fill'], ['PageHeader', 'padded'], ['OkButton', 'centered']]);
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
