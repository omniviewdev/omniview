import { timeText } from '@omniviewdev/kit';
import type { Uncovered } from './coverage';
import type { Absent } from './coverage';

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

const said = (words: Readonly<Record<string, string>>, word: string): string =>
  Object.hasOwn(words, word) ? words[word] : word;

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

  return Object.hasOwn(COVERAGE, reason)
    ? said(COVERAGE, reason)
    : `its type is not fully read (${reason})`;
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
  'not-lent': 'Not checked: its type is not shared with the plugin of the check.',
  'not-followed': 'Not checked: nothing else reads what the check needs.',
};

/** What the page of an object says where an empty answer would not mean that nothing is wrong with it. */
export function notCheckedWords({ of, reason }: Uncovered): string {
  if (of === 'connection') {
    return reason === 'off'
      ? 'Not checked: checks are turned off for this connection.'
      : `Not checked: what the connection holds is not read (${reason}).`;
  }

  return Object.hasOwn(NOT_CHECKED_TYPE, reason)
    ? said(NOT_CHECKED_TYPE, reason)
    : `Not checked (${reason}).`;
}

export const unjudgedWords = (checks: number): string =>
  `${String(checks)} ${checks === 1 ? 'check' : 'checks'} could not judge this resource.`;

export const OPEN_PROBLEMS = 'Open Problems';

/** Why the host cannot tell whether a finding still holds. */
export const unprovenWords = (reason: string): string =>
  said(
    {
      ...COVERAGE,
      off: 'checks are turned off',
      stopped: 'the connection is not checked',
      withdrawn: 'the check was withdrawn',
      quarantined: 'the check was stopped',
      undecided: 'the check could not decide',
      'no-finding': 'the host holds no such finding',
    },
    reason,
  );

const OFFER_REASONS = {
  'not-firing': 'The check does not fire on the object now.',
  unproven: 'Nothing can be said of the finding now.',
  'action-missing': 'The object has no action for this fix.',
  unsupported: 'This host does not run this kind of fix.',
  'no-preview': 'What it would change cannot be previewed for this object.',
  params: 'Its values cannot be made for this object.',
  withheld: 'Not offered.',
  running: 'A run of this finding is under way.',
  unavailable: 'The actions of the object could not be read now.',
  unpinned: 'Its plugin cannot hold the write to what was previewed.',
  'not-lent': 'Not offered. The type is not lent for changes.',
  'not-opened': 'Not offered. Its plugin does not open this action to other plugins.',
};

/** Why a fix cannot be run; `detail` is the host's own sentence about it. */
export const offerReasonWords = (reason: string, detail: string | undefined): string =>
  `${said(OFFER_REASONS, reason)}${detail === undefined || detail === '' ? '' : ` ${detail}`}`;

/** What a fix does to the object, and whether it can be undone, which the check says. `quoted` follows the words: what the check says of why, to be drawn as its quotation. */
export function effectWords({
  effect,
  rollback,
  rollbackReason = '',
}: {
  readonly effect?: string;
  readonly rollback?: string;
  readonly rollbackReason?: string;
}): { readonly words: string; readonly quoted?: string } {
  const does =
    effect === undefined || effect === ''
      ? ''
      : `${said({ write: 'Writes to the object', destructive: 'Destroys something' }, effect)}. `;
  if (rollback === 'none') {
    return rollbackReason === ''
      ? { words: `${does}Cannot be rolled back.` }
      : { words: `${does}Cannot be rolled back. The check says: `, quoted: rollbackReason };
  }

  // Why the named action cannot run is the host's own sentence.
  if (rollback === 'unavailable') {
    return { words: `${does}${rollbackReason}`.trim() };
  }

  return { words: rollback === 'bound' ? `${does}Can be rolled back.` : does.trim() };
}

/** Where a run of a fix stands. A finding that cleared says only that: another's change gives the same answer. */
const RUN_STATES = {
  asking: 'Waiting for approval',
  running: 'Running',
  verifying: 'Waiting for the check to clear',
  cleared: 'The finding cleared',
  'not-cleared': 'The check still fires',
  gone: 'The object is gone',
  unproven: "It can't be told whether the finding cleared",
  'rolled-back': 'Rolled back',
  'run-failed': 'The run failed or was canceled',
};
const UNANSWERED = 'It is not known whether this was done.';
/** A rollback that left some of what the fix wrote says where, naming the first paths and counting the others. */
const stayedWords = (paths: readonly string[]): string => {
  const more = paths.length - 3;
  return `Not rolled back as a whole: not shown as put back: ${paths.slice(0, 3).join(', ')}${more > 0 ? ` and ${String(more)} more` : ''}.`;
};

/**
 * Where a run stands. A write that got no answer is told as such until the finding cleared or the object went: what the check says does not say the run left it so.
 */
export const runWords = ({
  state,
  unanswered,
  stayed,
  ofRun,
}: {
  readonly state: string;
  readonly unanswered?: boolean;
  readonly stayed?: readonly string[] | null;
  readonly ofRun?: string;
}): string => {
  if (unanswered === true && state !== 'cleared' && state !== 'gone') {
    return UNANSWERED;
  }

  if (stayed !== undefined && stayed !== null && stayed.length > 0) {
    return stayedWords(stayed);
  }

  // What is not proven of a rollback is what it put back, not whether the finding cleared.
  return state === 'unproven' && ofRun !== undefined && ofRun !== ''
    ? "It can't be told whether all of the fix was rolled back."
    : said(RUN_STATES, state);
};

export const FIXES_FORBIDDEN = "Fixes can't be applied from this window.";
/** The host asked nothing, after a no of a moment ago. */
export const pausedWords = (seconds: number): string =>
  `Paused. Nothing was asked: try again in ${String(seconds)} ${seconds === 1 ? 'second' : 'seconds'}.`;
export const OFFER_CHANGED = 'The offer changed, so nothing was run. Preview it again.';
export const PREVIEW_STALE = 'The offer changed since this preview. Preview it again.';

/** What a suppression hides, in the words of the choice that makes one. */
export function coverWords({
  scope,
  dimension,
  value,
}: {
  readonly scope: string;
  readonly dimension?: string;
  readonly value?: string;
}): string {
  return said(
    {
      finding: 'this finding',
      subject: 'every finding on this object',
      check: 'this check on this connection',
      'check-in': `this check where ${dimension ?? ''} is ${value ?? ''}`,
      connection: 'every finding on this connection',
    },
    scope,
  );
}

const NO_VALUES = {
  missing: 'not found',
  forbidden: 'not allowed',
  'over-budget': 'over the limit',
  unavailable: 'not available',
  invalid: 'not valid',
};

/** A value of the evidence as text: it is what a plugin's data said, so it is only ever text. */
export function evidenceText(value: unknown, reason: string | undefined): string {
  if (reason !== undefined && reason !== '') {
    return `No value: ${said(NO_VALUES, reason)}`;
  }

  return typeof value === 'string' && value !== '' ? value : (JSON.stringify(value) ?? 'No value');
}

const RESOLUTIONS = {
  cleared: 'The finding cleared.',
  'subject-gone': 'The object is gone.',
  withdrawn: 'The check was withdrawn.',
};
export const resolvedWords = (resolution: string): string =>
  Object.hasOwn(RESOLUTIONS, resolution)
    ? said(RESOLUTIONS, resolution)
    : 'The finding is resolved.';

export const ABSENT_WORDS: Readonly<Record<Absent, string>> = {
  off: "This finding can't be read: checks are turned off for this connection.",
  unchecked: "This finding can't be read: its connection is not checked now.",
  forgotten: 'The host no longer holds this finding.',
};

const STEPS = {
  opened: 'Opened',
  cleared: 'Cleared',
  reopened: 'Reopened',
  stale: 'Not confirmed',
  confirmed: 'Confirmed',
  suppressed: 'Suppressed',
  unsuppressed: 'Unsuppressed',
  'subject-gone': 'Object gone',
  updated: 'Changed',
  withdrawn: 'Withdrawn',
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
export const SUPPRESS_ENDS = [
  { value: '', label: 'Never' },
  { value: String(DAY), label: 'In 1 day' },
  { value: String(7 * DAY), label: 'In 7 days' },
  { value: String(30 * DAY), label: 'In 30 days' },
];
export const SNOOZE_ENDS = [
  { value: '', label: 'When it changes' },
  { value: String(HOUR), label: 'In 1 hour' },
  { value: String(DAY), label: 'In 1 day' },
  { value: String(7 * DAY), label: 'In 7 days' },
];

/** A time of the host as a person reads it, or nothing for no time. */
export function timeWords(at: string | null | undefined): string | undefined {
  return at === undefined || at === null || at === '' || at.startsWith('0001-')
    ? undefined
    : timeText(Date.parse(at));
}
