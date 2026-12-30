import { test } from 'vitest';
import assert from 'node:assert/strict';
import { Batcher, utf8Length, type BatcherOptions } from '../batcher';
import type { ConsentLevel, StartupRecord, TelemetryRecord } from '../types';
import { FakeEnv, FakeTime, tick } from './fakes';

const ev = (i: number, pad = ''): TelemetryRecord => ({
  kind: 'event',
  name: 'ui.error',
  atMs: i,
  attrs: { i, pad },
});
const bytesOf = (s: string) => new TextEncoder().encode(s).length;

type Envelope = {
  v: number;
  seq: number;
  sentAtMs: number;
  dropped: number;
  records: Array<{ attrs: { i: number } }>;
};

function setup(
  over: Partial<BatcherOptions> = {},
  ingestImpl?: (p: string) => PromiseLike<unknown>,
) {
  const time = new FakeTime();
  let level: ConsentLevel = 'local';
  const sent: Envelope[] = [];
  const payloads: string[] = [];
  const b = new Batcher({
    ingest:
      ingestImpl ??
      (async (p) => {
        payloads.push(p);
        sent.push(JSON.parse(p));
      }),
    level: () => level,
    clock: time,
    timers: time,
    ...over,
  });
  return { time, b, sent, payloads, setLevel: (l: ConsentLevel) => (level = l) };
}

test('level off: zero work — nothing queued, serialized, scheduled or sent', async () => {
  let serialized = 0;
  const { time, b, sent, setLevel } = setup();
  setLevel('off');
  const rec = {
    kind: 'event',
    name: 'x',
    atMs: 0,
    attrs: {},
    toJSON() {
      serialized++;
      return {};
    },
  } as unknown as TelemetryRecord;
  for (let i = 0; i < 100; i++) {
    b.push(rec);
  }

  b.markDirty();
  assert.equal(b.length, 0);
  assert.equal(serialized, 0);
  assert.equal(time.pendingTimers(), 0);
  await b.flush('manual');
  assert.equal(sent.length, 0);
});

test('interval flush: one ingest call carrying a versioned envelope; no timer while idle', async () => {
  const { time, b, sent } = setup();
  assert.equal(time.pendingTimers(), 0, 'idle page: no wake-ups');
  for (let i = 0; i < 3; i++) {
    b.push(ev(i));
  }

  assert.equal(time.pendingTimers(), 1);
  time.advance(4999);
  assert.equal(sent.length, 0);
  time.advance(1);
  await tick();
  assert.equal(sent.length, 1);
  assert.deepEqual(
    { ...sent[0], records: sent[0].records.map((r) => r.attrs.i) },
    { v: 1, seq: 1, sentAtMs: Math.round(time.now()), dropped: 0, records: [0, 1, 2] },
  );
  assert.equal(time.pendingTimers(), 0, 'nothing left: timer not re-armed');
});

test('size flush: reaching flushAtCount sends at the next task, not per record', async () => {
  const { time, b, sent } = setup({ flushAtCount: 10 });
  for (let i = 0; i < 25; i++) {
    b.push(ev(i));
  }

  time.advance(0);
  await tick();
  time.advance(0);
  await tick();
  assert.equal(
    sent.reduce((n, e) => n + e.records.length, 0),
    25,
  );
  assert.ok(sent.length <= 3, `batched (${sent.length} calls)`);
});

test('bounded by count: oldest dropped first, dropped count reported in the next envelope', async () => {
  const { b, sent } = setup({ maxQueueCount: 5, flushAtCount: 1000 });
  for (let i = 0; i < 8; i++) {
    b.push(ev(i));
  }

  assert.equal(b.length, 5);
  assert.equal(b.stats().dropped, 3);
  await b.flush('manual');
  assert.deepEqual(
    sent[0].records.map((r) => r.attrs.i),
    [3, 4, 5, 6, 7],
  );
  assert.equal(sent[0].dropped, 3);
  b.push(ev(99));
  await b.flush('manual');
  assert.equal(sent[1].dropped, 0, 'reported once');
});

test('bounded by bytes, and a single oversized record is refused', () => {
  const { b } = setup({
    maxQueueBytes: 2000,
    flushAtBytes: 1e9,
    flushAtCount: 1e9,
    maxBatchBytes: 1500,
  });
  for (let i = 0; i < 50; i++) {
    b.push(ev(i, 'x'.repeat(100)));
  }

  assert.ok(b.stats().bytes <= 2000);
  const before = b.stats().dropped;
  b.push(ev(1, 'y'.repeat(5000)));
  assert.equal(b.stats().dropped, before + 1);
});

test('large queues split into envelopes under maxBatchBytes', async () => {
  const { b, payloads, time } = setup({
    maxBatchBytes: 4096,
    flushAtCount: 1e9,
    flushAtBytes: 1e9,
  });
  for (let i = 0; i < 200; i++) {
    b.push(ev(i, 'z'.repeat(50)));
  }

  await b.flush('manual');
  for (let k = 0; k < 20 && b.length; k++) {
    time.advance(0);
    await tick();
  }

  assert.ok(payloads.length > 1);
  assert.ok(
    payloads.every((p) => bytesOf(p) <= 4096),
    'every envelope within the cap',
  );
  const ids = payloads.flatMap((p) => (JSON.parse(p) as Envelope).records.map((r) => r.attrs.i));
  assert.deepEqual(
    ids,
    Array.from({ length: 200 }, (_, i) => i),
    'in order, nothing lost',
  );
});

test('one batch in flight; a flush requested meanwhile follows it', async () => {
  let release!: () => void;
  const calls: string[] = [];
  const { b, time } = setup({}, async (p) => {
    calls.push(p);
    return new Promise<void>((r) => (release = r));
  });
  b.push(ev(1));
  const first = b.flush('manual');
  b.push(ev(2));
  const second = b.flush('manual');
  assert.equal(first, second);
  assert.equal(calls.length, 1);
  release();
  await first;
  time.advance(0);
  await tick();
  assert.equal(calls.length, 2);
  release();
});

test('a failed batch is dropped (no retry storm) and the next interval backs off', async () => {
  let n = 0;
  const { b, time } = setup({}, async () => {
    n++;
    return Promise.reject(new Error('host busy'));
  });
  b.push(ev(1));
  await b.flush('manual');
  assert.equal(b.stats().failedBatches, 1);
  assert.equal(b.stats().failedRecords, 1);
  assert.equal(b.length, 0);
  b.push(ev(2));
  time.advance(5000);
  await tick();
  assert.equal(n, 1, 'interval doubled after a failure');
  time.advance(5000);
  await tick();
  assert.equal(n, 2);
});

test('synchronous ingest throw is contained: one failure, not also a success, and the next interval backs off', async () => {
  let n = 0;
  const { b, time } = setup({}, () => {
    n++;
    throw new Error('binding missing');
  });
  b.push(ev(1));
  await b.flush('manual');
  assert.equal(b.stats().failedBatches, 1);
  assert.equal(b.stats().failedRecords, 1);
  assert.equal(b.stats().sentBatches, 0);
  assert.equal(b.stats().sentRecords, 0);
  b.push(ev(2));
  time.advance(5000);
  await tick();
  assert.equal(n, 1, 'interval doubled after the failure');
  time.advance(5000);
  await tick();
  assert.equal(n, 2);
});

test('after a failed batch, a size-triggered flush waits for the backed-off interval too', async () => {
  let n = 0;
  const { b, time } = setup({ flushAtCount: 3 }, async () => {
    n++;
    return Promise.reject(new Error('host busy'));
  });
  b.push(ev(0));
  await b.flush('manual');
  assert.equal(n, 1);
  for (let i = 1; i <= 5; i++) {
    b.push(ev(i));
  }

  time.advance(0);
  await tick();
  assert.equal(n, 1, 'no zero-delay flush at a host that just failed');
  time.advance(9999);
  await tick();
  assert.equal(n, 1);
  time.advance(1);
  await tick();
  assert.equal(n, 2, 'sent at the backed-off interval');
});

test('a size flush armed while the batch was in flight waits for the backoff once that batch fails', async () => {
  let n = 0;
  let fail!: () => void;
  const { b, time } = setup({ flushAtCount: 3 }, async () => {
    n++;
    return new Promise<void>(
      (_, reject) =>
        (fail = () => {
          reject(new Error('host busy'));
        }),
    );
  });
  b.push(ev(0));
  const first = b.flush('manual');
  for (let i = 1; i <= 3; i++) {
    b.push(ev(i)); // reaches flushAtCount in flight: a zero-delay flush is armed
  }

  fail();
  await first;
  time.advance(0);
  await tick();
  assert.equal(n, 1, 'the zero-delay flush was re-armed at the backed-off interval');
  time.advance(10_000);
  await tick();
  assert.equal(n, 2);
});

test('an aggregate flush that fell due in flight is kept after that batch fails, with an empty queue', async () => {
  const payloads: string[] = [];
  let fail: (() => void) | undefined;
  let dirty = false;
  const holder: { b?: Batcher } = {};
  const { b, time } = setup(
    {
      beforeFlush: () => {
        if (dirty) {
          dirty = false;
          holder.b!.push(ev(99));
        }
      },
    },
    async (p) => {
      payloads.push(p);
      if (payloads.length === 1) {
        return new Promise<void>(
          (_, reject) =>
            (fail = () => {
              reject(new Error('host busy'));
            }),
        );
      }
    },
  );
  holder.b = b;
  b.push(ev(0));
  const first = b.flush('manual');
  dirty = true; // an aggregate observed while the batch is in flight
  b.markDirty();
  time.advance(5000); // its interval falls due in flight
  await tick();
  assert.equal(payloads.length, 1);
  fail!();
  await first;
  assert.equal(b.length, 0);
  time.advance(10_000);
  await tick();
  assert.equal(
    payloads.length,
    2,
    'the aggregate still reaches a flush, at the backed-off interval',
  );
  assert.deepEqual(
    (JSON.parse(payloads[1]) as Envelope).records.map((r) => r.attrs.i),
    [99],
  );
});

test('sizes are UTF-8 bytes: multibyte records count for what the host measures', async () => {
  const { b, payloads, time } = setup({
    maxBatchBytes: 4096,
    flushAtCount: 1e9,
    flushAtBytes: 1e9,
  });
  const rec = ev(0, 'é€😀'.repeat(100));
  const json = JSON.stringify(rec);
  assert.equal(utf8Length(json), bytesOf(json));
  assert.ok(utf8Length(json) > json.length);
  b.push(rec);
  assert.equal(b.stats().bytes, bytesOf(json));
  for (let i = 1; i < 40; i++) {
    b.push(ev(i, 'é€😀'.repeat(100)));
  }

  await b.flush('manual');
  for (let k = 0; k < 40 && b.length; k++) {
    time.advance(0);
    await tick();
  }

  assert.ok(payloads.length > 1);
  assert.ok(
    payloads.every((p) => bytesOf(p) <= 4096),
    'every envelope within the cap in bytes',
  );
  assert.equal(
    payloads.flatMap((p) => (JSON.parse(p) as Envelope).records).length,
    40,
    'nothing lost',
  );
});

test('a record that cannot fit an empty envelope is refused; one that just fits is sent within the cap', async () => {
  const { b, payloads } = setup({ maxBatchBytes: 4096, flushAtCount: 1e9, flushAtBytes: 1e9 });
  const base = JSON.stringify(ev(1, '')).length;
  b.push(ev(1, 'x'.repeat(4096 - base))); // serializes to exactly maxBatchBytes: no room for the envelope
  assert.equal(b.length, 0);
  assert.equal(b.stats().dropped, 1);
  b.push(ev(2, 'x'.repeat(4096 - 128 - base)));
  assert.equal(b.length, 1);
  await b.flush('manual');
  assert.equal(payloads.length, 1);
  assert.ok(bytesOf(payloads[0]) <= 4096, `envelope ${bytesOf(payloads[0])} bytes`);
});

test('switched off while a batch is in flight: no follow-up flush is scheduled', async () => {
  let release!: () => void;
  const { b, time, setLevel } = setup({}, async () => new Promise<void>((r) => (release = r)));
  b.push(ev(1));
  const first = b.flush('manual');
  b.push(ev(2));
  void b.flush('manual'); // asks for a follow-up
  setLevel('off');
  b.levelChanged();
  release();
  await first;
  await tick();
  assert.equal(time.pendingTimers(), 0);
});

test('drain sends every envelope, waiting for the batch in flight and its follow-ups', async () => {
  const releases: Array<() => void> = [];
  const payloads: string[] = [];
  const { b, time } = setup(
    { maxBatchBytes: 4096, flushAtCount: 1e9, flushAtBytes: 1e9 },
    async (p) => {
      payloads.push(p);
      return new Promise<void>((r) => releases.push(r));
    },
  );
  for (let i = 0; i < 200; i++) {
    b.push(ev(i, 'z'.repeat(50)));
  }

  void b.flush('manual'); // one batch already in flight when the drain starts
  let settled = false;
  const drained = b.drain().then(() => {
    settled = true;
  });
  for (let k = 0; k < 50 && !settled; k++) {
    await tick();
    releases.shift()?.();
  }

  await drained;
  assert.equal(b.length, 0);
  assert.ok(payloads.length > 1);
  const ids = payloads.flatMap((p) => (JSON.parse(p) as Envelope).records.map((r) => r.attrs.i));
  assert.deepEqual(
    ids,
    Array.from({ length: 200 }, (_, i) => i),
    'in order, nothing left queued',
  );
  b.dispose();
  assert.equal(time.pendingTimers(), 0);
});

test('flushes when the page is hidden or unloads', async () => {
  const { b, sent, time } = setup();
  const env = new FakeEnv(time);
  const off = b.attach(env);
  b.push(ev(1));
  env.setVisible(false);
  await tick();
  assert.equal(sent.length, 1);
  b.push(ev(2));
  env.emit('window', 'pagehide');
  await tick();
  assert.equal(sent.length, 2);
  off();
  assert.equal(env.listenerCount(), 0);
});

test('going off empties the queue and cancels timers', () => {
  const { b, time, setLevel } = setup();
  b.push(ev(1));
  assert.equal(time.pendingTimers(), 1);
  setLevel('off');
  b.levelChanged();
  assert.equal(b.length, 0);
  assert.equal(time.pendingTimers(), 0);
});

test('beforeFlush drains aggregates into the same envelope without scheduling another flush', async () => {
  const holder: { b?: Batcher } = {};
  const { b, sent, time } = setup({
    beforeFlush: () => {
      for (let i = 0; i < 300; i++) {
        holder.b!.push({
          kind: 'metric',
          name: 'm',
          instrument: 'counter',
          attrs: { i },
          startMs: 0,
          endMs: 1,
          count: 1,
          sum: 1,
        });
      }
    },
  });
  holder.b = b;
  b.push(ev(1));
  await b.flush('manual');
  assert.equal(sent[0].records.length, 301);
  assert.equal(time.pendingTimers(), 0);
});

const startupRecord: StartupRecord = {
  kind: 'startup',
  name: 'app.startup',
  timeOriginMs: 1,
  marks: { ui_interactive: 2 },
};
const kinds = (payload: string) =>
  (JSON.parse(payload) as { records: Array<{ kind: string }> }).records.map((r) => r.kind);

test('a retained record survives one failed send: it goes again with the next flush, once', async () => {
  let fail = 2;
  const payloads: string[] = [];
  const { time, b } = setup({}, async (p) => {
    payloads.push(p);
    if (fail > 0) {
      fail--;
      throw new Error('busy');
    }
  });
  b.push(ev(1));
  b.pushRetained(startupRecord);
  await b.flush('manual');
  assert.deepEqual(kinds(payloads[0]), ['startup', 'event'], 'the retained record goes first');
  assert.equal(b.stats().failedRecords, 1, 'the event is dropped; the startup record waits');
  assert.equal(b.stats().queued, 1);
  assert.equal(time.pendingTimers(), 1, 'the retry waits for the backed-off interval');
  time.advance(10_000);
  await tick();
  assert.deepEqual(kinds(payloads[1]), ['startup'], 'sent again with the next flush');
  // It failed twice: dropped like any other record, and nothing more is scheduled.
  assert.equal(b.stats().queued, 0);
  assert.equal(b.stats().failedRecords, 2);
  assert.equal(time.pendingTimers(), 0);
  await b.flush('manual');
  assert.equal(payloads.length, 2);
});

test('a retained record that goes through is not sent again', async () => {
  const { b, payloads } = setup();
  b.pushRetained(startupRecord);
  b.pushRetained(startupRecord); // one at a time
  await b.flush('manual');
  await b.flush('manual');
  assert.deepEqual(payloads.map(kinds), [['startup']]);
  assert.equal(b.stats().sentRecords, 1);
});

test('a retained record is not evicted when the queue overflows', async () => {
  const { b, payloads } = setup({ maxQueueCount: 3, flushAtCount: 100 });
  b.pushRetained(startupRecord);
  for (let i = 0; i < 10; i++) {
    b.push(ev(i));
  }

  assert.equal(b.stats().dropped, 7, 'the oldest events go');
  await b.flush('manual');
  assert.deepEqual(kinds(payloads[0]), ['startup', 'event', 'event', 'event']);
});

test('switched off while a retained record is in flight: it is not held for a retry, and none is taken at off', async () => {
  const { time, b, payloads, setLevel } = setup({}, async () => {
    throw new Error('busy');
  });
  b.pushRetained(startupRecord);
  const inFlight = b.flush('manual');
  setLevel('off');
  b.levelChanged();
  await inFlight;
  assert.equal(b.stats().queued, 0, 'not held for a retry at off');
  assert.equal(time.pendingTimers(), 0);
  setLevel('local');
  await b.flush('manual');
  assert.deepEqual(payloads, []);
  setLevel('off');
  b.pushRetained(startupRecord);
  assert.equal(b.stats().queued, 0, 'nothing queued at off');
});
