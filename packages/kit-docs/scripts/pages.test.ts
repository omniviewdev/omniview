import assert from 'node:assert/strict';
import { test } from 'node:test';
import { navFilePage, PAGE_IDS, PAGES, pageTitle, SITE_NAME, type PageCounts } from './pages.ts';

const counts: PageCounts = {
  components: 115,
  categories: 18,
  tokens: 185,
  tokenGroups: 30,
  colorRoles: 141,
  themes: 9,
  icons: 183,
  props: 1239,
  propNames: 396,
  exports: 730,
};

test('a page is at a path of its own below the root, and the overview is the root', () => {
  assert.equal(PAGES.overview.path, '');
  const paths = PAGE_IDS.map((id) => PAGES[id].path);
  assert.equal(new Set(paths).size, paths.length);
  for (const path of paths.filter(Boolean))
    assert.match(path, /^(?:foundations|reference)\/[a-z-]+$/);
});

test('a page says what it is in a title and a description that fit a search result, with the numbers of the build in it', () => {
  for (const id of PAGE_IDS) {
    const { title, description } = navFilePage(id, counts);
    assert.ok(title.length <= 60, title);
    assert.ok(
      description.length >= 40 && description.length <= 200,
      `${id}: ${description.length} characters`,
    );
  }
  assert.equal(navFilePage('overview', counts).title, SITE_NAME);
  assert.equal(navFilePage('tokens', counts).title, pageTitle('Tokens'));
  assert.match(navFilePage('tokens', counts).description, /^185 design tokens in 30 groups/);
  assert.match(
    navFilePage('overview', counts).description,
    /115 components in 18 categories, 185 design tokens, 183 icons and 9 themes/,
  );
  assert.match(
    navFilePage('props', counts).description,
    /^1,239 props of 115 components, 396 distinct names/,
  );
});

test('the sidebar counts the pages that are a collection', () => {
  assert.deepEqual(
    PAGE_IDS.map((id) => [id, navFilePage(id, counts).count]),
    [
      ['overview', undefined],
      ['tokens', 185],
      ['colors', 9],
      ['typography', undefined],
      ['icons', 183],
      ['themes', 9],
      ['props', 1239],
      ['api', 730],
    ],
  );
});
