import type { ApplyAnswer, CoverageAnswer, Explanation, FixOffer, FixRun, OffersAnswer, PreviewAnswer, Suppression } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import { ChangeOp } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/plugin-sdk/pkg/action/models';
import type { Row, SearchAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { FindingApi } from './api';

// The host's checks, as the tests of a finding's sheet need them: it says what a test says it holds, refuses what a test says it refuses, and records what it was asked to run.

/** An error as the window gets one of the host. */
export const hostError = (code: string, detail: string): Error => Object.assign(new Error(detail), { cause: { type: 'omniview:error', title: code, status: 400, code, detail } });

export const explanationOf = (over: { finding?: Partial<Explanation['detail']['finding']>; detail?: Partial<Explanation['detail']>; check?: Partial<NonNullable<Explanation['check']>> | null } = {}): Explanation => ({
  detail: {
    finding: {
      plugin: 'alpha', connection: 'c-1', id: 'f-1', check: 'fixture/check', checkVersion: '1', type: 'group::v1::Widget', subjectKey: 'k', severity: 'error',
      message: 'widget w-1 has no replica.', state: 'open', firstSeen: '2026-12-01T10:00:00Z', lastSeen: '2026-12-02T10:00:00Z', count: 3, ...over.finding,
    },
    subject: { route: { connection: 'c-1' }, reference: { address: { provider: 'p', type: 'group::v1::Widget', id: 'w-1', scope: [{ dimension: 'area', value: 'north' }] } } },
    transitions: [{ kind: 'opened', at: '2026-12-01T10:00:00Z' }],
    evidence: [{ name: 'replicas', value: 0 }],
    ...over.detail,
  },
  ...(over.check === null ? {} : {
    check: { id: 'fixture/check', version: '1', title: 'Widget without replicas', description: 'A widget with no replica serves nothing.', category: 'reliability', maturity: 'stable', enabled: true, severity: 'error', declaredSeverity: 'error', docs: 'Read the [guide](https://example.test/guide).', ...over.check },
  }),
});

export const offerOf = (over: Partial<FixOffer> = {}): FixOffer => ({ id: 'scale', title: 'Set one replica', kind: 'action', effect: 'write', rollback: 'bound', offer: 'hash-1', verifySeconds: 120, ...over });

export type Run = { readonly action: string; readonly input: Record<string, unknown> };

export function fakeFindingService(initial: Explanation | Error = explanationOf()) {
  const listeners = new Set<() => void>();
  let explanation = initial;
  let coverage: Partial<CoverageAnswer> = {};
  let suppressions: readonly Suppression[] = [];
  let problem: Partial<Row> | undefined = { id: 'r-1', source: 'checks', key: 'f:f-1', state: 'open', subject: { kind: 'resource', plugin: 'alpha', connection: 'c-1' } };
  /** Pages of other rows that a search answers before the finding's own. */
  let before: ReadonlyArray<ReadonlyArray<Partial<Row>>> = [];
  const searched: string[] = [];
  /** Runs of actions that are out until a test ends them. */
  const waiting: Array<() => void> = [];
  let waits = 0;
  const runs: Run[] = [];
  const refusals: Error[] = [];
  const opened: string[] = [];
  const asked: string[] = [];
  let offers: OffersAnswer | Error = { state: 'fires', fixes: [offerOf()] };
  let preview: PreviewAnswer | Error = { fix: offerOf(), changes: [{ op: ChangeOp.ChangeReplace, path: '/spec/replicas', before: '0', after: '1' }], warnings: [], blockers: [] };
  let applied: ApplyAnswer | Error = { record: 'run-1' };
  let fixRuns: readonly FixRun[] = [];
  /** Each call of the fix methods, by its name, with what it sent. */
  const calls: Array<readonly [string, unknown]> = [];
  function answered<T>(name: string, encoded: string, answer: T | Error): T {
    calls.push([name, JSON.parse(encoded)]);
    if (answer instanceof Error) {
      throw answer;
    }

    return answer;
  }

  const changed = (): void => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const api: FindingApi = {
    explain: async (encoded) => {
      asked.push(encoded);
      if (explanation instanceof Error) {
        throw explanation;
      }

      return explanation;
    },
    coverage: async () => ({ off: false, types: [], skipped: [], passes: 1, stale: false, rows: [], quarantines: [], sources: [], ...coverage }),
    suppressions: async () => ({ suppressions: [...suppressions], next: '' }),
    problem: async () => {
      if (problem === undefined) {
        throw hostError('NOT_FOUND', 'The problem was not found.');
      }

      return problem as Row;
    },
    search: async (encoded) => {
      const { query, cursor } = JSON.parse(encoded) as { query: string; cursor: string };
      searched.push(query);
      const page = Number(cursor === '' ? '0' : cursor);
      const rows = page < before.length ? before[page] : problem === undefined ? [] : [problem];
      const answer: SearchAnswer = {
        rows: rows as Row[], cursor: page < before.length ? String(page + 1) : '', facets: { severity: [], category: [], connection: [], class: [], scope: [] }, total: rows.length, unsure: 0, badge: 0, warnings: 0, leftOut: 0,
        revision: 1,
      };
      return answer;
    },
    run: async (encoded) => {
      runs.push(JSON.parse(encoded) as Run);
      const refused = refusals.shift();
      if (refused !== undefined) {
        throw refused;
      }

      if (waits > 0) {
        waits -= 1;
        const { promise, resolve } = Promise.withResolvers<void>();
        waiting.push(resolve);
        await promise;
      }
    },
    offers: async (encoded) => answered('offers', encoded, offers),
    previewFix: async (encoded) => {
      const answer = answered('previewFix', encoded, preview);
      if (waits > 0) {
        waits -= 1;
        const { promise, resolve } = Promise.withResolvers<void>();
        waiting.push(resolve);
        await promise;
      }

      return answer;
    },
    applyFix: async (encoded) => {
      // What it answers is settled as it is asked, and said when the question is.
      calls.push(['applyFix', JSON.parse(encoded)]);
      const answer = applied;
      if (waits > 0) {
        waits -= 1;
        const { promise, resolve } = Promise.withResolvers<void>();
        waiting.push(resolve);
        await promise;
      }

      if (answer instanceof Error) {
        throw answer;
      }

      return answer;
    },
    rollback: async (encoded) => answered('rollback', encoded, applied),
    fixRuns: async (encoded) => answered('fixRuns', encoded, { runs: [...fixRuns] }),
    onChange: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    openLink: async (url) => {
      opened.push(url);
    },
  };

  return {
    api,
    runs,
    calls,
    offers: (next: OffersAnswer | Error): void => {
      offers = next;
    },
    previews: (next: PreviewAnswer | Error): void => {
      preview = next;
    },
    applies: (next: ApplyAnswer | Error): void => {
      applied = next;
    },
    ran: (next: readonly FixRun[]): void => {
      fixRuns = next;
    },
    /** The host says that findings changed. */
    says: changed,
    opened,
    asked,
    listeners,
    /** The host now answers this for the finding, and says that findings changed. */
    holds: (next: Explanation | Error): void => {
      explanation = next;
      changed();
    },
    covers: (next: Partial<CoverageAnswer>): void => {
      coverage = next;
    },
    suppressed: (next: readonly Suppression[]): void => {
      suppressions = next;
    },
    lists: (next: Partial<Row> | undefined): void => {
      problem = next === undefined ? undefined : { ...problem, ...next };
    },
    /** A search answers these pages of rows first. */
    listsAfter: (pages: ReadonlyArray<ReadonlyArray<Partial<Row>>>): void => {
      before = pages;
    },
    searched,
    /** The host answers this from now, and says nothing. */
    holdsQuietly: (next: Explanation): void => {
      explanation = next;
    },
    /** The next run of an action is out until the function this answers is called. */
    waits: (): (() => void) => {
      waits += 1;
      return () => {
        waiting.shift()?.();
      };
    },
    /** The next run of an action is refused with this. */
    refuses: (error: Error): void => {
      refusals.push(error);
    },
  };
}
