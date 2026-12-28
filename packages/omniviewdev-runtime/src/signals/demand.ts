// What a table's demand is, apart from what reads it: which cells are mounted, when that is published, what the host is asked for, and which cells still await an answer. `useTableSignalDemand` uses it.

import type { HostRecord } from '../resource/v2/host';
import { targetIdentity } from '../hooks/metric/targetIdentity';
import type { MetricTarget } from '../hooks/metric/types';

/** Cell demand publishes once it has been still for this long... */
const QUIET_MS = 120;
/** ...and never later than this after its first unpublished change, so continuous scrolling still publishes. */
const MAX_WAIT_MS = 250;

const targetsByRecord = new WeakMap<HostRecord, MetricTarget>();
/** The target an admitted record asks the host for: its host token, reference and route, never anything reconstructed from a body. */
export function targetOf(record: HostRecord): MetricTarget {
  let target = targetsByRecord.get(record);
  if (!target) {
    target = { token: record.key, reference: record.record.reference, route: record.route };
    targetsByRecord.set(record, target);
  }
  return target;
}
/** Admitted resource identity, incarnation included. A recreated resource keeps its host token, never its samples. */
export const identityOf = (record: HostRecord): string => targetIdentity(targetOf(record));

/** Mounted bodies at one publication, each with the admitted record the table held for it then. */
export interface PublishedDemand {
  readonly members: ReadonlyMap<object, HostRecord | undefined>;
  /** Plugin, connection and resource type that admitted those records. */
  readonly owner: string;
}
export const NO_DEMAND: PublishedDemand = Object.freeze({
  members: new Map<object, HostRecord | undefined>(),
  owner: '',
});
const NO_RECORDS = new WeakMap<object, HostRecord>();

function samePublished(a: PublishedDemand, b: PublishedDemand): boolean {
  if (!a.members.size || !b.members.size) return a.members.size === b.members.size;
  if (a.owner !== b.owner || a.members.size !== b.members.size) return false;
  for (const [body, record] of b.members) {
    if (!a.members.has(body)) return false;
    const held = a.members.get(body);
    if (held === record) continue;
    // A refreshed record object for the same membership and incarnation changes nothing.
    if (!held || !record || held.key !== record.key || identityOf(held) !== identityOf(record))
      return false;
  }
  return true;
}

const now = (): number => (typeof performance === 'undefined' ? Date.now() : performance.now());

/**
 * Mounted-cell registry and its bounded publication. One timer at most is outstanding, and only while the owning hook is attached. React cleans a parent up before its cells, so a cell that cleans up after its owner must not arm one; a StrictMode replay
 * re-arms the demand that was still unpublished when the owner attaches again.
 */
export class DemandRegistry {
  private readonly mounted = new Map<object, number>();
  private readonly publish: (demand: PublishedDemand) => void;
  private latest: { records: WeakMap<object, HostRecord>; owner: string } | undefined;
  private published = NO_DEMAND;
  private attached = false;
  private pending = false;
  private timer: number | undefined;
  private firstTouch = 0;
  private lastTouch = 0;

  constructor(publish: (demand: PublishedDemand) => void) {
    this.publish = publish;
  }

  register = (body: object): (() => void) => {
    const count = this.mounted.get(body) ?? 0;
    this.mounted.set(body, count + 1);
    if (!count) this.touch();
    let registered = true;
    return () => {
      if (!registered) return;
      registered = false;
      const remaining = (this.mounted.get(body) ?? 1) - 1;
      if (remaining > 0) this.mounted.set(body, remaining);
      else {
        this.mounted.delete(body);
        this.touch();
      }
    };
  };

  /** The table's current admitted membership. Published demand keeps its own records until the next publication. */
  retarget(records: WeakMap<object, HostRecord>, owner: string) {
    this.latest = { records, owner };
    if (!samePublished(this.published, this.snapshot())) this.touch();
  }

  attach(): () => void {
    this.attached = true;
    if (this.pending) this.arm();
    return () => {
      this.attached = false;
      this.disarm();
    };
  }

  private snapshot(): PublishedDemand {
    if (!this.mounted.size) return NO_DEMAND;
    const { records, owner } = this.latest ?? { records: NO_RECORDS, owner: '' };
    const members = new Map<object, HostRecord | undefined>();
    for (const body of this.mounted.keys()) members.set(body, records.get(body));
    return { members, owner };
  }

  private touch() {
    this.pending = true;
    this.arm();
  }

  private arm() {
    if (!this.attached) return;
    // A burst costs one timer, not a clear and a set per touch: the timer is left running and re-checks what is due when it fires.
    this.lastTouch = now();
    if (this.timer === undefined) {
      this.firstTouch = this.lastTouch;
      this.timer = window.setTimeout(this.settle, QUIET_MS);
    }
  }

  /** Publishes once QUIET_MS have passed since the last touch, or MAX_WAIT_MS since the first; else waits out the rest. */
  private settle = () => {
    const remaining = Math.min(this.lastTouch + QUIET_MS, this.firstTouch + MAX_WAIT_MS) - now();
    if (remaining <= 0) {
      this.flush();
      return;
    }
    this.timer = window.setTimeout(this.settle, remaining);
  };

  private disarm() {
    window.clearTimeout(this.timer);
    this.timer = undefined;
  }

  private flush = () => {
    this.disarm();
    this.pending = false;
    const next = this.snapshot();
    if (samePublished(this.published, next)) return;
    this.published = next;
    this.publish(next);
  };
}

/** What the host is asked for: each admitted record once, under its host token. */
export interface AdmittedTargets {
  readonly targets: readonly MetricTarget[];
  /** Host token to the admitted identity it is requested under. */
  readonly requested: ReadonlyMap<string, string>;
}

/**
 * The current map answers first. A body it has dropped keeps the record it was published with
 * until the next publication, but never for another owner's table.
 */
export function resolveTargets(
  published: PublishedDemand,
  records: WeakMap<object, HostRecord>,
  owner: string,
): AdmittedTargets {
  const resolved: MetricTarget[] = [];
  const requested = new Map<string, string>();
  for (const [body, retained] of published.members) {
    const record = records.get(body) ?? (published.owner === owner ? retained : undefined);
    if (!record || requested.has(record.key)) continue;
    const target = targetOf(record);
    resolved.push(target);
    requested.set(record.key, targetIdentity(target));
  }
  return { targets: resolved, requested };
}

/** Equal when the host would be asked for the same tokens and identities, whichever record objects carry them. */
export function sameTargets(a: AdmittedTargets, b: AdmittedTargets): boolean {
  if (a === b) return true;
  if (a.targets.length !== b.targets.length) return false;
  return a.targets.every(
    (target, index) =>
      target === b.targets[index] ||
      (target.token === b.targets[index]?.token &&
        targetIdentity(target) === targetIdentity(b.targets[index] as MetricTarget)),
  );
}

/**
 * The request whose answer completed last, kept as the cells it covered: each admitted target, by host
 * token and admitted identity, under each value it selected. Requests for other targets or values leave
 * those cells answered, so a cell answered without a sample does not load again because its neighbours
 * changed. The next request to complete replaces it, so only one request's cells are ever held and a
 * target that left the table is forgotten.
 */
export interface AnsweredRequest {
  /** The request in canonical form: its scope, selection and requested targets. */
  readonly key: string;
  /** What it was made under. Nothing answered carries across another. */
  readonly scope: string;
  readonly requested: ReadonlyMap<string, string>;
  readonly selected: ReadonlySet<string>;
}

/** Everything a cell's answer derives from; replaced as a whole when any part changes. */
export interface CellInputs<Sample> {
  readonly recordsByBody: WeakMap<object, HostRecord>;
  readonly requested: ReadonlyMap<string, string>;
  readonly metrics: ReadonlyMap<string, ReadonlyMap<string, Sample>>;
  readonly selected: ReadonlySet<string>;
  readonly allowed: boolean;
  readonly loading: boolean;
  /** The last completed request, when it was made under the table's current scope. */
  readonly answered: AnsweredRequest | null;
  readonly error: unknown;
}

/**
 * The host token a body's samples are read under. A recreated resource keeps its token, so it is
 * withheld while the only samples held under it belong to the previous incarnation.
 */
export function tokenOf(
  record: HostRecord,
  requested: ReadonlyMap<string, string>,
  metrics: ReadonlyMap<string, unknown>,
): string | undefined {
  const held = requested.get(record.key);
  return held !== undefined && held !== identityOf(record) && metrics.has(record.key)
    ? undefined
    : record.key;
}

/** The sample held for one admitted record and value, unless its token is withheld. */
export function sampleOf<Sample>(
  inputs: CellInputs<Sample>,
  record: HostRecord,
  id: string,
): Sample | undefined {
  const token = tokenOf(record, inputs.requested, inputs.metrics);
  return token === undefined ? undefined : inputs.metrics.get(token)?.get(id);
}

/** Whether a completed request answered any cell the table currently asks for. */
export function answersAny(
  answered: AnsweredRequest | null,
  requested: ReadonlyMap<string, string>,
  selected: ReadonlySet<string>,
): boolean {
  if (answered === null) return false;
  let chosen = false;
  for (const id of selected) {
    if (answered.selected.has(id)) {
      chosen = true;
      break;
    }
  }
  if (!chosen) return false;
  for (const [token, identity] of requested) {
    if (answered.requested.get(token) === identity) return true;
  }
  return false;
}

/**
 * Whether the cell of one admitted record still awaits its first answer for a value. A completed
 * request answers it when it asked for this host token under this admitted identity, and this value.
 */
export function isAwaiting<Sample>(
  inputs: CellInputs<Sample>,
  record: HostRecord,
  hasSample: boolean,
  id: string,
): boolean {
  if (inputs.error || !inputs.selected.has(id) || hasSample) return false;
  if (inputs.loading) return true;
  if (!inputs.allowed) return false;
  const identity = identityOf(record);
  const { answered } = inputs;
  const isAnswered =
    answered !== null &&
    answered.selected.has(id) &&
    answered.requested.get(record.key) === identity;
  return inputs.requested.get(record.key) !== identity || !isAnswered;
}
