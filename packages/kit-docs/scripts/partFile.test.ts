import assert from 'node:assert/strict';
import { test } from 'node:test';
import ts from 'typescript';
import { previewTags, type ExampleSource } from './exampleSources.ts';
import { buildPartFile, isShown, type PartFileInput } from './partFile.ts';

const example = (
  group: string,
  name: string,
  extra: Partial<ExampleSource> = {},
): ExampleSource => ({ group, name, files: [], path: '', line: 1, ...extra });

const input = (examples: ExampleSource[], extra: Partial<PartFileInput> = {}): PartFileInput => ({
  part: 'DataTable',
  from: '@omniviewdev/kit',
  examples,
  layout: 'fill',
  bundle: ({ group, name }) => `revisions/abc/examples/${group}/${name}.json`,
  exports: ['DataTable', 'DataTableColumn'],
  usage: ['Name the region.'],
  propGroups: [],
  tokenUsage: [],
  ...extra,
});

test('the page shows the examples of the part itself: not a parity case, and not one marked @hidden', () => {
  const file = buildPartFile(
    input([
      example('DataTable', 'Default'),
      example('DataTableParity', 'Wide'),
      example('DataTable', 'Probe', { hidden: true }),
      example('DataTable', 'Selection', { caption: 'Pick rows.' }),
    ]),
  );
  assert.deepEqual(
    file.examples.map(({ name }) => name),
    ['Default', 'Selection'],
  );
  assert.equal(isShown(example('DataTableParity', 'Wide'), 'DataTable'), false);
  assert.equal(file.examples[1]?.caption, 'Pick rows.');
  assert.equal(file.examples[0]?.source, 'revisions/abc/examples/DataTable/Default.json');
});

test("an example takes the part's layout unless it names its own, and a height only when it asks for one", () => {
  const file = buildPartFile(
    input([
      example('DataTable', 'Default'),
      example('DataTable', 'Padded', { layout: 'padded' }),
      example('DataTable', 'Tall', { height: 640 }),
    ]),
  );
  assert.deepEqual(
    file.examples.map(({ layout, height }) => [layout, height]),
    [
      ['fill', undefined],
      ['padded', undefined],
      ['fill', 640],
    ],
  );
});

test("the page opens on the part's preferred example, else Default, else the first it shows", () => {
  const some = [
    example('Chip', 'Static'),
    example('Chip', 'Default'),
    example('Chip', 'WithCount'),
  ];
  assert.equal(
    buildPartFile(input(some, { part: 'Chip', preferred: 'WithCount' })).primary,
    'WithCount',
  );
  assert.equal(buildPartFile(input(some, { part: 'Chip' })).primary, 'Default');
  assert.equal(buildPartFile(input(some.slice(0, 1), { part: 'Chip' })).primary, 'Static');
  // A preference for an example the page hides is no preference.
  assert.equal(
    buildPartFile(
      input([example('Chip', 'Default'), example('Chip', 'WithCount', { hidden: true })], {
        part: 'Chip',
        preferred: 'WithCount',
      }),
    ).primary,
    'Default',
  );
});

test('a part with nothing to show is an error, not an empty page', () => {
  assert.throws(
    () =>
      buildPartFile(
        input([
          example('DataTableParity', 'Wide'),
          example('DataTable', 'Probe', { hidden: true }),
        ]),
      ),
    /DataTable has no example/,
  );
});

test('the import names the export the part is known by', () => {
  const some = [example('Menu', 'Default')];
  assert.equal(
    buildPartFile(input(some, { part: 'Menu', exports: ['MenuHost', 'useMenu'] })).exportName,
    'MenuHost',
  );
  assert.equal(
    buildPartFile(
      input([example('Sortable', 'Default')], {
        part: 'Sortable',
        exports: ['sortableItem', 'useSortable'],
      }),
    ).exportName,
    'useSortable',
  );
});

/** The JSDoc tags of a declaration, as `exampleSources` reads them. */
const tagsOf = (doc: string) => {
  const source = ts.createSourceFile(
    'X.examples.tsx',
    `${doc}\nexport const Example = () => null;\n`,
    ts.ScriptTarget.Latest,
    true,
  );
  const statement = source.statements[0];
  if (!statement) throw new Error('no statement');
  return previewTags(ts.getJSDocTags(statement), 'X.Example');
};

test('an example says how it is shown in its JSDoc, beside its caption', () => {
  assert.deepEqual(tagsOf('/** A caption.\n * @layout padded\n * @height 360\n * @hidden\n */'), {
    layout: 'padded',
    height: 360,
    hidden: true,
  });
  assert.deepEqual(tagsOf('/** A caption. */'), {});
  assert.deepEqual(tagsOf('/** @layout fill */'), { layout: 'fill' });
});

test('a tag that does not say something the page can use fails the build, so that it is never a silent no-op', () => {
  assert.throws(
    () => tagsOf('/** @layout full */'),
    /@layout takes centered, padded, fill; it has "full"/,
  );
  assert.throws(() => tagsOf('/** @layout */'), /@layout takes/);
  assert.throws(
    () => tagsOf('/** @height tall */'),
    /@height takes a whole number of pixels from 120 to 1200/,
  );
  assert.throws(() => tagsOf('/** @height 20 */'), /@height takes/);
  assert.throws(() => tagsOf('/** @height 640px */'), /@height takes/);
});
