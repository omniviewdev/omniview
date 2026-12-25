import type { ToolBadge } from '../badge';
import type { Fixes, ProblemsSnapshot } from './types';

/** What is listed while nothing is searched: what a person silenced or snoozed is found by searching for it. */
export const UNSEARCHED = '-is:snoozed -is:suppressed';

/** What the tool says before the host has answered. */
export const NOTHING: ProblemsSnapshot = {
  rows: [], unsure: [], total: 0, unsureTotal: 0, leftOut: 0, severities: [], categories: [], query: '', answered: '', refusal: undefined, failed: false, loaded: false, checking: undefined, badge: undefined,
};

export function sameFixes(a: Fixes | undefined, b: Fixes | undefined): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || a.length !== b?.length) {
    return false;
  }

  return a.every((fix, index) => {
    const other = b[index];
    return fix.label === other.label && fix.disabledReason === other.disabledReason &&
      fix.destructive === other.destructive && fix.run === other.run;
  });
}

const noun = (count: number, one: string): string => `${String(count)} ${count === 1 ? one : `${one}s`}`;

/** The tab's badge (S114; the mock, shell-panel.js 2511): the errors as a count; with no error, the warnings as a dot; an info never. Each says its words, because the tab's name carries them. */
export function badgeOf(errors: number, warnings: number): ToolBadge | undefined {
  if (errors > 0) {
    return { kind: 'count', count: errors, label: noun(errors, 'error') };
  }

  return warnings > 0 ? { kind: 'dot', tone: 'warning', label: noun(warnings, 'warning') } : undefined;
}
