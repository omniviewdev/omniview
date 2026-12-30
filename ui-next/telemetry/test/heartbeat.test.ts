import { afterEach, test } from 'vitest';
import assert from 'node:assert/strict';
import { BINDING_NAMES } from '../bindingNames.gen';
import { bootUiTelemetry, type BootedTelemetry } from '../boot';
import { createPageHeartbeat, pingSeq } from '../heartbeat';
import { DEFAULT_EXCLUDE } from '../index';
import { FakeEnv, FakeTime, tick } from './fakes';

/** The host's ping event: handlers the page subscribed, and a way to send them a ping. */
function pingBus() {
  const handlers = new Set<(data: unknown) => void>();
  return {
    pings: (handler: (data: unknown) => void) => {
      handlers.add(handler);
      return () => {
        handlers.delete(handler);
      };
    },
    send: (data: unknown) => {
      for (const handler of handlers) {
        handler(data);
      }
    },
    listeners: () => handlers.size,
  };
}

function setup(visible = true) {
  const bus = pingBus();
  const pongs: Array<[number, boolean]> = [];
  let isVisible = visible;
  const heartbeat = createPageHeartbeat({
    pings: bus.pings,
    pong: (seq, pageVisible) => {
      pongs.push([seq, pageVisible]);
    },
    visible: () => isVisible,
  });
  return {
    bus,
    pongs,
    heartbeat,
    setVisible: (v: boolean) => {
      isVisible = v;
    },
  };
}

test('off holds no ping listener; local and above subscribe once', () => {
  const s = setup();
  assert.equal(s.bus.listeners(), 0, 'built off');
  s.heartbeat.setLevel('off');
  assert.equal(s.bus.listeners(), 0);
  for (const level of ['local', 'crash', 'error', 'all'] as const) {
    s.heartbeat.setLevel(level);
    assert.equal(s.bus.listeners(), 1, level);
    assert.equal(s.heartbeat.listening(), true);
  }

  s.heartbeat.setLevel('off');
  assert.equal(s.bus.listeners(), 0, 'unsubscribed on the switch to off');
  assert.equal(s.heartbeat.listening(), false);
  s.bus.send({ seq: 1, hostMonoNs: 5 });
  assert.deepEqual(s.pongs, []);
});

test('a ping gets its pong at once, in the handler, with the page visibility', () => {
  const s = setup();
  s.heartbeat.setLevel('local');
  s.bus.send({ seq: 7, hostMonoNs: 123 });
  assert.deepEqual(s.pongs, [[7, true]], 'answered before send returned');
  s.setVisible(false);
  s.bus.send({ seq: 8, hostMonoNs: 456 });
  assert.deepEqual(s.pongs, [
    [7, true],
    [8, false],
  ]);
});

test('data that is not a ping gets no pong', () => {
  const s = setup();
  s.heartbeat.setLevel('all');
  for (const data of [
    undefined,
    null,
    3,
    'ping',
    {},
    { seq: '1' },
    { seq: 0 },
    { seq: -1 },
    { seq: 1.5 },
    { seq: Number.MAX_VALUE },
  ]) {
    s.bus.send(data);
  }

  assert.deepEqual(s.pongs, []);
  assert.equal(pingSeq({ seq: 2 ** 53 - 1, hostMonoNs: 0 }), 2 ** 53 - 1);
});

test('a pong that throws or rejects is a missed sample, not an error', async () => {
  const bus = pingBus();
  let calls = 0;
  const heartbeat = createPageHeartbeat({
    pings: bus.pings,
    pong(seq) {
      calls++;
      if (seq === 1) {
        throw new Error('no host');
      }

      return { catch: (onRejected: (error: unknown) => unknown) => onRejected(new Error('gone')) };
    },
    visible: () => true,
  });
  heartbeat.setLevel('local');
  bus.send({ seq: 1, hostMonoNs: 0 });
  bus.send({ seq: 2, hostMonoNs: 0 });

  // A real rejected binding promise: an unhandled rejection would fail the run.
  const rejecting = createPageHeartbeat({
    pings: bus.pings,
    async pong() {
      calls++;
      throw new Error('gone');
    },
    visible: () => true,
  });
  rejecting.setLevel('local');
  bus.send({ seq: 3, hostMonoNs: 0 });
  await tick();
  assert.equal(calls, 4);
  rejecting.dispose();
});

test('dispose unsubscribes for good', () => {
  const s = setup();
  s.heartbeat.setLevel('local');
  s.heartbeat.dispose();
  assert.equal(s.bus.listeners(), 0);
  s.heartbeat.setLevel('all');
  assert.equal(s.bus.listeners(), 0);
});

test('Pong is a TelemetryClient method, which the binding tracer leaves out', () => {
  const pong = Object.values(BINDING_NAMES).filter((name) => name === 'TelemetryClient.Pong');
  assert.equal(pong.length, 1);
  assert.ok((DEFAULT_EXCLUDE as readonly string[]).includes('TelemetryClient'));
});

let booted: BootedTelemetry | undefined;
afterEach(async () => {
  await booted?.dispose();
  booted = undefined;
});

test('boot answers pings at the host level and holds no listener at off', async () => {
  const bus = pingBus();
  const pongs: number[] = [];
  let levelListener: ((state: unknown) => void) | undefined;
  let answer!: (state: unknown) => void;
  const read = new Promise<unknown>((resolve) => {
    answer = resolve;
  });
  const time = new FakeTime();
  booted = bootUiTelemetry({
    ingest: async () => undefined,
    levels: {
      read: async () => read,
      subscribe: (l) => {
        levelListener = l;
        return () => {
          levelListener = undefined;
        };
      },
    },
    heartbeat: {
      pings: bus.pings,
      pong: (seq) => {
        pongs.push(seq);
      },
      visible: () => true,
    },
    install: {
      env: new FakeEnv(time),
      clock: time,
      timers: time,
      fetchHost: { fetch: () => undefined },
    },
  });

  assert.equal(bus.listeners(), 0, 'off until the host answers');
  answer({ level: 'local', locked: false, source: 'settings' });
  await tick();
  assert.equal(bus.listeners(), 1);
  bus.send({ seq: 1, hostMonoNs: 0 });
  assert.deepEqual(pongs, [1]);

  levelListener?.({ level: 'off', locked: false, source: 'settings' });
  assert.equal(bus.listeners(), 0);
  bus.send({ seq: 2, hostMonoNs: 0 });
  assert.deepEqual(pongs, [1]);

  levelListener?.({ level: 'all', locked: false, source: 'settings' });
  assert.equal(bus.listeners(), 1);
  await booted.dispose();
  booted = undefined;
  assert.equal(bus.listeners(), 0, 'dispose lets the ping event go');
});
