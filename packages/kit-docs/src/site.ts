/**
 * Where the site starts. The build is made once and served from wherever it is put: the root of its host, or a prefix such as
 * `/pr-12/`. The app therefore does not know it. It is the directory above the one this bundle is in: `assets/` in a build (which
 * `scripts/routes.ts` checks), `src/` under the dev server.
 */
// Not a literal: Vite would take `new URL('../', import.meta.url)` for a reference to a file and rewrite it.
const above = '../';
export const siteRoot = new URL(above, import.meta.url);

/** A file or a page of the site, by its path under the root: `nav.json`, `components/data-table/`. */
export const siteURL = (path: string) => new URL(path, siteRoot);

/** The same as the `href` of a link: the path, the query and the hash. Relative to the page, a link would mean something else on every page. */
export function siteHref(path: string) {
  const { pathname, search, hash } = siteURL(path);
  return pathname + search + hash;
}
