import type { ActionDescriptor, HostRecord, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { CollectionRootSource } from '../../../../packages/omniviewdev-runtime/src/resource/v2/extensionRoot';
import { createTabsStore } from '../../../shell';
import { createTabContextStore } from '../../../shell/core/context';
import { boot } from '../../../shell/core/panel/testing';
import type { DetailPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../../testing';
import { createPageContext } from '../context/context';
import { connection, connectionStore, pluginSource } from '../home/homeTesting';
import { createActionHost } from './host';
import { useDetailActionPage, useListActionPage } from './pages';
import { followActive } from './run';

const readiness = vi.hoisted(() => ({
  generation: undefined as number | undefined,
  watch:
    vi.fn<(plugin: string, route: { connection: string }, invalidated: () => void) => () => void>(),
}));
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    getConnectionReadinessGeneration: () => readiness.generation,
    isConnectionReadinessCurrent: (
      _plugin: string,
      _connection: string,
      expected: number | undefined,
    ) => expected !== undefined && expected === readiness.generation,
  }),
);
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  watchHostActionReadiness: readiness.watch,
}));

afterEach(() => {
  cleanup();
  readiness.generation = undefined;
  readiness.watch.mockReset();
});

const owner = { id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() } as const;
const connectionID = 'north';
const row = { id: 'a' };
const type: TypeActionTarget = {
  provider: 'acme',
  authority: 'known',
  type: 'widgets',
  scope: [{ dimension: 'acquisition-only', match: 'oneOf', values: ['north'] }],
};
const restart: ActionDescriptor = {
  id: 'restart',
  label: 'Restart',
  description: '',
  icon: '',
  streaming: false,
  scope: 'instance',
  effect: 'write',
};

function record(sourceRevision: string): HostRecord {
  return {
    key: 'a',
    addressKey: 'widgets/a',
    targetId: 'resolved',
    route: { connection: connectionID },
    record: {
      reference: {
        address: {
          provider: type.provider,
          authority: type.authority,
          type: type.type,
          scope: [],
          id: 'a',
        },
        incarnation: 'original',
      },
      representation: { id: 'raw', revision: 'r1' },
      coverage: { kind: 'complete', paths: [] },
      body: {},
      sourceRevision,
    },
  };
}

function windowHost(connectionAction?: ActionDescriptor, ofType: ActionDescriptor = restart) {
  const tabs = createTabsStore({ contributions: { describe: () => undefined } });
  const connections = connectionStore([connection(owner.id, connectionID, 'North')]);
  const load = vi.fn<NonNullable<Parameters<typeof createActionHost>[0]['load']>>(
    async (_id, route, key) => {
      if (key === type.type) {
        return [ofType];
      }

      return key === '' && route.connection === connectionID && connectionAction !== undefined
        ? [connectionAction]
        : [];
    },
  );
  const plugins = pluginSource([owner]);
  const { facts } = createPageContext({
    tabs,
    plugins,
    connections,
    scopes: undefined,
    parts: createTabContextStore(),
    panel: boot().store,
    actions: () => undefined,
  });
  const actions = createActionHost({ plugins, connections, tabs, facts, load });
  tabs.open({
    route: { plugin: owner.id, contribution: 'widgets', params: { connection: connectionID } },
  });
  const tabId = tabs.getSnapshot().active;
  if (tabId === null) {
    throw new Error('Expected an active tab');
  }

  const location = tabs.getSnapshot().tabs[tabId].location;
  const options = {
    actions,
    entry: owner,
    location,
    tabId,
    connection: connectionID,
    selection: undefined,
    chosen: undefined,
  };
  return { actions, load, options, stop: actions.attach() };
}

it('warms acquisition-only scopes without reading rows and follows a revised focused record', async () => {
  const { actions, options, stop } = windowHost();
  let shown = record('1');
  let filterOK = true;
  const readRow = vi.fn(() => shown);
  try {
    const { result } = renderHook(() =>
      useListActionPage({
        ...options,
        getRowKey: (value: typeof row) => value.id,
        view: { record: readRow, typeTarget: type },
      }),
    );
    await act(async () => {
      result.current.bind?.([row], 'applied', () => filterOK);
    });
    expect(readRow).not.toHaveBeenCalled();
    act(() => {
      result.current.onRowFocus?.(row, row.id);
    });
    const [focused] = actions.active();
    expect(focused?.ref.action).toBe('restart');
    expect(actions.current(focused)).toBe(true);
    filterOK = false;
    expect(actions.current(focused)).toBe(false);
    filterOK = true;
    shown = record('2');
    act(() => {
      result.current.bind?.([row], 'applied', () => true);
    });
    // The focus is of the object, so the new version is offered; the item of the old one is not current.
    expect(actions.active()[0]?.ref.action).toBe('restart');
    expect(actions.current(focused)).toBe(false);
    const [shownItem] = actions.active();
    const seen = followActive(actions, shownItem);
    act(() => {
      result.current.bind?.([], 'applied', () => true);
    });
    expect(actions.active()).toEqual([]);
    // A row the list no longer holds is said to be gone: nothing waits for it.
    expect(seen()).toBe('gone');
    act(() => {
      result.current.bind?.([row], 'applied', () => true);
    });
    expect(actions.active()).toEqual([]);
  } finally {
    stop();
  }
});

it('does not start discovery on a mixed-list row press', async () => {
  const { actions, load, options, stop } = windowHost();
  const readRow = vi.fn(() => record('1'));
  try {
    const { result } = renderHook(() =>
      useListActionPage({
        ...options,
        view: { record: readRow },
        getRowKey: (value: typeof row) => value.id,
      }),
    );
    await act(async () => {
      result.current.bind?.([row], undefined, undefined);
    });
    act(() => {
      result.current.onRowFocus?.(row, row.id);
    });
    expect(load.mock.calls.map(([, , type]) => type)).toEqual(['', '']);
    expect(readRow).not.toHaveBeenCalled();
    expect(actions.active()).toEqual([]);
  } finally {
    stop();
  }
});

it('does not retire a detail when only a connection action observed an idle generation', async () => {
  const inspect: ActionDescriptor = {
    id: 'inspect',
    label: 'Inspect',
    description: '',
    icon: '',
    streaming: false,
    scope: 'connection',
    effect: 'read',
  };
  const { actions, options, stop } = windowHost(inspect);
  const shown = record('1');
  const view: DetailPageViewV1 = {
    source: {
      state: { kind: 'ready' },
      view: { tabs: {} },
      refreshing: false,
      refresh: async () => undefined,
    },
    record: () => shown,
  };
  try {
    await act(async () => {
      renderHook(() => useDetailActionPage(options, view));
    });
    const [connectionItem, detailItem] = actions.active();
    expect(connectionItem?.ref.action).toBe('inspect');
    expect(detailItem?.ref.action).toBe('restart');

    readiness.generation = 19;
    expect(actions.current(connectionItem)).toBe(true);
    expect(readiness.watch).not.toHaveBeenCalled();
    readiness.generation = undefined;

    expect(actions.current(detailItem)).toBe(true);
  } finally {
    stop();
  }
});

it('rechecks committed detail evidence when its reader withdraws or revises without rendering', async () => {
  const { options, stop } = windowHost();
  const shown = record('7');
  let read = (): HostRecord | undefined => shown;
  const detail: DetailPageViewV1 = {
    source: {
      state: { kind: 'ready' },
      view: { tabs: {} },
      refreshing: false,
      refresh: async () => undefined,
    },
    record: () => read(),
  };
  try {
    const { result } = renderHook(() => useDetailActionPage(options, detail));
    const { readDisplayed } = result.current;
    expect(readDisplayed()).toMatchObject({ revision: '7', reference: shown.record.reference });
    read = () => record('8');
    expect(readDisplayed()).toBeUndefined();
    read = () => {
      throw new Error('Source closed');
    };

    expect(readDisplayed()).toBeUndefined();
    read = () => undefined;
    expect(readDisplayed()).toBeUndefined();
  } finally {
    stop();
  }
});

it('restores detail evidence only after a fresh native publication, even at the same revision', async () => {
  const { actions, options, stop } = windowHost();
  const release = vi.fn();
  readiness.watch.mockReturnValue(release);
  const shown = record('7');
  const native = new CollectionRootSource(
    owner.id,
    connectionID,
    'view',
    shown.targetId,
    type.provider,
    type.authority,
    type.type,
  );
  const rows = new Map([[shown.key, shown]]);
  native.remember(shown, '1');
  native.publish('first', rows);
  const resolve = vi.fn(() => shown);
  const detail: DetailPageViewV1 = {
    source: {
      state: { kind: 'ready' },
      view: { tabs: {} },
      refreshing: false,
      refresh: async () => undefined,
    },
    record: resolve,
  };
  try {
    const initialProps: { refreshing: boolean; record: DetailPageViewV1['record'] } = {
      refreshing: true,
      record: resolve,
    };
    const { result, rerender } = renderHook(
      ({ refreshing, record: displayed }) =>
        useDetailActionPage(options, {
          ...detail,
          source: { ...detail.source, refreshing },
          record: displayed,
        }),
      { initialProps },
    );
    expect(resolve).not.toHaveBeenCalled();
    await act(async () => {
      rerender({ refreshing: false, record: resolve });
    });
    const [item] = actions.active();
    expect(item?.ref.action).toBe('restart');
    expect(result.current.readDisplayed()).toMatchObject({ revision: '7' });
    expect(readiness.watch).not.toHaveBeenCalled();

    readiness.generation = 1;
    expect(actions.current(item)).toBe(true);
    expect(readiness.watch).toHaveBeenCalledExactlyOnceWith(
      owner.id,
      { connection: connectionID },
      expect.any(Function),
    );
    readiness.generation = 2;
    expect(actions.current(item)).toBe(false);
    act(() => {
      readiness.watch.mock.calls[0][2]();
    });
    expect(release).toHaveBeenCalledTimes(1);
    expect(result.current.readDisplayed()).toBeUndefined();

    act(() => {
      rerender({ refreshing: true, record: undefined });
    });
    act(() => {
      rerender({ refreshing: false, record: () => shown });
    });
    expect(result.current.readDisplayed()).toBeUndefined();
    expect(actions.active()).toEqual([]);
    act(() => {
      rerender({ refreshing: false, record: () => record('8') });
    });
    expect(result.current.readDisplayed()).toBeUndefined();

    const read = result.current.readDisplayed;
    act(() => {
      rerender({ refreshing: false, record: resolve });
    });
    expect(read()).toBeUndefined();
    native.publish('fresh', rows);
    await act(async () => {
      expect(read()).toMatchObject({ revision: '7', reference: shown.record.reference });
    });
    expect(actions.active()[0]?.ref.action).toBe('restart');
    expect(actions.current(item)).toBe(false);
  } finally {
    stop();
  }
});

it('keeps the page published while a newer version of its object is on the way to the screen', async () => {
  const { actions, load, options, stop } = windowHost();
  const shown = record('7');
  const native = new CollectionRootSource(
    owner.id,
    connectionID,
    'view',
    shown.targetId,
    type.provider,
    type.authority,
    type.type,
  );
  const rows = new Map([[shown.key, shown]]);
  native.remember(shown, '1');
  native.publish('first', rows);
  const detail: DetailPageViewV1 = {
    source: {
      state: { kind: 'ready' },
      view: { tabs: {} },
      refreshing: false,
      refresh: async () => undefined,
    },
  };
  try {
    const { result, rerender } = renderHook(
      ({ displayed }) => useDetailActionPage(options, { ...detail, record: () => displayed }),
      { initialProps: { displayed: shown } },
    );
    await act(async () => Promise.resolve());
    const reads = load.mock.calls.length;
    const told = vi.fn();
    actions.subscribe(told);

    // The binding store takes the newer version in at once, and the page draws it on its next frame.
    const next = record('8');
    native.remember(next, '2');
    rows.set(next.key, next);
    act(() => {
      native.publish('first', rows);
    });
    // Nothing is told and nothing is read again, and nothing can be run on the version that was replaced.
    expect(told).not.toHaveBeenCalled();
    expect(result.current.readDisplayed()).toBeUndefined();
    expect(actions.active()).toEqual([]);
    // A render that comes before the new record does is of the same page, too.
    rerender({ displayed: shown });
    expect(told).not.toHaveBeenCalled();

    await act(async () => {
      rerender({ displayed: next });
    });
    expect(load).toHaveBeenCalledTimes(reads);
    expect(actions.active()[0]?.ref.action).toBe('restart');
    expect(result.current.readDisplayed()).toMatchObject({ revision: '8' });
  } finally {
    stop();
  }
});

it('withdraws a page whose object left after its root was retired', async () => {
  const { actions, options, stop } = windowHost();
  const shown = record('7');
  const native = new CollectionRootSource(
    owner.id,
    connectionID,
    'view',
    shown.targetId,
    type.provider,
    type.authority,
    type.type,
  );
  const rows = new Map([[shown.key, shown]]);
  native.remember(shown, '1');
  native.publish('first', rows);
  const source: DetailPageViewV1['source'] = {
    state: { kind: 'ready' },
    view: { tabs: {} },
    refreshing: false,
    refresh: async () => undefined,
  };
  try {
    const initialProps: { displayed: HostRecord | undefined } = { displayed: shown };
    const { result, rerender } = renderHook(
      ({ displayed }) => useDetailActionPage(options, { source, record: () => displayed }),
      { initialProps },
    );
    await act(async () => Promise.resolve());
    rows.delete(shown.key);
    act(() => {
      native.publish('first', rows);
    });
    await act(async () => {
      rerender({ displayed: undefined });
    });
    expect(result.current.header).toBeUndefined();
    expect(actions.evidence()?.instance).toBeUndefined();
  } finally {
    stop();
  }
});

it.each(['following', 'finished'] as const)(
  'restores %s detail evidence after a temporary refresh and hide',
  (mode) => {
    const { options, stop } = windowHost();
    const shown = record('7');
    if (mode === 'following') {
      const native = new CollectionRootSource(
        owner.id,
        connectionID,
        'view',
        shown.targetId,
        type.provider,
        type.authority,
        type.type,
      );
      native.remember(shown, '1');
      native.publish('first', new Map([[shown.key, shown]]));
    }

    const observation: DetailPageViewV1 = {
      source: {
        state: { kind: 'ready' },
        view: { tabs: {} },
        refreshing: false,
        refresh: async () => undefined,
      },
      resourceReference: shown.record.reference,
      ...(mode === 'following'
        ? { record: () => shown }
        : {
            deleteTarget: () => ({
              name: 'a',
              kind: 'Widget',
              reference: shown.record.reference,
              expectedRevision: '7',
            }),
          }),
    };
    const hidden = vi.spyOn(document, 'hidden', 'get');
    try {
      const { result, rerender } = renderHook(
        ({ refreshing }) =>
          useDetailActionPage(options, {
            ...observation,
            source: { ...observation.source, refreshing },
          }),
        { initialProps: { refreshing: false } },
      );
      const read = result.current.readDisplayed;
      expect(read()).toMatchObject({ revision: '7' });
      rerender({ refreshing: true });
      expect(read()).toBeUndefined();
      rerender({ refreshing: false });
      expect(read()).toMatchObject({ revision: '7' });

      act(() => {
        hidden.mockReturnValue(true);
        document.dispatchEvent(new Event('visibilitychange'));
      });
      expect(read()).toBeUndefined();
      act(() => {
        hidden.mockReturnValue(false);
        document.dispatchEvent(new Event('visibilitychange'));
      });
      expect(read()).toMatchObject({ revision: '7' });
    } finally {
      hidden.mockRestore();
      stop();
    }
  },
);

it.each(['new read generation', 'new provider revision'] as const)(
  'recovers a retired Delete snapshot only with a %s',
  (freshness) => {
    const { actions, options, stop } = windowHost();
    const {
      record: { reference },
    } = record('7');
    const source: DetailPageViewV1['source'] = {
      state: { kind: 'ready' },
      view: { tabs: {} },
      refreshing: false,
      refresh: async () => undefined,
    };
    const target = (revision: string) => () => ({
      name: 'a',
      kind: 'Widget',
      reference,
      expectedRevision: revision,
    });
    const initial = { deleteGeneration: 'snapshot-1', deleteTarget: target('7') };
    readiness.generation = 1;
    readiness.watch.mockReturnValue(() => undefined);
    try {
      const { result, rerender } = renderHook(
        (evidence) =>
          useDetailActionPage(options, { ...evidence, resourceReference: reference, source }),
        { initialProps: initial },
      );
      const read = result.current.readDisplayed;
      expect(read()).toMatchObject({ revision: '7' });
      act(() => {
        readiness.generation = 2;
        readiness.watch.mock.calls[0][2]();
      });
      rerender({ ...initial, deleteTarget: target('7') });
      expect(read()).toBeUndefined();

      const nextRevision = freshness === 'new provider revision' ? '8' : '7';
      rerender({
        deleteGeneration: freshness === 'new read generation' ? 'snapshot-2' : 'snapshot-1',
        deleteTarget: target(nextRevision),
      });
      expect(read()).toMatchObject({ revision: nextRevision });
      expect(actions.active()).toEqual([]);

      rerender(initial);
      expect(read()).toBeUndefined();
    } finally {
      stop();
    }
  },
);

it('uses a current delete-only snapshot without discovering instance actions', async () => {
  const { actions, load, options, stop } = windowHost();
  const shown = record('7');
  let live = true;
  const detail: DetailPageViewV1 = {
    source: {
      state: { kind: 'ready' },
      view: { tabs: {} },
      refreshing: false,
      refresh: async () => undefined,
    },
    resourceReference: shown.record.reference,
    deleteTarget: () =>
      live
        ? { reference: shown.record.reference, expectedRevision: '7', name: 'a', kind: 'Widget' }
        : undefined,
  };
  try {
    const { result } = renderHook(() => useDetailActionPage(options, detail));
    expect(result.current.readDisplayed()).toMatchObject({
      revision: '7',
      reference: shown.record.reference,
    });
    expect(actions.active()).toEqual([]);
    expect(load.mock.calls.map(([, , key]) => key)).toEqual(['', '']);
    live = false;
    expect(result.current.readDisplayed()).toBeUndefined();
  } finally {
    stop();
  }
});

// macOS hides the document of a window that is only covered. A detail page's own `current` asks for a visible page, so
// what it published has to be taken as it stood.
it('keeps the object of a detail page for the record while its window is covered', async () => {
  const { actions, options, stop } = windowHost();
  const shown = record('1');
  const view: DetailPageViewV1 = {
    source: {
      state: { kind: 'ready' },
      view: { tabs: {} },
      refreshing: false,
      refresh: async () => undefined,
    },
    record: () => shown,
  };
  const cover = async (hidden: boolean) => {
    await act(async () => {
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
      document.dispatchEvent(new Event('visibilitychange'));
    });
  };

  try {
    const { rerender } = await act(async () =>
      renderHook(() => useDetailActionPage(options, view)),
    );
    const held = actions.evidence();
    expect(held?.instance).toMatchObject({ reference: { incarnation: 'original' } });

    await cover(true);
    expect(actions.evidence()).toBe(held);
    expect(actions.active()).toEqual([]);
    // The page is drawn again while it is covered, and publishes nothing.
    await act(async () => {
      rerender();
    });
    expect(actions.evidence()).toBe(held);

    await cover(false);
    expect(actions.evidence()).toEqual(held);
    expect(actions.active().map((item) => item.ref.action)).toContain('restart');
  } finally {
    Reflect.deleteProperty(document, 'hidden');
    stop();
  }
});

it.each([
  ['covered', ['/token'], 'The resource data needed for this action is unavailable.'],
  ['absent', undefined, undefined],
])('judges a field of a row that is %s', async (_name, covered, disabled) => {
  const { actions, options, stop } = windowHost(undefined, {
    ...restart,
    availability: {
      representation: 'raw',
      when: [{ field: ['token'], op: 'absent' }],
      reason: 'It has a token.',
    },
  });
  const listed = record('1');
  // A covered value comes as `null`, with the pointer to it beside the record.
  const shown: HostRecord = {
    ...listed,
    record: { ...listed.record, body: { token: null } },
    covered,
  };
  try {
    const { result } = renderHook(() =>
      useListActionPage({
        ...options,
        getRowKey: (value: typeof row) => value.id,
        view: { record: () => shown, typeTarget: type },
      }),
    );
    await act(async () => {
      result.current.bind?.([row], 'applied', () => true);
    });
    act(() => {
      result.current.onRowFocus?.(row, row.id);
    });
    expect(actions.active().map((item) => item.disabledReason)).toEqual([disabled]);
  } finally {
    stop();
  }
});
