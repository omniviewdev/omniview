import { describe, expect, it, vi } from 'vitest';
import { cardCalls } from './cardTesting';
import { createOrganization } from './store';
import { type OrganizationApi } from '../../../shell/organization/contracts';
import type { SaidPage, SaidRow } from '../../../shell/organization/types';

// The window's copy of what the host says (store.ts), over a host that a test speaks for.

const row = (name: string): SaidRow => ({ plugin: 'acme', key: name, name, place: 'listed' });
const page = (epoch: number, pages: number, rows: readonly SaidRow[], first = true): SaidPage => ({
  version: { revision: 1, epoch },
  pages,
  rows,
  ...(first
    ? {
        asks: [],
        favourites: { rows: [] },
        folders: [],
        loose: { rows: rows.map((_, at) => at) },
        headings: [
          { id: 'region:eu', by: 'region' as const, name: 'eu', rows: rows.map((_, at) => at) },
        ],
        offers: ['environment' as const],
        by: 'none',
        recents: { rows: [] },
        apps: [{ plugin: 'acme', name: 'Acme', rows: rows.map((_, at) => at), last: rows[0]?.key }],
        unread: [],
      }
    : {}),
});

function made() {
  const told = new Map<number, (answer: SaidPage | undefined) => void>();
  const api: OrganizationApi = {
    follow: vi.fn<OrganizationApi['follow']>((at, tell) => {
      told.set(at, tell);
      return () => {
        told.delete(at);
      };
    }),
    opened: async () => Promise.resolve(),
    confirm: async () => Promise.resolve(),
    putAway: async () => Promise.resolve(),
    setLook: async () => Promise.resolve(),
    ...cardCalls(),
  };
  const store = createOrganization(api);
  return { store, told, api, names: () => store.getSnapshot().home?.rows.map(({ name }) => name) };
}

describe('what the host says is organized', () => {
  it('is put together of pages of one epoch, and what was told before stays until the next is whole', () => {
    const { store, told, names } = made();
    const stop = store.attach();
    expect(store.getSnapshot().phase).toBe('asked');

    told.get(0)?.(page(1, 2, [row('a')]));
    expect(store.getSnapshot().phase).toBe('asked');
    told.get(1)?.(page(1, 2, [row('b')], false));
    expect(names()).toEqual(['a', 'b']);

    told.get(1)?.(page(2, 2, [row('c')], false));
    expect(names()).toEqual(['a', 'b']);
    told.get(0)?.(page(2, 2, [row('b')]));
    expect(names()).toEqual(['b', 'c']);
    expect(store.last('acme')).toBe('b');

    told.get(0)?.(page(3, 1, [row('d')]));
    expect(names()).toEqual(['d']);
    expect([...told.keys()]).toEqual([0]);
    stop();
    expect(told.size).toBe(0);
  });

  it('has every block that the host said', () => {
    const { store, told } = made();
    store.attach();
    const {
      version,
      pages: _,
      ...said
    } = {
      ...page(1, 1, [row('a')]),
      look: { by: 'app' as const, folds: [{ heading: 'loose', closed: true }] },
      keepers: ['acme'],
      last: { revision: 1 },
    };
    told.get(0)?.({ version, pages: 1, ...said });
    expect(store.getSnapshot().home).toEqual({ ...said, revision: version.revision });
  });

  it('stays when the host can say it no longer, and is asked for again', () => {
    const { store, told, api, names } = made();
    store.attach();
    told.get(0)?.(page(1, 1, [row('a')]));
    told.get(0)?.(undefined);

    expect(store.getSnapshot().phase).toBe('unread');
    expect(names()).toEqual(['a']);
    store.retry();
    expect(api.follow).toHaveBeenCalledTimes(2);
    told.get(0)?.(page(1, 1, [row('b')]));
    expect(store.getSnapshot().phase).toBe('ready');
  });
});
