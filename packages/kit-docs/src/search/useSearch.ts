import { useEffect, useSyncExternalStore } from 'react';
import { siteURL } from '../site';
import { KINDS, loadShard, type ShardName, type Shards, type Stored } from './engine';
import { searchShortcut } from './shortcut';

type Store = { revision: string; shards: Shards; failed: readonly ShardName[] };

let store: Store = { revision: '', shards: {}, failed: [] };
const requested = new Set<string>();
const listeners = new Set<() => void>();

function publish(next: Store) {
  store = next;
  for (const listener of listeners) listener();
}

/**
 * Fetch a shard, once. `core` is what the dialog needs to open and loads when the browser is idle or the search button is
 * reached for; `api` (props, exports and usage tips) loads on the first keystroke.
 */
export function loadSearch(revision: string, name: ShardName) {
  if (!revision) return;
  if (store.revision !== revision) publish({ revision, shards: {}, failed: [] });
  const key = `${revision}/${name}`;
  if (store.shards[name] || requested.has(key)) return;
  requested.add(key);
  if (store.failed.includes(name))
    publish({ ...store, failed: store.failed.filter((failed) => failed !== name) });
  fetch(siteURL(`search/${revision}/${name}.json`))
    .then((response) => {
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      return response.text();
    })
    .then((text) => publish({ ...store, shards: { ...store.shards, [name]: loadShard(text) } }))
    .catch(() => publish({ ...store, failed: [...store.failed, name] }))
    .finally(() => requested.delete(key));
}

export function useShards(): Store {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => void listeners.delete(listener);
    },
    () => store,
  );
}

/** Load `core` when nothing else is going on: by the time search is reached for, it is there. */
export function useWarmSearch(revision: string | undefined) {
  useEffect(() => {
    if (!revision) return;
    const idle = window.requestIdleCallback?.(() => loadSearch(revision, 'core'), {
      timeout: 4000,
    });
    const timer =
      idle === undefined ? window.setTimeout(() => loadSearch(revision, 'core'), 1500) : undefined;
    return () => {
      if (idle !== undefined) window.cancelIdleCallback(idle);
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [revision]);
}

/** `⌘K` and `Ctrl+K` anywhere, `/` outside a field that takes text. */
export function useSearchShortcut(toggle: () => void, open: () => void) {
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      const shortcut = searchShortcut(event);
      if (!shortcut) return;
      event.preventDefault();
      // Both forwarded frame keys and page keys reach this listener. Don't open a second dialog over a full-screen example.
      if (document.querySelector('.preview-stage[aria-modal]')) return;
      if (shortcut === 'toggle') toggle();
      else open();
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [toggle, open]);
}

/** Whether keys are written the way a Mac writes them: `⌘↵`, not `Ctrl↵`. */
export const isApple = /Mac|iPhone|iPad|iPod/.test(navigator.platform || navigator.userAgent);

const recentKey = 'kit-docs:recent-search';
const recentLimit = 8;

const isStored = (value: unknown): value is Stored =>
  typeof value === 'object' &&
  value !== null &&
  KINDS.some((kind) => kind === Reflect.get(value, 'k')) &&
  typeof Reflect.get(value, 'n') === 'string';

export function readRecents(): Stored[] {
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(recentKey) ?? '[]');
    return Array.isArray(stored) ? stored.filter(isStored) : [];
  } catch {
    return [];
  }
}

/** The pages a person chose from search, newest first, for an empty query. */
export function rememberRecent(hit: Stored) {
  const { k, n, p, s, d, a, u } = hit;
  const same = (other: Stored) => other.k === k && other.n === n && other.p === p;
  const next = [{ k, n, p, s, d, a, u }, ...readRecents().filter((other) => !same(other))].slice(
    0,
    recentLimit,
  );
  try {
    localStorage.setItem(recentKey, JSON.stringify(next));
  } catch {
    // Recent pages are a convenience.
  }
}
