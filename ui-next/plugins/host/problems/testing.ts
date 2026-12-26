import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { fakeFindingService } from '../checks/testing';
import type { ProblemsApi } from './api';

// The host's problems service for the tests of the window: it lists what a test says the host has and what the window published, and says that the list may be another. It searches, orders and counts nothing.

type Published = { readonly source: string; readonly rows: ReadonlyArray<{ readonly key: string; readonly severity: string; readonly label: string; readonly title: string; readonly sourceName: string; readonly targetName: string; readonly subject: Row['subject'] }> };

export function fakeProblemsService(findings = fakeFindingService()) {
  const listeners = new Set<() => void>();
  const published = new Map<string, readonly Row[]>();
  let held: readonly Row[] = [];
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
        rows, cursor: '', facets: { severity: [], category: [], connection: [], class: [], scope: [] }, total: rows.length,
        unsure: 0, badge: rows.filter((row) => row.severity === 'error').length, warnings: rows.filter((row) => row.severity === 'warning').length, leftOut: 0, revision: 1, reads: [], checking: false,
      };
      return answer;
    },
    publish: async (encoded) => {
      const { source, rows } = JSON.parse(encoded) as Published;
      published.set(source, rows.map((row) => ({ ...row, id: `${source}:${row.key}`, source: `window:${source}`, state: 'open', firstSeen: '', lastSeen: '', count: 1 })));
      changed();
    },
    onChange: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };

  return {
    api,
    findings,
    /** The host's own rows are now these. */
    holds: (rows: readonly Row[]): void => {
      held = rows;
      changed();
    },
  };
}
