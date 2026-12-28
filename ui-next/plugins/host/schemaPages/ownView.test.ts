import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Listing } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/views/models';
import { ownFile, useOwnView } from './ownView';
import { DERIVED_VIEW } from './view/view';

const held = vi.hoisted(() => ({
  listing: undefined as unknown,
  listeners: new Set<() => void>(),
}));
vi.mock('../../../shell/plugins-page/viewFiles', () => ({
  windowViewFiles: () => ({
    getSnapshot: () => held.listing,
    subscribe: (listener: () => void) => {
      held.listeners.add(listener);
      return () => held.listeners.delete(listener);
    },
  }),
}));

const file = {
  plugin: 'acme',
  provider: 'acme',
  type: 'pumps',
  sections: [{ id: 'f', kind: 'facts', title: 'F', rows: [] }],
};
const listing = (...views: readonly unknown[]) =>
  ({ revision: 1, views, refused: [], pending: [] }) as unknown as Listing;
const tell = (next: Listing | undefined) => {
  act(() => {
    held.listing = next;
    for (const listener of held.listeners) {
      listener();
    }
  });
};

const viewed = { plugin: 'acme', type: 'pumps', representation: 'raw' };

beforeEach(() => {
  vi.useFakeTimers();
  held.listing = undefined;
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('the file of a view', () => {
  it('fits the type of the plugin\u2019s own, in the representations it names', () => {
    expect(ownFile(listing(file), viewed)).toEqual(file);
    expect(ownFile(listing({ ...file, representations: ['v2', 'raw'] }), viewed)).toBeDefined();
    for (const other of [
      { ...file, representations: ['v2'] },
      { ...file, type: 'cogs' },
      { ...file, plugin: 'gears', provider: 'gears' },
      { ...file, provider: 'gears' },
    ]) {
      expect(ownFile(listing(other), viewed)).toBeUndefined();
    }
  });
});

describe('the view of one visit', () => {
  it('is taken once, so that a file that changes or goes changes nothing until the next visit', () => {
    held.listing = listing(file);
    const visit = renderHook(() => useOwnView(viewed));
    const first = visit.result.current;
    expect(first).toEqual({ file: true, sections: file.sections });
    tell(listing());
    expect(visit.result.current).toBe(first);
    expect(renderHook(() => useOwnView(viewed)).result.current).toBe(DERIVED_VIEW);
  });

  it('waits for the host to tell the views, and takes what it tells', () => {
    const visit = renderHook(() => useOwnView(viewed));
    expect(visit.result.current).toBeUndefined();
    tell(listing(file));
    expect(visit.result.current).toMatchObject({ file: true });
  });

  it('is the host\u2019s own after five seconds without an answer, for the whole visit', () => {
    const visit = renderHook(() => useOwnView(viewed));
    act(() => {
      vi.advanceTimersByTime(4999);
    });
    expect(visit.result.current).toBeUndefined();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(visit.result.current).toBe(DERIVED_VIEW);
    tell(listing(file));
    expect(visit.result.current).toBe(DERIVED_VIEW);
  });

  it.each([
    ['says the plugin\u2019s files are not read yet', () => ({ ...listing(), pending: ['acme'] })],
    ['is being read again', () => ({ ...listing(), stale: true })],
  ])('takes a listing with no file for no answer while it %s', (_, unread) => {
    held.listing = unread();
    const visit = renderHook(() => useOwnView(viewed));
    expect(visit.result.current).toBeUndefined();
    tell(listing(file));
    expect(visit.result.current).toMatchObject({ file: true });
  });

  it('takes the file anew when a person asks again, and keeps what is drawn until the listing can answer', () => {
    held.listing = listing(file);
    const visit = renderHook((asked: number) => useOwnView(viewed, asked), { initialProps: 0 });
    const first = visit.result.current;
    visit.rerender(1);
    // Right after a save the host has not read the file yet.
    act(() => {
      vi.advanceTimersByTime(150);
    });
    expect(visit.result.current).toBe(first);
    tell({ ...listing(file), stale: true } as unknown as Listing);
    act(() => {
      vi.advanceTimersByTime(500);
    });
    expect(visit.result.current).toBe(first);
    tell(listing({ ...file, sections: [] }));
    expect(visit.result.current).toEqual({ file: true, sections: [] });
  });

  it('lets a file go that no longer fits the representation the page reads, and decides again', () => {
    held.listing = listing({ ...file, representations: ['raw'] });
    const visit = renderHook(
      (representation: string) => useOwnView({ ...viewed, representation }),
      { initialProps: 'raw' },
    );
    expect(visit.result.current).toMatchObject({ file: true });
    visit.rerender('v2');
    expect(visit.result.current).toBe(DERIVED_VIEW);
  });

  it('asks for no file of an object whose values are not read', () => {
    expect(renderHook(() => useOwnView(undefined)).result.current).toBe(DERIVED_VIEW);
  });
});
