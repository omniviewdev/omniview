import type { IconName } from '@omniviewdev/kit';

// What the profiling indicator knows of the host's recorder, and how it is read. The host (`internal/wkperf/live.go`) tells the window its status on an event; this is the page's side of that shape, the rules that make a status of
// whatever arrives, and the words, numbers and states the indicator draws from it. Host only, and only in the profiling build: no shared module exports it and no plugin reads it.

/** What the host's boot script tells the page of its recorder (`internal/wkperf/boot.js`), at load: never the token that opens the profiling listener. */
export type WkPerfStatus = {
  /** The NDJSON file the host writes its trace to. */
  readonly trace: string;
  /** The loopback origin of the profiling listener, or empty when the host launched with no `OMNIVIEW_WKPERF_READY`. */
  readonly listener: string;
  /** Whether the native Inspector was asked for at launch: a privileged channel into the page, which a person looking at this window should know is on. */
  readonly inspector: boolean;
};

export type WkPerfClientKind = 'wkperf' | 'pprof' | 'inspector' | 'other';
export type WkPerfCaptureKind = 'cpu' | 'trace' | 'webkit';
export type WkPerfProcessRole = 'host' | 'plugin' | 'webcontent' | 'gpu';

/** The recorder's live status, as the host sends it. Times are milliseconds on the recorder's own clock, so a duration is the difference of two of them. */
export type WkPerfLive = {
  /** Numbers the statuses the host handed out: the newest wins when two arrive out of order. */
  readonly seq: number;
  /** The age of the recorder: the time since the trace was opened. */
  readonly uptimeMs: number;
  readonly trace: {
    readonly bytes: number;
    readonly events: number;
    readonly marks: number;
    /** The events the page's own queue overflowed. */
    readonly dropped: number;
    /** The batches the host refused as invalid. */
    readonly rejected: number;
    /** A write to the trace failed: nothing is recorded after it. */
    readonly failed: boolean;
    /** The events written each second over the last minute, the newest last. */
    readonly rate: readonly number[];
  };
  readonly clients: readonly WkPerfClient[];
  readonly captures: readonly WkPerfCapture[];
  readonly processes: readonly WkPerfProcess[];
};

export type WkPerfClient = {
  readonly kind: WkPerfClientKind;
  /** The program's name as its User-Agent gives it. */
  readonly agent: string;
  /** How many connections it holds open. */
  readonly conns: number;
  readonly sinceMs: number;
};

export type WkPerfCapture = {
  readonly kind: WkPerfCaptureKind;
  readonly startMs: number;
  /** The length that was asked for, or zero when the capture runs until its client stops it. */
  readonly durationMs: number;
};

export type WkPerfProcess = {
  readonly key: string;
  readonly role: WkPerfProcessRole;
  /** The plugin's id; the other roles have none. */
  readonly name: string;
  readonly pid: number;
  /** Percent of one core over the last minute, the newest last. */
  readonly cpu: readonly number[];
  /** Resident memory in MiB over the last minute, the newest last. */
  readonly rss: readonly number[];
};

const CLIENT_KINDS: readonly string[] = ['wkperf', 'pprof', 'inspector', 'other'];
const CAPTURE_KINDS: readonly string[] = ['cpu', 'trace', 'webkit'];
const PROCESS_ROLES: readonly string[] = ['host', 'plugin', 'webcontent', 'gpu'];

type Json = Readonly<Record<string, unknown>>;

const isObject = (value: unknown): value is Json => typeof value === 'object' && value !== null && !Array.isArray(value);
const count = (value: unknown): number => (typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : 0);
const text = (value: unknown): string => (typeof value === 'string' ? value : '');
const numbers = (value: unknown): readonly number[] => (Array.isArray(value) ? value.filter((entry): entry is number => typeof entry === 'number' && Number.isFinite(entry)) : []);
const records = (value: unknown): readonly Json[] => (Array.isArray(value) ? value.filter(isObject) : []);

/**
 * The status in what arrived, or `undefined` when it is not one: the payload is the host's, but the page reads it as data. A list entry that is not what it should be is left out and its list kept, so a field the host adds
 * later, or one it gets wrong, loses that entry and never the window's indicator.
 */
export function parseStatus(value: unknown): WkPerfLive | undefined {
  if (!isObject(value) || typeof value.seq !== 'number' || !isObject(value.trace)) {
    return undefined;
  }

  const { trace } = value;
  return {
    seq: count(value.seq),
    uptimeMs: count(value.uptimeMs),
    trace: {
      bytes: count(trace.bytes),
      events: count(trace.events),
      marks: count(trace.marks),
      dropped: count(trace.dropped),
      rejected: count(trace.rejected),
      failed: trace.failed === true,
      rate: numbers(trace.rate),
    },
    clients: records(value.clients)
      .filter((client) => CLIENT_KINDS.includes(text(client.kind)))
      .map((client) => ({ kind: text(client.kind) as WkPerfClientKind, agent: text(client.agent), conns: count(client.conns), sinceMs: count(client.sinceMs) })),
    captures: records(value.captures)
      .filter((capture) => CAPTURE_KINDS.includes(text(capture.kind)))
      .map((capture) => ({ kind: text(capture.kind) as WkPerfCaptureKind, startMs: count(capture.startMs), durationMs: count(capture.durationMs) })),
    processes: records(value.processes)
      .filter((process) => PROCESS_ROLES.includes(text(process.role)) && text(process.key) !== '')
      .map((process) => ({ key: text(process.key), role: text(process.role) as WkPerfProcessRole, name: text(process.name), pid: count(process.pid), cpu: numbers(process.cpu), rss: numbers(process.rss) })),
  };
}

/** The states of the profiling indicator: not recording (the overhead control), a recorder that is ready, and a recorder with a capture running. */
export type WkPerfState = 'off' | 'idle' | 'capturing';

/** Whether the recorder lost anything: nothing, events it was sent and could not keep, or the trace itself. */
export type WkPerfHealth = 'ok' | 'attention' | 'error';

/** What the recorder lost, as the bar words it: events the page's own queue overflowed, and batches the host refused as invalid. */
export type WkPerfLoss = 'dropped' | 'rejected';

/** What the status bar draws: a few facts, so that it is told only when one of them changes. */
export type WkPerfFace = {
  readonly state: WkPerfState;
  readonly health: WkPerfHealth;
  /** What was lost, in the order the name words it. The trace failing is `health: 'error'` and is not in it. */
  readonly lost: readonly WkPerfLoss[];
  /** The programs attached to the host's listener and its Inspector. */
  readonly clients: number;
  readonly captures: readonly WkPerfCaptureKind[];
};

/** The face of the recorder, from what the host told at load (`undefined`: it launched with no controls) and from its newest status. */
export function faceOf(boot: WkPerfStatus | undefined, live: WkPerfLive | undefined): WkPerfFace {
  if (boot === undefined) {
    return { state: 'off', health: 'ok', lost: [], clients: 0, captures: [] };
  }

  const captures = live?.captures.map((capture) => capture.kind) ?? [];
  const lost: WkPerfLoss[] = [];
  if (live !== undefined && live.trace.dropped > 0) {
    lost.push('dropped');
  }

  if (live !== undefined && live.trace.rejected > 0) {
    lost.push('rejected');
  }

  const health: WkPerfHealth = live?.trace.failed === true ? 'error' : lost.length > 0 ? 'attention' : 'ok';
  return { state: captures.length > 0 ? 'capturing' : 'idle', health, lost, clients: live?.clients.length ?? 0, captures };
}

/** Two faces that draw the same: nothing of the bar needs to change. */
export function sameFace(a: WkPerfFace, b: WkPerfFace): boolean {
  return (
    a.state === b.state &&
    a.health === b.health &&
    a.clients === b.clients &&
    a.lost.length === b.lost.length &&
    a.lost.every((loss, index) => loss === b.lost[index]) &&
    a.captures.length === b.captures.length &&
    a.captures.every((kind, index) => kind === b.captures[index])
  );
}

/** What a client is called: the tool's own name where the host knows it, else the program's. */
export function clientName(client: Pick<WkPerfClient, 'kind' | 'agent'>): string {
  switch (client.kind) {
    case 'wkperf':
      return 'wkperf-wails';
    case 'pprof':
      return 'pprof';
    case 'inspector':
      return 'Inspector';
    case 'other':
      return client.agent === '' ? 'Client' : client.agent;
  }
}

/** What a capture is called. */
export const CAPTURE_NAMES: Readonly<Record<WkPerfCaptureKind, string>> = { cpu: 'CPU', trace: 'Trace', webkit: 'WebKit' };

/** The glyph of each capture, in the bar and in the panel. */
export const CAPTURE_GLYPHS: Readonly<Record<WkPerfCaptureKind, IconName>> = { cpu: 'cpu', trace: 'waypoints', webkit: 'globe' };

/** The glyph of each kind of client: a command-line tool, a reader of profiles, the native Inspector, anything else. None is the glyph of a capture: the Inspector client is an eye, and the capture of the WebKit timeline is the globe. */
export const CLIENT_GLYPHS: Readonly<Record<WkPerfClientKind, IconName>> = { wkperf: 'square-terminal', pprof: 'gauge', inspector: 'eye', other: 'plug' };

/** What a process is called: a plugin by its id, the others by their role. */
export function processName(process: Pick<WkPerfProcess, 'role' | 'name'>): string {
  switch (process.role) {
    case 'host':
      return 'Host';
    case 'plugin':
      return process.name === '' ? 'Plugin' : process.name;
    case 'webcontent':
      return 'WebContent';
    case 'gpu':
      return 'GPU';
  }
}

const LOSS_WORDS: Readonly<Record<WkPerfLoss, string>> = { dropped: 'events dropped', rejected: 'batches rejected' };

/**
 * What the indicator says of its state, for assistive technology after its name and in the tip: the state in a word, then what is attached and what went wrong, a phrase and not a sentence ("capturing CPU and WebKit, 2 clients,
 * events dropped").
 */
export function stateOf(face: WkPerfFace): string {
  if (face.state === 'off') {
    return 'off';
  }

  const parts = [face.state === 'capturing' ? `capturing ${face.captures.map((kind) => CAPTURE_NAMES[kind]).join(' and ')}` : 'idle'];
  if (face.clients > 0) {
    parts.push(`${String(face.clients)} ${face.clients === 1 ? 'client' : 'clients'}`);
  }

  if (face.health === 'error') {
    parts.push('trace write failed');
  }

  parts.push(...face.lost.map((loss) => LOSS_WORDS[loss]));
  return parts.join(', ');
}

/** The tip of the indicator: its name, then its state ("Profiling, capturing CPU, 2 clients"; "Profiling off"). */
export function labelOf(face: WkPerfFace): string {
  return face.state === 'off' ? 'Profiling off' : `Profiling, ${stateOf(face)}`;
}

const UNITS = ['B', 'KiB', 'MiB', 'GiB'] as const;

/** A size in bytes: "812 B", "12.3 KiB", "1.2 MiB". */
export function formatBytes(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024;
    unit += 1;
  }

  return unit === 0 ? `${String(Math.round(value))} B` : `${value.toFixed(value < 100 ? 1 : 0)} ${UNITS[unit] ?? ''}`;
}

/** A whole number with its thousands separated: "4,512". */
export function formatCount(value: number): string {
  return Math.round(value).toLocaleString('en-US');
}

/** A load or a rate: one decimal below ten and whole above, so that a quiet process is not zero: "0.4", "3", "12", "1,204". */
export function formatFigure(value: number): string {
  const figure = Math.max(0, value);
  return figure >= 10 ? Math.round(figure).toLocaleString('en-US') : (Math.round(figure * 10) / 10).toLocaleString('en-US', { maximumFractionDigits: 1 });
}

/** The top of a CPU line: 100, one core, or the next hundred above the highest sample, so that a process that runs on several cores is not clipped. */
export const cpuCeiling = (values: readonly number[]): number => Math.max(100, Math.ceil(Math.max(0, ...values) / 100) * 100);

/** A span of time: "0:07", "12:34", "1:02:03". */
export function formatClock(ms: number): string {
  const total = Math.max(0, Math.floor(ms / 1000));
  const seconds = String(total % 60).padStart(2, '0');
  const minutes = Math.floor(total / 60) % 60;
  const hours = Math.floor(total / 3600);
  return hours > 0 ? `${String(hours)}:${String(minutes).padStart(2, '0')}:${seconds}` : `${String(minutes)}:${seconds}`;
}

/** The newest sample of a series, or none. */
export const latest = (values: readonly number[]): number | undefined => values[values.length - 1];
