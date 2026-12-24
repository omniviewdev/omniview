import type { Uncovered, Unjudged } from './coverage';
import type { Absent } from './store';

// The words of a finding's sheet. What the host says in words of its own (a cause, a reason, a step) is put in a sentence here; a word this window does not know is said as it is.

/** The ids of the host's actions that the sheet runs. */
export const ACTIONS = {
  suppress: 'omniview/checks.suppress.v1',
  unsuppress: 'omniview/checks.unsuppress.v1',
  setEnabled: 'omniview/checks.set_enabled.v1',
  snooze: 'omniview/problems.snooze.v1',
} as const;

/** What begins the key of a row of the checks that is a finding: the others say what was not checked. */
export const FINDING_KEY = 'f:';

const said = (words: Readonly<Record<string, string>>, word: string): string => (Object.hasOwn(words, word) ? words[word] : word);

const CAUSES = {
  missing: 'a value it reads is missing',
  forbidden: 'reading it is not allowed',
  'over-budget': 'the check took too much',
  unavailable: 'what it reads is not available',
  invalid: 'what it reads is not valid',
};
export const causeWords = (cause: string): string => said(CAUSES, cause);

const COVERAGE = {
  waiting: 'its type is being listed again',
  incomplete: 'only part of its type was listed',
  unavailable: 'its type could not be read',
  denied: 'access to its type was refused',
  'over-limit': 'the host reads no more types in the background',
  unsupported: 'the host does not follow its type',
};

/** Why a finding that a relist left is not confirmed: what the coverage of its type says now, and no coverage says that the type is read and the finding not checked since. */
export function relistWords(reason: string | undefined): string {
  if (reason === undefined) {
    return 'its type was listed again, and it has not been checked since';
  }

  return Object.hasOwn(COVERAGE, reason) ? said(COVERAGE, reason) : `its type is not fully read (${reason})`;
}

const NOT_CHECKED_TYPE = {
  waiting: 'Not checked: its type has not been listed yet.',
  unsupported: 'Not checked: the host does not follow its type.',
  denied: 'Not checked: access to its type was refused.',
  unavailable: 'Not checked: its type could not be read.',
  'over-limit': 'Not checked: the host reads no more types in the background.',
  incomplete: 'Only partly checked: only part of its type was listed.',
  'no-body': 'Not checked: the content of its type is not read.',
  'withheld-labels': 'Not checked: its type withholds label values, so its content is not read.',
  'turned-off': 'Not checked: every check of this type is turned off.',
};

/** What the page of an object says where an empty answer would not mean that nothing is wrong with it. */
export function notCheckedWords({ of, reason }: Uncovered): string {
  if (of === 'connection') {
    return reason === 'off' ? 'Not checked: checks are turned off for this connection.' : `Not checked: what the connection holds is not read (${reason}).`;
  }

  return Object.hasOwn(NOT_CHECKED_TYPE, reason) ? said(NOT_CHECKED_TYPE, reason) : `Not checked (${reason}).`;
}

export const unjudgedWords = ({ checks, all }: Unjudged): string =>
  `${String(checks)} ${checks === 1 ? 'check' : 'checks'} could not judge ${all ? 'this resource' : 'some resources of this type'}.`;

export const OPEN_PROBLEMS = 'Open Problems';

/** What a suppression hides, in the words of the choice that makes one. */
export function coverWords({ scope, dimension, value }: { readonly scope: string; readonly dimension?: string; readonly value?: string }): string {
  return said({
    finding: 'this finding', subject: 'every finding on this object', check: 'this check on this connection', 'check-in': `this check where ${dimension ?? ''} is ${value ?? ''}`,
    connection: 'every finding on this connection',
  }, scope);
}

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
