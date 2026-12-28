import type {
  ExtensionEdge,
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  ExtensionAuthority,
  type ExtensionSource,
  type ExtensionSwitches,
} from '../extensions/extensionAuthority';
import type { ExtensionSettings, SwitchWrite } from '../extensions/extensionSettings';
import { NO_FILTER } from './model';
import { createExtensionsStore, type ExtensionsStoreDeps } from './store';

// What the Extensions page holds (EX5b): that it listens to each of the four things it reads only while somebody listens to it, that what it builds follows them, and that a switch's answer is told as the host gave it while the switch shows what is live.

const point = 'owner/tabs';
const definition = { protocol: 'owner/item@1', kind: 'view', fields: { kind: 'string' } } as const;
const tabs = {
  ...definition,
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail tabs',
  contract: { package: '@unit/points', version: '1.2.0', export: 'tabs' },
} as const satisfies ExtensionPoint;
const detail = {
  ...definition,
  id: 'detail',
  label: 'Detail',
  requests: ['kind'],
} as const satisfies ExtensionOffer;
const quiet = {
  ...definition,
  id: 'quiet',
  label: 'Quiet',
  requests: ['kind'],
} as const satisfies ExtensionOffer;

function source(
  id: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
  bindings: readonly ExtensionEdge[],
  name: string,
): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
  return {
    id,
    generation: `g-${id}`,
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
    name,
  };
}

const owner = source('owner', [tabs], [], [], 'Owner');
const peer = source(
  'peer',
  [],
  [detail, quiet],
  [
    { offer: 'detail', target: point },
    { offer: 'quiet', target: point },
  ],
  'Peer',
);

const nothingOff: ExtensionSwitches = { enabled: true, disabled: new Set() };

/** The window's switches as a store the test drives: what is live, and what a write answers. */
function switches(answer: () => Promise<SwitchWrite>) {
  let live = nothingOff;
  const listeners = new Set<() => void>();
  const store: Pick<ExtensionSettings, 'getSnapshot' | 'subscribe' | 'setOfferOff' | 'setEnabled'> =
    {
      getSnapshot: () => live,
      subscribe: (listener) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      setOfferOff: vi.fn(async () => answer()),
      setEnabled: vi.fn(async () => answer()),
    };
  return {
    store,
    set: (next: ExtensionSwitches) => {
      live = next;
      for (const listener of listeners) {
        listener();
      }
    },
    listening: () => listeners.size,
  };
}

/** A subscription that counts itself while it is held: added when it is asked for, taken away when it is let go. */
const counted =
  <Args extends unknown[]>(held: { n: number }, subscribe: (...args: Args) => () => void) =>
  (...args: Args): (() => void) => {
    held.n += 1;
    const stop = subscribe(...args);
    return () => {
      held.n -= 1;
      stop();
    };
  };

const made = async (patch: Partial<ExtensionsStoreDeps> = {}) => {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([owner, peer]);
  const held = switches(async () => ({ applied: true, message: '' }));
  // What the store asks of the authority, its diagnostics and the plugins, counted: all four are held only while somebody listens to the store.
  const live = { catalogue: { n: 0 }, diagnostics: { n: 0 }, plugins: { n: 0 } };
  const [subscribeCatalogue, subscribeDiagnostics] = [
    authority.subscribeCatalogue.bind(authority),
    authority.diagnostics.subscribe.bind(authority.diagnostics),
  ];
  vi.spyOn(authority, 'subscribeCatalogue').mockImplementation(
    counted(live.catalogue, subscribeCatalogue),
  );
  vi.spyOn(authority.diagnostics, 'subscribe').mockImplementation(
    counted(live.diagnostics, subscribeDiagnostics),
  );
  const plugins = {
    getSnapshot: () => [],
    subscribe: counted(live.plugins, () => () => undefined),
  };
  const store = createExtensionsStore({ authority, settings: held.store, plugins, ...patch });
  const holding = () => [live.catalogue.n, live.diagnostics.n, live.plugins.n, held.listening()];
  return { authority, store, held, holding };
};

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => {
  vi.restoreAllMocks();
});

describe('listening', () => {
  it('listens to the authority, its diagnostics, the plugins and the switches while somebody listens, and to each of them no longer when the last listener goes', async () => {
    const { authority, store, holding } = await made();
    const catalogue = vi.spyOn(authority, 'catalogue');
    expect(catalogue).not.toHaveBeenCalled();
    expect(holding()).toEqual([0, 0, 0, 0]);
    const first = store.subscribe(() => undefined);
    const second = store.subscribe(() => undefined);
    expect(holding()).toEqual([1, 1, 1, 1]);
    store.getSnapshot();
    expect(catalogue).toHaveBeenCalledOnce();
    first();
    expect(holding()).toEqual([1, 1, 1, 1]);
    second();
    expect(holding()).toEqual([0, 0, 0, 0]);
    authority.dispose();
  });

  it('tells its listener when a failure, a switch or a choice changes what the page draws, and builds once for each change however often it is read', async () => {
    const { authority, store, held } = await made();
    const told = vi.fn();
    store.subscribe(told);
    const catalogue = vi.spyOn(authority, 'catalogue');
    const first = store.getSnapshot();
    expect(store.getSnapshot()).toBe(first);
    expect(catalogue).toHaveBeenCalledOnce();
    const [binding] = authority.point(point);
    authority.diagnostics.failed(binding, 'render', new Error('boom'));
    await Promise.resolve();
    expect(told).toHaveBeenCalled();
    const second = store.getSnapshot();
    expect(second).not.toBe(first);
    expect(second.view.subjects.filter(({ state }) => state === 'failed')).toHaveLength(1);
    expect(catalogue).toHaveBeenCalledTimes(2);
    // The screen tells the authority what the host's switches say as they change; the catalogue then says `off`, and the store is told of it.
    const off = { enabled: true, disabled: new Set(['peer/quiet']) };
    authority.setSwitches(off);
    held.set(off);
    expect(
      store
        .getSnapshot()
        .view.rows.find((row) => row.kind === 'entry' && row.offer === 'peer/quiet'),
    ).toMatchObject({ state: 'off', on: false });
    authority.dispose();
  });
});

describe('what a person chose', () => {
  it('filters the rows by what is typed and by a state, and says what was chosen', async () => {
    const { authority, store } = await made();
    const typed = { ...NO_FILTER, text: 'quiet' };
    store.setFilter(typed);
    expect(store.getSnapshot().filter).toBe(typed);
    const rows = store.getSnapshot().view.rows;
    expect(rows.filter((row) => row.kind === 'entry').map((row) => row.key)).toEqual([
      `${point}|peer/quiet`,
    ]);
    store.setFilter({ ...typed, clauses: [{ field: 'state', values: ['failed'] }] });
    expect(store.getSnapshot().view.rows).toEqual([]);
    expect(store.getSnapshot().view.active).toBe(true);
    authority.dispose();
  });
});

describe('a switch', () => {
  it('asks the host to turn the extension off by its qualified ID, and tells nothing when the host took it into effect', async () => {
    const { authority, store, held } = await made();
    await store.toggle({ offer: 'peer/quiet', label: 'Quiet', contributorName: 'Peer' }, false);
    expect(held.store.setOfferOff).toHaveBeenCalledWith('peer/quiet', true);
    expect(store.getSnapshot().feedback).toBeUndefined();
    authority.dispose();
  });

  it('tells the host\u2019s own sentence when it saved a change and did not take it into effect, and the switch shows what is live', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, peer]);
    const held = switches(async () => ({
      applied: false,
      message: 'Saved. It takes effect when Omniview restarts.',
    }));
    const store = createExtensionsStore({
      authority,
      settings: held.store,
      plugins: { getSnapshot: () => [], subscribe: () => () => undefined },
    });
    store.subscribe(() => undefined);
    await store.toggle({ offer: 'peer/quiet', label: 'Quiet', contributorName: 'Peer' }, false);
    const snapshot = store.getSnapshot();
    expect(snapshot.feedback).toEqual({
      tone: 'warning',
      title: 'Peer › Quiet is not off yet',
      text: 'Saved. It takes effect when Omniview restarts.',
    });
    expect(
      snapshot.view.rows.find((row) => row.kind === 'entry' && row.offer === 'peer/quiet'),
    ).toMatchObject({ state: 'active', on: true });
    store.dismiss();
    expect(store.getSnapshot().feedback).toBeUndefined();
    authority.dispose();
  });

  it('tells a refusal of the host in its own class of words, never the text of a thrown value', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, peer]);
    const held = switches(async () => {
      throw new Error('secret thrown text');
    });
    const store = createExtensionsStore({
      authority,
      settings: held.store,
      plugins: { getSnapshot: () => [], subscribe: () => () => undefined },
    });
    await store.setEnabled(false);
    const { feedback } = store.getSnapshot();
    expect(feedback).toMatchObject({ tone: 'error', title: "Couldn't change Extensions" });
    expect(feedback?.text).not.toContain('secret thrown text');
    authority.dispose();
  });

  it('is no switch in a window that keeps none: the rows say why, and nothing is written', async () => {
    const { authority, store } = await made({ settings: null });
    const snapshot = store.getSnapshot();
    expect(snapshot.switchable).toBe(false);
    expect(
      snapshot.view.rows
        .filter((row) => row.kind === 'entry')
        .every((row) => row.locked === 'This window does not keep the switches.'),
    ).toBe(true);
    await store.toggle({ offer: 'peer/quiet', label: 'Quiet', contributorName: 'Peer' }, false);
    expect(store.getSnapshot().feedback).toBeUndefined();
    authority.dispose();
  });
});

describe('what the host says of itself', () => {
  it('says that the host started with every extension off, and that the switch for them all is off', async () => {
    const { authority, store, held } = await made();
    authority.setStartupOverride(true);
    held.set({ enabled: false, disabled: new Set() });
    const snapshot = store.getSnapshot();
    expect([snapshot.startupOff, snapshot.enabled]).toEqual([true, false]);
    authority.dispose();
  });
});
