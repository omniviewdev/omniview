// The two topics of a v2 session, and what is heard on them before a store takes over: bounded, with the table of sources kept outside the bound. The transport is a stand-in for the Wails events the test emits on.
import type * as WailsRuntime from '@wailsio/runtime';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { EARLY_BOUNDS, subscribeSessionTopics, type SessionTopics } from './logSessionTopics';
import { setFrontendSpanRecorder } from './telemetry/frontendSpans';

type Listener = (event: { data: unknown }) => void;
const transport = vi.hoisted(() => ({
  listeners: new Map<string, Set<(event: { data: unknown }) => void>>(),
  /** A topic whose subscription throws, by a part of its name. */
  refuse: undefined as string | undefined,
}));
vi.mock('@wailsio/runtime', async (importOriginal) => {
  const actual = await importOriginal<typeof WailsRuntime>();
  return {
    ...actual,
    Events: {
      ...actual.Events,
      On(key: string, listener: Listener) {
        if (transport.refuse !== undefined && key.includes(transport.refuse)) {
          throw new Error('subscription failed');
        }
        const listeners = transport.listeners.get(key) ?? new Set();
        listeners.add(listener);
        transport.listeners.set(key, listeners);
        return () => {
          listeners.delete(listener);
        };
      },
    },
  };
});

afterEach(() => {
  transport.listeners.clear();
  transport.refuse = undefined;
  setFrontendSpanRecorder(null);
  vi.restoreAllMocks();
});

const ID = 'ac3f6c1e-0000-4000-8000-000000000001';
/** The smallest bounds that a few lines cross. */
const bounds = { lines: 3, chars: 20, events: 2 };
const listenerCount = (): number =>
  [...transport.listeners.values()].reduce((count, listeners) => count + listeners.size, 0);
function emit(channel: 'lines' | 'event', data: unknown): void {
  for (const listener of [...(transport.listeners.get(`core/logs2/${channel}/${ID}`) ?? [])]) {
    listener({ data });
  }
}
const entry = (n: number, id: string) => ({
  n,
  origin: 0,
  id,
  label: id,
  labels: {},
  replay: false,
});
const line = (n: number, text: string) => ({ n, ts: 1, text, level: 0, origin: 1 });
const sourceState = (id: string) => ({
  type: 'source_state',
  source: { origin: 0, id, state: 'streaming' },
});

/** Takes over with handlers that write what they are handed, in order. */
function attach(topics: SessionTopics): Array<readonly ['lines' | 'event', unknown]> {
  const heard: Array<readonly ['lines' | 'event', unknown]> = [];
  topics.attach({
    onLines: (data) => heard.push(['lines', data] as const),
    onEvent: (data) => heard.push(['event', data] as const),
  });
  return heard;
}

describe('the topics', () => {
  it('listens to the lines and the events of the session, one listener each, and stops on release (twice is safe)', () => {
    const topics = subscribeSessionTopics(ID);
    expect([...transport.listeners.keys()].sort()).toEqual([
      `core/logs2/event/${ID}`,
      `core/logs2/lines/${ID}`,
    ]);
    expect(listenerCount()).toBe(2);
    topics.release();
    expect(listenerCount()).toBe(0);
    topics.release();
    expect(listenerCount()).toBe(0);
  });

  it('keeps the numbers of its bounds: 10,000 lines, 8 Mi characters of their text (as the stores count them, not the bytes of 8 MiB) and 100 events', () => {
    expect(EARLY_BOUNDS).toEqual({ lines: 10_000, chars: 8 * 1024 * 1024, events: 100 });
  });

  it('releases the first listener when the second subscription throws, and says so', () => {
    const recorded = vi.fn();
    setFrontendSpanRecorder(recorded);
    transport.refuse = 'event';
    expect(() => subscribeSessionTopics(ID)).toThrow('subscription failed');
    expect(listenerCount()).toBe(0);
    expect(recorded).toHaveBeenCalledExactlyOnceWith(
      'frontend.event.anomaly',
      expect.objectContaining({ family: 'logs', kind: 'subscription_failure' }),
      expect.any(Number),
      expect.any(Number),
      false,
    );
  });

  it('subscribes nothing when the first subscription throws', () => {
    transport.refuse = 'lines';
    expect(() => subscribeSessionTopics(ID)).toThrow('subscription failed');
    expect(listenerCount()).toBe(0);
  });
});

describe('what it heard before a store took over', () => {
  it('hands over the table and the lines as one payload, with every entry ahead of the lines that use it, and then the events in the order they came', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    emit('lines', JSON.stringify({ sources: [entry(1, 'a')], lines: [line(1, 'one')] }));
    emit('event', JSON.stringify(sourceState('a')));
    emit('lines', { sources: [entry(2, 'b')], lines: [line(2, 'two')] });
    emit('event', JSON.stringify({ type: 'ready' }));
    const heard = attach(topics);
    expect(heard).toEqual([
      [
        'lines',
        { sources: [entry(1, 'a'), entry(2, 'b')], lines: [line(1, 'one'), line(2, 'two')] },
      ],
      ['event', sourceState('a')],
      ['event', { type: 'ready' }],
    ]);
    expect(heard[0]?.[1]).not.toHaveProperty('dropped');
    expect(listenerCount()).toBe(2);
  });

  it("hands over a payload of Wails' argument array as the payload it holds", () => {
    const topics = subscribeSessionTopics(ID, bounds);
    emit('lines', [JSON.stringify({ sources: [entry(1, 'a')], lines: [line(1, 'one')] })]);
    expect(attach(topics)).toEqual([
      ['lines', { sources: [entry(1, 'a')], lines: [line(1, 'one')] }],
    ]);
  });

  it('hands over nothing when it heard nothing, and takes payloads that come later straight, as they came', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    const heard = attach(topics);
    expect(heard).toEqual([]);
    const raw = JSON.stringify({ sources: [], lines: [line(1, 'x')] });
    emit('lines', raw);
    emit('event', 'not decoded here');
    expect(heard).toEqual([
      ['lines', raw],
      ['event', 'not decoded here'],
    ]);
    expect(listenerCount()).toBe(2);
  });

  it('lets go of the oldest lines past its bound, counts each by the n it belonged to, and keeps every entry of the table', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    emit('lines', {
      sources: [entry(1, 'a'), entry(2, 'b')],
      lines: [line(1, '1'), line(2, '2'), line(1, '3'), line(2, '4'), line(1, '5')],
    });
    expect(attach(topics)).toEqual([
      [
        'lines',
        {
          sources: [entry(1, 'a'), entry(2, 'b')],
          lines: [line(1, '3'), line(2, '4'), line(1, '5')],
          dropped: { 1: 1, 2: 1 },
        },
      ],
    ]);
  });

  it('keeps the table of a source whose lines are all gone, so that the lines that come after them can still be named', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    emit('lines', { sources: [entry(1, 'a')], lines: [line(1, '1')] });
    emit('lines', { sources: [entry(2, 'b')], lines: [line(2, '2'), line(2, '3'), line(2, '4')] });
    const [[, payload]] = attach(topics);
    expect(payload).toMatchObject({
      sources: [entry(1, 'a'), entry(2, 'b')],
      lines: [line(2, '2'), line(2, '3'), line(2, '4')],
      dropped: { 1: 1 },
    });
  });

  it('adds what the host says it dropped to what it let go of, for each n', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    emit('lines', { sources: [entry(1, 'a')], lines: [line(1, 'x')], dropped: { 1: 4, 9: 2 } });
    emit('lines', { sources: [], lines: [line(1, '1'), line(1, '2'), line(1, '3')] });
    const [[, payload]] = attach(topics);
    expect(payload).toMatchObject({
      lines: [line(1, '1'), line(1, '2'), line(1, '3')],
      dropped: { 1: 5, 9: 2 },
    });
  });

  it('hands over the highest number the host gave the payloads it heard, with the payload it hands over, so that the store acknowledges them', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    emit('lines', { seq: 1, sources: [entry(1, 'a')], lines: [line(1, 'one')] });
    emit('lines', { seq: 3, sources: [], lines: [line(1, 'two')] });
    emit('lines', JSON.stringify({ seq: 2, sources: [], lines: [] }));
    const [[, payload]] = attach(topics);
    expect(payload).toEqual({
      seq: 3,
      sources: [entry(1, 'a')],
      lines: [line(1, 'one'), line(1, 'two')],
    });
  });

  it('hands over the number of a payload whose lines it let go of: it was heard all the same', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    emit('lines', {
      seq: 7,
      sources: [entry(1, 'a')],
      lines: [line(1, '1'), line(1, '2'), line(1, '3'), line(1, '4'), line(1, '5')],
    });
    const [[, payload]] = attach(topics);
    expect(payload).toMatchObject({ seq: 7, dropped: { 1: 2 } });
  });

  it('hands over a number that nothing else came with, and none when the host numbered nothing', () => {
    const alone = subscribeSessionTopics(ID, bounds);
    emit('lines', { seq: 4 });
    expect(attach(alone)).toEqual([['lines', { seq: 4, sources: [], lines: [] }]]);
    const unnumbered = subscribeSessionTopics(ID, bounds);
    for (const seq of ['9', 0, -2, 2.5, null, true]) {
      emit('lines', { seq, sources: [entry(1, 'a')], lines: [line(1, 'one')] });
    }

    const [[, payload]] = attach(unnumbered);
    expect(payload).not.toHaveProperty('seq');
  });

  it('bounds the characters it holds as well as the lines, and lets go of a line that alone is over the bound, and of everything older with it', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    const eight = 'x'.repeat(8);
    emit('lines', {
      sources: [entry(1, 'a')],
      lines: [line(1, eight), line(1, eight), line(1, eight)],
    });
    emit('lines', { sources: [], lines: [line(1, 'y'.repeat(21))] });
    const [[, payload]] = attach(topics);
    expect(payload).toEqual({ sources: [entry(1, 'a')], lines: [], dropped: { 1: 4 } });
  });

  it('counts the characters of a line that leaves as well as of one that comes: lines that fit again are all kept', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    const ten = 'x'.repeat(10);
    emit('lines', { sources: [entry(1, 'a')], lines: [line(1, ten), line(1, ten), line(1, ten)] });
    emit('lines', { sources: [], lines: [line(1, 'z'), line(1, 'z')] });
    const [[, payload]] = attach(topics);
    expect(payload).toMatchObject({
      lines: [line(1, ten), line(1, 'z'), line(1, 'z')],
      dropped: { 1: 2 },
    });
  });

  it('counts characters, as the stores count them, and not bytes: a line of letters that take two bytes is as long as it has letters, and an astral character is two', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    const letters = 'é'.repeat(10);
    emit('lines', { sources: [entry(1, 'a')], lines: [line(1, letters), line(1, letters)] });
    const [[, payload]] = attach(topics);
    expect(payload).toEqual({
      sources: [entry(1, 'a')],
      lines: [line(1, letters), line(1, letters)],
    });
    const astral = subscribeSessionTopics(ID, bounds);
    // Eleven of them are 22 UTF-16 units, over the bound of 20 on their own, and are 11 code points.
    emit('lines', { sources: [entry(1, 'a')], lines: [line(1, '\u{1F600}'.repeat(11))] });
    expect(attach(astral)).toEqual([
      ['lines', { sources: [entry(1, 'a')], lines: [], dropped: { 1: 1 } }],
    ]);
  });

  it('keeps the latest summary, the ready and the end through a burst of events of sources, and the latest of those', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    emit('event', { type: 'summary', summary: { revision: 1 } });
    emit('event', { type: 'ready' });
    for (const id of ['a', 'b', 'c']) {
      emit('event', sourceState(id));
    }
    emit('event', { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    emit('event', { type: 'summary', summary: { revision: 2 } });
    emit('event', { type: 'ended', cause: 'completed' });
    expect(attach(topics).map(([, data]) => data)).toEqual([
      { type: 'ready' },
      sourceState('c'),
      { type: 'caught_up', ref: { origin: 0, id: 'a' } },
      { type: 'summary', summary: { revision: 2 } },
      { type: 'ended', cause: 'completed' },
    ]);
  });

  it('takes no slot for an event it does not read, and hands none of them on', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    emit('event', sourceState('a'));
    emit('event', sourceState('b'));
    for (let index = 0; index < 50; index++) {
      emit('event', { type: `quantum-${String(index)}`, source: { id: 'phantom' } });
      emit('event', { type: 7 });
      emit('event', null);
      emit('event', 'null');
    }
    expect(attach(topics).map(([, data]) => data)).toEqual([sourceState('a'), sourceState('b')]);
  });

  it('ignores a payload that does not parse or is not a payload, and goes on', () => {
    const errors = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const topics = subscribeSessionTopics(ID, bounds);
    emit('lines', '{not json');
    emit('lines', '[]');
    emit('lines', '7');
    emit('lines', { sources: 'no', lines: 'no', dropped: 'no' });
    emit('event', '{not json');
    emit('lines', {
      sources: [entry(1, 'a'), null, 'x'],
      lines: [line(1, 'ok'), null, 'x', { text: 'no n' }],
    });
    expect(errors).toHaveBeenCalledTimes(2);
    expect(attach(topics)).toEqual([
      ['lines', { sources: [entry(1, 'a')], lines: [line(1, 'ok')] }],
    ]);
  });

  it('is released when a handler throws while it hands over, and the throw reaches the caller', () => {
    for (const channel of ['lines', 'event'] as const) {
      const topics = subscribeSessionTopics(ID, bounds);
      emit('lines', { sources: [entry(1, 'a')], lines: [line(1, 'x')] });
      emit('event', { type: 'ready' });
      const fail = (): never => {
        throw new Error('consumer failed');
      };
      expect(() => {
        topics.attach({
          onLines: channel === 'lines' ? fail : vi.fn(),
          onEvent: channel === 'event' ? fail : vi.fn(),
        });
      }, channel).toThrow('consumer failed');
      expect(listenerCount(), channel).toBe(0);
    }
  });

  it('delivers nothing after release, and a take-over after it hands over nothing', () => {
    const topics = subscribeSessionTopics(ID, bounds);
    emit('lines', { sources: [entry(1, 'a')], lines: [line(1, 'x')] });
    topics.release();
    expect(attach(topics)).toEqual([]);
    emit('lines', { sources: [], lines: [line(1, 'late')] });
    expect(listenerCount()).toBe(0);
  });
});
