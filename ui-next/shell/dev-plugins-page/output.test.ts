import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { linesOfBatch, pluginOf, pluginsOfBatch } from './core/read';
import type { Plugin } from './core/types';
import { createOutput, PAGE_LINES, RESTARTED, TAIL_LINES, UNREADABLE, type Output } from './output';
import { createMemoryHost, devPlugin, type MemoryHost } from './testing';

// The output of one plugin as a feed, over the in-memory host. What is asserted is what the view would read from the feed (`feed.read`), the calls the output made of the host (the cursor it reads by), and what it lets go of when its last reader leaves.

const ID = 'orders';

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

/** The host's promises have all run: time moves by nothing, and the pending jobs are let through. */
const settle = async (): Promise<void> => {
  await vi.advanceTimersByTimeAsync(0);
};

const plugin = (overrides: Record<string, unknown> = {}): Plugin => {
  const read = pluginOf(devPlugin({ id: ID, ...overrides }));
  if (read === undefined) {
    throw new Error('The plugin did not read.');
  }

  return read;
};

type World = {
  readonly host: MemoryHost;
  readonly output: Output;
  readonly texts: () => string[];
  readonly warn: Mock<(message: string, error?: unknown) => void>;
};

/** An output over a host, listening for the host's output event as the store does for every output. */
function world(options: { readonly written?: number; readonly generation?: string } = {}): World {
  const host = createMemoryHost([devPlugin({ id: ID })]);
  if (options.written !== undefined) {
    host.write(
      ID,
      Array.from({ length: options.written }, (_, index) => `line ${String(index + 1)}`),
      { quiet: true },
    );
  }

  const warn = vi.fn<(message: string, error?: unknown) => void>();
  const output = createOutput({
    id: ID,
    client: host.client,
    warn,
    clock: () => Date.parse('2026-12-08T11:00:00Z'),
    listen: () =>
      host.client.onLog((batch) => {
        for (const id of pluginsOfBatch(batch)) {
          if (id === ID) {
            output.deliver(linesOfBatch(batch, id));
          }
        }
      }),
  });
  output.observe(plugin({ generation: options.generation ?? 'g1' }));
  return {
    host,
    output,
    warn,
    texts: () =>
      output
        .getFeed()
        .read(100_000)
        .lines.map((line) => line.text),
  };
}

describe('an output that is read', () => {
  it("starts from the last lines of the host's output, in order, and says its stream is live", async () => {
    const { host, output, texts } = world({ written: 3 });
    const feed = output.getFeed();
    expect(feed.getSnapshot().state).toBe('starting');
    output.subscribe(() => undefined);
    await settle();
    expect(host.calls).toEqual([`tail:${ID}:${String(TAIL_LINES)}`]);
    expect(texts()).toEqual(['line 1', 'line 2', 'line 3']);
    expect(feed.getSnapshot().state).toBe('streaming');
  });

  it("reads nothing while nobody reads, and does not listen to the host's event", () => {
    const { host, output } = world({ written: 3 });
    output.deliver([]);
    expect(host.calls).toEqual([]);
    expect(host.listening().log).toBe(0);
    output.subscribe(() => undefined);
    expect(host.listening().log).toBe(1);
  });

  it('gives the view the line: its number, its time, its level, its text and the colours that were written in it, and names no source', async () => {
    const { host, output } = world();
    host.write(ID, [{ text: '\u001b[31mfailed\u001b[0m', level: 'error' }], { quiet: true });
    output.subscribe(() => undefined);
    await settle();
    expect(output.getFeed().read(10).lines).toEqual([
      {
        seq: 1,
        source: '',
        timestamp: '2026-12-08T10:30:00Z',
        text: 'failed',
        level: 'error',
        spans: 'AGS',
      },
    ]);
  });

  it('holds each line the host says after the last it has, once, and reads nothing more of the host', async () => {
    const { host, output, texts } = world({ written: 2 });
    output.subscribe(() => undefined);
    await settle();
    expect(texts()).toEqual(['line 1', 'line 2']);
    host.write(ID, ['line 3', 'line 4']);
    host.write(ID, ['line 5']);
    expect(texts()).toEqual(['line 3', 'line 4', 'line 5']);
    expect(host.calls).toEqual([`tail:${ID}:${String(TAIL_LINES)}`]);
  });

  it('skips a line it already has, as when the event told what the first read had already returned', async () => {
    const { host, output, texts } = world({ written: 3 });
    output.subscribe(() => undefined);
    await settle();
    expect(texts()).toHaveLength(3);
    host.emit(host.write(ID, [], { quiet: true }));
    host.emit([
      { seq: 2, timestamp: '', source: 'vite', level: 'info', message: 'line 2', pluginID: ID },
      { seq: 3, timestamp: '', source: 'vite', level: 'info', message: 'line 3', pluginID: ID },
    ]);
    expect(texts()).toEqual([]);
    host.write(ID, ['line 4']);
    expect(texts()).toEqual(['line 4']);
  });

  it('holds what the event tells while the first read is under way, and puts it after what the read returns, without repeating a line', async () => {
    const { host, output, texts } = world({ written: 2 });
    const hold = host.hold('tail');
    output.subscribe(() => undefined);
    host.write(ID, ['line 3']);
    host.write(ID, ['line 4']);
    expect(texts()).toEqual([]);
    hold.release();
    await settle();
    expect(texts()).toEqual(['line 1', 'line 2', 'line 3', 'line 4']);
  });

  it("holds a line once when the event's batch begins with one the first read already returned", async () => {
    const { host, output, texts } = world({ written: 2 });
    const hold = host.hold('tail');
    output.subscribe(() => undefined);
    // The host has line 3 when the read is answered; the batch that carries it, told while the read was under way, carries line 4 as well.
    host.write(ID, ['line 3'], { quiet: true });
    host.emit([
      { seq: 3, timestamp: '', source: 'go-build', level: 'info', message: 'line 3', pluginID: ID },
      { seq: 4, timestamp: '', source: 'go-build', level: 'info', message: 'line 4', pluginID: ID },
    ]);
    hold.release();
    await settle();
    expect(texts()).toEqual(['line 1', 'line 2', 'line 3', 'line 4']);
  });

  it('reads the lines in between from the host when the event jumps, and drops none of them', async () => {
    const { host, output, texts } = world({ written: 2 });
    output.subscribe(() => undefined);
    await settle();
    texts();
    // The event of lines 3 and 4 was lost; the one that comes says line 5.
    host.write(ID, ['line 3', 'line 4'], { quiet: true });
    host.write(ID, ['line 5']);
    await settle();
    expect(host.calls.at(-1)).toBe(`logs:${ID}:2:${String(PAGE_LINES)}`);
    expect(texts()).toEqual(['line 3', 'line 4', 'line 5']);
    expect(output.getFeed().stats().dropped).toBe(0);
  });

  it("says the lines the host's buffer rolled over before they could be read, as dropped, ahead of the first line it has after them", async () => {
    const { host, output } = world({ written: 2 });
    output.subscribe(() => undefined);
    await settle();
    output.getFeed().read(10);
    // The host keeps 5,000 lines: of the 5,012 it was told, it holds the last 5,000, from the line numbered 13, and the output has line 2.
    const written = host.write(
      ID,
      Array.from({ length: 5010 }, (_, index) => `bulk ${String(index + 1)}`),
      { quiet: true },
    );
    const last = written.at(-1);
    if (last === undefined) {
      throw new Error('The host wrote nothing.');
    }

    host.emit([last]);
    await settle();
    const batch = output.getFeed().read(100_000);
    expect(batch.lines).toHaveLength(5000);
    expect(batch.lines[0]?.seq).toBe(13);
    expect(batch.lines.at(-1)?.seq).toBe(5012);
    // Lines 3 to 12 are the gap: ten lines the host no longer had.
    expect(batch.dropped).toBe(10);
  });

  it('reads a long catch-up a page at a time until the host has no more', async () => {
    const { host, output, texts } = world({ written: 1 });
    output.subscribe(() => undefined);
    await settle();
    texts();
    host.write(
      ID,
      Array.from({ length: PAGE_LINES * 2 + 5 }, (_, index) => `late ${String(index + 1)}`),
      { quiet: true },
    );
    host.emit([
      {
        seq: PAGE_LINES * 2 + 6,
        timestamp: '',
        source: 'vite',
        level: 'info',
        message: 'jump',
        pluginID: ID,
      },
    ]);
    await settle();
    expect(host.calls.filter((call) => call.startsWith('logs:'))).toEqual([
      `logs:${ID}:1:${String(PAGE_LINES)}`,
      `logs:${ID}:${String(PAGE_LINES + 1)}:${String(PAGE_LINES)}`,
      `logs:${ID}:${String(PAGE_LINES * 2 + 1)}:${String(PAGE_LINES)}`,
    ]);
    expect(texts()).toHaveLength(PAGE_LINES * 2 + 5);
  });

  it('reads from its cursor when the events connection came back, and only then', async () => {
    const { host, output, texts } = world({ written: 2 });
    output.subscribe(() => undefined);
    await settle();
    texts();
    host.write(ID, ['while the connection was down'], { quiet: true });
    output.resync();
    await settle();
    expect(host.calls.at(-1)).toBe(`logs:${ID}:2:${String(PAGE_LINES)}`);
    expect(texts()).toEqual(['while the connection was down']);
  });
});

describe('an output across development sessions', () => {
  it('reads a session that was replaced from its start, with a line where it began, and keeps what was read of the one before above it', async () => {
    const { host, output, texts } = world({ written: 3 });
    output.subscribe(() => undefined);
    await settle();
    expect(texts()).toEqual(['line 1', 'line 2', 'line 3']);
    host.newSession(ID);
    host.write(ID, ['new 1', 'new 2'], { quiet: true });
    output.observe(plugin({ generation: 'g2' }));
    await settle();
    expect(host.calls.at(-1)).toBe(`tail:${ID}:${String(TAIL_LINES)}`);
    expect(texts()).toEqual([RESTARTED, 'new 1', 'new 2']);
    host.write(ID, ['new 3']);
    expect(texts()).toEqual(['new 3']);
  });

  it("puts the line where the session began, as the log engine's own words", async () => {
    const { host, output } = world({ written: 1 });
    output.subscribe(() => undefined);
    await settle();
    output.getFeed().read(10);
    host.newSession(ID);
    output.observe(plugin({ generation: 'g2' }));
    await settle();
    expect(output.getFeed().read(10).lines[0]).toMatchObject({
      text: RESTARTED,
      origin: 'system',
      timestamp: '2026-12-08T11:00:00.000Z',
      level: 'info',
    });
  });

  it('recovers the lines of the new session that the event told before the page knew the session was another: they were skipped as lines it had', async () => {
    const { host, output, texts } = world({ written: 40 });
    output.subscribe(() => undefined);
    await settle();
    texts();
    host.newSession(ID);
    // The new session's first lines carry small numbers, below the cursor: they are taken for lines it has, and skipped.
    host.write(ID, ['new 1', 'new 2', 'new 3']);
    expect(texts()).toEqual([]);
    output.observe(plugin({ generation: 'g2' }));
    await settle();
    expect(texts()).toEqual([RESTARTED, 'new 1', 'new 2', 'new 3']);
  });

  it('says its stream ended when the plugin has no session, keeps what it has, and reads the new session when one begins', async () => {
    const { host, output, texts } = world({ written: 2 });
    output.subscribe(() => undefined);
    await settle();
    texts();
    output.observe(plugin({ generation: undefined, phase: 'stopped' }));
    expect(output.getFeed().getSnapshot().state).toBe('ended');
    // A plugin that was stopped and is the same session is not read again from its start.
    expect(host.calls).toEqual([`tail:${ID}:${String(TAIL_LINES)}`]);
    host.newSession(ID);
    host.write(ID, ['again'], { quiet: true });
    output.observe(plugin({ generation: 'g2' }));
    await settle();
    expect(output.getFeed().getSnapshot().state).toBe('streaming');
    expect(texts()).toEqual([RESTARTED, 'again']);
  });

  it('is ended from the start for a plugin with no session: it reads the last output the host kept', async () => {
    const { host, output, texts } = world({ written: 2, generation: '' });
    output.subscribe(() => undefined);
    await settle();
    expect(output.getFeed().getSnapshot().state).toBe('ended');
    expect(texts()).toEqual(['line 1', 'line 2']);
    expect(host.calls).toEqual([`tail:${ID}:${String(TAIL_LINES)}`]);
  });

  it('is not read again from its start for a session it is already reading', async () => {
    const { host, output } = world({ written: 2 });
    output.subscribe(() => undefined);
    await settle();
    output.observe(plugin({ generation: 'g1', phase: 'building' }));
    output.observe(plugin({ generation: 'g1' }));
    await settle();
    expect(host.calls).toEqual([`tail:${ID}:${String(TAIL_LINES)}`]);
  });
});

describe('an output that loses its last reader', () => {
  it("lets go of the host's event, and of the lines it held, and makes a new feed for the next reader, which starts from the last lines again", async () => {
    const { host, output, texts } = world({ written: 2 });
    const first = output.getFeed();
    const stop = output.subscribe(() => undefined);
    await settle();
    expect(texts()).toEqual(['line 1', 'line 2']);
    expect(host.listening().log).toBe(1);
    stop();
    expect(host.listening().log).toBe(0);
    expect(output.getFeed()).not.toBe(first);
    host.write(ID, ['while nobody read']);
    expect(output.getFeed().read(10).lines).toEqual([]);
    output.subscribe(() => undefined);
    await settle();
    expect(host.calls).toEqual([
      `tail:${ID}:${String(TAIL_LINES)}`,
      `tail:${ID}:${String(TAIL_LINES)}`,
    ]);
    expect(texts()).toEqual(['line 1', 'line 2', 'while nobody read']);
  });

  it('keeps one read for two readers, and lets go only when the second leaves', async () => {
    const { host, output } = world({ written: 1 });
    const one = output.subscribe(() => undefined);
    const two = output.subscribe(() => undefined);
    await settle();
    expect(host.calls).toHaveLength(1);
    expect(host.listening().log).toBe(1);
    one();
    expect(host.listening().log).toBe(1);
    two();
    expect(host.listening().log).toBe(0);
  });

  it('is the feed the first reader found when the same reader subscribes, lets go and subscribes again at once: what a development build does with an effect', async () => {
    const { host, output, texts } = world({ written: 2 });
    const rendered = output.getFeed();
    const stop = output.subscribe(() => undefined);
    stop();
    expect(output.getFeed()).not.toBe(rendered);
    output.subscribe(() => undefined);
    await settle();
    expect(texts()).toEqual(['line 1', 'line 2']);
    expect(host.listening().log).toBe(1);
  });

  it("gives up a read that was under way, and says nothing of it: its answer is not the new reader's", async () => {
    const { host, output, warn } = world({ written: 2 });
    const hold = host.hold('tail');
    const stop = output.subscribe(() => undefined);
    stop();
    hold.release();
    await settle();
    expect(output.getFeed().read(10).lines).toEqual([]);
    expect(warn).not.toHaveBeenCalled();
  });
});

describe('an output that cannot be read', () => {
  it("says so in its feed, with a sentence of the page's own, and tells the host's error to the console's warn only", async () => {
    const { host, output, warn } = world({ written: 2 });
    host.fail('tail', new Error('plugin not found'));
    output.subscribe(() => undefined);
    await settle();
    expect(output.getFeed().getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'session', message: UNREADABLE },
    });
    expect(warn).toHaveBeenCalledTimes(1);
    expect(JSON.stringify(output.getFeed().getSnapshot())).not.toContain('plugin not found');
  });
});
