import { useMemo, useSyncExternalStore } from 'react';
import { PAGES } from '../scripts/pages.ts';
import { componentPath } from './links.ts';
import { siteRoot, siteURL } from './site.ts';

/** An address, below the site root: the path never starts with a slash, and ends with one unless it is empty (`components/data-table/`). */
export type Location = { path: string; search: string; hash: string };

/** Where an address is, below the site root. */
export function locate(url: URL, root: URL = siteRoot): Location {
  const path = url.pathname.startsWith(root.pathname)
    ? url.pathname.slice(root.pathname.length)
    : url.pathname.replace(/^\//, '');
  return { path, search: url.search, hash: url.hash };
}

// The first directory of every page that is not a component's (`foundations`, `reference`), and of the components.
const PAGE_DIRECTORIES = new Set([
  'components',
  ...Object.values(PAGES).flatMap(({ path }) => path.split('/', 1)[0] || []),
]);

/** The pages of this app, as opposed to the files the host serves (Markdown, Storybook): the ones that open without a reload. */
export const isPagePath = (path: string) => {
  const [pathname = ''] = path.split(/[?#]/, 1);
  return pathname === '' || PAGE_DIRECTORIES.has(pathname.split('/', 1)[0]!);
};

/** A component's page: the part, and the slug its address is written with. */
export type PageEntry = { part: string; slug: string; hidden?: 'nav' | 'all' | undefined };

/** A page that is not a component's (`nav.json`): its id, and its path below the site root, which is empty for the overview. */
export type SitePage = { id: string; path: string };

export type Resolved =
  | { kind: 'component'; part: string }
  | { kind: 'page'; id: string }
  /** The address is another way to write a page's: show the page's own, keeping the hash. `to` is under the site root. */
  | { kind: 'redirect'; to: string }
  | { kind: 'missing'; name: string };

const lower = (text: string) => text.toLowerCase();

/**
 * What an address shows. The root is the overview, and `foundations/tokens/` and the like are pages of their own. A component's page
 * is `components/<slug>/`. Older links wrote it `?component=DataTable` on the root page, whatever the case of the name; they, and a path
 * in the wrong case, go to the page's own address with the hash and the other parameters kept.
 */
export function resolveLocation(
  { path, search, hash }: Location,
  parts: readonly PageEntry[],
  pages: readonly SitePage[],
): Resolved {
  const live = parts.filter(({ hidden }) => hidden !== 'all');
  const named = (name: string) =>
    live.find((page) => page.part === name || page.slug === name) ??
    live.find((page) => lower(page.part) === lower(name) || lower(page.slug) === lower(name));
  const segments = path.split('/').filter(Boolean);
  const joined = segments.join('/');

  if (segments.length === 0) {
    const params = new URLSearchParams(search);
    const legacy = params.get('component');
    if (!legacy) {
      const overview = pages.find((page) => page.path === '');
      return overview ? { kind: 'page', id: overview.id } : { kind: 'missing', name: '' };
    }
    const page = named(legacy);
    if (!page) return { kind: 'missing', name: legacy };
    params.delete('component');
    const rest = params.toString();
    return { kind: 'redirect', to: `${componentPath(page.slug)}${rest ? `?${rest}` : ''}${hash}` };
  }

  const own =
    pages.find((page) => page.path === joined) ??
    pages.find((page) => page.path !== '' && lower(page.path) === lower(joined));
  if (own)
    return own.path === joined
      ? { kind: 'page', id: own.id }
      : { kind: 'redirect', to: `${own.path}/${search}${hash}` };

  const [section, slug] = segments;
  if (segments.length === 2 && section === 'components' && slug) {
    const name = decodeURIComponent(slug);
    const page = named(name);
    if (!page) return { kind: 'missing', name };
    return page.slug === name
      ? { kind: 'component', part: page.part }
      : { kind: 'redirect', to: `${componentPath(page.slug)}${search}${hash}` };
  }
  return { kind: 'missing', name: path };
}

// Whether the next page, once it is there, takes the focus: a link followed moves it to the page's title, as a new page does for a screen reader.
let focusRequested = false;

/** True once after a navigation to another page. */
export function takeFocusRequest() {
  const requested = focusRequested;
  focusRequested = false;
  return requested;
}

/** Go to a page of the app, or another place on the one that is open, without a reload. `to` is under the site root, and may carry a query and a hash. */
export function navigate(to: string, { replace = false }: { replace?: boolean } = {}) {
  const url = siteURL(to);
  if (url.href === window.location.href) {
    // Already here: a link to the page starts it over, and a link to an anchor of it goes to the anchor again.
    const target = url.hash ? document.getElementById(decodeURIComponent(url.hash.slice(1))) : null;
    if (target) target.scrollIntoView({ block: 'start', behavior: 'instant' });
    else {
      window.scrollTo({ top: 0, behavior: 'instant' });
      document.getElementById('page-title')?.focus({ preventScroll: true });
    }
    return;
  }
  if (!replace && url.pathname !== window.location.pathname) focusRequested = true;
  window.history[replace ? 'replaceState' : 'pushState'](null, '', url);
  // What listens for Back (this hook, the drawer that closes) hears of it as well.
  window.dispatchEvent(new PopStateEvent('popstate'));
}

function subscribe(listener: () => void) {
  window.addEventListener('popstate', listener);
  window.addEventListener('hashchange', listener);
  return () => {
    window.removeEventListener('popstate', listener);
    window.removeEventListener('hashchange', listener);
  };
}

export function useLocation(): Location {
  const href = useSyncExternalStore(subscribe, () => window.location.href);
  return useMemo(() => locate(new URL(href)), [href]);
}
