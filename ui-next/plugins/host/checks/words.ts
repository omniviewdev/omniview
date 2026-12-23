import type { Absent } from './store';

// The words of a finding's sheet. What the host says in words of its own (a cause, a reason, a step) is put in a sentence here; a word this window does not know is said as it is.

/** The ids of the host's actions that the sheet runs. */
export const ACTIONS = {
  suppress: 'omniview/checks.suppress.v1',
  unsuppress: 'omniview/checks.unsuppress.v1',
  setEnabled: 'omniview/checks.set_enabled.v1',
  snooze: 'omniview/problems.snooze.v1',
} as const;

const said = (words: Readonly<Record<string, string>>, word: string): string => (Object.hasOwn(words, word) ? words[word] : word);

const CAUSES = {
  relist: 'its type is being listed again',
  missing: 'a value it reads is missing',
  forbidden: 'reading it is not allowed',
  'over-budget': 'the check took too much',
  unavailable: 'what it reads is not available',
  invalid: 'what it reads is not valid',
};
export const causeWords = (cause: string): string => said(CAUSES, cause);

const NO_VALUES = { missing: 'not found', forbidden: 'not allowed', 'over-budget': 'over the limit', unavailable: 'not available', invalid: 'not valid' };

/** A value of the evidence as text: it is what a plugin's data said, so it is only ever text. */
export function evidenceText(value: unknown, reason: string | undefined): string {
  if (reason !== undefined && reason !== '') {
    return `No value: ${said(NO_VALUES, reason)}`;
  }

  return typeof value === 'string' && value !== '' ? value : JSON.stringify(value) ?? 'No value';
}

const RESOLUTIONS = { cleared: 'The finding cleared.', 'subject-gone': 'The object is gone.', withdrawn: 'The check was withdrawn.' };
export const resolvedWords = (resolution: string): string => (Object.hasOwn(RESOLUTIONS, resolution) ? said(RESOLUTIONS, resolution) : 'The finding is resolved.');

export const ABSENT_WORDS: Readonly<Record<Absent, string>> = {
  off: 'This finding can\'t be read: checks are turned off for this connection.',
  unchecked: 'This finding can\'t be read: its connection is not checked now.',
  forgotten: 'The host no longer holds this finding.',
};

const STEPS = {
  opened: 'Opened', cleared: 'Cleared', reopened: 'Reopened', stale: 'Not confirmed', confirmed: 'Confirmed', suppressed: 'Suppressed', unsuppressed: 'Unsuppressed', 'subject-gone': 'Object gone',
  updated: 'Changed', withdrawn: 'Withdrawn',
};
export const stepWords = (kind: string): string => said(STEPS, kind);

export const REASONS: ReadonlyArray<{ readonly value: string; readonly label: string }> = [
  { value: '', label: 'No reason' },
  { value: 'accepted-risk', label: 'Accepted risk' },
  { value: 'false-positive', label: 'False positive' },
  { value: 'not-applicable', label: 'Not applicable' },
  { value: 'handled-elsewhere', label: 'Handled elsewhere' },
  { value: 'other', label: 'Other' },
];

const HOUR = 3_600_000;
const DAY = 24 * HOUR;

/** When a suppression or a snooze ends: after so long, or with no time. */
export const SUPPRESS_ENDS = [{ value: '', label: 'Never' }, { value: String(DAY), label: 'In 1 day' }, { value: String(7 * DAY), label: 'In 7 days' }, { value: String(30 * DAY), label: 'In 30 days' }];
export const SNOOZE_ENDS = [{ value: '', label: 'When it changes' }, { value: String(HOUR), label: 'In 1 hour' }, { value: String(DAY), label: 'In 1 day' }, { value: String(7 * DAY), label: 'In 7 days' }];

/** A time of the host as a person reads it, or nothing for no time. */
export function timeWords(at: string | null | undefined): string | undefined {
  return at === undefined || at === null || at === '' || at.startsWith('0001-') ? undefined : new Date(at).toLocaleString();
}
