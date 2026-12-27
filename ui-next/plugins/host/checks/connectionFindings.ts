import type { ConnectionFindingsOfV1, ConnectionFindingsV1, ConnectionFindingV1, NotCheckedV1 } from '@omniviewdev/runtime/ui/v2';
import type { Check, CoverageAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { HostProblems } from '../problems/store';
import type { FindingApi } from './api';
import { judges, readOfConnection } from './objectFindings';
import { followed, sharedViews } from './subject';
import { FINDING_KEY } from './words';

// What a plugin's page is told of the findings on a connection (`ctx.findings.connection`): one search of the list of problems, which the host narrows to what the plugin's own checks found there, and the coverage that the objects' readers share.

const LOADING: ConnectionFindingsV1 = Object.freeze({ state: 'loading' });
const UNAVAILABLE: ConnectionFindingsV1 = Object.freeze({ state: 'unavailable' });

/** The open findings, the notes and what is only not known left out. */
const QUERY = 'is:open severity:>=warning -is:unknown';
const ROWS = 200;

const findingOf = (row: Row): ConnectionFindingV1 => {
  const { plugin, connection, reference } = row.subject;
  const members = row.members ?? 1;
  return Object.freeze({
    id: members > 1 ? row.group! : row.key.slice(FINDING_KEY.length),
    check: row.labels?.check ?? '',
    title: row.label ?? '',
    severity: row.severity as ConnectionFindingV1['severity'],
    sentence: row.title,
    name: (members > 1 ? row.labels?.owner : undefined) ?? row.targetName ?? '',
    ...(plugin !== undefined && connection !== undefined && reference ? { target: Object.freeze({ pluginID: plugin, route: Object.freeze({ connection }), reference }) as ConnectionFindingV1['target'] } : {}),
    members,
    stale: row.stale === true,
  });
};

/** Why a type was not checked, or not all of it, by the plugin's checks that are on; nothing where all of them judged it. */
function whyOf(coverage: CoverageAnswer, checks: readonly Check[], type: string): string | undefined {
  // No check of the plugin on it is on: a person's check can keep the type on.
  if (checks.length === 0 || coverage.turnedOff.includes(type)) {
    return 'turned-off';
  }

  const unread = coverage.types.find((one) => one.type === type)?.reason;
  if (unread !== undefined) {
    return unread;
  }

  const skipped = new Set(coverage.skipped.find((one) => one.type === type)?.checks);
  let pending = false;
  let stopped = false;
  let undecided = false;
  let nothing = 0;
  for (const { id, refusals } of checks) {
    const row = coverage.rows.find((one) => one.type === type && one.check === id);
    const quarantined = row?.quarantined === true || coverage.quarantines.some((one) => one.check === id);
    stopped ||= quarantined;
    if (row === undefined) {
      // A check with no row has not had its turn, unless something keeps it from one.
      if (quarantined || skipped.has(id) || refusals?.includes('params')) {
        nothing += 1;
      } else {
        pending = true;
      }

      continue;
    }

    const unknown = Object.values(row.unknown).some((count) => (count ?? 0) > 0);
    pending ||= row.first === true && !quarantined && row.refused.length === 0;
    undecided ||= unknown || row.refused.length > 0;
    if (quarantined || row.refused.length > 0 || (row.cleared === 0 && (row.fired ?? 0) === 0 && (row.skipped > 0 || unknown))) {
      nothing += 1;
    }
  }

  return pending ? 'not-yet' : nothing > 0 && nothing === checks.length ? 'could-not-judge' : stopped ? 'quarantined' : undecided ? 'undecided' : undefined;
}

/** The types of the plugin's checks that were not checked, in the order of their ids, so that the list does not move between two reads. */
function notCheckedOf(coverage: CoverageAnswer, checks: readonly Check[]): readonly NotCheckedV1[] {
  const on = checks.filter((check) => check.enabled);
  const types = new Set([
    ...checks.map((check) => check.type).filter((type) => !type.includes('*')),
    ...[...coverage.types.map((one) => one.type), ...coverage.rows.map((one) => one.type), ...coverage.turnedOff].filter((type) => checks.some((check) => judges(check.type, type))),
  ]);
  return Object.freeze([...types].sort().flatMap((type) => {
    const why = whyOf(coverage, on.filter((check) => judges(check.type, type)), type);
    return why === undefined ? [] : [Object.freeze({ type, why })];
  }));
}

async function readConnection(api: FindingApi, plugin: string, { connection, scope }: ConnectionFindingsOfV1): Promise<ConnectionFindingsV1> {
  // The coverage first: a list read before it could lack what the checks have found by the time they say they have checked.
  const [coverage, listed] = await readOfConnection(api, plugin, connection)();
  const answer = await api.search(JSON.stringify({ query: QUERY, cursor: '', limit: ROWS, fold: true, checksOf: { plugin, connection }, ...(scope ? { scope } : {}) }));
  if (answer === null || coverage === null || listed === null) {
    throw new Error('The host did not answer.');
  }

  const found = { total: answer.total, findings: Object.freeze(answer.rows.map(findingOf)) };
  const checks = listed.checks.filter((check) => !check.refusals?.includes('provider'));
  const { off, unread = '' } = coverage;
  const why = off ? 'off' : unread !== '' ? unread : checks.length === 0 ? 'no-check' : undefined;
  const notChecked = why === undefined ? notCheckedOf(coverage, checks) : [];
  return Object.freeze(why === undefined && notChecked.length === 0
    ? { state: 'ready', checked: true, ...found }
    : { state: 'ready', checked: false, why, notChecked, ...found });
}

const views = sharedViews<ConnectionFindingsV1>();

/** Reads the connection and follows its changes until the function it answers is called; readers who ask the same share one read. */
export function watchConnection(host: HostProblems, plugin: string, of: ConnectionFindingsOfV1, listener: () => void): () => void {
  if (host.api === undefined) {
    listener();
    return () => undefined;
  }

  // A read that failed keeps nothing: what was shown may be of an access that has ended.
  return views.watch(host, JSON.stringify([plugin, of]), () => followed(host, LOADING, async (api) => readConnection(api, plugin, of), () => UNAVAILABLE), listener);
}

export function connectionSnapshot(host: HostProblems, plugin: string, of: ConnectionFindingsOfV1): ConnectionFindingsV1 | undefined {
  return host.api === undefined ? UNAVAILABLE : views.snapshot(host, JSON.stringify([plugin, of]));
}
