import { addressKey, type FindingsV1, type FindingV1, type GraphResourceTarget } from '@omniviewdev/runtime/ui/v2';
import type { Check, ChecksAnswer, CoverageAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { withLimit } from '../problems/reading';
import type { HostProblems } from '../problems/store';
import type { FindingApi } from './api';
import { unjudged } from './coverage';
import { followed, readSubject, type Followed } from './subject';
import { FINDING_KEY } from './words';

// What a plugin's page is told of the findings of one of its own objects (`ctx.findings`): what the Findings section of the object's page reads, narrowed to the checks of the plugin. An answer is made of the members it names and nothing else of a row,
// and a finding's detail, which holds its evidence, is never asked for.

const LOADING: FindingsV1 = Object.freeze({ state: 'loading' });
const UNAVAILABLE: FindingsV1 = Object.freeze({ state: 'unavailable' });

/** Whether a check of these types, written as a check writes its target, judges `type`: the host's rule. */
const judges = (pattern: string, type: string): boolean => pattern === '*' || pattern === type || (pattern.endsWith('/*') && type.startsWith(pattern.slice(0, -1)));

const findingOf = (row: Row): FindingV1 => Object.freeze({
  id: row.key.slice(FINDING_KEY.length),
  check: row.labels?.check ?? '',
  severity: row.severity as FindingV1['severity'],
  sentence: row.title,
  stale: row.stale === true,
  ...(row.subject.part ? { part: Object.freeze({ kind: row.subject.part.kind, name: row.subject.part.name }) } : {}),
  firstSeen: row.firstSeen,
  lastSeen: row.lastSeen,
});

/** Of the checks of the plugin that judge the type: how many are known not to have judged the object, and whether one has not judged the type yet. */
function judgement(coverage: CoverageAnswer, checks: readonly Check[], type: string, found: ReadonlySet<string>): { readonly missed: number; readonly pending: boolean } {
  const rows = coverage.rows.filter((row) => row.type === type && checks.some((check) => check.id === row.check));
  const stopped = new Set(coverage.quarantines.map((one) => one.check));
  const skipped = new Set(coverage.skipped.find((one) => one.type === type)?.checks);
  let missed = unjudged({ ...coverage, rows }, type, found);
  let pending = false;
  for (const { id, refusals } of checks) {
    if (found.has(id)) {
      continue;
    }

    const row = rows.find((each) => each.check === id);
    // A check with no row has not had its turn, unless something keeps it from one; a row of a first pass says so itself.
    if (row === undefined && (stopped.has(id) || skipped.has(id) || refusals?.includes('params'))) {
      missed += 1;
    } else if (row === undefined || (row.first === true && !row.quarantined && row.refused.length === 0)) {
      pending = true;
    }
  }

  return { missed, pending };
}

/** One object as the host is asked about it. */
type Asked = { readonly plugin: string; readonly connection: string; readonly type: string; readonly addressKey: string };

/** What every object of a connection needs of it: what its checks cover, and which checks there are. */
type OfConnection = readonly [CoverageAnswer | null, ChecksAnswer | null];

const reads = new WeakMap<FindingApi, Map<string, () => Promise<OfConnection>>>();

/**
 * The read of a connection that all its objects share: at most one is out and one waits, so whoever asks is answered by a read that began after it asked, and all who ask meanwhile by the same one. Nothing of an answer is kept.
 */
function readOfConnection(api: FindingApi, plugin: string, connection: string): () => Promise<OfConnection> {
  let held = reads.get(api);
  if (held === undefined) {
    held = new Map();
    reads.set(api, held);
  }

  const key = JSON.stringify([plugin, connection]);
  let shared = held.get(key);
  if (shared === undefined) {
    let out: Promise<unknown> = Promise.resolve();
    let next: Promise<OfConnection> | undefined;
    const read = async (): Promise<OfConnection> => {
      await out;
      next = undefined;
      const answered = Promise.all([
        api.coverage(JSON.stringify({ plugin, connection })),
        // No document of a check: a page is told none, and they are large.
        api.checks(JSON.stringify({ plugin, connection, withoutDocs: true })),
      ]);
      // A read that never answers holds back the next one no longer than it may.
      out = withLimit(answered).catch(() => undefined);
      return answered;
    };

    shared = async () => (next ??= read());
    held.set(key, shared);
  }

  return shared;
}

async function readObject(api: FindingApi, object: Asked): Promise<FindingsV1> {
  const { plugin, connection, type } = object;
  const both = readOfConnection(api, plugin, connection)();
  const [{ findings, coverage, gap }, [, listed]] = await Promise.all([readSubject(api, object, both.then(([covered]) => covered)), both]);
  if (listed === null) {
    throw new Error('The host did not answer.');
  }

  const own = new Set(listed.checks.map((check) => check.id));
  const ofPlugin = findings.filter((row) => own.has(row.labels?.check ?? ''));
  const open = Object.freeze(ofPlugin.filter((row) => row.state === 'open').map(findingOf));
  const checks = listed.checks.filter((check) => check.enabled && !check.refusals?.includes('provider') && judges(check.type, type));
  const { missed, pending } = judgement(coverage, checks, type, new Set(ofPlugin.map((row) => row.labels?.check ?? '')));
  // The words are those the host answers agents with.
  const why = gap?.reason ?? (checks.length === 0 ? 'no-check' : pending ? 'not-yet' : missed >= checks.length ? 'could-not-judge' : undefined);
  return Object.freeze(why === undefined
    ? { state: 'ready', checked: true, couldNotJudge: missed, findings: open }
    : { state: 'ready', checked: false, why, findings: open });
}

/** The views of the objects that are read now, of each window. */
const views = new WeakMap<HostProblems, Map<string, { readonly view: Followed<FindingsV1>; listeners: number }>>();

/** What the host is asked for a target, or nothing where the handle of `plugin` answers none: another plugin's resource, an address that the host would refuse, or a window with no list of problems. */
function askedOf(host: HostProblems, plugin: string, { pluginID, route, reference }: GraphResourceTarget): Asked | undefined {
  const key = addressKey(reference.address);
  return pluginID !== plugin || key === undefined || host.api === undefined ? undefined : { plugin, connection: route.connection, type: reference.address.type, addressKey: key };
}

/** Reads the object and follows its changes until the function it answers is called; readers of one object share one read, and the last to leave ends it. */
export function watchObject(host: HostProblems, plugin: string, target: GraphResourceTarget, listener: () => void): () => void {
  const object = askedOf(host, plugin, target);
  if (object === undefined) {
    // The reader was told "loading" before this code had come.
    listener();
    return () => undefined;
  }

  let held = views.get(host);
  if (held === undefined) {
    held = new Map();
    views.set(host, held);
  }

  const key = JSON.stringify(object);
  let entry = held.get(key);
  if (entry === undefined) {
    // A read that failed keeps nothing: what was shown may be of an access that has ended.
    entry = { view: followed(host, LOADING, async (api) => readObject(api, object), () => UNAVAILABLE), listeners: 0 };
    held.set(key, entry);
  }

  const { view } = entry;
  entry.listeners += 1;
  const stop = view.subscribe(listener);
  // The reader was told "loading" before this code had come.
  listener();
  return () => {
    stop();
    entry.listeners -= 1;
    if (entry.listeners === 0) {
      held.delete(key);
    }
  };
}

export function objectSnapshot(host: HostProblems, plugin: string, target: GraphResourceTarget): FindingsV1 | undefined {
  const object = askedOf(host, plugin, target);
  return object === undefined ? UNAVAILABLE : views.get(host)?.get(JSON.stringify(object))?.view.getSnapshot();
}
