import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import type {
  CoverageAnswer,
  CoverageRow,
} from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import { uncovered, unjudged } from './coverage';

// The host answers agents by the same two rules (check_coverage.go), and its test reads the same cases.
type Case = {
  readonly name: string;
  readonly type: string;
  readonly coverage: Partial<Omit<CoverageAnswer, 'rows'>> & {
    readonly rows?: ReadonlyArray<Partial<CoverageRow>>;
  };
  readonly found?: readonly string[];
  readonly gap?: string;
  readonly unjudged?: number;
  /** The gap is one that the page says nothing of: it draws no section there, and so claims nothing. */
  readonly page?: 'silent';
};

const cases = JSON.parse(
  readFileSync(
    path.join(
      path.dirname(fileURLToPath(import.meta.url)),
      '../../../../backend/pkg/plugin/resource/testdata/check_coverage_corpus.json',
    ),
    'utf8',
  ),
) as readonly Case[];

const answerOf = ({ rows = [], ...coverage }: Case['coverage']): CoverageAnswer => ({
  off: false,
  types: [],
  skipped: [],
  turnedOff: [],
  absent: [],
  dimensions: [],
  passes: 1,
  stale: false,
  quarantines: [],
  sources: [],
  notRun: [],
  ...coverage,
  rows: rows.map((row) => ({
    type: '',
    check: '',
    evaluated: 0,
    cleared: 0,
    unknown: {},
    skipped: 0,
    evidenceErrors: 0,
    quarantined: false,
    refused: [],
    ...row,
  })),
});

describe('what the checks of a connection cover', () => {
  it.each(cases)('$name', ({ type, coverage, found = [], gap, page, unjudged: missed = 0 }) => {
    const answer = answerOf(coverage);
    expect(uncovered(answer, type)?.reason).toBe(page === 'silent' ? undefined : gap);
    if (gap === undefined) {
      expect(unjudged(answer, type, new Set(found))).toBe(missed);
    }
  });
});
