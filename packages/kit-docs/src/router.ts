import { useMemo, useSyncExternalStore } from 'react';
import { componentPath } from './links.ts';
import { siteRoot, siteURL } from './site.ts';

/** An address, below the site root: the path never starts with a slash, and ends with one unless it is empty (`components/data-table/`). */
export type Location = { path: string; search: string; hash: string };

/** Where an address is, below the site root. */
export function locate(url: URL, root: URL = siteRoot): Location {
  const path = url.pathname.startsWith(root.pathname) ? url.pathname.slice(root.pathname.length) : url.pathname.replace(/^\//, '');
  return { path, search: url.search, hash: url.hash };
}

/** The pages of this app, as opposed to the files the host serves (Markdown, Storybook): the ones that open without a reload. */
export const isPagePath = (path: string) => path === '' || path.startsWith('components/');

export type PageEntry = { part: string; slug: string; hidden?: 'nav' | 'all' | undefined };

export type Resolved =
  | { kind: 'component'; part: string }
  /** The address is another way to write a page's: show the page's own, keeping the hash. `to` is under the site root. */
  | { kind: 'redirect'; to: string }
  | { kind: 'missing'; name: string };

const lower = (text: string) => text.toLowerCase();

/**
 * What an address shows. A component's page is `components/<slug>/`. Older links wrote it `?component=DataTable` on the root page, whatever
 * the case of the name; they, and a slug in the wrong case, go to the page's own address with the hash and the other parameters kept.
 * The root with no name opens `home`, the part the site starts with.
 */
export function resolveLocation({ path, search, hash }: Location, pages: readonly PageEntry[], home: string | undefined): Resolved {
  const live = pages.filter(({ hidden }) => hidden !== 'all');
  const named = (name: string) => live.find((page) => page.part === name || page.slug === name)
    ?? live.find((page) => lower(page.part) === lower(name) || lower(page.slug) === lower(name));
  const segments = path.split('/').filter(Boolean);

  if (segments.length === 0) {
    const params = new URLSearchParams(search);
    const legacy = params.get('component');
    if (!legacy) {
      const page = live.find(({ part }) => part === home) ?? live[0];
      return page ? { kind: 'redirect', to: `${componentPath(page.slug)}${search}${hash}` } : { kind: 'missing', name: '' };
    }
    const page = named(legacy);
    if (!page) return { kind: 'missing', name: legacy };
    params.delete('component');
    const rest = params.toString();
    return { kind: 'redirect', to: `${componentPath(page.slug)}${rest ? `?${rest}` : ''}${hash}` };
  }

  const [section, slug] = segments;
  if (segments.length === 2 && section === 'components' && slug) {
    const name = decodeURIComponent(slug);
    const page = named(name);
    if (!page) return { kind: 'missing', name };
    return page.slug === name ? { kind: 'component', part: page.part } : { kind: 'redirect', to: `${componentPath(page.slug)}${search}${hash}` };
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
      document.getElementById('component-title')?.focus({ preventScroll: true });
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
