import { PLACEMENTS, PLACEMENTS_BY_KIND } from '@omniviewdev/runtime/internal/extensions-v2';
import { act, cleanup, render, screen } from '@testing-library/react';
import { StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ChromeLayoutStore } from '../../../page/columnLayout';
import type { ChromeBindings } from '../../../shell/chrome/types';
import { makeNotices } from '../../../shell/core/notices/testing';
import { staticTabs } from '../../../shell/testing';
import type { PluginSource } from '../../loader/pluginSource';
import { ExtensionAuthority, type ExtensionSource } from '../extensions/extensionAuthority';
import type { ExtensionMenuNavigation } from '../extensions/extensionMenuNavigation';
import type { ChromeStart } from './chrome';
import { createHostItems, type HostItemStore } from '../../../shell/chrome/hostItems';
import type { ItemPlacement } from '../../../shell/chrome/itemFace';
import { useChromeBindings, type ChromeSources } from './useChromeBindings';

// The gate that reads the code that draws the bars: when it reads it, how often, and what it holds while it waits. The chunk is a stand-in here (what it makes is `chrome.test.tsx`'s, over the real one).

const started = vi.hoisted(() => vi.fn<(sources: ChromeStart) => void>());
const stopped = vi.hoisted(() => vi.fn());
// What the chunk makes is a stand-in with one member the gate hands on: the gate does not look into it.
const BARS = vi.hoisted(() => ({
  statusBar: { Items: () => null },
  topBar: { Items: () => null },
}));
const CHUNK = vi.hoisted(() => ({
  startChrome: (sources: ChromeStart) => {
    started(sources);
    return { bindings: BARS, stop: stopped };
  },
}));
vi.mock('./chrome', () => CHUNK);

// ── a fake animation frame ────────────────────────────────────────────────────

const frames = new Map<number, FrameRequestCallback>();
let nextFrame = 1;
const frame = () => {
  const due = [...frames.values()];
  frames.clear();
  for (const callback of due) {
    callback(performance.now());
  }
};

/** The window paints: two animation frames. The chunk, once asked for, arrives in turns of the event loop. */
async function paint(): Promise<void> {
  await act(async () => {
    frame();
    frame();
    await vi.advanceTimersByTimeAsync(0);
  });
}

const arrived = async (): Promise<void> => {
  await act(async () => {
    for (let i = 0; i < 20; i++) {
      await Promise.resolve();
      await vi.advanceTimersByTimeAsync(0);
    }
  });
};

/** The point of every bar the catalogue has: the gate follows each of them and nothing else. */
const POINTS = PLACEMENTS_BY_KIND.item.map(
  (placement) => `host/${PLACEMENTS[placement].hostPoint.id}`,
);

/** A contributor that offers one item at a bar: only its manifest, which is all the gate's question reads. */
function contributor(plugin: string, placement: ItemPlacement = 'status-bar'): ExtensionSource {
  const { hostPoint } = PLACEMENTS[placement];
  const offers = [
    { id: 'item', label: 'item', kind: 'item', protocol: hostPoint.protocol, requests: [] },
  ];
  const bindings = [{ offer: 'item', target: `host/${hostPoint.id}` }];
  return {
    id: plugin,
    generation: 'one',
    ordinaryReady: false,
    manifest: JSON.stringify({ schemaVersion: 2, id: plugin, points: [], offers, bindings }),
  };
}

const layouts: { readonly chrome: ChromeLayoutStore } = {
  chrome: {
    subscribe: () => () => undefined,
    snapshot: () => ({ statusBar: [], topBar: [], writable: true }),
    waiting: () => false,
    unreadable: () => false,
    writer: () => () => undefined,
  },
};
/** The window's plugins: none is installed. The gate hands them on and does not look into them. */
const plugins: PluginSource = { subscribe: () => () => undefined, getSnapshot: () => [] };
/** A navigation of the window that opens nothing. */
const navigationOf = (): ExtensionMenuNavigation => ({
  canOpenSidebar: () => false,
  openSidebar: () => false,
  canOpenOwnView: () => false,
  openOwnView: () => false,
  canOpenDetail: () => false,
  openDetail: () => false,
  onDetailReady: () => undefined,
  openPage: () => false,
  openOwnPage: () => undefined,
  viewsAt: () => () => undefined,
});

type Given = Partial<ChromeSources> & { readonly authority: ExtensionAuthority | null };
const tabs = staticTabs([{ title: 'Widgets', icon: 'box', path: ['Acme', 'Widgets'] }]);
const notices = makeNotices();

/** A window that has the bars of `use`: the hook of this file's import, or one imported again (see the last test of the file). */
const probeOf = (use: typeof useChromeBindings) =>
  function Probe(given: Given) {
    const bindings: ChromeBindings | undefined = use({
      layouts,
      hostItems: createStore(),
      tabs,
      notices: notices.store,
      plugins,
      navigation: null,
      ...given,
    });
    return <p data-testid="seat">{bindings === undefined ? 'none' : 'seated'}</p>;
  };

const Probe = probeOf(useChromeBindings);

/** Counts what a gate follows and has not let go of: the point of the bar and the host's items. */
function following(authority: ExtensionAuthority, items: HostItemStore): Set<symbol> {
  const live = new Set<symbol>();
  const follow =
    <A extends unknown[]>(name: string, make: (...args: A) => () => void) =>
    (...args: A): (() => void) => {
      const stop = make(...args);
      const token = Symbol(name);
      live.add(token);
      return () => {
        live.delete(token);
        stop();
      };
    };

  const subscribePoint = authority.subscribePoint.bind(authority);
  const subscribe = items.subscribe.bind(items);
  vi.spyOn(authority, 'subscribePoint').mockImplementation(follow('point', subscribePoint));
  vi.spyOn(items, 'subscribe').mockImplementation(follow('items', subscribe));
  return live;
}

// One store of the host's items for the whole file, as the window has one: a probe draws again with the same store.
let store: HostItemStore;
const createStore = (): HostItemStore => store;
const seat = () => screen.getByTestId('seat').textContent;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  frames.clear();
  started.mockClear();
  stopped.mockClear();
  store = createHostItems();
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    const id = nextFrame++;
    frames.set(id, callback);
    return id;
  });
  vi.stubGlobal('cancelAnimationFrame', (id: number) => {
    frames.delete(id);
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('the gate of the bars', () => {
  it('reads nothing before the window has painted, even for an offer that is already at the point', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([contributor('alpha')]);
    render(<Probe authority={authority} />);
    await arrived();

    expect(started).not.toHaveBeenCalled();
    expect(seat()).toBe('none');
  });

  it('reads the code once the window has painted and a bar has an offer at its point, once, and gives its bars to the shell until the window goes', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([contributor('alpha')]);
    const { unmount } = render(<Probe authority={authority} />);
    await paint();
    await arrived();

    expect(started).toHaveBeenCalledOnce();
    expect(started).toHaveBeenCalledWith(
      expect.objectContaining({ authority, layouts, hostItems: store }),
    );
    const [{ now }] = started.mock.calls[0];
    expect(now().tabs).toBe(tabs);
    expect(now().plugins).toBe(plugins);
    expect(seat()).toBe('seated');
    expect(stopped).not.toHaveBeenCalled();
    unmount();
    expect(stopped).toHaveBeenCalledOnce();
  });

  it("reads nothing for bars that have nothing at their points, and holds no frame and no timer after the paint: it follows the point of each bar and the host's items, and nothing else", async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([]);
    const follow = vi.spyOn(authority, 'subscribePoint');
    render(<Probe authority={authority} />);
    await paint();
    await arrived();

    expect(started).not.toHaveBeenCalled();
    expect(seat()).toBe('none');
    expect(frames.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(follow.mock.calls.map(([point]) => point)).toEqual(POINTS);
  });

  it.each(PLACEMENTS_BY_KIND.item)(
    'reads the code, once, for an offer at the %s only: either bar has the window read it',
    async (placement) => {
      const authority = new ExtensionAuthority();
      await authority.replaceSources([contributor('alpha', placement)]);
      render(<Probe authority={authority} />);
      await paint();
      await arrived();

      expect(started).toHaveBeenCalledOnce();
      expect(seat()).toBe('seated');
    },
  );

  it('reads the code once for offers at every bar', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources(
      PLACEMENTS_BY_KIND.item.map((placement, at) => contributor(`plugin${String(at)}`, placement)),
    );
    render(<Probe authority={authority} />);
    await paint();
    await arrived();

    expect(started).toHaveBeenCalledOnce();
  });

  it('reads the code when an offer comes to a point that had none, once whatever comes after, and follows nothing from the moment it asked', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([]);
    const followed = following(authority, store);
    render(<Probe authority={authority} />);
    await paint();
    expect(followed.size).toBe(POINTS.length + 1);
    expect(started).not.toHaveBeenCalled();

    await act(async () => {
      await authority.replaceSources([contributor('alpha')]);
    });
    await arrived();
    expect(started).toHaveBeenCalledOnce();
    expect(followed.size).toBe(0);

    act(() => {
      store.set({ id: 'host/mark', point: 'status-bar', label: 'mark', face: { text: 'Mark' } });
    });
    await arrived();
    expect(started).toHaveBeenCalledOnce();
  });

  it('reads the code when the host says an item of its own at a bar that had nothing', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([]);
    render(<Probe authority={authority} />);
    await paint();
    await arrived();
    expect(started).not.toHaveBeenCalled();

    act(() => {
      store.set({ id: 'host/mark', point: 'status-bar', label: 'mark', face: { text: 'Mark' } });
    });
    await arrived();
    expect(started).toHaveBeenCalledOnce();
    expect(seat()).toBe('seated');
  });

  it('makes no bars in a window that has no extension authority, no layout store or no host items', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([contributor('alpha')]);
    for (const lacking of [
      { authority: null },
      { authority, layouts: undefined },
      { authority, hostItems: undefined },
    ] as const) {
      const view = render(<Probe {...lacking} />);
      await paint();
      await arrived();
      expect(started).not.toHaveBeenCalled();
      expect(seat()).toBe('none');
      view.unmount();
    }
  });

  it('is started once in the strict mode of React, and the controller of the effect that was let go of is never made', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([contributor('alpha')]);
    const { unmount } = render(
      <StrictMode>
        <Probe authority={authority} />
      </StrictMode>,
    );
    await paint();
    await arrived();

    expect(started).toHaveBeenCalledOnce();
    expect(seat()).toBe('seated');
    unmount();
    expect(stopped).toHaveBeenCalledOnce();
  });

  it('hands a command or a press the navigation of the moment it asks, tells the bars only when it is another, and is not made again when it changes', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([contributor('alpha')]);
    const first = navigationOf();
    const second = navigationOf();
    const view = render(<Probe authority={authority} navigation={first} />);
    await paint();
    await arrived();
    const [{ now, navigated }] = started.mock.calls[0];
    expect(now().navigation).toBe(first);
    const told = vi.fn();
    const stop = navigated(told);
    view.rerender(<Probe authority={authority} navigation={first} />);
    expect(told).not.toHaveBeenCalled(); // The window drew again and its navigation is the one it was.

    view.rerender(<Probe authority={authority} navigation={second} />);
    expect(now().navigation).toBe(second);
    expect(told).toHaveBeenCalledOnce();
    expect(started).toHaveBeenCalledOnce();
    expect(stopped).not.toHaveBeenCalled();

    stop();
    view.rerender(<Probe authority={authority} navigation={first} />);
    expect(told).toHaveBeenCalledOnce();
  });
});

// The chunk is a module of its own, and one that cannot be read is an `import()` that fails: said once, and asked for again when what the gate follows next changes (never at once, never by a timer). The window's tests of another part of the shell make the same chunk fail the same
// way (`panel/terminal/profiles.test.ts`): the module that reads it is imported again after it is made to fail, because a static import is bound to this file's own stand-in for it. This describe is the file's last, because it ends by taking the stand-in away.
describe('the gate of the bars when the code that draws them cannot be read', () => {
  const SAID = '[placements] the code that draws the bars could not be read';

  /** The chunk fails the first time it is read and is the stand-in the next, and a window over a copy of the gate that was imported after that. The console is the test's: what it says is asserted. */
  async function lost() {
    let reads = 0;
    vi.resetModules();
    vi.doMock('./chrome', () => {
      if (reads++ === 0) {
        throw new Error('chunk lost');
      }

      return CHUNK;
    });
    const said = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { useChromeBindings: fresh } = await import('./useChromeBindings');
    return { Lost: probeOf(fresh), said };
  }

  afterEach(() => {
    vi.doUnmock('./chrome');
    vi.resetModules();
    vi.restoreAllMocks();
  });

  it('says once that it could not, draws no bar, follows what could give a bar an item again and asks nothing at once, and reads it again when that changes', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([contributor('alpha')]);
    const followed = following(authority, store);
    const { Lost, said } = await lost();
    render(<Lost authority={authority} />);
    await paint();
    await arrived();

    // What the read failed with is handed on: an error of the test runner's own realm is not an `Error` of this file's, so it is known by its message.
    expect(said).toHaveBeenCalledExactlyOnceWith(
      SAID,
      expect.objectContaining({ message: expect.any(String) }),
    );
    expect(started).not.toHaveBeenCalled();
    expect(seat()).toBe('none');
    expect(followed.size).toBe(POINTS.length + 1);
    expect(frames.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);

    act(() => {
      store.set({ id: 'host/mark', point: 'status-bar', label: 'mark', face: { text: 'Mark' } });
    });
    await arrived();
    expect(started).toHaveBeenCalledOnce();
    expect(seat()).toBe('seated');
    expect(followed.size).toBe(0);
    expect(said).toHaveBeenCalledOnce();
  });

  it('says nothing and follows nothing for a window that went before the read failed', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([contributor('alpha')]);
    const followed = following(authority, store);
    const { Lost, said } = await lost();
    const { unmount } = render(<Lost authority={authority} />);
    // The window paints and asks for the code, and goes before a turn of the event loop could bring the answer.
    act(() => {
      frame();
      frame();
    });
    unmount();
    await arrived();

    expect(said).not.toHaveBeenCalled();
    expect(followed.size).toBe(0);
    expect(started).not.toHaveBeenCalled();
  });
});
