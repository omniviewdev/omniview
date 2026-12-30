import type { ToolBadge } from '../badge';
import type { Fixes, ProblemsSnapshot } from './types';
import { PROBLEM_NOUNS } from './words';

const NOT_PUT_AWAY = '-is:snoozed -is:suppressed';

/** What is listed while nothing is searched: what a person silenced or snoozed is found by searching for it, and a note is no problem. */
export const UNSEARCHED = `${NOT_PUT_AWAY} -is:note`;

/** The search of the notes, which their chip asks for. */
export const NOTES = `is:note ${NOT_PUT_AWAY}`;

/** What the tool says before the host has answered. */
export const NOTHING: ProblemsSnapshot = {
  rows: [],
  unsure: [],
  total: 0,
  unsureTotal: 0,
  putAway: 0,
  leftOut: 0,
  under: 0,
  openUnder: 0,
  notRead: [],
  severities: [],
  categories: [],
  query: '',
  answered: '',
  refusal: undefined,
  failed: false,
  loaded: false,
  checking: undefined,
  open: 0,
  notes: 0,
  off: [],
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
    return (
      fix.label === other.label &&
      fix.disabledReason === other.disabledReason &&
      fix.destructive === other.destructive &&
      fix.run === other.run
    );
  });
}

/** What the tool's tab carries: how many problems are open, which is what the foot of the tool says, in the tone of the worst. The words say the worst too: a colour alone tells nobody who does not see it. */
export function badgeOf(open: number, worst: string, lost = false): ToolBadge | undefined {
  if (open === 0) {
    return lost ? { kind: 'dot', tone: 'quiet', label: 'not everything read' } : undefined;
  }

  const count = `${String(open)} ${open === 1 ? PROBLEM_NOUNS.one : PROBLEM_NOUNS.other}`;
  const tone =
    worst === 'fatal' || worst === 'error' ? 'error' : worst === 'warning' ? 'warning' : undefined;
  const said = tone === undefined ? count : `${count}, worst: ${tone}`;
  return lost
    ? { kind: 'count', count: open, tone, quiet: true, label: `${said}, not everything read` }
    : { kind: 'count', count: open, tone, label: said };
}
