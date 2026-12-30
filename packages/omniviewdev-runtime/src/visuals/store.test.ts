import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { describedVisualKey, resourceVisualKey, typeVisualKey } from './keys';
import { VisualStore, type VisualHost } from './store';
import type { VisualDelta, VisualSnapshot, VisualStyle } from './types';

const style = (id: number, extra: Partial<VisualStyle> = {}): VisualStyle => ({ id, ...extra });

/** A host the test answers by hand: its snapshot, its watch answers, its topic and its reconnects. */
function fakeHost(snapshot: VisualSnapshot = { epoch: 'e1', types: {} }) {
  let receive: ((delta: VisualDelta) => void) | undefined;
  let reconnect: (() => void) | undefined;
  const frames: Array<() => void> = [];
  const host = {
    types: vi.fn(async () => snapshot),
    watch: vi.fn(async (_keys: readonly string[]): Promise<unknown> => ({ bindings: [] })),
    unwatch: vi.fn(async (_keys: readonly string[]) => undefined),
    listen: vi.fn((handler: (delta: VisualDelta) => void) => {
      receive = handler;
      return () => undefined;
    }),
    onReconnect: vi.fn((listener: () => void) => {
      reconnect = listener;
      return () => undefined;
    }),
    frame: (flush: () => void) => {
      frames.push(flush);
    },
  } satisfies VisualHost;
  return {
    host,
    tell: (delta: VisualDelta) => receive?.(delta),
    reconnect: () => reconnect?.(),
    setSnapshot: (next: VisualSnapshot) => {
      snapshot = next;
    },
    /** Runs the frame the store asked for, as the browser would before its next paint. */
    paint: () => {
      for (const flush of frames.splice(0)) {
        flush();
      }
    },
    frames,
  };
}

/** Lets the host's answers (already resolved promises) reach the store. */
const settle = async () => {
  for (let tick = 0; tick < 8; tick++) {
    await Promise.resolve();
  }
};

describe('the visual store', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("keeps a record's visuals and its parts', one object per style id, and a record without visuals clears what an earlier one set", () => {
    const { host } = fakeHost();
    const store = new VisualStore(host);
    const pod = resourceVisualKey('pod-a');
    const app = resourceVisualKey('pod-a', ['container', 'app']);
    const sidecar = resourceVisualKey('pod-a', ['container', 'sidecar']);
    store.admit('pod-a', {
      self: style(1, { icon: 'layers' }),
      parts: {
        'container/app': style(2, { src: '/_visuals/a.png' }),
        'container/sidecar': style(1, { icon: 'layers' }),
      },
    });
    expect(store.get(pod)).toEqual({ id: 1, icon: 'layers' });
    expect(store.get(sidecar)).toBe(store.get(pod));
    expect(Object.isFrozen(store.get(pod))).toBe(true);
    expect(store.get(app)?.src).toBe('/_visuals/a.png');

    store.admit('pod-a', { parts: { 'container/app': style(2) } });
    expect(store.get(pod)).toBeUndefined();
    expect(store.get(app)?.id).toBe(2);
    expect(store.get(sidecar)).toBeUndefined();

    store.admit('pod-a', undefined);
    expect(store.get(app)).toBeUndefined();
  });

  it('tells only the readers of a changed key, once per frame, and nothing for a value that did not change', () => {
    const { host, paint, frames } = fakeHost();
    const store = new VisualStore(host);
    const pod = resourceVisualKey('pod-a');
    const read = vi.fn();
    const other = vi.fn();
    store.subscribe(pod, read);
    store.subscribe(resourceVisualKey('pod-b'), other);

    store.admit('pod-a', { self: style(1) });
    store.admit('pod-a', { self: style(2) });
    store.admit('pod-c', { self: style(3) });
    expect(read).not.toHaveBeenCalled();
    expect(frames).toHaveLength(1);
    paint();
    expect(read).toHaveBeenCalledTimes(1);
    expect(other).not.toHaveBeenCalled();

    store.admit('pod-a', { self: style(2) });
    expect(frames).toHaveLength(0);
  });

  it('stops telling a reader that unsubscribed, even with a change already waiting for the frame', () => {
    const { host, paint } = fakeHost();
    const store = new VisualStore(host);
    const read = vi.fn();
    const stop = store.subscribe(resourceVisualKey('pod-a'), read);
    store.admit('pod-a', { self: style(1) });
    stop();
    paint();
    expect(read).not.toHaveBeenCalled();
  });

  // The ids of styles start again with each start of the host, which a window can outlive.
  it('takes another style of the same id for another where only its letters differ', async () => {
    const fake = fakeHost({
      epoch: 'e1',
      types: { 'conn:k/dev': style(1, { tone: 'teal', letters: 'DE' }) },
    });
    const store = new VisualStore(fake.host);
    store.subscribe('conn:k/dev', vi.fn());
    await settle();
    expect(store.get('conn:k/dev')?.letters).toBe('DE');
    fake.tell({ epoch: 'e1', set: [['conn:k/dev', style(1, { tone: 'teal', letters: 'PR' })]] });
    expect(store.get('conn:k/dev')?.letters).toBe('PR');
  });

  it("hears the topic before it asks for the defaults, replaces them on each snapshot, and follows the topic's changes", async () => {
    const fake = fakeHost({
      epoch: 'e1',
      types: {
        'type:k/pods': style(10, { icon: 'box' }),
        'conn:k/dev': style(11, { tone: 'teal' }),
      },
    });
    const store = new VisualStore(fake.host);
    store.subscribe('type:k/pods', vi.fn());
    store.watch('res:x');
    expect(fake.host.listen.mock.invocationCallOrder[0]).toBeLessThan(
      fake.host.types.mock.invocationCallOrder[0],
    );
    await settle();
    expect(store.get('type:k/pods')?.icon).toBe('box');
    expect(store.get('conn:k/dev')?.tone).toBe('teal');

    fake.tell({
      epoch: 'e1',
      set: [
        ['type:k/pods', style(12, { icon: 'layers' })],
        ['res:x', style(13)],
      ],
      clear: ['conn:k/dev'],
    });
    expect(store.get('type:k/pods')?.icon).toBe('layers');
    expect(store.get('res:x')?.id).toBe(13);
    expect(store.get('conn:k/dev')).toBeUndefined();

    fake.setSnapshot({ epoch: 'e1', types: { 'folder:k/prod': style(14) } });
    // After a reconnect the watches are sent again, and the host answers what it holds now.
    fake.host.watch.mockResolvedValue({ bindings: [['res:x', style(13)]] });
    fake.reconnect();
    await settle();
    expect(store.get('type:k/pods')).toBeUndefined();
    expect(store.get('folder:k/prod')?.id).toBe(14);
    expect(store.get('res:x')?.id).toBe(13);
  });

  it('interns equivalent type advice but replaces changed or removed hints even when the style id is reused', async () => {
    const key = typeVisualKey('alpha', 'item');
    const target = { provider: 'alpha', type: 'item' };
    const graph = { types: [{ target, tier: 0, fold: { atLeast: 3 } }] };
    const fake = fakeHost({ epoch: 'e1', types: { [key]: style(9, { icon: 'box', graph }) } });
    const store = new VisualStore(fake.host);
    const read = vi.fn();
    store.subscribe(key, read);
    await settle();
    fake.paint();
    const original = store.get(key);
    expect(original?.graph).toEqual(graph);
    expect(Object.isFrozen(original?.graph?.types?.[0]?.target)).toBe(true);

    const same = { types: [{ fold: { atLeast: 3 }, tier: 0, target }] };
    fake.tell({ epoch: 'e1', set: [[key, style(9, { icon: 'box', graph: same })]] });
    expect(store.get(key)).toBe(original);
    expect(fake.frames).toHaveLength(0);

    const changed = { types: [{ target, tier: 4 }] };
    fake.tell({ epoch: 'e1', set: [[key, style(9, { icon: 'box', graph: changed })]] });
    expect(store.get(key)?.graph).toStrictEqual(changed);
    expect(original?.graph).toStrictEqual(graph);
    fake.paint();
    expect(read).toHaveBeenCalledTimes(2);

    fake.tell({ epoch: 'e1', set: [[key, style(9, { icon: 'box' })]] });
    expect(store.get(key)).toEqual({ id: 9, icon: 'box' });
    fake.tell({ epoch: 'e1', set: [[key, style(9, { graph })]] });
    fake.tell({ epoch: 'e1', clear: [key] });
    expect(store.get(key)).toBeUndefined();
  });

  it('drops malformed or misplaced hints without losing glyphs or leaking advice through shared ids', async () => {
    const key = typeVisualKey('alpha', 'item');
    const graph = { types: [{ target: { provider: 'alpha', type: 'item' }, tier: 1 }] };
    const visual = style(3, { graph, icon: 'box' });
    const fake = fakeHost({ epoch: 'e1', types: { [key]: visual, 'conn:alpha/dev': visual } });
    const store = new VisualStore(fake.host);
    store.subscribe(key, vi.fn());
    await settle();
    store.admit('row', { self: visual });
    expect(store.get(key)?.graph).toStrictEqual(graph);
    expect(store.get('conn:alpha/dev')).toStrictEqual({ id: 3, icon: 'box' });
    expect(store.get(resourceVisualKey('row'))).toStrictEqual({ id: 3, icon: 'box' });

    const invalid = { types: [{ target: { provider: 'alpha', type: 'item' }, tier: 99 }] };
    fake.tell({ epoch: 'e1', set: [[key, style(3, { icon: 'box', graph: invalid })]] });
    expect(store.get(key)).toStrictEqual({ id: 3, icon: 'box' });
  });

  it('keeps newer sets and clears while accepting untouched defaults from an in-flight snapshot', async () => {
    const key = typeVisualKey('alpha', 'item');
    const removed = typeVisualKey('alpha', 'disabled');
    const previous = style(1, {
      graph: { types: [{ target: { provider: 'alpha', type: '*' }, tier: 1 }] },
    });
    const current = style(2, {
      graph: { types: [{ target: { provider: 'alpha', type: '*' }, tier: 4 }] },
    });
    const fake = fakeHost({
      epoch: 'e1',
      types: { [key]: previous, [removed]: previous, 'conn:alpha/dev': style(3) },
    });
    const store = new VisualStore(fake.host);
    store.subscribe(key, vi.fn());
    fake.tell({ epoch: 'e1', set: [[key, current]], clear: [removed] });
    await settle();
    expect(store.get(key)).toStrictEqual(current);
    expect(store.get(removed)).toBeUndefined();
    expect(store.get('conn:alpha/dev')?.id).toBe(3);

    fake.setSnapshot({ epoch: 'e1', types: {} });
    fake.reconnect();
    await settle();
    expect(store.get(key)).toBeUndefined();
  });

  it('does not restore a stale graph when the first delta is from a restarted host', async () => {
    const key = typeVisualKey('alpha', 'item');
    const old = style(1, {
      graph: { types: [{ target: { provider: 'alpha', type: '*' }, tier: 1 }] },
    });
    const fake = fakeHost({ epoch: 'e1', types: { [key]: old } });
    const store = new VisualStore(fake.host);
    store.subscribe(key, vi.fn());
    fake.setSnapshot({ epoch: 'e2', types: { [key]: style(1, { icon: 'box' }) } });
    fake.tell({ epoch: 'e2', clear: [key] });
    await settle();
    expect(store.get(key)).toStrictEqual({ id: 1, icon: 'box' });
  });

  it("drops what the host told of an old epoch and reads the defaults again, but sets again what the window's records said", async () => {
    const fake = fakeHost({ epoch: 'e1', types: {} });
    const store = new VisualStore(fake.host);
    store.admit('pod-a', { self: style(1, { icon: 'layers' }) });
    store.watch('res:b');
    store.watch('res:c');
    fake.tell({
      epoch: 'e1',
      set: [
        ['res:b', style(2)],
        ['res:unheld', style(3)],
      ],
    });
    expect(store.get(resourceVisualKey('pod-a'))?.icon).toBe('layers');
    expect(store.get('res:b')?.id).toBe(2);
    // A key nothing holds is not kept.
    expect(store.get('res:unheld')).toBeUndefined();
    await settle();

    const read = vi.fn();
    store.subscribe(resourceVisualKey('pod-a'), read);
    fake.setSnapshot({ epoch: 'e2', types: { 'type:k/pods': style(1, { icon: 'box' }) } });
    fake.tell({ epoch: 'e2', set: [['res:c', style(1, { icon: 'box' })]] });
    // A view sends a record again only when it changes: what the record said holds in the new epoch.
    expect(store.get(resourceVisualKey('pod-a'))?.icon).toBe('layers');
    expect(store.get('res:b')).toBeUndefined();
    // Ids belong to their epoch: id 1 is the new epoch's style, not the old one.
    expect(store.get('res:c')?.icon).toBe('box');
    fake.paint();
    expect(read).toHaveBeenCalledTimes(1);
    await settle();
    expect(store.get('type:k/pods')?.icon).toBe('box');
  });

  it("keeps a resource's visuals while a view lists it or a watch holds it, and a bounded number of those only a read told of", () => {
    const { host } = fakeHost();
    const store = new VisualStore(host);
    store.hold('pod-a');
    store.hold('pod-a');
    store.admit('pod-a', { self: style(1), parts: { 'container/app': style(2) } });
    store.release('pod-a');
    expect(store.get(resourceVisualKey('pod-a'))?.id).toBe(1);
    store.release('pod-a');
    expect(store.get(resourceVisualKey('pod-a'))).toBeUndefined();
    expect(store.get(resourceVisualKey('pod-a', ['container', 'app']))).toBeUndefined();

    for (let read = 0; read <= 1024; read++) {
      store.admit(`pod-${String(read)}`, { self: style(read + 10) });
    }

    expect(store.get(resourceVisualKey('pod-0'))).toBeUndefined();
    expect(store.get(resourceVisualKey('pod-1'))?.id).toBe(11);
    expect(store.get(resourceVisualKey('pod-1024'))?.id).toBe(1034);
  });

  it('counts watches, sends them in batches of at most 1024 once the snapshot is read, takes the answer (parts included, a default cleared), resends after a reconnect and lets go on release', async () => {
    const fake = fakeHost();
    fake.host.watch.mockImplementation(async (keys) => ({
      bindings: keys.includes('res:pod')
        ? [
            ['res:pod', style(1)],
            ['res:pod#container/app', style(2)],
            ['res:node', null],
          ]
        : [],
      skipped: keys.filter((key) => key.startsWith('res:skip')),
    }));
    const store = new VisualStore(fake.host);
    const first = store.watch('res:pod');
    const second = store.watch('res:pod');
    const node = store.watch('res:node');
    const many = Array.from({ length: 1100 }, (_, at) => store.watch(`res:many-${String(at)}`));
    store.watch(`res:${'x'.repeat(5000)}`);
    await settle();
    vi.advanceTimersByTime(50);
    expect(fake.host.watch).toHaveBeenCalledTimes(2);
    expect(fake.host.watch.mock.calls.map(([keys]) => keys.length)).toEqual([1024, 78]);
    await settle();
    expect(store.get('res:pod')?.id).toBe(1);
    expect(store.get('res:pod#container/app')?.id).toBe(2);
    expect(store.get('res:node')).toBeUndefined();
    for (const release of many) {
      release();
    }

    first();
    first();
    node();
    vi.advanceTimersByTime(50);
    expect(fake.host.unwatch.mock.calls.flatMap(([keys]) => keys)).toContain('res:node');

    fake.reconnect();
    await settle();
    expect(fake.host.watch).toHaveBeenLastCalledWith(['res:pod']);

    second();
    vi.advanceTimersByTime(50);
    expect(fake.host.unwatch).toHaveBeenLastCalledWith(['res:pod']);
    // Nothing holds the resource any more: its values and its parts' go.
    expect(store.get('res:pod')).toBeUndefined();
    expect(store.get('res:pod#container/app')).toBeUndefined();
  });

  it('keeps the visual of a key that is watched again before its unwatch left, with what the host told meanwhile', async () => {
    const { host, tell } = fakeHost();
    const store = new VisualStore(host);
    host.watch.mockResolvedValueOnce({
      bindings: [
        ['res:pod', style(1)],
        ['res:pod#container/app', style(2)],
      ],
    });
    const release = store.watch('res:pod');
    await settle();
    vi.advanceTimersByTime(50);
    await settle();
    release();
    tell({ epoch: 'e1', set: [['res:pod', style(3)]] });
    const again = store.watch('res:pod');
    vi.advanceTimersByTime(50);
    await settle();
    expect(host.unwatch).not.toHaveBeenCalled();
    expect(host.watch).toHaveBeenCalledTimes(1);
    expect(store.get('res:pod')?.id).toBe(3);
    expect(store.get('res:pod#container/app')?.id).toBe(2);

    again();
    vi.advanceTimersByTime(50);
    await settle();
    expect(host.unwatch).toHaveBeenCalledExactlyOnceWith(['res:pod']);
    expect(store.get('res:pod')).toBeUndefined();
    expect(store.get('res:pod#container/app')).toBeUndefined();
  });

  it('drops the visual of a key that left while the window reconnected', async () => {
    const fake = fakeHost();
    const store = new VisualStore(fake.host);
    fake.host.watch.mockResolvedValueOnce({ bindings: [['res:pod', style(1)]] });
    const release = store.watch('res:pod');
    await settle();
    vi.advanceTimersByTime(50);
    await settle();
    release();
    fake.reconnect();
    await settle();
    vi.advanceTimersByTime(50);
    await settle();
    expect(store.get('res:pod')).toBeUndefined();
  });

  it.each(['watch', 'view'])(
    "clears a record's parts when its watch and its view both go, the %s first",
    async (first) => {
      const { host } = fakeHost();
      const store = new VisualStore(host);
      const unwatch = store.watch('res:pod');
      store.hold('pod');
      store.admit('pod', { self: style(1), parts: { 'container/app': style(2) } });
      await settle();
      vi.advanceTimersByTime(50);
      store.admit('pod', { self: style(1), parts: { 'container/app': style(2) } });
      await settle();
      const leave = [
        unwatch,
        () => {
          store.release('pod');
        },
      ];
      for (const go of first === 'watch' ? leave : leave.reverse()) {
        go();
      }

      vi.advanceTimersByTime(50);
      await settle();
      expect(store.get('res:pod')).toBeUndefined();
      expect(store.get('res:pod#container/app')).toBeUndefined();
    },
  );

  it('asks nothing for a watch released before its batch left', async () => {
    const fake = fakeHost();
    const store = new VisualStore(fake.host);
    store.subscribe('type:k/pods', vi.fn());
    await settle();
    fake.host.watch.mockClear();
    store.watch('res:tab')();
    vi.advanceTimersByTime(50);
    expect(fake.host.watch).not.toHaveBeenCalled();
    expect(fake.host.unwatch).not.toHaveBeenCalled();
  });

  it('watches a described thing, and keeps the last ones that scrolled away', async () => {
    const { host, paint } = fakeHost();
    const store = new VisualStore(host);
    const key = (name: string) =>
      describedVisualKey('kubernetes', 'helm:releases', { chart: name });
    const logo = style(7, { src: '/_visuals/a.png', mode: 'image' });
    host.watch.mockResolvedValue({ bindings: [[key('redis'), logo]] });
    const read = vi.fn();
    const unread = store.subscribe(key('redis'), read);
    const stop = store.watch(key('redis'));
    await settle();
    vi.advanceTimersByTime(50);
    await settle();
    paint();
    expect(host.watch).toHaveBeenCalledExactlyOnceWith([key('redis')]);
    expect(store.get(key('redis'))).toEqual(logo);
    expect(read).toHaveBeenCalledTimes(1);

    // Out of the list and back in: nothing is asked, and nothing blinks.
    unread();
    stop();
    vi.advanceTimersByTime(50);
    await settle();
    const again = store.watch(key('redis'));
    vi.advanceTimersByTime(50);
    await settle();
    expect(store.get(key('redis'))).toEqual(logo);
    expect(host.watch).toHaveBeenCalledTimes(1);
    expect(host.unwatch).not.toHaveBeenCalled();
    again();

    for (let at = 0; at < 256; at++) {
      store.watch(key(`chart-${String(at)}`))();
    }

    vi.advanceTimersByTime(50);
    await settle();
    expect(host.unwatch).toHaveBeenCalledExactlyOnceWith([key('redis')]);
    expect(store.get(key('redis'))).toBeUndefined();
  });

  it('watches a described thing that anybody reads, once however many read it, and asks nothing of one that left before the batch', async () => {
    const { host } = fakeHost();
    const store = new VisualStore(host);
    const key = (name: string) => describedVisualKey('kubernetes', 'k8s:x/y', { kind: name });
    host.watch.mockResolvedValue({ bindings: [[key('a'), style(7, { icon: 'box' })]] });
    // Strict mode and a glyph that leaves and returns within a frame: subscribe, let go, subscribe.
    store.subscribe(key('a'), vi.fn())();
    const first = store.subscribe(key('a'), vi.fn());
    const second = store.subscribe(key('a'), vi.fn());
    store.subscribe(typeVisualKey('kubernetes', 'k8s:x/y'), vi.fn());
    await settle();
    vi.advanceTimersByTime(50);
    await settle();
    expect(host.watch).toHaveBeenCalledExactlyOnceWith([key('a')]);
    expect(store.get(key('a'))?.id).toBe(7);

    first();
    first();
    second();
    const again = store.subscribe(key('a'), vi.fn());
    vi.advanceTimersByTime(50);
    await settle();
    expect(host.watch).toHaveBeenCalledTimes(1);
    expect(host.unwatch).not.toHaveBeenCalled();
    again();
  });

  it('lets the described things that nobody reads give their places to those the host had no room for', async () => {
    const { host } = fakeHost();
    const store = new VisualStore(host);
    const key = (name: string) => describedVisualKey('kubernetes', 'k8s:x/y', { kind: name });
    store.subscribe(key('gone'), vi.fn())();
    store.subscribe(key('gone'), vi.fn())();
    await settle();
    vi.advanceTimersByTime(50);
    await settle();
    host.watch.mockResolvedValueOnce({ bindings: [], skipped: [key('new')] });
    store.subscribe(key('new'), vi.fn());
    vi.advanceTimersByTime(50);
    await settle();
    vi.advanceTimersByTime(50);
    await settle();
    expect(host.unwatch).toHaveBeenCalledExactlyOnceWith([key('gone')]);
    expect(host.watch).toHaveBeenLastCalledWith([key('new')]);
  });

  it.each(['answers', 'fails'])(
    'sends a watch that needs freed places only once the unwatch %s',
    async (how) => {
      const { host } = fakeHost();
      const store = new VisualStore(host);
      const first = store.watch('res:a');
      await settle();
      vi.advanceTimersByTime(50);
      await settle();
      let finish: () => void = () => undefined;
      host.unwatch.mockImplementationOnce(
        () =>
          new Promise<undefined>((resolve, reject) => {
            finish = how === 'answers' ? () => resolve(undefined) : () => reject(new Error('gone'));
          }),
      );
      first();
      store.watch('res:b');
      vi.advanceTimersByTime(50);
      await settle();
      expect(host.unwatch).toHaveBeenCalledExactlyOnceWith(['res:a']);
      expect(host.watch).toHaveBeenCalledTimes(1);
      finish();
      await settle();
      expect(host.watch).toHaveBeenLastCalledWith(['res:b']);
    },
  );

  it('sends a waiting watch before it lets go of what left during the unwatch', async () => {
    const { host } = fakeHost();
    const store = new VisualStore(host);
    const first = store.watch('res:a');
    const second = store.watch('res:b');
    await settle();
    vi.advanceTimersByTime(50);
    await settle();
    const answer = Promise.withResolvers<undefined>();
    // The host never answers the second one.
    const never = Promise.withResolvers<undefined>();
    host.unwatch.mockReturnValueOnce(answer.promise).mockReturnValueOnce(never.promise);
    first();
    vi.advanceTimersByTime(50);
    await settle();
    store.watch('res:new');
    second();
    answer.resolve(undefined);
    await settle();
    expect(host.unwatch).toHaveBeenLastCalledWith(['res:b']);
    expect(host.watch).toHaveBeenLastCalledWith(['res:new']);
  });

  it('names a described thing by its facts alone, whatever their order', () => {
    const key = describedVisualKey('kubernetes', 'helm:releases', {
      chartIcon: 'https://icons.dev/a.svg',
      chart: 'redis',
      chartSources: ['https://a.dev'],
      chartRepository: undefined,
    });
    expect(key).toBe(
      'like:kubernetes/helm:releases?{"chart":"redis","chartIcon":"https://icons.dev/a.svg","chartSources":["https://a.dev"]}',
    );
    expect(
      describedVisualKey('kubernetes', 'helm:releases', {
        chartSources: ['https://a.dev'],
        chart: 'redis',
        chartIcon: 'https://icons.dev/a.svg',
        other: '',
      }),
    ).toBe(key);
  });
});
