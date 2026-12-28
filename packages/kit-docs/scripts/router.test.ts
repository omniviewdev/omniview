import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  isPagePath,
  locate,
  resolveLocation,
  type PageEntry,
  type SitePage,
} from '../src/router.ts';

const parts: PageEntry[] = [
  { part: 'DataTable', slug: 'data-table' },
  { part: 'Button', slug: 'button' },
  { part: 'TabTooltip', slug: 'tab-tooltip', hidden: 'nav' },
  { part: 'Retired', slug: 'retired', hidden: 'all' },
];

const pages: SitePage[] = [
  { id: 'overview', path: '' },
  { id: 'tokens', path: 'foundations/tokens' },
  { id: 'api', path: 'reference/api' },
];

const at = (path: string, search = '', hash = '') =>
  resolveLocation({ path, search, hash }, parts, pages);

test('an address is read below the site root, whatever prefix the site is served under', () => {
  const root = locate(
    new URL('https://kit.omniview.dev/components/data-table/#props'),
    new URL('https://kit.omniview.dev/'),
  );
  const preview = locate(
    new URL('https://kit-preview.omniview.dev/pr-12/components/data-table/?theme=light#props'),
    new URL('https://kit-preview.omniview.dev/pr-12/'),
  );
  assert.deepEqual(root, { path: 'components/data-table/', search: '', hash: '#props' });
  assert.deepEqual(preview, {
    path: 'components/data-table/',
    search: '?theme=light',
    hash: '#props',
  });
  assert.equal(
    locate(
      new URL('https://kit-preview.omniview.dev/pr-12/'),
      new URL('https://kit-preview.omniview.dev/pr-12/'),
    ).path,
    '',
  );
});

test('a component page is its slug, and a page the sidebar hides is still a page', () => {
  assert.deepEqual(at('components/data-table/'), { kind: 'component', part: 'DataTable' });
  assert.deepEqual(at('components/data-table'), { kind: 'component', part: 'DataTable' });
  assert.deepEqual(at('components/tab-tooltip/'), { kind: 'component', part: 'TabTooltip' });
});

test('the root is the overview, and the foundations and the reference have pages of their own', () => {
  assert.deepEqual(at(''), { kind: 'page', id: 'overview' });
  assert.deepEqual(at('', '?theme=light', '#category-layout'), { kind: 'page', id: 'overview' });
  assert.deepEqual(at('foundations/tokens/'), { kind: 'page', id: 'tokens' });
  assert.deepEqual(at('foundations/tokens'), { kind: 'page', id: 'tokens' });
  assert.deepEqual(at('reference/api/', '', '#api-useTheme'), { kind: 'page', id: 'api' });
});

test('an older ?component= link goes to the page, in any case, keeping the hash and the other parameters', () => {
  assert.deepEqual(at('', '?component=DataTable', '#props'), {
    kind: 'redirect',
    to: 'components/data-table/#props',
  });
  assert.deepEqual(at('', '?component=datatable&theme=light', '#prop-onRowActivate'), {
    kind: 'redirect',
    to: 'components/data-table/?theme=light#prop-onRowActivate',
  });
  assert.deepEqual(at('', '?theme=light&component=data-table'), {
    kind: 'redirect',
    to: 'components/data-table/?theme=light',
  });
});

test("a path in the wrong case goes to the page's own address", () => {
  assert.deepEqual(at('components/Data-Table/', '', '#usage'), {
    kind: 'redirect',
    to: 'components/data-table/#usage',
  });
  assert.deepEqual(at('Foundations/Tokens/', '?theme=light', '#token-ov-accent'), {
    kind: 'redirect',
    to: 'foundations/tokens/?theme=light#token-ov-accent',
  });
});

test('a name that is no component, a part with no page and a path with no page are missing', () => {
  assert.deepEqual(at('', '?component=Dialog'), { kind: 'missing', name: 'Dialog' });
  assert.deepEqual(at('components/dialog/'), { kind: 'missing', name: 'dialog' });
  assert.deepEqual(at('components/retired/'), { kind: 'missing', name: 'retired' });
  assert.deepEqual(at('', '?component=Retired'), { kind: 'missing', name: 'Retired' });
  assert.deepEqual(at('foundations/nothing/'), { kind: 'missing', name: 'foundations/nothing/' });
});

test('the pages of the app open without a reload, and the files the host serves do not', () => {
  for (const path of [
    '',
    '#components',
    'components/data-table/#props',
    'foundations/tokens/',
    'reference/api/#api-useTheme',
    '?theme=light',
  ])
    assert.equal(isPagePath(path), true, path);
  for (const path of [
    'storybook/',
    'llms.txt',
    'revisions/abc/styling.md',
    'search/abc/core.json',
    'foundations.json',
  ])
    assert.equal(isPagePath(path), false, path);
});
