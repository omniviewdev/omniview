import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import type { NavFile } from './nav.ts';
import { emitRoutes, routeHtml, routesFromNav, sitemapXml } from './routes.ts';

const template = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="description" content="The Kit." />
    <meta property="og:site_name" content="Omniview Kit" />
    <meta property="og:title" content="Omniview Kit" />
    <meta property="og:description" content="The Kit." />
    <link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg%3E%3C/svg%3E" />
    <title>Omniview Kit</title>
    <script>if (/\\/[^/.]+$/.test(location.pathname)) history.replaceState(null, '', location.pathname + '/');</script>
    <script type="module" crossorigin src="./assets/docs-abc.js"></script>
    <link rel="modulepreload" crossorigin href="./assets/runtime-abc.js">
    <link rel="stylesheet" crossorigin href="./assets/docs-abc.css">
  </head>
  <body><div id="root"></div></body>
</html>`;

const page = (id: 'overview' | 'tokens', path: string, label: string) =>
  ({
    id,
    path,
    label,
    title: id === 'overview' ? 'Omniview Kit' : `${label} · Omniview Kit`,
    description: `About ${label}.`,
  }) as const;

const nav = (
  parts: { slug: string; label: string; summary: string; hidden?: 'nav' | 'all' }[],
): NavFile => ({
  revision: 'abc',
  version: '1.0.0',
  sections: [
    {
      id: 'start',
      label: 'Get started',
      pages: [page('overview', '', 'Overview')],
      categories: [],
    },
    {
      id: 'foundations',
      label: 'Foundations',
      pages: [page('tokens', 'foundations/tokens', 'Tokens')],
      categories: [],
    },
    {
      id: 'components',
      label: 'Components',
      pages: [],
      categories: [
        {
          id: 'all',
          label: 'All',
          icon: 'box',
          parts: parts.map((part) => ({
            part: part.label,
            icon: 'box',
            examples: 1,
            source: 'tag',
            ...part,
          })),
        },
      ],
    },
  ],
});

test('a route page reaches assets/ by climbing out of its own directory, one level for each segment', () => {
  const html = routeHtml(template, {
    path: 'components/data-table',
    title: 'DataTable · Omniview Kit',
    description: 'Compare records.',
  });
  assert.match(html, /src="\.\.\/\.\.\/assets\/docs-abc\.js"/);
  assert.match(html, /href="\.\.\/\.\.\/assets\/runtime-abc\.js"/);
  assert.match(html, /href="\.\.\/\.\.\/assets\/docs-abc\.css"/);
  assert.doesNotMatch(html, /"\.\/assets/);
  // Not a prefix of its own: the same file serves the root of a host and a preview under /pr-12/.
  assert.doesNotMatch(html, /pr-\d|https?:\/\/kit/);
  assert.match(
    routeHtml(template, { path: 'a/b/c', title: 't', description: 'd' }),
    /src="\.\.\/\.\.\/\.\.\/assets\/docs-abc\.js"/,
  );
});

test('the root page keeps its assets where they are, so that it can be written again from itself', () => {
  const root = routeHtml(template, {
    path: '',
    title: 'Omniview Kit',
    description: 'The Kit, again.',
  });
  assert.match(root, /src="\.\/assets\/docs-abc\.js"/);
  assert.equal(
    routeHtml(root, { path: '', title: 'Omniview Kit', description: 'The Kit, again.' }),
    root,
  );
  assert.match(
    routeHtml(root, { path: 'foundations/tokens', title: 'Tokens', description: 'd' }),
    /src="\.\.\/\.\.\/assets\/docs-abc\.js"/,
  );
});

test('a route page says what it is to a reader, a search engine and a link preview, and what it says cannot break out of its tag', () => {
  const html = routeHtml(template, {
    path: 'components/x',
    title: 'A "quoted" <b> & Co',
    description: 'Say "hi" & <leave>.',
  });
  assert.match(html, /<title>A &quot;quoted&quot; &lt;b&gt; &amp; Co<\/title>/);
  assert.match(
    html,
    /<meta name="description" content="Say &quot;hi&quot; &amp; &lt;leave&gt;\." \/>/,
  );
  assert.match(
    html,
    /<meta property="og:title" content="A &quot;quoted&quot; &lt;b&gt; &amp; Co" \/>/,
  );
  assert.match(
    html,
    /<meta property="og:description" content="Say &quot;hi&quot; &amp; &lt;leave&gt;\." \/>/,
  );
  assert.match(html, /<meta property="og:site_name" content="Omniview Kit" \/>/);
});

test('a page names its own address only where the build knows where the site is served from', () => {
  const route = { path: 'foundations/tokens', title: 'Tokens', description: 'd' };
  assert.doesNotMatch(routeHtml(template, route), /og:url|canonical/);
  const preview = routeHtml(template, route, 'https://kit-preview.omniview.dev/pr-12/');
  assert.match(
    preview,
    /<meta property="og:url" content="https:\/\/kit-preview\.omniview\.dev\/pr-12\/foundations\/tokens\/" \/>/,
  );
  assert.match(
    preview,
    /<link rel="canonical" href="https:\/\/kit-preview\.omniview\.dev\/pr-12\/foundations\/tokens\/" \/>/,
  );
  // The root page, written again for another host, has the one address.
  const root = { path: '', title: 'Omniview Kit', description: 'd' };
  const again = routeHtml(
    routeHtml(template, root, 'https://kit-preview.omniview.dev/pr-12/'),
    root,
    'https://kit.omniview.dev/',
  );
  assert.equal(again.match(/og:url/g)?.length, 1);
  assert.match(again, /<link rel="canonical" href="https:\/\/kit\.omniview\.dev\/" \/>/);
});

test('a document-relative URL that is not an asset is an error, since it would point elsewhere one level down', () => {
  const stray = template.replace(
    '<title>',
    '<link rel="manifest" href="manifest.webmanifest" />\n<title>',
  );
  assert.throws(
    () => routeHtml(stray, { path: 'components/x', title: 't', description: 'd' }),
    /manifest\.webmanifest/,
  );
  assert.throws(
    () =>
      routeHtml(template.replace('<title>Omniview Kit</title>', ''), {
        path: 'components/x',
        title: 't',
        description: 'd',
      }),
    /<title>/,
  );
  assert.throws(
    () =>
      routeHtml(template.replace('<meta property="og:title" content="Omniview Kit" />', ''), {
        path: 'components/x',
        title: 't',
        description: 'd',
      }),
    /og:title/,
  );
});

test('every page and every part with a page has a route, and a part with no page has none', () => {
  const routes = routesFromNav(
    nav([
      { slug: 'data-table', label: 'DataTable', summary: 'Compare records.' },
      { slug: 'tab-tooltip', label: 'TabTooltip', summary: 'A tip.', hidden: 'nav' },
      { slug: 'retired', label: 'Retired', summary: 'Gone.', hidden: 'all' },
    ]),
  );
  assert.deepEqual(
    routes.map(({ path }) => path),
    ['', 'foundations/tokens', 'components/data-table', 'components/tab-tooltip'],
  );
  assert.deepEqual(
    routes.map(({ title }) => title),
    [
      'Omniview Kit',
      'Tokens · Omniview Kit',
      'DataTable · Omniview Kit',
      'TabTooltip · Omniview Kit',
    ],
  );
});

test('the sitemap lists every route at its address under the host, with the prefix a preview has', () => {
  const routes = [
    { path: '', title: 'a', description: 'b' },
    { path: 'components/data-table', title: 'a', description: 'b' },
    { path: 'foundations/tokens', title: 'a & b', description: 'b' },
  ];
  const xml = sitemapXml(routes, 'https://kit-preview.omniview.dev/pr-12');
  assert.deepEqual(
    [...xml.matchAll(/<loc>([^<]*)<\/loc>/g)].map(([, url]) => url),
    [
      'https://kit-preview.omniview.dev/pr-12/',
      'https://kit-preview.omniview.dev/pr-12/components/data-table/',
      'https://kit-preview.omniview.dev/pr-12/foundations/tokens/',
    ],
  );
  assert.match(
    xml,
    /^<\?xml version="1\.0" encoding="UTF-8"\?>\n<urlset xmlns="http:\/\/www\.sitemaps\.org\/schemas\/sitemap\/0\.9">/,
  );
});

test('the built site gets a page for every route and a sitemap, and a build that puts its entry below assets/ is refused', () => {
  const dist = mkdtempSync(join(tmpdir(), 'kit-routes-'));
  try {
    writeFileSync(join(dist, 'index.html'), template);
    writeFileSync(
      join(dist, 'nav.json'),
      JSON.stringify(
        nav([
          { slug: 'button', label: 'Button', summary: 'Do.' },
          { slug: 'data-table', label: 'DataTable', summary: 'Compare.' },
        ]),
      ),
    );
    assert.equal(emitRoutes(dist), 4);
    assert.match(
      readFileSync(join(dist, 'components/button/index.html'), 'utf8'),
      /<title>Button · Omniview Kit<\/title>/,
    );
    assert.match(
      readFileSync(join(dist, 'foundations/tokens/index.html'), 'utf8'),
      /<meta property="og:title" content="Tokens · Omniview Kit" \/>/,
    );
    assert.ok(existsSync(join(dist, 'components/data-table/index.html')));
    // The root page is the overview.
    assert.match(
      readFileSync(join(dist, 'index.html'), 'utf8'),
      /<meta name="description" content="About Overview\." \/>/,
    );
    assert.match(
      readFileSync(join(dist, 'sitemap.xml'), 'utf8'),
      /<loc>https:\/\/kit\.omniview\.dev\/foundations\/tokens\/<\/loc>/,
    );

    // A second run reads the root page it wrote, and writes the same pages.
    const before = readFileSync(join(dist, 'components/button/index.html'), 'utf8');
    emitRoutes(dist);
    assert.equal(readFileSync(join(dist, 'components/button/index.html'), 'utf8'), before);

    writeFileSync(
      join(dist, 'index.html'),
      template.replace('./assets/docs-abc.js', './assets/js/docs-abc.js'),
    );
    assert.throws(() => emitRoutes(dist), /below assets\//);
  } finally {
    rmSync(dist, { recursive: true, force: true });
  }
});

test('a formatted root page, whose tags are broken over lines, is read like one with a tag to a line', () => {
  const formatted = template.replace(
    /<(meta|link|script)( [^>]*?)>/g,
    (_, tag, attributes) => `<${tag}${attributes.replace(/ (?=[\w:-]+=")/g, '\n      ')}\n    >`,
  );
  assert.match(formatted, /<meta\n {6}property="og:title"\n {6}content=/);
  const html = routeHtml(formatted, { path: 'components/x', title: 'Table', description: 'Rows.' });
  assert.match(html, /<title>Table<\/title>/);
  for (const name of ['name="description"', 'property="og:description"']) {
    assert.match(html, new RegExp(`<meta\\s+${name}\\s+content="Rows\\."`));
  }
  assert.match(html, /<meta\s+property="og:title"\s+content="Table"/);
});
