import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { ResolvedAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/history/models';
import { fakeFindingService } from '../checks/testing';
import type { ProblemsApi } from '../../../shell/panel/problems/hostProblems';
import { addListener } from '../../../listen';

// The host's problems service for the tests of the window: it lists what a test says the host has and what the window published, and says that the list may be another. It searches, orders and counts nothing.

type Published = {
  readonly source: string;
  readonly rows: ReadonlyArray<{
    readonly key: string;
    readonly severity: string;
    readonly label: string;
    readonly title: string;
    readonly sourceName: string;
    readonly targetName: string;
    readonly subject: Row['subject'];
  }>;
};

export function fakeProblemsService(findings = fakeFindingService()) {
  const listeners = new Set<() => void>();
  const published = new Map<string, readonly Row[]>();
  let held: readonly Row[] = [];
  let lost: ReadonlyArray<{ readonly plugin: string; readonly connection: string }> = [];
  let off: ReadonlyArray<{ readonly plugin: string; readonly connection: string }> = [];
  let resolved: Pick<ResolvedAnswer, 'rows' | 'total' | 'gaps' | 'since'> = {
    rows: [],
    total: 0,
    gaps: [],
    since: '2026-12-25T18:04:00',
  };
  const changed = (): void => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const api: ProblemsApi = {
    findings: async () => findings.api,
    search: async () => {
      const rows = [...held, ...[...published.values()].flat()];
      const answer = {
        rows,
        cursor: '',
        facets: { severity: [], category: [], connection: [], class: [], scope: [] },
        total: rows.length,
        unsure: 0,
        putAway: 0,
        open: rows.length,
        notes: 0,
        worst:
          ['fatal', 'error', 'warning', 'info'].find((word) =>
            rows.some((row) => row.severity === word),
          ) ?? '',
        leftOut: 0,
        revision: 1,
        reads: off.map((one) => ({ ...one, answered: true, off: true })),
        checking: false,
        resolved: resolved.total > 0,
        unread: resolved.gaps.length > 0,
        lostConnections: [...lost],
        lost: lost.length === 0 ? undefined : '2026-01-01T00:00:00Z',
      };
      return answer;
    },
    resolved: async () => ({ ...resolved, cursor: '', revision: 1 }),
    publish: async (encoded) => {
      const { source, rows } = JSON.parse(encoded) as Published;
      published.set(
        source,
        rows.map((row) => ({
          ...row,
          id: `${source}:${row.key}`,
          source: `window:${source}`,
          state: 'open',
          firstSeen: '',
          lastSeen: '',
          count: 1,
        })),
      );
      changed();
    },
    onChange: (listener) => addListener(listeners, listener),
  };

  return {
    api,
    findings,
    /** What the host says resolved, and when its connections were not read. */
    resolves: (answer: Partial<typeof resolved>): void => {
      resolved = { ...resolved, total: answer.rows?.length ?? resolved.total, ...answer };
      changed();
    },
    /** The checks of these connections are turned off. */
    checksOff: (next: typeof off): void => {
      off = next;
      changed();
    },
    /** The host says these connections are lost. */
    loses: (next: typeof lost): void => {
      lost = next;
      changed();
    },
    /** The host's own rows are now these. */
    holds: (rows: readonly Row[]): void => {
      held = rows;
      changed();
    },
  };
}
