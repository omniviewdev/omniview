import {
  HOST_GENERATION,
  HOST_OWNER,
  type ExtensionEdge,
  type ExtensionManifest,
  type ExtensionOffer,
  type ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  createColumnLayouts,
  type ColumnLayouts,
  type DetailLayoutStore,
} from '../../../page/columnLayout';
import { createHostDocument } from '../../../shell/settings/hostDocument';
import { LAYOUT_DOCUMENT } from '../../../shell/settings/layoutReset';
import type { DetailScope } from './detailScope';
import { useDetailPoints, type DetailPoint } from './detailPlacements';
import { ExtensionAuthority, type ExtensionSource } from '../extensions/extensionAuthority';
import { memoryLayoutHost } from '../layout/testing';

// The person's order and hiding of a page's tabs, from the window's layout store to the tabs other plugins contribute: what the store holds for the page's scope is what the strip lists, with no reload, and a slot that goes lets go of the store.

const SCOPE = 'type:owner/item';
const locator = { package: '@unit/points', version: '1.2.0', export: 'tabs' };
const definition = { protocol: 'owner/item@1', kind: 'view', fields: { kind: 'string' } } as const;
const tabs: ExtensionPoint = {
  ...definition,
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail tabs',
  contract: locator,
};
const owner: ExtensionSource = {
  id: 'owner',
  generation: 'owner-life',
  ordinaryReady: true,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'owner',
    points: [tabs],
    offers: [],
    bindings: [],
  } satisfies ExtensionManifest),
};

function contributor(id: string, names: readonly string[]): ExtensionSource {
  const offers = names.map((name): ExtensionOffer => ({
    ...definition,
    id: name,
    label: name,
    requests: ['kind'],
  }));
  const bindings = names.map((name): ExtensionEdge => ({ offer: name, target: 'owner/tabs' }));
  return {
    id,
    generation: `${id}-life`,
    ordinaryReady: false,
    name: id,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id,
      points: [],
      offers,
      bindings,
    } satisfies ExtensionManifest),
  };
}

// A detail tab shows 4 in all and 3 of one contributor: the fourth offer of `aaa` has no room until one of the first three is hidden.
const crowd = [contributor('aaa', ['x0', 'x1', 'x2', 'x3']), contributor('bbb', ['y0'])];
type Requests = Parameters<typeof useDetailPoints>[1];
const requests: Requests = [
  { point: 'owner/tabs', surface: 'detail-tab', context: { kind: 'item' } },
];

type Subject = {
  readonly authority: ExtensionAuthority;
  readonly layouts: ColumnLayouts;
  readonly store: DetailLayoutStore;
  readonly scope: DetailScope;
  readonly open: () => number;
};

async function subject(initial?: unknown): Promise<Subject> {
  const host = memoryLayoutHost(initial);
  const layouts = createColumnLayouts({
    backend: createHostDocument(host.client(), LAYOUT_DOCUMENT),
    lifecycle: { onHide: () => () => undefined },
  });
  layouts.activate();
  await vi.advanceTimersByTimeAsync(0);
  const authority = new ExtensionAuthority();
  await authority.replaceSources([owner, ...crowd]);
  const real = layouts.detailsOf('owner');
  let open = 0;
  // The store the page is given, which counts what is subscribed to it.
  const store: DetailLayoutStore = {
    ...real,
    subscribe: (listener) => {
      open++;
      const stop = real.subscribe(listener);
      return () => {
        open--;
        stop();
      };
    },
  };
  const scope: DetailScope = {
    authority,
    generation: owner.generation,
    owner: 'owner',
    connection: 'west',
    extensionScopeKey: 'first',
    subject: 'owner',
    route: { page: 'item', params: {} },
    identity: { name: 'name' },
    layout: { store, scope: SCOPE },
    visit: {},
    current: () => true,
    watch: () => () => undefined,
  };
  return { authority, layouts, store: real, scope, open: () => open };
}

const ids = (displayed: readonly DetailPoint[]): string[] =>
  displayed[0]?.bindings.map((binding) => binding.offer) ?? [];
const arranged = (
  store: DetailLayoutStore,
  order: readonly string[],
  hidden: readonly string[] = [],
): void => {
  act(() => {
    store.writer(SCOPE)({
      tabs: [...new Set([...order, ...hidden])].map((id) => ({
        id,
        ...(hidden.includes(id) ? { hidden: true } : {}),
      })),
      sections: [],
      panels: [],
    });
  });
};

let live: Subject | undefined;
beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  live?.authority.dispose();
  live?.layouts.dispose();
  live = undefined;
  vi.useRealTimers();
});

describe('the tabs a person arranged', () => {
  it("orders and hides the tabs at the host's point under the page's own list, counted by a cap of their own", async () => {
    live = await subject();
    const protocol = 'host/resource-tab@1';
    const atHost = ['hhh', 'iii'].map((id): ExtensionSource => ({
      id,
      generation: `${id}-life`,
      ordinaryReady: false,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id,
        points: [],
        offers: ['z0', 'z1', 'z2', 'z3'].map((name): ExtensionOffer => ({
          id: name,
          label: name,
          kind: 'view',
          protocol,
          requests: [],
        })),
        bindings: ['z0', 'z1', 'z2', 'z3'].map((name): ExtensionEdge => ({
          offer: name,
          target: 'host/resource-tab',
        })),
      } satisfies ExtensionManifest),
    }));
    await live.authority.replaceSources([owner, ...crowd, ...atHost]);
    const host: DetailScope = { ...live.scope, owner: HOST_OWNER, generation: HOST_GENERATION };
    const hosted: Requests = [
      {
        point: 'host/resource-tab',
        surface: 'resource-tab',
        context: { plugin: 'owner', connection: 'west' },
      },
    ];
    const owned = renderHook(() => useDetailPoints(live!.scope, requests));
    const { result } = renderHook(() => useDetailPoints(host, hosted));
    expect(ids(result.current.displayed)).toEqual(['hhh/z0', 'hhh/z1', 'hhh/z2', 'iii/z0']);
    arranged(live.store, ['iii/z0'], ['hhh/z0']);
    expect(ids(result.current.displayed)).toEqual(['iii/z0', 'hhh/z1', 'hhh/z2', 'hhh/z3']);
    // The owner's point keeps its own four: neither takes a place of the other's.
    expect(ids(owned.result.current.displayed)).toEqual(['aaa/x0', 'aaa/x1', 'aaa/x2', 'bbb/y0']);
  });

  it("lists the contributed tabs in the order the store holds, and in the host's order when it holds none", async () => {
    live = await subject();
    const { result } = renderHook(() => useDetailPoints(live!.scope, requests));
    expect(ids(result.current.displayed)).toEqual(['aaa/x0', 'aaa/x1', 'aaa/x2', 'bbb/y0']);
    arranged(live.store, ['bbb/y0', 'aaa/x2']);
    expect(ids(result.current.displayed)).toEqual(['bbb/y0', 'aaa/x2', 'aaa/x0', 'aaa/x1']);
  });

  it('follows an order that was stored before the page was opened', async () => {
    const stored = {
      version: 1,
      revision: 1,
      lists: {},
      details: { [`owner/${SCOPE}`]: { tabs: [{ id: 'bbb/y0' }, { id: 'aaa/x1' }] } },
      chrome: {},
    };
    live = await subject(stored);
    const { result } = renderHook(() => useDetailPoints(live!.scope, requests));
    expect(ids(result.current.displayed)).toEqual(['bbb/y0', 'aaa/x1', 'aaa/x0', 'aaa/x2']);
  });

  it('frees the cap slot of a hidden tab, and takes it back when the tab is shown again, with no reload', async () => {
    live = await subject();
    const { result } = renderHook(() => useDetailPoints(live!.scope, requests));
    const first = result.current.displayed[0].bindings.find(
      (binding) => binding.offer === 'aaa/x0',
    );
    arranged(live.store, [], ['aaa/x0']);
    expect(ids(result.current.displayed)).toEqual(['aaa/x1', 'aaa/x2', 'aaa/x3', 'bbb/y0']);
    arranged(live.store, []);
    expect(ids(result.current.displayed)).toEqual(['aaa/x0', 'aaa/x1', 'aaa/x2', 'bbb/y0']);
    expect(result.current.displayed[0].bindings.find((binding) => binding.offer === 'aaa/x0')).toBe(
      first,
    );
  });

  it('is one subscription for the slot whatever the tabs, and none once the slot is gone', async () => {
    live = await subject();
    const { rerender, unmount } = renderHook(({ wanted }) => useDetailPoints(live!.scope, wanted), {
      initialProps: { wanted: requests },
    });
    expect(live.open()).toBe(1);
    rerender({ wanted: [] });
    expect(live.open()).toBe(0);
    rerender({ wanted: requests });
    expect(live.open()).toBe(1);
    unmount();
    expect(live.open()).toBe(0);
  });

  it('does not tell the strip of a change that leaves the order and hiding of its tabs as they were', async () => {
    live = await subject();
    renderHook(() => useDetailPoints(live!.scope, requests));
    const told = vi.fn();
    live.authority.subscribePoint('owner/tabs', told);
    arranged(live.store, ['bbb/y0']);
    expect(told).toHaveBeenCalledTimes(1);
    arranged(live.store, ['bbb/y0']);
    act(() => {
      live!.store.writer(SCOPE)({
        tabs: [{ id: 'bbb/y0' }],
        sections: [{ id: 'info' }],
        panels: [],
      });
      live!.store.writer('type:owner/other')({
        tabs: [{ id: 'aaa/x3' }],
        sections: [],
        panels: [],
      });
    });
    expect(told).toHaveBeenCalledTimes(1);
  });

  it('names no place for any surface but the strip', async () => {
    live = await subject();
    const menu: Requests = [
      { point: 'owner/tabs', surface: 'context-menu', context: { kind: 'item' } },
    ];
    const spy = vi.spyOn(live.authority, 'setArrangement');
    renderHook(() => useDetailPoints(live!.scope, menu));
    expect(spy).not.toHaveBeenCalled();
  });
});
