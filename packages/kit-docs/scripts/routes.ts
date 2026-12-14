/**
 * The pages of the site, as files. The host (S3 behind CloudFront) answers `/components/data-table` and `/components/data-table/` with
 * `components/data-table/index.html` and has no fallback to the root page, so a route with no file is a 403. Every route is therefore
 * written when the site is built, from the page Vite built, with the one thing that differs between depths: where `assets/` is.
 *
 * The build is made once and served from wherever it is put: the root of `kit.omniview.dev`, or `kit-preview.omniview.dev/pr-<N>/`.
 * So nothing here knows a prefix. A page reaches `assets/` by climbing out of its own directory (`../../assets/…`), and the app finds
 * the site root by climbing out of the directory its own chunks are in (`src/site.ts`). The inline script of `index.html` settles the
 * trailing slash, which is what makes the climb the same for `/x` and `/x/`.
 *
 * To add a route, add it to `routesFromNav`: the rest is the same for every one.
 */
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { NavFile } from './nav.ts';

export type Route = {
  /** Under the site root, without a slash at either end: `components/data-table`. */
  path: string;
  title: string;
  description: string;
};

const ASSET_URL = /(\b(?:src|href)=")\.\/assets\//g;
const URL_ATTRIBUTE = /\b(?:src|href)="([^"]*)"/g;
const ABSOLUTE = /^(?:[a-z][a-z0-9+.-]*:|\/|#)/i;

const escapeHtml = (text: string) => text.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;');

/** The page of one route: `template` (the page Vite built for the root) one directory level deeper per segment of the path. */
export function routeHtml(template: string, { path, title, description }: Route): string {
  const depth = path.split('/').filter(Boolean).length;
  const up = '../'.repeat(depth);
  const html = template
    .replace(ASSET_URL, `$1${up}assets/`)
    .replace(/<title>[^<]*<\/title>/, () => `<title>${escapeHtml(title)}</title>`)
    .replace(/(<meta name="description" content=")[^"]*(")/, (_, open: string, close: string) => `${open}${escapeHtml(description)}${close}`);
  if (!html.includes(`<title>${escapeHtml(title)}</title>`) || !html.includes(`content="${escapeHtml(description)}"`)) {
    throw new Error('The root page has no <title> or <meta name="description">: a route page cannot say what it is');
  }
  // A URL that is relative to the page and is not an asset would point somewhere else one level down.
  const stray = [...html.matchAll(URL_ATTRIBUTE)].map(([, url]) => url).filter((url) => !ABSOLUTE.test(url) && !url.startsWith(`${up}assets/`));
  if (stray.length) throw new Error(`The root page has URLs that a route page cannot keep (${stray.join(', ')}): route them through assets/`);
  return html;
}

/** The pages the reference has: a component's, for every part with a page. */
export function routesFromNav(nav: NavFile): Route[] {
  return nav.sections.flatMap(({ categories }) => categories.flatMap(({ parts }) => parts))
    .filter(({ hidden }) => hidden !== 'all')
    .map(({ slug, label, summary }) => ({ path: `components/${slug}`, title: `${label} · Omniview Kit`, description: summary }));
}

/**
 * Write every route's page into the built site. The app reads where the site starts from where its chunks are (`src/site.ts`), so the
 * entry has to be one directory below it: `assets/<chunk>.js`.
 */
export function emitRoutes(dist: string): number {
  const template = readFileSync(join(dist, 'index.html'), 'utf8');
  const nested = [...template.matchAll(/\b(?:src|href)="\.\/assets\/([^"]*)"/g)].find(([, file]) => file.includes('/'));
  if (nested) throw new Error(`The build puts ${nested[0]} below assets/; src/site.ts finds the site root one directory above the chunks`);
  if (!/<script type="module"[^>]*src="\.\/assets\/[^"/]+"/.test(template)) throw new Error('The root page has no module script in assets/');
  const nav: NavFile = JSON.parse(readFileSync(join(dist, 'nav.json'), 'utf8'));
  const routes = routesFromNav(nav);
  for (const route of routes) {
    const file = join(dist, route.path, 'index.html');
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, routeHtml(template, route));
  }
  return routes.length;
}

if (import.meta.main) {
  const dist = fileURLToPath(new URL('../dist', import.meta.url));
  console.log(`Wrote ${emitRoutes(dist)} route pages into ${dist}`);
}
