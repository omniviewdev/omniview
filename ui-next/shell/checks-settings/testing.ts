import type {
  Check,
  ChecksAnswer,
  CoverageAnswer,
  Suppression,
} from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { ChecksSettingsApi } from './api';

// The host's checks as the tests of the Checks page need them: it says what a test says it holds, refuses what a test says it refuses, and records what it was asked to run.

export const checkOf = (over: Partial<Check> = {}): Check => ({
  id: 'fixture/widget.failed',
  version: '1.0.0',
  title: 'Widget has failed',
  category: 'reliability',
  maturity: 'stable',
  enabled: true,
  severity: 'warning',
  declaredSeverity: 'warning',
  type: 'group::v1::Widget',
  ...over,
});

export const coverageOf = (over: Partial<CoverageAnswer> = {}): CoverageAnswer => ({
  off: false,
  types: [],
  skipped: [],
  turnedOff: [],
  absent: [],
  dimensions: [],
  passes: 1,
  stale: false,
  rows: [],
  quarantines: [],
  sources: [],
  notRun: [],
  ...over,
});

export type Run = { readonly action: string; readonly input: Record<string, unknown> };

export function fakeChecksSettings() {
  const listeners = new Set<() => void>();
  const runs: Run[] = [];
  const saved: Array<{ name: string; text: string }> = [];
  const read: string[] = [];
  /** Runs of actions that are out until a test ends them. */
  const waiting: Array<() => void> = [];
  let waits = false;
  let listed: ChecksAnswer = { checks: [checkOf()], notLoaded: [], unreadable: false };
  let coverage = coverageOf();
  let suppressions: readonly Suppression[] | Error = [];
  let failure: Error | undefined;
  let refusal: Error | undefined;
  const changed = (): void => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const api: ChecksSettingsApi = {
    checks: async (encoded) => {
      read.push(encoded);
      if (failure !== undefined) {
        throw failure;
      }

      return listed;
    },
    coverage: async () => coverage,
    suppressions: async () => {
      if (suppressions instanceof Error) {
        throw suppressions;
      }

      return { suppressions: [...suppressions], next: '' };
    },
    exportSuppressions: async () => ({ yaml: 'suppressions: []\n' }),
    save: async (name, text) => {
      saved.push({ name, text });
    },
    run: async (encoded) => {
      runs.push(JSON.parse(encoded) as Run);
      if (waits) {
        const { promise, resolve } = Promise.withResolvers<void>();
        waiting.push(resolve);
        await promise;
      }

      if (refusal !== undefined) {
        throw refusal;
      }

      return undefined;
    },
    onChange: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    openLink: async () => undefined,
    connections: {
      list: async () => [
        {
          plugin: 'fixture-plugin',
          connections: [
            { id: 'c-1', name: 'North' },
            { id: 'c-2', name: 'South' },
          ],
        },
      ],
      onChanged: () => () => undefined,
    },
  };

  return {
    api,
    runs,
    saved,
    read,
    listeners,
    answers(next: {
      listed?: Partial<ChecksAnswer>;
      coverage?: Partial<CoverageAnswer>;
      suppressions?: readonly Suppression[] | Error;
    }): void {
      listed = { ...listed, ...next.listed };
      coverage = { ...coverage, ...next.coverage };
      suppressions = next.suppressions ?? suppressions;
    },
    change: changed,
    fails(error: Error | undefined): void {
      failure = error;
    },
    refuses(error: Error): void {
      refusal = error;
    },
    holdRuns(): void {
      waits = true;
    },
    endRuns(): void {
      for (const end of waiting.splice(0)) {
        end();
      }
    },
  };
}
