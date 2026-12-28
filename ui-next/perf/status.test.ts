import { describe, expect, it } from 'vitest';
import {
  clientName,
  cpuCeiling,
  faceOf,
  formatBytes,
  formatClock,
  formatCount,
  formatFigure,
  parseStatus,
  processName,
  sameFace,
  stateOf,
  type WkPerfFace,
} from './status';
import { bootStatus, statusPayload } from './testing';

const live = (changes: Record<string, unknown> = {}) => {
  const parsed = parseStatus(statusPayload(changes));
  if (parsed === undefined) {
    throw new Error('the payload is a status');
  }

  return parsed;
};

describe('reading a status the host sent', () => {
  it('reads every field of a whole one', () => {
    const status = live({
      clients: [{ kind: 'wkperf', agent: 'wkperf-wails', conns: 2, sinceMs: 500 }],
      captures: [{ kind: 'cpu', startMs: 1000, durationMs: 30_000 }],
      processes: [
        { key: 'plugin:acme', role: 'plugin', name: 'acme', pid: 7, cpu: [1, 2.5], rss: [300.2] },
      ],
    });

    expect(status.seq).toBe(1);
    expect(status.uptimeMs).toBe(61_000);
    expect(status.trace).toEqual({
      bytes: 2048,
      events: 40,
      marks: 9,
      dropped: 0,
      rejected: 0,
      failed: false,
      rate: [1, 2, 3],
    });
    expect(status.clients).toEqual([
      { kind: 'wkperf', agent: 'wkperf-wails', conns: 2, sinceMs: 500 },
    ]);
    expect(status.captures).toEqual([{ kind: 'cpu', startMs: 1000, durationMs: 30_000 }]);
    expect(status.processes).toEqual([
      { key: 'plugin:acme', role: 'plugin', name: 'acme', pid: 7, cpu: [1, 2.5], rss: [300.2] },
    ]);
  });

  it('is not a status when it is not an object with a sequence number and a trace', () => {
    for (const value of [
      undefined,
      null,
      'status',
      7,
      [],
      {},
      { seq: 1 },
      { trace: {} },
      { seq: '1', trace: {} },
      { seq: 1, trace: [] },
    ]) {
      expect(parseStatus(value), JSON.stringify(value)).toBeUndefined();
    }
  });

  it("leaves out a list entry that is not what it should be, and keeps the list and the window's indicator", () => {
    const status = live({
      clients: [
        { kind: 'wkperf', conns: 1, sinceMs: 0 },
        { kind: 'telepathy', conns: 1 },
        'nobody',
        null,
      ],
      captures: [{ kind: 'webkit', startMs: 5, durationMs: 0 }, { kind: 'heap' }],
      processes: [
        { key: 'host', role: 'host', pid: 1, cpu: [1, 'x', Number.NaN, 3], rss: [] },
        { key: '', role: 'host' },
        { key: 'x', role: 'daemon' },
      ],
    });

    expect(status.clients.map((client) => client.kind)).toEqual(['wkperf']);
    expect(status.captures.map((capture) => capture.kind)).toEqual(['webkit']);
    expect(status.processes.map((process) => process.key)).toEqual(['host']);
    expect(status.processes[0]?.cpu).toEqual([1, 3]);
  });

  it('reads a number that is negative, not finite or not a number as zero, and never lets one into a draw', () => {
    const status = live({
      uptimeMs: -5,
      trace: {
        bytes: Number.NaN,
        events: 'many',
        marks: -1,
        dropped: Number.POSITIVE_INFINITY,
        rejected: null,
        failed: 'yes',
        rate: 'fast',
      },
    });

    expect(status.uptimeMs).toBe(0);
    expect(status.trace).toEqual({
      bytes: 0,
      events: 0,
      marks: 0,
      dropped: 0,
      rejected: 0,
      failed: false,
      rate: [],
    });
  });
});

describe('the face of the recorder', () => {
  it('is off with no recorder, whatever the host says', () => {
    expect(faceOf(undefined, live({ clients: [{ kind: 'pprof', conns: 1, sinceMs: 0 }] }))).toEqual(
      { state: 'off', health: 'ok', lost: [], clients: 0, captures: [] },
    );
  });

  it('is idle with a recorder and nothing running, before the first status and after it', () => {
    expect(faceOf(bootStatus, undefined)).toEqual({
      state: 'idle',
      health: 'ok',
      lost: [],
      clients: 0,
      captures: [],
    });
    expect(faceOf(bootStatus, live())).toEqual({
      state: 'idle',
      health: 'ok',
      lost: [],
      clients: 0,
      captures: [],
    });
  });

  it('is capturing while any capture runs, with the kinds in the order they started, and counts the clients', () => {
    const face = faceOf(
      bootStatus,
      live({
        clients: [
          { kind: 'wkperf', conns: 1, sinceMs: 0 },
          { kind: 'inspector', conns: 1, sinceMs: 0 },
        ],
        captures: [
          { kind: 'cpu', startMs: 1 },
          { kind: 'webkit', startMs: 2 },
        ],
      }),
    );

    expect(face).toEqual({
      state: 'capturing',
      health: 'ok',
      lost: [],
      clients: 2,
      captures: ['cpu', 'webkit'],
    });
  });

  it('is in attention when events were dropped or batches refused, and says which, and is in error when the trace stopped being written, which outranks it', () => {
    expect(faceOf(bootStatus, live({ trace: { dropped: 4 } }))).toMatchObject({
      health: 'attention',
      lost: ['dropped'],
    });
    expect(faceOf(bootStatus, live({ trace: { rejected: 1 } }))).toMatchObject({
      health: 'attention',
      lost: ['rejected'],
    });
    expect(faceOf(bootStatus, live({ trace: { dropped: 4, rejected: 1 } }))).toMatchObject({
      health: 'attention',
      lost: ['dropped', 'rejected'],
    });
    expect(faceOf(bootStatus, live({ trace: { dropped: 4, failed: true } })).health).toBe('error');
  });

  it('is the same face when nothing it draws changed, and a different one when anything did', () => {
    const base: WkPerfFace = {
      state: 'capturing',
      health: 'ok',
      lost: [],
      clients: 1,
      captures: ['cpu'],
    };

    expect(sameFace(base, { ...base, captures: ['cpu'] })).toBe(true);
    for (const changed of [
      { state: 'idle' },
      { health: 'attention' },
      { lost: ['dropped'] },
      { lost: ['rejected'] },
      { clients: 2 },
      { captures: ['cpu', 'trace'] },
      { captures: ['trace'] },
    ] as const) {
      expect(sameFace(base, { ...base, ...changed }), JSON.stringify(changed)).toBe(false);
    }

    expect(sameFace({ ...base, lost: ['dropped'] }, { ...base, lost: ['rejected'] })).toBe(false);
  });
});

describe('what the indicator says of its state', () => {
  it('names the state, then what is attached and what went wrong: a phrase and not a sentence', () => {
    expect(stateOf(faceOf(undefined, undefined))).toBe('off');
    expect(stateOf(faceOf(bootStatus, undefined))).toBe('idle');
    const busy = faceOf(
      bootStatus,
      live({
        clients: [
          { kind: 'wkperf', conns: 1, sinceMs: 0 },
          { kind: 'inspector', conns: 1, sinceMs: 0 },
        ],
        captures: [
          { kind: 'cpu', startMs: 1 },
          { kind: 'webkit', startMs: 2 },
        ],
        trace: { dropped: 1 },
      }),
    );
    expect(stateOf(busy)).toBe('capturing CPU and WebKit, 2 clients, events dropped');
    expect(
      stateOf(
        faceOf(
          bootStatus,
          live({ clients: [{ kind: 'pprof', conns: 1, sinceMs: 0 }], trace: { failed: true } }),
        ),
      ),
    ).toBe('idle, 1 client, trace write failed');
  });

  it('words a refused batch as a refused batch and not as a dropped event, and both when both happened', () => {
    expect(stateOf(faceOf(bootStatus, live({ trace: { rejected: 2 } })))).toBe(
      'idle, batches rejected',
    );
    expect(stateOf(faceOf(bootStatus, live({ trace: { dropped: 1, rejected: 2 } })))).toBe(
      'idle, events dropped, batches rejected',
    );
  });

  it('calls a client by its tool, and a process by its role or its plugin', () => {
    expect(clientName({ kind: 'wkperf', agent: 'Go-http-client' })).toBe('wkperf-wails');
    expect(clientName({ kind: 'pprof', agent: 'pprof' })).toBe('pprof');
    expect(clientName({ kind: 'inspector', agent: '' })).toBe('Inspector');
    expect(clientName({ kind: 'other', agent: 'curl' })).toBe('curl');
    expect(clientName({ kind: 'other', agent: '' })).toBe('Client');
    expect(processName({ role: 'host', name: '' })).toBe('Host');
    expect(processName({ role: 'plugin', name: 'gadgets' })).toBe('gadgets');
    expect(processName({ role: 'webcontent', name: '' })).toBe('WebContent');
    expect(processName({ role: 'gpu', name: '' })).toBe('GPU');
  });
});

describe('the numbers', () => {
  it('writes a size in the unit that keeps it short', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(812)).toBe('812 B');
    expect(formatBytes(12_595)).toBe('12.3 KiB');
    expect(formatBytes(150 * 1024)).toBe('150 KiB');
    expect(formatBytes(1_258_291)).toBe('1.2 MiB');
    expect(formatBytes(3 * 1024 ** 3)).toBe('3.0 GiB');
  });

  it('writes a span as minutes and seconds, and hours when there are some, and never a negative one', () => {
    expect(formatClock(7000)).toBe('0:07');
    expect(formatClock(754_000)).toBe('12:34');
    expect(formatClock(3_723_000)).toBe('1:02:03');
    expect(formatClock(-4000)).toBe('0:00');
  });

  it('separates thousands', () => {
    expect(formatCount(4512)).toBe('4,512');
    expect(formatCount(12.6)).toBe('13');
  });

  it('writes a load or a rate with a decimal below ten, so that a quiet process is not zero, and whole above', () => {
    expect(formatFigure(0.4)).toBe('0.4');
    expect(formatFigure(0)).toBe('0');
    expect(formatFigure(0.04)).toBe('0');
    expect(formatFigure(3)).toBe('3');
    expect(formatFigure(3.46)).toBe('3.5');
    expect(formatFigure(9.96)).toBe('10');
    expect(formatFigure(12.4)).toBe('12');
    expect(formatFigure(1204.5)).toBe('1,205');
    expect(formatFigure(-3)).toBe('0');
  });

  it('draws a load against one core, or the next hundred above its peak when a process uses more', () => {
    expect(cpuCeiling([])).toBe(100);
    expect(cpuCeiling([3, 99])).toBe(100);
    expect(cpuCeiling([100])).toBe(100);
    expect(cpuCeiling([40, 150])).toBe(200);
    expect(cpuCeiling([201])).toBe(300);
  });
});
