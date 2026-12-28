import { MenuHost } from '@omniviewdev/kit';
import type { HostRecord, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useCallback, useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as Context from '../../shell/core/context';
import type { PageContextV1, TabContextStore } from '../../shell/core/context';
import type * as Page from './context/context';
import type { PageContextSource } from './context/context';
import type { SubjectV1 } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { TabsStore } from '../../shell';
import { admitOrThrow } from '../contract/admit';
import { acme, answering, widgetPage, type Widget } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { PluginHost } from './PluginHost';

// The selection of a list reaches the per-tab store through the real host: the rows a person checks, the references an action from the same page would target, and nothing else. The plugin and its rows are invented (Acme, widgets).

// The window's store is made inside the host: it is the real one, wrapped to count what is told to its listeners and to hand the test the tabs it follows.
const seen = vi.hoisted(() => ({
  store: undefined as undefined | TabContextStore,
  tabs: undefined as undefined | TabsStore,
  source: undefined as undefined | PageContextSource,
  told: 0,
}));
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
      return {
        ...store,
        attach: (tabs: Parameters<typeof store.attach>[0]) => {
          seen.tabs = tabs as TabsStore;
          return store.attach(tabs);
        },
      };
    },
  };
});

vi.mock('./context/context', async (original) => {
  const real = await original<typeof Page>();
  return {
    ...real,
    createPageContext: (deps: Parameters<typeof real.createPageContext>[0]) => {
      seen.source = real.createPageContext(deps);
      return seen.source;
    },
  };
});

const typeTarget: TypeActionTarget = {
  provider: 'acme',
  authority: 'workshop',
  type: 'widget',
  scope: [],
};
type Row = Widget & { readonly observed: HostRecord | undefined };

function observed(
  name: string,
  patch: {
    readonly connection?: string;
    readonly type?: string;
    readonly incarnation?: string | null;
    readonly displayName?: string;
  } = {},
): HostRecord {
  const {
    connection = 'north',
    type = 'widget',
    incarnation = `birth:${name}`,
    displayName = `Widget ${name}`,
  } = patch;
  return {
    key: `record:${name}`,
    addressKey: `address:${name}`,
    targetId: 'widgets',
    route: { connection },
    displayName,
    record: {
      reference: {
        address: { provider: 'acme', authority: 'workshop', type, scope: [], id: name },
        ...(incarnation === null ? {} : { incarnation }),
      },
      sourceRevision: '1',
      representation: { id: 'current', revision: '1' },
      coverage: { kind: 'complete', paths: [] },
      body: { secret: 'SECRET-ROW' },
    },
  };
}

/** `null`: the page has no record for the row. */
const row = (name: string, record: HostRecord | null = observed(name)): Row => ({
  key: name,
  name,
  observed: record ?? undefined,
});
const names = (count: number) =>
  Array.from({ length: count }, (_, index) => `w${String(index + 1).padStart(2, '0')}`);
const noShells = Object.freeze([]);

/** The record of the page on screen. */
const latest = (): PageContextV1 | undefined => seen.source?.get();

/** What the page has now: its rows, what its records say in place of what the rows carry (a row key to a record, or `undefined` for none), and whether it is being read again or throws. */
type Delivery = {
  readonly rows: readonly Row[];
  readonly records: ReadonlyMap<string, HostRecord | undefined>;
  readonly refreshing: boolean;
  readonly failing: boolean;
};

function scenario(initial: readonly Row[]) {
  let delivery: Delivery = { rows: initial, records: new Map(), refreshing: false, failing: false };
  let reads = 0;
  const listeners = new Set<() => void>();
  const subscribe = (listener: () => void) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
  };

  const snapshot = () => delivery;
  const widgets = widgetPage('Widgets', function useWidgets(context) {
    const current = useSyncExternalStore(subscribe, snapshot);
    if (current.failing) {
      throw new Error('The page fails');
    }

    const list = answering(current.rows)(context);
    // As a plugin's page writes it: the function that answers for a row is made again when what it answers from changes, and the rows are the same objects.
    const record = useCallback(
      (item: Widget) => {
        reads += 1;
        return current.records.has(item.key)
          ? current.records.get(item.key)
          : (item as Row).observed;
      },
      [current.records],
    );
    return {
      ...list,
      typeTarget,
      record,
      selectionActions: [{ id: 'inspect', label: 'Inspect selected', onSelect: () => undefined }],
      source: { ...list.source, refreshing: current.refreshing },
    };
  });
  const entry = {
    id: 'acme',
    name: 'Acme',
    phase: 'ready' as const,
    generation: 'fixture',
    contribution: admitOrThrow({
      contributionV1: acme({
        pages: {
          ...acme().pages,
          widgets: {
            ...widgets,
            definition: {
              ...widgets.definition,
              nouns: { one: 'Widget', other: 'Widgets' },
              rowLabel: (item: Widget) => item.name,
            },
          },
        },
      }),
    }),
  };
  const connections: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: [{ connection: { id: 'north', name: 'North lab' }, readiness: 'CONNECTED' }],
    }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  render(
    <MenuHost>
      <PluginHost
        plugins={pluginSource([entry])}
        inventory="ready"
        link={{ plugin: 'acme', page: 'widgets', connection: 'north', params: {} }}
        connections={connections}
        terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }}
        onRetry={() => undefined}
        onRetryInventory={() => undefined}
      />
    </MenuHost>,
  );
  const tab = () => seen.tabs?.getSnapshot().active ?? '';
  return {
    tab,
    reads: () => reads,
    parts: () => seen.store?.get(tab()),
    update(next: readonly Row[]) {
      change({ rows: next });
    },
    /** What the records say now, with the rows the same objects: `undefined` withdraws a record. */
    answer(patch: Readonly<Record<string, HostRecord | undefined>>) {
      change({ records: new Map([...delivery.records, ...Object.entries(patch)]) });
    },
    refreshing(on: boolean) {
      change({ refreshing: on });
    },
    fail() {
      change({ failing: true });
    },
  };

  function change(patch: Partial<Delivery>) {
    act(() => {
      delivery = { ...delivery, ...patch };
      for (const listener of listeners) {
        listener();
      }
    });
  }
}

const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const everything = () => screen.getByRole('checkbox', { name: 'Select all loaded rows' });
const addressIds = (subjects: readonly SubjectV1[] | undefined) =>
  (subjects ?? []).flatMap((subject) =>
    subject.kind === 'resource' ? [subject.reference.address.id] : [],
  );

beforeEach(() => {
  seen.store = undefined;
  seen.tabs = undefined;
  seen.told = 0;
  seen.source = undefined;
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
      {
        kind: 'resource',
        route: { connection: 'north' },
        reference: {
          address: {
            provider: 'acme',
            authority: 'workshop',
            type: 'widget',
            scope: [],
            id: 'w01',
          },
          incarnation: 'birth:w01',
        },
        label: 'Widget w01',
      },
      {
        kind: 'resource',
        route: { connection: 'north' },
        reference: {
          address: {
            provider: 'acme',
            authority: 'workshop',
            type: 'widget',
            scope: [],
            id: 'w02',
          },
          incarnation: 'birth:w02',
        },
        label: 'Widget w02',
      },
      {
        kind: 'resource',
        route: { connection: 'north' },
        reference: {
          address: {
            provider: 'acme',
            authority: 'workshop',
            type: 'widget',
            scope: [],
            id: 'w04',
          },
          incarnation: 'birth:w04',
        },
        label: 'Widget w04',
      },
    ]);
    // The record of the page on screen carries it too.
    expect(latest()?.selection?.count).toBe(3);
  });

  it("names the first twenty checked rows in the list's order, whatever the order they were checked in, and counts them all", async () => {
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
    expect(latest()?.selection).toBeUndefined();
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

  it("reads each selected row's record once, as selecting did before the store: naming the rows reads no record again", async () => {
    const { parts, reads } = scenario(names(30).map((name) => row(name)));
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    expect(parts()?.selection?.count).toBe(30);
    expect(addressIds(parts()?.selection?.subjects)).toHaveLength(20);
    expect(reads()).toBe(30);
  });

  it('holds nothing of the rows but their references and names', async () => {
    const { parts } = scenario([row('w01'), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    const text = JSON.stringify([parts(), latest()]);
    expect(text).not.toContain('SECRET-ROW');
    expect(text).toContain('Widget w01');
  });

  it('keeps the selection in the entry of a tab that is not on screen, and drops it with the tab', async () => {
    const { parts, tab } = scenario([row('w01'), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select w01' }));
    const first = tab();
    act(() => {
      seen.tabs?.open(
        { route: { plugin: 'acme', contribution: 'gadgets', params: { connection: 'north' } } },
        { how: 'new' },
      );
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

describe('what a bulk action from the page would target now', () => {
  it('drops a row whose record was withdrawn, with the row object the same', async () => {
    const { parts, answer } = scenario([row('w01'), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    expect(addressIds(parts()?.selection?.subjects)).toEqual(['w01', 'w02']);
    answer({ w01: undefined });
    expect(parts()?.selection?.count).toBe(2);
    expect(addressIds(parts()?.selection?.subjects)).toEqual(['w02']);
    expect(addressIds(latest()?.selection?.subjects)).toEqual(['w02']);
  });

  it('carries the new incarnation of a row that was replaced under the same key, never the old one', async () => {
    const { parts, answer } = scenario([row('w01'), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select w01' }));
    answer({ w01: observed('w01', { incarnation: 'birth:again' }) });
    const subjects = parts()?.selection?.subjects ?? [];
    expect(JSON.stringify(subjects)).not.toContain('birth:w01');
    expect(
      subjects.flatMap((subject) =>
        subject.kind === 'resource' ? [subject.reference.incarnation] : [],
      ),
    ).toEqual(['birth:again']);
  });

  it('drops a row whose record is now of another connection', async () => {
    const { parts, answer } = scenario([row('w01'), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    answer({ w02: observed('w02', { connection: 'south' }) });
    expect(parts()?.selection?.count).toBe(2);
    expect(addressIds(parts()?.selection?.subjects)).toEqual(['w01']);
  });

  it('names no row while the list is read again, and names the rows again from what it answers when it has', async () => {
    const { parts, answer, refreshing } = scenario([row('w01'), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    expect(addressIds(parts()?.selection?.subjects)).toEqual(['w01', 'w02']);
    refreshing(true);
    expect(parts()?.selection?.count).toBe(2);
    expect(parts()?.selection?.subjects).toEqual([]);
    // What the read brought: one record gone, one replaced.
    answer({ w01: undefined, w02: observed('w02', { incarnation: 'birth:again' }) });
    expect(parts()?.selection?.subjects).toEqual([]);
    refreshing(false);
    expect(addressIds(parts()?.selection?.subjects)).toEqual(['w02']);
    expect(JSON.stringify(parts()?.selection)).not.toContain('birth:w02');
  });

  it('holds no selection behind the page that failed after it was made', async () => {
    const { parts, fail } = scenario([row('w01'), row('w02')]);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    expect(parts()?.selection?.count).toBe(2);
    fail();
    expect(await screen.findByText('This page failed to display.')).toBeInTheDocument();
    await waitFor(() => {
      expect(parts()?.selection).toBeUndefined();
    });
    expect(latest()?.selection).toBeUndefined();
  });
});
