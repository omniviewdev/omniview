import type {
  ConnectionFindingsOfV1,
  ConnectionFindingsV1,
  ConnectionFindingV1,
  MutedTargetV1,
  NotCheckedV1,
} from '@omniviewdev/runtime/ui/v2';
import type {
  Check,
  CoverageAnswer,
} from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type {
  Row,
  SearchAnswer,
} from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { HostProblems } from '../../../shell/panel/problems/hostProblems';
import type { FindingApi } from '../../../shell/checks/api';
import { judges, ownCheck, readOfConnection } from './objectFindings';
import { followed, sharedViews } from './subject';
import { FINDING_KEY } from '../../../shell/checks/words';

// What a plugin's page is told of the findings on a connection (`ctx.findings.connection`): one search of the list of problems, which the host narrows to what the plugin's own checks found there, and the coverage that the objects' readers share.

const LOADING: ConnectionFindingsV1 = Object.freeze({ state: 'loading' });
const UNAVAILABLE: ConnectionFindingsV1 = Object.freeze({ state: 'unavailable' });
const BAD_SCOPE: ConnectionFindingsV1 = Object.freeze({
  state: 'ready',
  checked: false,
  why: 'bad-scope',
  notChecked: Object.freeze([]),
  total: 0,
  muted: 0,
  mutedTargets: Object.freeze([]),
  findings: Object.freeze([]),
});

/** The findings above notes, what is only not known left out: the open ones, and those that somebody put away. */
const FINDINGS = 'severity:>=warning -is:unknown';
const OPEN = `is:open ${FINDINGS}`;
const MUTED = `is:snoozed is:suppressed ${FINDINGS}`;
const ROWS = 200;
/** The muted findings are read for their objects alone: as many to a search as it gives, and at most so many searches. */
const MUTED_PAGE = 500;
const MUTED_PAGES = 10;
/** As many values of a dimension as the host's search takes. */
const SCOPE_VALUES = 64;

const badScope = ({ scope }: ConnectionFindingsOfV1): boolean =>
  scope !== undefined &&
  (scope.dimension === '' || scope.values.length === 0 || scope.values.length > SCOPE_VALUES);

function targetOf({
  subject: { plugin, connection, reference },
}: Row): ConnectionFindingV1['target'] {
  return plugin !== undefined && connection !== undefined && reference
    ? (Object.freeze({
        pluginID: plugin,
        route: Object.freeze({ connection }),
        reference,
      }) as ConnectionFindingV1['target'])
    : undefined;
}

/** The objects of `rows`, each with how many of the rows are on it; a row of nothing that can be named is of none. */
function mutedTargetsOf(rows: readonly Row[]): readonly MutedTargetV1[] {
  const on = new Map<string, { readonly target: MutedTargetV1['target']; count: number }>();
  for (const row of rows) {
    const target = targetOf(row);
    if (target === undefined) {
      continue;
    }

    const { provider, authority, type, scope, id } = target.reference.address;
    const key = JSON.stringify([provider, authority, type, scope, id]);
    const held = on.get(key);
    if (held === undefined) {
      on.set(key, { target, count: 1 });
    } else {
      held.count += 1;
    }
  }

  return Object.freeze([...on.values()].map((one) => Object.freeze(one)));
}

const findingOf = (row: Row): ConnectionFindingV1 => {
  const target = targetOf(row);
  const members = row.members ?? 1;
  return Object.freeze({
    // Those of one owner that are not confirmed make a row of their own, beside the one of the confirmed.
    id:
      members > 1
        ? `${row.group!}${row.stale === true ? ':unsure' : ''}`
        : row.key.slice(FINDING_KEY.length),
    check: row.labels?.check ?? '',
    title: row.label ?? '',
    severity: row.severity as ConnectionFindingV1['severity'],
    sentence: row.title,
    name: (members > 1 ? row.labels?.owner : undefined) ?? row.targetName ?? '',
    ...(target === undefined ? {} : { target }),
    members,
    stale: row.stale === true,
  });
};

/** Why a type was not checked, or not all of it, by the plugin's checks that are on; nothing where all of them judged it. */
function whyOf(
  coverage: CoverageAnswer,
  checks: readonly Check[],
  type: string,
): string | undefined {
  const unread = coverage.types.find((one) => one.type === type)?.reason;
  if (unread !== undefined) {
    return unread;
  }

  const skipped = new Set(coverage.skipped.find((one) => one.type === type)?.checks);
  let pending = false;
  let stopped = false;
  // Some check did not judge all of the type.
  let undecided = false;
  // The checks that judged nothing of it.
  let nothing = 0;
  for (const { id, refusals } of checks) {
    const row = coverage.rows.find((one) => one.type === type && one.check === id);
    const quarantined =
      row?.quarantined === true || coverage.quarantines.some((one) => one.check === id);
    stopped ||= quarantined;
    // A check with no row has not had its turn, unless something keeps it from one. One that leaves a sensitive type out never has one, whatever its row says.
    if (skipped.has(id) || (row === undefined && (quarantined || refusals?.includes('params')))) {
      nothing += 1;
      continue;
    }

    if (row === undefined) {
      pending = true;
      continue;
    }

    const unknown = Object.values(row.unknown).some((count) => (count ?? 0) > 0);
    pending ||= row.first === true && !quarantined && row.refused.length === 0;
    // Skipped are the objects the check did not reach within its budget.
    undecided ||= unknown || row.skipped > 0;
    if (
      quarantined ||
      row.refused.length > 0 ||
      (row.cleared === 0 && (row.fired ?? 0) === 0 && (row.skipped > 0 || unknown))
    ) {
      nothing += 1;
    }
  }

  return pending
    ? 'not-yet'
    : nothing === checks.length
      ? 'could-not-judge'
      : stopped
        ? 'quarantined'
        : undecided || nothing > 0
          ? 'undecided'
          : undefined;
}

/**
 * The types that were not checked among those that the plugin's checks that are on look at, in the order of their ids, so that the list does not move between two reads; `undefined` where they look at none. A type whose checks are all off is not
 * one of them, shipped so or switched off, nor one that the connection does not have, which holds nothing, nor within a scope one that is not scoped by its `dimension`, of which nothing is in it: none of these is a gap. A type of which the host
 * does not say how it is scoped stays one.
 */
function notCheckedOf(
  coverage: CoverageAnswer,
  checks: readonly Check[],
  dimension: string | undefined,
): readonly NotCheckedV1[] | undefined {
  const on = checks.filter((check) => check.enabled);
  const outside = new Set(coverage.absent);
  if (dimension !== undefined) {
    for (const { type, names } of coverage.dimensions) {
      if (!names.includes(dimension)) {
        outside.add(type);
      }
    }
  }

  const types = [
    ...new Set([
      ...on.map((check) => check.type).filter((type) => !type.includes('*')),
      ...[coverage.types, coverage.rows, coverage.skipped].flatMap((list) =>
        list.map((one) => one.type),
      ),
    ]),
  ]
    .filter((type) => !outside.has(type) && on.some((check) => judges(check.type, type)))
    .sort();
  return types.length === 0
    ? undefined
    : Object.freeze(
        types.flatMap((type) => {
          const why = whyOf(
            coverage,
            on.filter((check) => judges(check.type, type)),
            type,
          );
          return why === undefined ? [] : [Object.freeze({ type, why })];
        }),
      );
}

async function readConnection(
  api: FindingApi,
  plugin: string,
  { connection, scope }: ConnectionFindingsOfV1,
): Promise<ConnectionFindingsV1> {
  // The coverage first: a list read before it could lack what the checks have found by the time they say they have checked.
  const [coverage, listed] = await readOfConnection(api, plugin, connection)();
  const search = async (asked: {
    readonly query: string;
    readonly limit: number;
    readonly fold?: boolean;
    readonly cursor?: string;
  }) =>
    api.search(
      JSON.stringify({
        cursor: '',
        ...asked,
        checksOf: { plugin, connection },
        ...(scope ? { scope } : {}),
      }),
    );
  // Unfolded, so that each muted finding names its own object. Its total counts past the rows that are read.
  const searchMuted = async (): Promise<SearchAnswer | null> => {
    const first = await search({ query: MUTED, limit: MUTED_PAGE });
    if (first === null) {
      return null;
    }

    const rows = [...first.rows];
    let { cursor } = first;
    for (let page = 1; cursor !== '' && page < MUTED_PAGES; page++) {
      const next = await search({ query: MUTED, limit: MUTED_PAGE, cursor });
      if (next === null) {
        return null;
      }

      rows.push(...next.rows);
      cursor = next.cursor;
    }

    return { ...first, rows };
  };

  const [answer, muted] = await Promise.all([
    search({ query: OPEN, limit: ROWS, fold: true }),
    searchMuted(),
  ]);
  if (answer === null || muted === null || coverage === null || listed === null) {
    throw new Error('The host did not answer.');
  }

  const found = {
    total: answer.total,
    muted: muted.total,
    mutedTargets: mutedTargetsOf(muted.rows),
    findings: Object.freeze(answer.rows.map(findingOf)),
  };
  const checks = listed.checks.filter(
    (check) => ownCheck(check) && !check.refusals?.includes('provider'),
  );
  const { off, unread = '' } = coverage;
  // What keeps the types from being read leaves none to name.
  const unreadWhy = off ? 'off' : unread !== '' ? unread : undefined;
  const gaps =
    unreadWhy === undefined && checks.length > 0
      ? notCheckedOf(coverage, checks, scope?.dimension)
      : [];
  const notChecked = gaps ?? [];
  // An empty answer reads as clean only where the list holds what the checks of this connection say now: it may have left those they read since the coverage was read, not have answered again, or wait for a rebuild. The next read says which. Another
  // connection says nothing of this one, and may never answer.
  const mine = answer.reads.find((one) => one.plugin === plugin && one.connection === connection);
  const unsure =
    notChecked.length === 0 &&
    answer.total === 0 &&
    muted.total === 0 &&
    !(mine?.answered === true && !mine.off && !answer.behind);
  // Nothing looked at is never nothing wrong.
  const why =
    unreadWhy ??
    (listed.notLoaded.length > 0
      ? 'not-loaded'
      : checks.length === 0
        ? 'no-check'
        : answer.leftOut > 0
          ? 'left-out'
          : gaps === undefined
            ? 'nothing-checked'
            : unsure
              ? 'not-yet'
              : undefined);
  return Object.freeze(
    why === undefined && notChecked.length === 0
      ? { state: 'ready', checked: true, ...found }
      : { state: 'ready', checked: false, why, notChecked, ...found },
  );
}

const views = sharedViews<ConnectionFindingsV1>();

/** Reads the connection and follows its changes until the function it answers is called; readers who ask the same share one read. */
export function watchConnection(
  host: HostProblems,
  plugin: string,
  of: ConnectionFindingsOfV1,
  listener: () => void,
): () => void {
  if (host.api === undefined || badScope(of)) {
    listener();
    return () => undefined;
  }

  // A read that failed keeps nothing: what was shown may be of an access that has ended.
  return views.watch(
    host,
    JSON.stringify([plugin, of]),
    () =>
      followed(
        host,
        LOADING,
        async (api) => readConnection(api, plugin, of),
        () => UNAVAILABLE,
      ),
    listener,
  );
}

export function connectionSnapshot(
  host: HostProblems,
  plugin: string,
  of: ConnectionFindingsOfV1,
): ConnectionFindingsV1 | undefined {
  return host.api === undefined
    ? UNAVAILABLE
    : badScope(of)
      ? BAD_SCOPE
      : views.snapshot(host, JSON.stringify([plugin, of]));
}
