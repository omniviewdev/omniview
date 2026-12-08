import { act, cleanup, render, screen } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { openSession, SESSION_VERSION } from '../../shell/session';
import type { ContextV1, ListPageV1, ListPageViewV1, ListSelectionActionV1 } from '../contract/v1';
import { acme } from '../testing';
import { PluginHost, type PluginHostProps } from './PluginHost';
import { NO_ROUTE } from './route';

// A list declares ahead of its data that it offers row selection (`ListPageV1.selection`): the host draws the selection column in the first frame of a first visit, before the page has said anything of its rows, so the
// header does not move when they arrive. The plugin is invented (Acme).

Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 1117 : 0;
} });

type Row = { readonly key: string; readonly name: string };
const ROWS: readonly Row[] = [{ key: 'a', name: 'alpha' }, { key: 'b', name: 'beta' }];

let loaded = false;
const listeners = new Set<() => void>();
const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
};

const noop: ListSelectionActionV1<Row>['onSelect'] = () => undefined;

/** `offers`: the page's hook answers its selection commands only once its rows are read, as a page whose commands wait for its catalog does. */
function listPage(declared: boolean, offers: boolean): ListPageV1<Row> {
  return {
    kind: 'list',
    ...(declared ? { selection: 'rows' as const } : {}),
    definition: {
      title: 'Widgets', nouns: { one: 'Widget', other: 'Widgets' }, lines: 1,
      columns: [{ id: 'name', header: 'Name', fit: 'id', text: (row: Row) => row.name, cell: (row: Row) => row.name }],
      getRowKey: (row: Row) => row.key, searchText: (row: Row) => row.name,
    },
    usePage(context: ContextV1): ListPageViewV1<Row> {
      const done = useSyncExternalStore(subscribe, () => loaded);
      return {
        frame: { tab: { title: 'Widgets', icon: 'box' }, path: ['Acme', 'Widgets'], scope: [{ label: 'Scope', icon: 'server', text: context.route.connection ?? 'none' }] },
        source: done
          ? { state: { kind: 'ready' }, rows: ROWS, complete: true, refreshing: false, refresh: async () => undefined }
          : { state: { kind: 'loading' }, rows: [], complete: false, refreshing: false, refresh: async () => undefined },
        ...(offers && done ? { selectionActions: [{ id: 'copy', label: 'Copy names', onSelect: noop }] } : {}),
      };
    },
  };
}

function mount(page: ListPageV1<Row>) {
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: { version: 1, active: 't1', tabs: [{ id: 't1', route: { plugin: 'acme', contribution: 'widgets', params: {} }, key: 'acme:widgets:', pinned: false, preview: false }] },
    rail: null,
    panel: { version: 1 },
  });
  const entries = [{ id: 'acme', name: 'Acme plugin', phase: 'ready' as const, contribution: acme({ pages: { widgets: page } }) }];
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  const props: PluginHostProps = {
    plugins, inventory: 'ready', link: NO_ROUTE, onRetry: vi.fn(), onRetryInventory: vi.fn(),
    session: openSession({ read: async () => text, write: async () => undefined, keep: async () => undefined }, text),
  };
  return render(<PluginHost {...props} />);
}

const heads = () => screen.getAllByRole('columnheader').map((head) => head.getAttribute('data-ov-kind') ?? head.textContent);

beforeEach(() => {
  loaded = false;
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('a plugin\'s list through the host: a declared selection', () => {
  it('has the selection column in the first frame of a first visit and the same header when the rows arrive', () => {
    mount(listPage(true, true));
    const loading = heads();
    expect(loading[0]).toBe('select');

    act(() => {
      loaded = true;
      for (const listener of [...listeners]) {
        listener();
      }
    });
    expect(heads()).toEqual(loading);
  });

  it('draws no selection column for a list that declares none and offers none, loaded or not', () => {
    mount(listPage(false, false));
    expect(heads()).toEqual(['Name']);
  });
});
