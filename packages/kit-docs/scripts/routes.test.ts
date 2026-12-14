import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import type { NavFile } from './nav.ts';
import { emitRoutes, routeHtml, routesFromNav } from './routes.ts';

const template = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="description" content="The Kit." />
    <link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg%3E%3C/svg%3E" />
    <title>Omniview Kit</title>
    <script>if (/\\/[^/.]+$/.test(location.pathname)) history.replaceState(null, '', location.pathname + '/');</script>
    <script type="module" crossorigin src="./assets/docs-abc.js"></script>
    <link rel="modulepreload" crossorigin href="./assets/runtime-abc.js">
    <link rel="stylesheet" crossorigin href="./assets/docs-abc.css">
  </head>
  <body><div id="root"></div></body>
</html>`;

const nav = (parts: { slug: string; label: string; summary: string; hidden?: 'nav' | 'all' }[]): NavFile => ({
  revision: 'abc',
  version: '1.0.0',
  sections: [{ id: 'components', label: 'Components', categories: [{ id: 'all', label: 'All', parts: parts.map((part) => ({ part: part.label, examples: 1, source: 'tag', ...part })) }] }],
});

test('a route page reaches assets/ by climbing out of its own directory, one level for each segment', () => {
  const html = routeHtml(template, { path: 'components/data-table', title: 'DataTable · Omniview Kit', description: 'Compare records.' });
  assert.match(html, /src="\.\.\/\.\.\/assets\/docs-abc\.js"/);
  assert.match(html, /href="\.\.\/\.\.\/assets\/runtime-abc\.js"/);
  assert.match(html, /href="\.\.\/\.\.\/assets\/docs-abc\.css"/);
  assert.doesNotMatch(html, /"\.\/assets/);
  // Not a prefix of its own: the same file serves the root of a host and a preview under /pr-12/.
  assert.doesNotMatch(html, /pr-\d|https?:\/\/kit/);
  assert.match(routeHtml(template, { path: 'a/b/c', title: 't', description: 'd' }), /src="\.\.\/\.\.\/\.\.\/assets\/docs-abc\.js"/);
});

test('a route page says what it is, and what it says cannot break out of its tag', () => {
  const html = routeHtml(template, { path: 'components/x', title: 'A "quoted" <b> & Co', description: 'Say "hi" & <leave>.' });
  assert.match(html, /<title>A &quot;quoted&quot; &lt;b&gt; &amp; Co<\/title>/);
  assert.match(html, /<meta name="description" content="Say &quot;hi&quot; &amp; &lt;leave&gt;\." \/>/);
});

test('a document-relative URL that is not an asset is an error, since it would point elsewhere one level down', () => {
  const stray = template.replace('<title>', '<link rel="manifest" href="manifest.webmanifest" />\n<title>');
  assert.throws(() => routeHtml(stray, { path: 'components/x', title: 't', description: 'd' }), /manifest\.webmanifest/);
  assert.throws(() => routeHtml(template.replace('<title>Omniview Kit</title>', ''), { path: 'components/x', title: 't', description: 'd' }), /<title>/);
});

test('every part with a page has a route, and a part with no page has none', () => {
  const routes = routesFromNav(nav([
    { slug: 'data-table', label: 'DataTable', summary: 'Compare records.' },
    { slug: 'tab-tooltip', label: 'TabTooltip', summary: 'A tip.', hidden: 'nav' },
    { slug: 'retired', label: 'Retired', summary: 'Gone.', hidden: 'all' },
  ]));
  assert.deepEqual(routes.map(({ path }) => path), ['components/data-table', 'components/tab-tooltip']);
  assert.equal(routes[0]?.title, 'DataTable · Omniview Kit');
});

test('the built site gets a page for every route, and a build that puts its entry below assets/ is refused', () => {
  const dist = mkdtempSync(join(tmpdir(), 'kit-routes-'));
  try {
    writeFileSync(join(dist, 'index.html'), template);
    writeFileSync(join(dist, 'nav.json'), JSON.stringify(nav([{ slug: 'button', label: 'Button', summary: 'Do.' }, { slug: 'data-table', label: 'DataTable', summary: 'Compare.' }])));
    assert.equal(emitRoutes(dist), 2);
    assert.match(readFileSync(join(dist, 'components/button/index.html'), 'utf8'), /<title>Button · Omniview Kit<\/title>/);
    assert.ok(existsSync(join(dist, 'components/data-table/index.html')));

    writeFileSync(join(dist, 'index.html'), template.replace('./assets/docs-abc.js', './assets/js/docs-abc.js'));
    assert.throws(() => emitRoutes(dist), /below assets\//);
  } finally {
    rmSync(dist, { recursive: true, force: true });
  }
});
