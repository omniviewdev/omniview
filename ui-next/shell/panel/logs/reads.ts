// How a Logs session is read, and what the host says about it (LOGS-MS 4.5): the choices of Since, the face of its control, what the log says once it was read again and why it was not, and why its controls cannot be used. The host
// owns the words of its own choices; the words a plugin gives for the options its resource supports (their labels) come in as they are. Nothing here names a kind of source: Since is a time to start from and Previous is what the
// plugin calls the reading of the instance before. Pure.

/** How far back the reader asks a log to start: the host's choices. A feed that supports a time to start from is opened with an absolute time, which the host works out when the reader chooses. */
export type LogSinceId = '5m' | '15m' | '1h' | '6h' | '24h';

/** One range the reader may choose: its length, its label in the menu and its words in a sentence. */
export type LogSinceChoice = {
  readonly id: LogSinceId;
  /** How far back it reaches, in milliseconds. */
  readonly ms: number;
  readonly label: string;
  readonly words: string;
  /** The length alone, beside another word. */
  readonly short: string;
};

/** The ranges, shortest first. The default, which is no range, is the feed's own tail and is `SINCE_DEFAULT`. */
export const SINCE_CHOICES: readonly LogSinceChoice[] = [
  { id: '5m', ms: 5 * 60_000, label: 'Last 5 minutes', words: 'last 5 minutes', short: '5 min' },
  {
    id: '15m',
    ms: 15 * 60_000,
    label: 'Last 15 minutes',
    words: 'last 15 minutes',
    short: '15 min',
  },
  { id: '1h', ms: 60 * 60_000, label: 'Last hour', words: 'last hour', short: '1 h' },
  { id: '6h', ms: 6 * 60 * 60_000, label: 'Last 6 hours', words: 'last 6 hours', short: '6 h' },
  {
    id: '24h',
    ms: 24 * 60 * 60_000,
    label: 'Last 24 hours',
    words: 'last 24 hours',
    short: '24 h',
  },
];

/** The choice of no range: the lines the feed starts with. */
export const SINCE_DEFAULT = { label: 'Latest lines', words: 'latest lines' } as const;

/** The range a session is read from: what the reader chose, and the time it came to when the log was last read. The time is worked out from the range and the clock at every reading: pressing the range again, or asking for the previous instance, counts it back from then. */
export type LogSince = { readonly id: LogSinceId; readonly from: Date };

/** What a session is read with: the range the reader chose, by its id, and whether the previous instance is read. */
export type LogReadWords = { readonly since: LogSinceId | undefined; readonly previous: boolean };

/** What the registry keeps of how a session is read: the range with the time it came to, and whether the previous instance is read. */
export type LogReads = { readonly since: LogSince | undefined; readonly previous: boolean };

/** What the reader changes about how a session is read. A member left out is not changed. */
export type LogReadChange = {
  /** A range, or `null` for the feed's own tail. */
  readonly since?: LogSinceId | null | undefined;
  readonly previous?: boolean | undefined;
};

/** The words and the label of a choice: the default's for no choice. */
export function sinceChoice(id: LogSinceId | undefined): Pick<LogSinceChoice, 'label' | 'words'> {
  return SINCE_CHOICES.find((choice) => choice.id === id) ?? SINCE_DEFAULT;
}

/** What the control says of how the log is read: the range, or the plugin's word for the previous reading first, as its lines are not of what runs now, with the length of the range after it. */
export function readsFace(
  { since, previous }: LogReadWords,
  previousLabel: string | undefined,
): string {
  if (!previous || previousLabel === undefined) {
    return sinceChoice(since).label;
  }

  const range = SINCE_CHOICES.find((choice) => choice.id === since);
  return range === undefined ? previousLabel : `${previousLabel} · ${range.short}`;
}

/**
 * What the status strip says once the log was read again: how it is read now, so that the sentence says the same whichever of the two options the reader changed ("Read again: last 15 minutes", "Read again: last 15 minutes,
 * Previous instance"), and the latest lines when neither is asked for. The previous reading goes by the plugin's own label for it.
 */
export function readNote({ since, previous }: LogReadWords, previousLabel: string): string {
  const parts = [
    ...(since === undefined ? [] : [sinceChoice(since).words]),
    ...(previous ? [previousLabel] : []),
  ];
  return `Read again: ${parts.length === 0 ? SINCE_DEFAULT.words : parts.join(', ')}`;
}

/** What the status strip says when the log could not be read again: that it was not, and why in the words the reason came in. */
export function reopenFailure(why: string): string {
  const said = why.trim();
  return said === ''
    ? 'The log was not read again.'
    : `The log was not read again: ${/[.!?]$/.test(said) ? said : `${said}.`}`;
}

/** How long the strip keeps what it says of a reading (that the log was read again, or why it was not), in ms: as long as it keeps the word that an export is whole or could not be saved (`EXPORT_NOTE_MS`). */
export const READ_NOTE_MS = 8000;

/** Why the controls cannot be used while the feed that was opened for them has not started, and while a change of the sources is on its way to the feed. */
export const CONNECTING = 'The log is connecting';
export const SOURCES_BUSY = 'The sources are being changed';

/** Why Since and Previous cannot be used now, in the words the controls say; undefined when they can. Connecting first: nothing is read again from a log that is still being made. */
export function readsReason({
  connecting,
  changing,
}: {
  readonly connecting: boolean;
  readonly changing: boolean;
}): string | undefined {
  if (connecting) {
    return CONNECTING;
  }

  return changing ? SOURCES_BUSY : undefined;
}
