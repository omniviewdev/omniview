import type { CoverageAnswer, Explanation, Suppression } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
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

export type Run = { readonly action: string; readonly input: Record<string, unknown> };

export function fakeFindingService(initial: Explanation | Error = explanationOf()) {
  const listeners = new Set<() => void>();
  let explanation = initial;
  let coverage: Partial<CoverageAnswer> = {};
  let suppressions: readonly Suppression[] = [];
  let problem: Partial<Row> | undefined = { state: 'open' };
  const runs: Run[] = [];
  const refusals: Error[] = [];
  const opened: string[] = [];
  const asked: string[] = [];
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
    run: async (encoded) => {
      runs.push(JSON.parse(encoded) as Run);
      const refused = refusals.shift();
      if (refused !== undefined) {
        throw refused;
      }
    },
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
      problem = next;
    },
    /** The next run of an action is refused with this. */
    refuses: (error: Error): void => {
      refusals.push(error);
    },
  };
}
