import { MenuHost } from '@omniviewdev/kit';
import type { HostRecord, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as Context from '../../shell/core/context';
import type { PageContextV1, TabContextStore } from '../../shell/core/context';
import type { SubjectV1 } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { TabsStore } from '../../shell';
import { admitOrThrow } from '../contract/admit';
import { acme, answering, widgetPage, type Widget } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { pluginSource, unusedVerbs } from './homeTesting';
import { usePageContext } from './context';
import { PluginHost } from './PluginHost';

// The selection of a list reaches the per-tab store through the real host: the rows a person checks, the references an action from the same page would target, and nothing else. The plugin and its rows are invented (Acme, widgets).

// The window's store is made inside the host: it is the real one, wrapped to count what is told to its listeners and to hand the test the tabs it follows.
const seen = vi.hoisted(() => ({ store: undefined as undefined | TabContextStore, tabs: undefined as undefined | TabsStore, told: 0 }));
vi.mock('../../shell/core/context', async (original) => {
  const real = await original<typeof Context>();
  return {
    ...real,
    createTabContextStore: () => {
      const store = real.createTabContextStore();
      seen.store = store;
      store.subscribe(() => {
        seen.told += 1;
      });
      return { ...store, attach: (tabs: Parameters<typeof store.attach>[0]) => {
        seen.tabs = tabs as TabsStore;
        return store.attach(tabs);
      } };
    },
  };
});

const typeTarget: TypeActionTarget = { provider: 'acme', authority: 'workshop', type: 'widget', scope: [] };
type Row = Widget & { readonly observed: HostRecord | undefined };

function observed(name: string, patch: { readonly connection?: string; readonly type?: string; readonly incarnation?: string | null; readonly displayName?: string } = {}): HostRecord {
  const { connection = 'north', type = 'widget', incarnation = `birth:${name}`, displayName = `Widget ${name}` } = patch;
  return {
    key: `record:${name}`, addressKey: `address:${name}`, targetId: 'widgets', route: { connection }, displayName,
    record: {
      reference: { address: { provider: 'acme', authority: 'workshop', type, scope: [], id: name }, ...(incarnation === null ? {} : { incarnation }) },
      sourceRevision: '1', representation: { id: 'current', revision: '1' }, coverage: { kind: 'complete', paths: [] },
      body: { kind: 'map', value: { secret: { kind: 'string', value: 'SECRET-ROW' } } },
    },
  };
}

/** `null`: the page has no record for the row. */
const row = (name: string, record: HostRecord | null = observed(name)): Row => ({ key: name, name, observed: record ?? undefined });
const names = (count: number) => Array.from({ length: count }, (_, index) => `w${String(index + 1).padStart(2, '0')}`);
const noShells = Object.freeze([]);

/** The record of the page on screen, as the last draw of the list page was given it. */
const latest: { current: PageContextV1 | undefined } = { current: undefined };

function scenario(initial: readonly Row[]) {
  let rows = initial;
  let reads = 0;
  const listeners = new Set<() => void>();
  const subscribe = (listener: () => void) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
  };

  const snapshot = () => rows;
  const widgets = widgetPage('Widgets', function useWidgets(context) {
    const current = useSyncExternalStore(subscribe, snapshot);
    latest.current = usePageContext().context;
    const list = answering(current)(context);
    return {
      ...list, typeTarget, selectionActions: [{ id: 'inspect', label: 'Inspect selected', onSelect: () => undefined }],
      record: (item: Widget) => {
        reads += 1;
        return (item as Row).observed;
      },
    };
  });
  const entry = {
    id: 'acme', name: 'Acme', phase: 'ready' as const, generation: 'fixture',
    contribution: admitOrThrow({ contributionV1: acme({ pages: { ...acme().pages, widgets: { ...widgets, definition: { ...widgets.definition, nouns: { one: 'Widget', other: 'Widgets' }, rowLabel: (item: Widget) => item.name } } } }) }),
  };
  const connections: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [{ connection: { id: 'north', name: 'North lab' }, readiness: 'CONNECTED' }] }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  render(<MenuHost><PluginHost plugins={pluginSource([entry])} inventory="ready"
    link={{ plugin: 'acme', page: 'widgets', connection: 'north', params: {} }} connections={connections}
    terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }}
    onRetry={() => undefined} onRetryInventory={() => undefined} /></MenuHost>);
  const tab = () => seen.tabs?.getSnapshot().active ?? '';
  return {
    tab,
    reads: () => reads,
    parts: () => seen.store?.get(tab()),
    update(next: readonly Row[]) {
      act(() => {
        rows = next;
        for (const listener of listeners) {
          listener();
        }
      });
    },
  };
}

const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const everything = () => screen.getByRole('checkbox', { name: 'Select all loaded rows' });
const addressIds = (subjects: readonly SubjectV1[] | undefined) => (subjects ?? []).flatMap((subject) => (subject.kind === 'resource' ? [subject.reference.address.id] : []));

beforeEach(() => {
  seen.store = undefined;
  seen.tabs = undefined;
  seen.told = 0;
  latest.current = undefined;
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(4000);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1000);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('what is selected in a list, in the per-tab store', () => {
  it('holds the count and a subject for each checked row, with its incarnation, the route it was read through and its display name', async () => {
    const { parts } = scenario([row('w01'), row('w02'), row('w03'), row('w04')]);
    expect(await screen.findByRole('checkbox', { name: 'Select w01' })).toBeInTheDocument();
    expect(parts()?.selection).toBeUndefined();
    fireEvent.click(box('w01'));
    fireEvent.click(box('w02'));
    fireEvent.click(box('w04'));
    const held = parts()?.selection;
    expect(held?.count).toBe(3);
    expect(held?.subjects).toEqual([
      { kind: 'resource', route: { connection: 'north' }, reference: { address: { provider: 'acme', authority: 'workshop', type: 'widget', scope: [], id: 'w01' }, incarnation: 'birth:w01' }, label: 'Widget w01' },
      { kind: 'resource', route: { connection: 'north' }, reference: { address: { provider: 'acme', authority: 'workshop', type: 'widget', scope: [], id: 'w02' }, incarnation: 'birth:w02' }, label: 'Widget w02' },
      { kind: 'resource', route: { connection: 'north' }, reference: { address: { provider: 'acme', authority: 'workshop', type: 'widget', scope: [], id: 'w04' }, incarnation: 'birth:w04' }, label: 'Widget w04' },
    ]);
    // The record of the page on screen carries it too.
    expect(latest.current?.selection?.count).toBe(3);
  });

  it('names the first twenty checked rows in the list\'s order, whatever the order they were checked in, and counts them all', async () => {
    const { parts } = scenario(names(25).map((name) => row(name)));
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    const held = parts()?.selection;
    expect(held?.count).toBe(25);
    expect(addressIds(held?.subjects)).toEqual(names(20));
  });

  it('orders by the rows, not by when a row was checked', async () => {
    const { parts } = scenario(names(5).map((name) => row(name)));
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select w04' }));
    fireEvent.click(box('w02'));
    fireEvent.click(box('w05'));
    expect(addressIds(parts()?.selection?.subjects)).toEqual(['w02', 'w04', 'w05']);
  });

  it('counts a checked row that has no record and names none for it', async () => {
    const { parts } = scenario([row('w01'), row('w02', null), row('w03')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select w02' }));
    fireEvent.click(box('w03'));
    expect(parts()?.selection?.count).toBe(2);
    expect(addressIds(parts()?.selection?.subjects)).toEqual(['w03']);
  });

  it('names no row whose record is of another connection or outside the type the page lists, as an action from the page would not', async () => {
    const { parts } = scenario([
      row('w01', observed('w01', { connection: 'south' })),
      row('w02', observed('w02', { type: 'gadget' })),
      row('w03'),
    ]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    expect(parts()?.selection?.count).toBe(3);
    expect(addressIds(parts()?.selection?.subjects)).toEqual(['w03']);
  });

  it('names no row whose record has no incarnation that a subject could carry, and keeps the others', async () => {
    const { parts } = scenario([row('w01', observed('w01', { incarnation: '' })), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    expect(parts()?.selection?.count).toBe(2);
    expect(addressIds(parts()?.selection?.subjects)).toEqual(['w02']);
  });

  it('holds no selection once the person clears it', async () => {
    const { parts } = scenario([row('w01'), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select w01' }));
    expect(parts()?.selection?.count).toBe(1);
    fireEvent.click(screen.getByRole('button', { name: 'Clear selection' }));
    expect(parts()?.selection).toBeUndefined();
    expect(latest.current?.selection).toBeUndefined();
    fireEvent.click(everything());
    expect(parts()?.selection?.count).toBe(2);
    fireEvent.click(everything());
    expect(parts()?.selection).toBeUndefined();
  });

  it('writes nothing when a live patch changes no checked row, and the new label when it changes one', async () => {
    const w01 = row('w01');
    const w02 = row('w02');
    const w03 = row('w03');
    const { parts, update } = scenario([w01, w02, w03]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select w01' }));
    const held = parts();
    const told = seen.told;
    // An unchecked row is patched: a new row object for it, the checked row the same.
    update([w01, { ...w02 }, w03]);
    expect(seen.told).toBe(told);
    expect(parts()).toBe(held);
    // A new array of the same rows.
    update([w01, w02, w03]);
    expect(seen.told).toBe(told);
    // The checked row is patched and its record says another name.
    update([{ ...w01, observed: observed('w01', { displayName: 'Renamed' }) }, w02, w03]);
    expect(seen.told).toBe(told + 1);
    expect(parts()?.selection?.subjects[0]).toMatchObject({ label: 'Renamed' });
  });

  it('reads each selected row\'s record once, as selecting did before the store: naming the rows reads no record again', async () => {
    const { parts, reads } = scenario(names(30).map((name) => row(name)));
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    expect(parts()?.selection?.count).toBe(30);
    expect(addressIds(parts()?.selection?.subjects)).toHaveLength(20);
    expect(reads()).toBe(30);
  });

  it('holds nothing of the rows but their references and names', async () => {
    const { parts } = scenario([row('w01'), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    const text = JSON.stringify([parts(), latest.current]);
    expect(text).not.toContain('SECRET-ROW');
    expect(text).toContain('Widget w01');
  });

  it('keeps the selection in the entry of a tab that is not on screen, and drops it with the tab', async () => {
    const { parts, tab } = scenario([row('w01'), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select w01' }));
    const first = tab();
    act(() => {
      seen.tabs?.open({ route: { plugin: 'acme', contribution: 'gadgets', params: { connection: 'north' } } }, { how: 'new' });
    });
    expect(tab()).not.toBe(first);
    expect(parts()?.selection).toBeUndefined();
    expect(seen.store?.get(first)?.selection?.count).toBe(1);
    act(() => {
      seen.tabs?.close(first);
    });
    expect(seen.store?.get(first)).toBeUndefined();
  });
});
