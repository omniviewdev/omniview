import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';
import MiniSearch from 'minisearch';
import { exampleSlug } from '../src/exampleName.ts';
import { anchors, readAnchor } from '../src/links.ts';
import { resolveLocation } from '../src/router.ts';
import { readUsage } from '../src/usage.ts';
import {
  highlight,
  indexOptions,
  loadShard,
  matchTerms,
  search,
  suggest,
  type Hit,
  type Outcome,
  type Shards,
} from '../src/search/engine.ts';
import { hrefOf, payloadOf } from '../src/search/targets.ts';
import type { IconsFile, ThemesFile, TokensFile } from './foundations.ts';
import type { PartFile } from './partFile.ts';
import type { ApiFile } from './reference.ts';
import { searchDocs, searchShards, type SearchInput } from './searchIndex.ts';

const docs = fileURLToPath(new URL('..', import.meta.url));

const part = (
  name: string,
  extra: Partial<SearchInput['parts'][number]> = {},
): SearchInput['parts'][number] => ({
  part: name,
  label: name,
  category: 'Things',
  summary: `The ${name} part.`,
  exports: [name],
  examples: [],
  usage: [],
  props: [],
  ...extra,
});

/** A few parts, enough to tell what the index does with a name, a prop shared by two parts, a synonym and a token. */
const fixture: SearchInput = {
  parts: [
    part('DataTable', {
      category: 'Tables & lists',
      summary: 'Compare records in a virtualized table with sticky headers.',
      examples: [
        { name: 'TwoLines', caption: 'Two-line rows: an identity with a second line under it.' },
        { name: 'Selection' },
      ],
      usage: ['Own sort and selection in the caller.'],
      props: [
        {
          name: 'onRowActivate',
          variant: '',
          type: '(row: Row) => void',
          description: 'Called when a row is activated.',
        },
        { name: 'label', variant: '', type: 'string', description: 'Names the table.' },
      ],
    }),
    part('Sheet', { summary: 'Sheet opens a panel over the page.' }),
    part('ConfirmDialog', { summary: 'Ask a person to confirm one action.' }),
    part('Select', {
      summary: 'Choose one value from a short list.',
      props: [{ name: 'label', variant: '', type: 'string', description: 'Names the field.' }],
    }),
    part('Menu', {
      exports: ['MenuHost', 'useMenu', 'menuTrigger'],
      label: 'Menu',
      summary: 'Command dropdowns and context menus.',
    }),
  ],
  exports: [
    { name: 'useMenu', kind: 'hook', part: 'Menu', owner: 'Menu' },
    { name: 'useTheme', kind: 'hook', owner: 'Theming' },
    { name: 'ThemeProvider', kind: 'function', owner: 'Theming' },
  ],
  tokens: [
    {
      name: '--ov-selection-active',
      kind: 'color',
      group: 'selection',
      description: 'The selected row.',
      users: ['DataTable'],
    },
    {
      name: '--ov-accent',
      kind: 'color',
      group: 'accent',
      description: 'Primary action.',
      users: [],
    },
    { name: '--ov-spacing-4', kind: 'scale', group: 'spacing', users: [] },
  ],
  icons: ['arrow-down', 'arrow-left', 'trash'],
  themes: [
    { id: 'light', name: 'Light', scheme: 'light' },
    { id: 'void', name: 'Void', scheme: 'dark' },
  ],
  guides: [
    {
      title: 'Styling & setup',
      sections: [
        {
          href: 'styling.md#layers',
          heading: 'Cascade layers',
          text: 'Kit declares one layer order.',
        },
      ],
    },
  ],
  synonyms: {
    modal: ['Sheet', 'ConfirmDialog'],
    color: ['tokens:color'],
    padding: ['tokens:spacing'],
  },
  iconTags: { trash: ['delete', 'bin'] },
};

const load = (input: SearchInput): Shards => {
  const built = searchShards(input);
  return { core: loadShard(built.core), api: loadShard(built.api) };
};

const names = (hits: readonly Hit[]) => hits.map(({ n }) => n);
const group = (outcome: Outcome, id: string) =>
  outcome.groups.find((entry) => entry.id === id)?.hits ?? [];

describe('what the index makes of a record', () => {
  const shards = load(fixture);

  test('a camelCase name is found by its words and by itself, a typed one by its words', () => {
    for (const query of ['datatable', 'data table', 'DataTable', 'table', 'dat tab']) {
      assert.equal(
        search(shards, query).top?.n ?? group(search(shards, query), 'components')[0]?.n,
        'DataTable',
        query,
      );
    }
  });

  test('a kebab-case icon and a token are found by their words, and a token by its whole name', () => {
    assert.deepEqual(names(group(search(shards, 'arrow'), 'icons')), ['arrow-down', 'arrow-left']);
    assert.equal(search(shards, 'arrow-down').top?.n, 'arrow-down');
    assert.equal(search(shards, '--ov-selection-active').top?.n, '--ov-selection-active');
    assert.deepEqual(
      names(
        group(search(shards, 'selection active'), 'tokens').concat(
          search(shards, 'selection active').top ?? [],
        ),
      ),
      ['--ov-selection-active'],
    );
  });

  test('a synonym finds the parts and tokens that carry it, and an icon tag finds its glyph', () => {
    assert.deepEqual(names(group(search(shards, 'modal'), 'components')).sort(), [
      'ConfirmDialog',
      'Sheet',
    ]);
    assert.deepEqual(names(group(search(shards, 'color'), 'tokens')).sort(), [
      '--ov-accent',
      '--ov-selection-active',
    ]);
    assert.deepEqual(names(group(search(shards, 'padding'), 'tokens')), ['--ov-spacing-4']);
    assert.equal(search(shards, 'delete').groups[0]?.hits[0]?.n, 'trash');
  });

  test('an export that a part does not own keeps its owner', () => {
    const top = search(shards, 'useTheme').top;
    assert.deepEqual(
      { k: top?.k, s: top?.s, p: top?.p, a: top?.a },
      { k: 'export', s: 'Theming', p: undefined, a: 'hook' },
    );
  });

  test('a part is also found by the other exports of its barrel', () => {
    assert.deepEqual(names(group(search(shards, 'menuTrigger'), 'components')), ['Menu']);
  });
});

describe('what a query asks for', () => {
  const shards = load(fixture);

  test('a name is the top hit; a prop shared by two parts is not, and a unique one is only when it is written as an identifier', () => {
    assert.deepEqual(
      { k: search(shards, 'select').top?.k, n: search(shards, 'select').top?.n },
      { k: 'component', n: 'Select' },
    );
    assert.equal(search(shards, 'label').top, undefined);
    assert.equal(search(shards, 'label').total > 1, true);
    assert.deepEqual(
      { n: search(shards, 'onRowActivate').top?.n, p: search(shards, 'onRowActivate').top?.p },
      { n: 'onRowActivate', p: 'DataTable' },
    );
    assert.equal(search(shards, 'rowactivate').top, undefined);
  });

  test('a prefix scopes the query to one kind and beats the chip', () => {
    assert.deepEqual(
      search(shards, 'p:label', 'tokens').groups.map(({ id }) => id),
      ['api'],
    );
    assert.deepEqual(
      search(shards, 'e:selection').groups.map(({ id }) => id),
      ['examples'],
    );
    assert.deepEqual(
      search(shards, 't:selection').groups.map(({ id }) => id),
      ['tokens'],
    );
    assert.deepEqual(
      search(shards, 'api:useMenu')
        .groups.flatMap(({ hits }) => hits.map(({ k }) => k))
        .concat(search(shards, 'api:useMenu').top?.k ?? []),
      ['export'],
    );
    assert.deepEqual(
      search(shards, 'selection', 'examples').groups.map(({ id }) => id),
      ['examples'],
    );
  });

  test('a token starts the tokens, an identifier the props and API', () => {
    assert.equal(search(shards, '--ov-select').groups[0]?.id, 'tokens');
    assert.equal(search(shards, 'onRowActivate').groups[0]?.id, 'api');
    assert.equal(search(shards, 'select').groups[0]?.id, 'components');
  });

  test('nothing typed lists what a scope holds, in the order of the build', () => {
    assert.deepEqual(names(group(search(shards, '', 'components'), 'components')), [
      'DataTable',
      'Sheet',
      'ConfirmDialog',
      'Select',
      'Menu',
    ]);
    assert.deepEqual(names(group(search(shards, '', 'icons'), 'icons')), [
      'arrow-down',
      'arrow-left',
      'trash',
    ]);
  });

  test('a typo is forgiven when nothing else matches and not otherwise', () => {
    assert.deepEqual(names(group(search(shards, 'modall'), 'components')).sort(), [
      'ConfirmDialog',
      'Sheet',
    ]);
    assert.equal(search(shards, 'modl').total, 0);
    assert.deepEqual(suggest(shards, 'datatabel'), ['DataTable']);
  });

  test('a shard that is not loaded yet is pending, not empty', () => {
    const outcome = search({ core: shards.core }, 'label');
    assert.equal(outcome.pending, true);
    assert.equal(search({ core: shards.core }, 'datatable').top?.n, 'DataTable');
  });
});

describe('what the shards carry', () => {
  test('a shard loads to the index it was written from', () => {
    const built = searchShards(fixture);
    const written = searchDocs(fixture);
    for (const [name, json] of Object.entries({ core: built.core, api: built.api }) as [
      'core' | 'api',
      string,
    ][]) {
      const direct = new MiniSearch(indexOptions);
      direct.addAll(written[name]);
      const loaded = loadShard(json);
      for (const query of [
        'data',
        'table',
        'selection',
        'row activate',
        'use',
        'label',
        'arrow',
        'ov selection',
        'light',
        'layer',
        'datatable',
      ]) {
        const options = { combineWith: 'AND' as const };
        assert.deepEqual(
          loaded.search(query, options).map(({ id, score }) => [id, score]),
          direct.search(query, options).map(({ id, score }) => [id, score]),
          `${name}: ${query}`,
        );
        assert.deepEqual(
          loaded.search(query).map(({ id, k, n, p, s, d, a, u }) => ({ id, k, n, p, s, d, a, u })),
          direct.search(query).map(({ id, k, n, p, s, d, a, u }) => ({ id, k, n, p, s, d, a, u })),
        );
      }
    }
  });

  test('the words that matched are the ones to mark', () => {
    assert.deepEqual(highlight('DataTable', matchTerms('data')), [
      { text: 'Data', hit: true },
      { text: 'Table', hit: false },
    ]);
    assert.deepEqual(highlight('--ov-accent', matchTerms('--ov-accent')), [
      { text: '--ov-accent', hit: true },
    ]);
    assert.deepEqual(highlight('Two Lines', matchTerms('lines two')), [
      { text: 'Two', hit: true },
      { text: ' ', hit: false },
      { text: 'Lines', hit: true },
    ]);
  });

  test('a synonym or an icon tag that names nothing is an error', () => {
    assert.throws(() => searchDocs({ ...fixture, synonyms: { popup: ['Popover'] } }), /"Popover"/);
    assert.throws(
      () => searchDocs({ ...fixture, synonyms: { padding: ['tokens:gap'] } }),
      /"tokens:gap"/,
    );
    assert.throws(() => searchDocs({ ...fixture, iconTags: { bin: ['x'] } }), /"bin"/);
  });
});

describe('where a result goes', () => {
  test('an example, a prop and a usage tip open their part at an anchor that the page reads back', () => {
    const example = hrefOf({ k: 'example', n: 'Two Lines', p: 'DataTable' });
    const prop = hrefOf({ k: 'prop', n: 'onRowActivate', p: 'DataTable' });
    assert.deepEqual(
      [example, prop, hrefOf({ k: 'usage', n: 'Own sort.', p: 'DataTable' })],
      [
        'components/data-table/#example-two-lines',
        'components/data-table/#prop-onRowActivate',
        'components/data-table/#usage',
      ],
    );
    assert.deepEqual(readAnchor(example.split('#')[1]), { kind: 'example', name: 'two-lines' });
    assert.deepEqual(readAnchor(prop.split('#')[1]), { kind: 'prop', name: 'onRowActivate' });
  });

  test('a token, an icon, a theme and an export open their row on the page of the foundations or the reference', () => {
    assert.equal(
      hrefOf({ k: 'token', n: '--ov-accent', p: 'Button', u: 56 }),
      'foundations/tokens/#token-ov-accent',
    );
    // A token that no part reads has a row all the same.
    assert.equal(
      hrefOf({ k: 'token', n: '--ov-syntax-keyword', u: 0 }),
      'foundations/tokens/#token-ov-syntax-keyword',
    );
    assert.equal(hrefOf({ k: 'icon', n: 'arrow-down' }), 'foundations/icons/#icon-arrow-down');
    assert.equal(
      hrefOf({ k: 'theme', n: 'Solarized Light', a: 'solarized-light' }),
      'foundations/themes/#theme-solarized-light',
    );
    assert.equal(
      hrefOf({ k: 'export', n: 'useTheme', s: 'Theming', a: 'hook' }),
      'reference/api/#api-useTheme',
    );
    assert.equal(
      hrefOf({ k: 'export', n: 'useMenu', p: 'Menu', s: 'Menu', a: 'hook' }),
      'reference/api/#api-useMenu',
    );
  });

  test('a record opens the page that the router resolves for it', () => {
    const parts = [{ part: 'DataTable', slug: 'data-table' }];
    const pages = [
      { id: 'tokens', path: 'foundations/tokens' },
      { id: 'icons', path: 'foundations/icons' },
      { id: 'themes', path: 'foundations/themes' },
      { id: 'api', path: 'reference/api' },
    ];
    const places: [Parameters<typeof hrefOf>[0], ReturnType<typeof resolveLocation>][] = [
      [
        { k: 'component', n: 'DataTable', p: 'DataTable' },
        { kind: 'component', part: 'DataTable' },
      ],
      [
        { k: 'usage', n: 'Own sort and selection in the caller.', p: 'DataTable' },
        { kind: 'component', part: 'DataTable' },
      ],
      [
        { k: 'token', n: '--ov-accent', u: 3 },
        { kind: 'page', id: 'tokens' },
      ],
      [
        { k: 'icon', n: 'arrow-down' },
        { kind: 'page', id: 'icons' },
      ],
      [
        { k: 'theme', n: 'Solarized Light', a: 'solarized-light' },
        { kind: 'page', id: 'themes' },
      ],
      [
        { k: 'export', n: 'useTheme', s: 'Theming', a: 'hook' },
        { kind: 'page', id: 'api' },
      ],
    ];
    for (const [hit, resolved] of places) {
      const [path, hash = ''] = hrefOf(hit).split('#');
      assert.deepEqual(
        resolveLocation({ path: path!, search: '', hash: hash && `#${hash}` }, parts, pages),
        resolved,
        hit.k,
      );
    }
  });

  test('a guide opens the pinned Markdown that agents read', () => {
    assert.equal(
      hrefOf({ k: 'guide', n: 'Cascade layers', a: 'revisions/abc123/styling.md#layers' }),
      'revisions/abc123/styling.md#layers',
    );
  });

  test('copying gives the thing as it is written in code', () => {
    assert.equal(payloadOf({ k: 'token', n: '--ov-accent' }, ''), 'var(--ov-accent)');
    assert.equal(payloadOf({ k: 'icon', n: 'arrow-down' }, ''), '<Icon name="arrow-down" />');
    assert.equal(payloadOf({ k: 'prop', n: 'selection', p: 'DataTable' }, ''), 'selection');
    assert.equal(
      payloadOf({ k: 'component', n: 'useSortable', p: 'Sortable', a: 'useSortable' }, ''),
      "import { useSortable } from '@omniviewdev/kit';",
    );
    assert.equal(
      payloadOf({ k: 'component', n: 'Select', p: 'Select' }, ''),
      "import { Select } from '@omniviewdev/kit';",
    );
    assert.equal(
      payloadOf({ k: 'export', n: 'MenuItem', a: 'type' }, ''),
      "import type { MenuItem } from '@omniviewdev/kit';",
    );
    assert.equal(
      payloadOf(
        { k: 'example', n: 'Two Lines', p: 'DataTable' },
        'http://x/components/data-table/#example-two-lines',
      ),
      'http://x/components/data-table/#example-two-lines',
    );
  });
});

// The golden queries read the shards that `node scripts/generate.ts` writes, so that they test what the site loads.
function shipped() {
  const nav = join(docs, 'public/nav.json');
  if (!existsSync(nav))
    throw new Error(
      'Run `node scripts/generate.ts` first: the golden queries read the shards it writes to public/search/.',
    );
  const {
    revision,
    sections,
  }: {
    revision: string;
    sections: {
      pages: { path: string }[];
      categories: { parts: { part: string; slug: string; examples: number; hidden?: string }[] }[];
    }[];
  } = JSON.parse(readFileSync(nav, 'utf8'));
  const read = (name: string) =>
    readFileSync(join(docs, 'public/search', revision, `${name}.json`));
  const files = { core: read('core'), api: read('api') };
  const listed = sections
    .flatMap(({ categories }) => categories.flatMap(({ parts }) => parts))
    .filter(({ hidden }) => hidden !== 'all');
  const sitePages = sections
    .flatMap((section) => section.pages)
    .map(({ path }) => (path ? `${path}/` : ''));
  return {
    revision,
    files,
    listed,
    sitePages,
    shards: {
      core: loadShard(files.core.toString('utf8')),
      api: loadShard(files.api.toString('utf8')),
    } satisfies Shards,
  };
}

/** The page of every part, by its slug, as the site loads it: `public/parts/<Part>.json`. */
function pages(listed: readonly { part: string; slug: string }[]) {
  return new Map(
    listed.map(({ part, slug }) => [
      slug,
      {
        part,
        file: JSON.parse(
          readFileSync(join(docs, 'public/parts', `${part}.json`), 'utf8'),
        ) as PartFile,
      },
    ]),
  );
}

describe('the golden queries', () => {
  const { shards, files, listed } = shipped();
  const components = (query: string) =>
    group(search(shards, query), 'components').map(({ p }) => p);

  test('modal is the Sheet and the ConfirmDialog', () => {
    assert.deepEqual(components('modal').slice(0, 2).sort(), ['ConfirmDialog', 'Sheet']);
  });

  test('dropdown is the Select, the RichSelect and the Menu', () => {
    assert.deepEqual(components('dropdown').slice(0, 3).sort(), ['Menu', 'RichSelect', 'Select']);
  });

  test('toast is the Notice', () => {
    assert.equal(components('toast')[0], 'Notice');
  });

  test('chart is every part that draws one, with the LineChart first', () => {
    const found = components('chart');
    assert.equal(found[0], 'LineChart');
    for (const expected of [
      'LineChart',
      'Sparkline',
      'BarList',
      'StackBar',
      'Donut',
      'Gauge',
      'Heatmap',
    ])
      assert.ok(found.includes(expected), `${expected} is in ${found.join(', ')}`);
  });

  test('color is the SwatchPicker and the colour tokens', () => {
    const outcome = search(shards, 'color');
    assert.ok(components('color').slice(0, 5).includes('SwatchPicker'));
    assert.ok(group(outcome, 'tokens').some(({ n }) => n === '--ov-accent'));
    assert.equal(outcome.top, undefined);
  });

  test('a component name is the top hit, in any case and without its humps', () => {
    for (const query of ['datatable', 'DataTable', 'dataTable'])
      assert.deepEqual(
        { k: search(shards, query).top?.k, p: search(shards, query).top?.p },
        { k: 'component', p: 'DataTable' },
        query,
      );
  });

  test('a prop name is the top hit and the props come first', () => {
    const outcome = search(shards, 'onRowActivate');
    assert.deepEqual(
      { k: outcome.top?.k, n: outcome.top?.n, p: outcome.top?.p },
      { k: 'prop', n: 'onRowActivate', p: 'DataTable' },
    );
    assert.equal(outcome.groups[0]?.id, 'api');
  });

  test('an export of the theme is the Theming export', () => {
    const top = search(shards, 'useTheme').top;
    assert.deepEqual(
      { k: top?.k, n: top?.n, s: top?.s, a: top?.a },
      { k: 'export', n: 'useTheme', s: 'Theming', a: 'hook' },
    );
  });

  test('a token name is the token, and the tokens come first', () => {
    const outcome = search(shards, '--ov-accent');
    assert.deepEqual({ k: outcome.top?.k, n: outcome.top?.n }, { k: 'token', n: '--ov-accent' });
    assert.equal(outcome.groups[0]?.id, 'tokens');
    assert.ok((outcome.top?.u ?? 0) > 0);
  });

  test('arrow is the arrow icons', () => {
    const icons = names(group(search(shards, 'arrow'), 'icons'));
    for (const expected of ['arrow-down', 'arrow-left', 'arrow-right', 'arrow-up'])
      assert.ok(icons.includes(expected), `${expected} is in ${icons.join(', ')}`);
    assert.ok(icons.every((name) => name.startsWith('arrow-')));
  });

  test('light is the light themes', () => {
    const outcome = search(shards, 'light');
    const themes = [
      ...(outcome.top?.k === 'theme' ? [outcome.top.n] : []),
      ...names(group(outcome, 'themes')),
    ];
    assert.deepEqual(themes.sort(), ['High Contrast Light', 'Light', 'Solarized Light']);
  });

  test('every record opens a page that has what its anchor names', () => {
    const { listed, sitePages } = shipped();
    const byPage = pages(listed);
    const names = new Set(listed.map(({ part }) => part));
    const data = <T>(file: string) =>
      JSON.parse(readFileSync(join(docs, 'public', file), 'utf8')) as T;
    // What each page of the foundations and the reference has an anchor for.
    const rows = {
      'foundations/tokens/': new Set(
        data<TokensFile>('foundations/tokens.json').groups.flatMap(({ tokens }) =>
          tokens.map(({ name }) => anchors.token(name)),
        ),
      ),
      'foundations/icons/': new Set(
        data<IconsFile>('foundations/icons.json').icons.map(({ name }) => anchors.icon(name)),
      ),
      'foundations/themes/': new Set(
        data<ThemesFile>('foundations/themes.json').themes.map(({ id }) => anchors.theme(id)),
      ),
      'reference/api/': new Set(
        data<ApiFile>('reference/api.json').exports.map(({ name }) => anchors.api(name)),
      ),
    };
    const own: Partial<Record<string, keyof typeof rows>> = {
      token: 'foundations/tokens/',
      icon: 'foundations/icons/',
      theme: 'foundations/themes/',
      export: 'reference/api/',
    };
    let checked = 0;
    for (const scope of [
      'components',
      'examples',
      'api',
      'tokens',
      'icons',
      'themes',
      'guides',
    ] as const) {
      for (const { hits } of search(shards, '', scope).groups) {
        for (const hit of hits) {
          if (hit.k === 'guide') continue;
          const [path, hash = ''] = hrefOf(hit).split('#');
          const what = `${hit.k} ${hit.n} opens ${path}#${hash}`;
          const home = own[hit.k];
          if (home) {
            assert.equal(path, home, what);
            assert.ok(sitePages.includes(home), `${what}, and ${home} is no page of the site`);
            assert.ok(rows[home].has(hash), `${what}, and the page has no such row`);
            checked++;
            continue;
          }
          const slug = /^components\/([^/]+)\/$/.exec(path ?? '')?.[1];
          const page = slug === undefined ? undefined : byPage.get(slug);
          assert.ok(page, `${what}, which is no component page`);
          const target = readAnchor(hash);
          if (target?.kind === 'example')
            assert.ok(
              page.file.examples.some(({ name }) => exampleSlug(name) === target.name),
              `${what}, and the page has no such example`,
            );
          else if (target?.kind === 'prop')
            assert.ok(
              page.file.propGroups.some(({ props }) =>
                props.some(({ name }) => name === target.name),
              ),
              `${what}, and the page has no such prop`,
            );
          else if (hash === 'usage')
            assert.ok(
              readUsage(page.file.usage, names, page.part).bullets.length > 0,
              `${what}, and the page has no Usage section`,
            );
          else assert.equal(hash, '', what);
          checked++;
        }
      }
    }
    assert.ok(checked > 3000, `${checked} records were checked`);
  });

  test('every part and every example is in a shard', () => {
    assert.deepEqual(search(shards, '', 'components').total, listed.length);
    assert.deepEqual(
      search(shards, '', 'examples').total,
      listed.reduce((count, { examples }) => count + examples, 0),
    );
  });

  test('a shard is at most 60 KB (core) or 120 KB (api) gzipped', () => {
    assert.ok(
      gzipSync(files.core).length <= 60 * 1024,
      `core is ${gzipSync(files.core).length} bytes gzipped`,
    );
    assert.ok(
      gzipSync(files.api).length <= 120 * 1024,
      `api is ${gzipSync(files.api).length} bytes gzipped`,
    );
  });
});
