/**
 * The pages of the site, as files. The host (S3 behind CloudFront) answers `/components/data-table` and `/components/data-table/` with
 * `components/data-table/index.html` and has no fallback to the root page, so a route with no file is a 403. Every route is therefore
 * written when the site is built, from the page Vite built, with the things that differ between routes: where `assets/` is, and what the page
 * says of itself (its title, its description and the tags a link preview reads).
 *
 * The build is made once and served from wherever it is put: the root of `kit.omniview.dev`, or `kit-preview.omniview.dev/pr-<N>/`.
 * So nothing here knows a prefix. A page reaches `assets/` by climbing out of its own directory (`../../assets/…`), and the app finds
 * the site root by climbing out of the directory its own chunks are in (`src/site.ts`). The inline script of `index.html` settles the
 * trailing slash, which is what makes the climb the same for `/x` and `/x/`. A page names its own address (`og:url`, the canonical link)
 * and the sitemap lists every page only where the build is told where it will be served from (`SITE_URL`, which the workflow sets).
 *
 * To add a route, add a page to `scripts/pages.ts` and list it in `content/nav.ts`: the rest is the same for every one.
 */
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { NavFile } from './nav.ts';
import { pageTitle } from './pages.ts';

export type Route = {
  /** Under the site root, without a slash at either end: `components/data-table`. The overview is the root: its path is empty. */
  path: string;
  title: string;
  description: string;
};

/** Where the sitemap says the site is when the build is not told: the production host. */
export const PRODUCTION_URL = 'https://kit.omniview.dev/';

const ASSET_URL = /(\b(?:src|href)=")\.\/assets\//g;
const URL_ATTRIBUTE = /\b(?:src|href)="([^"]*)"/g;
const ABSOLUTE = /^(?:[a-z][a-z0-9+.-]*:|\/|#)/i;

const escapeHtml = (text: string) =>
  text
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');

/** The address of a route below `siteURL`, which ends with a slash: `https://kit.omniview.dev/components/data-table/`. */
export const routeURL = (siteURL: string, path: string) =>
  new URL(path ? `${path}/` : '', siteURL.endsWith('/') ? siteURL : `${siteURL}/`).href;

/** Replace a tag of the page, or add it at the end of the head when the page has none. */
const setTag = (html: string, pattern: RegExp, tag: string) =>
  pattern.test(html)
    ? html.replace(pattern, () => tag)
    : html.replace('</head>', () => `    ${tag}\n  </head>`);

/** The tag of a page that holds one value in its `content` attribute. */
const contentOf = (selector: string, value: string) => ({
  // The tags of the page are formatted, so white space between their parts may be a line break.
  pattern: new RegExp(`(<meta\\s+${selector}\\s+content=")[^"]*(")`),
  replacement: (_: string, open: string, close: string) => `${open}${escapeHtml(value)}${close}`,
});

/**
 * The page of one route: `template` (the page Vite built for the root) one directory level deeper per segment of the path. `siteURL` is where the
 * site is served from, when the build knows it: the page then names its own address.
 */
export function routeHtml(
  template: string,
  { path, title, description }: Route,
  siteURL?: string,
): string {
  const depth = path.split('/').filter(Boolean).length;
  const up = depth === 0 ? './' : '../'.repeat(depth);
  const says = [
    contentOf('name="description"', description),
    contentOf('property="og:title"', title),
    contentOf('property="og:description"', description),
  ];
  if (
    !/<title>[^<]*<\/title>/.test(template) ||
    says.some(({ pattern }) => !pattern.test(template))
  ) {
    throw new Error(
      'The root page has no <title>, <meta name="description"> or og:title and og:description: a route page cannot say what it is',
    );
  }
  let html = template
    .replace(ASSET_URL, `$1${up}assets/`)
    .replace(/<title>[^<]*<\/title>/, () => `<title>${escapeHtml(title)}</title>`);
  for (const { pattern, replacement } of says) html = html.replace(pattern, replacement);
  if (siteURL) {
    const url = escapeHtml(routeURL(siteURL, path));
    html = setTag(
      html,
      /<meta\s+property="og:url"[^>]*>/,
      `<meta property="og:url" content="${url}" />`,
    );
    html = setTag(html, /<link\s+rel="canonical"[^>]*>/, `<link rel="canonical" href="${url}" />`);
  }
  // A URL that is relative to the page and is not an asset would point somewhere else one level down.
  const stray = [...html.matchAll(URL_ATTRIBUTE)]
    .map(([, url]) => url)
    .filter((url) => !ABSOLUTE.test(url) && !url.startsWith(`${up}assets/`));
  if (stray.length)
    throw new Error(
      `The root page has URLs that a route page cannot keep (${stray.join(', ')}): route them through assets/`,
    );
  return html;
}

/** Every page the site has: the pages of the sections, and a component's for every part with one. */
export function routesFromNav(nav: NavFile): Route[] {
  const pages = nav.sections
    .flatMap(({ pages: listed }) => listed)
    .map(({ path, title, description }): Route => ({ path, title, description }));
  const components = nav.sections
    .flatMap(({ categories }) => categories.flatMap(({ parts }) => parts))
    .filter(({ hidden }) => hidden !== 'all')
    .map(({ slug, label, summary }): Route => ({
      path: `components/${slug}`,
      title: pageTitle(label),
      description: summary,
    }));
  return [...pages, ...components];
}

/** `sitemap.xml`: every route, at the address it has under `siteURL`. */
export function sitemapXml(routes: readonly Route[], siteURL: string): string {
  const urls = routes.map(
    ({ path }) => `  <url><loc>${escapeHtml(routeURL(siteURL, path))}</loc></url>`,
  );
  return `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${urls.join('\n')}\n</urlset>\n`;
}

/**
 * Write every route's page into the built site, and the sitemap. The app reads where the site starts from where its chunks are (`src/site.ts`),
 * so the entry has to be one directory below it: `assets/<chunk>.js`.
 */
export function emitRoutes(
  dist: string,
  { siteURL }: { siteURL?: string | undefined } = {},
): number {
  const template = readFileSync(join(dist, 'index.html'), 'utf8');
  const nested = [...template.matchAll(/\b(?:src|href)="\.\/assets\/([^"]*)"/g)].find(([, file]) =>
    file.includes('/'),
  );
  if (nested)
    throw new Error(
      `The build puts ${nested[0]} below assets/; src/site.ts finds the site root one directory above the chunks`,
    );
  if (!/<script\s+type="module"[^>]*src="\.\/assets\/[^"/]+"/.test(template))
    throw new Error('The root page has no module script in assets/');
  const nav: NavFile = JSON.parse(readFileSync(join(dist, 'nav.json'), 'utf8'));
  const routes = routesFromNav(nav);
  for (const route of routes) {
    // The overview is the root page itself: it takes its own title and description.
    const file = join(dist, route.path, 'index.html');
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, routeHtml(template, route, siteURL));
  }
  writeFileSync(join(dist, 'sitemap.xml'), sitemapXml(routes, siteURL ?? PRODUCTION_URL));
  return routes.length;
}

if (import.meta.main) {
  const dist = fileURLToPath(new URL('../dist', import.meta.url));
  const siteURL = process.env.SITE_URL || undefined;
  console.log(`Wrote ${emitRoutes(dist, { siteURL })} route pages and the sitemap into ${dist}`);
}
