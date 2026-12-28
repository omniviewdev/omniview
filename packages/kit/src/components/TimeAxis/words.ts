/**
 * The words the time parts say themselves, in the product's voice: plain sentences, sentence case, never a storage term. A string a
 * caller should own (the name of the control, a reason a gap happened, the note of a band) is a prop, not a word here. What the strip
 * draws is a label of a few words, a number or a time: the sentences here are the tips, the names and the description of the marks.
 */
export const WORDS = {
  live: 'Live',
  now: 'Now',
  followingNow: 'Following now',
  followLive: 'Follow live',
  previousChange: 'Previous change',
  nextChange: 'Next change',
  noEarlierChange: 'There is no earlier change.',
  noLaterChange: 'There is no later change.',
  followingNoLater: 'Following now: there is nothing later.',
  rangeShown: 'Range shown',
  timeZone: 'Time zone',
  local: 'Local',
  utc: 'UTC',
  observed: 'Observed',
  partlyObserved: 'Partly observed',
  notObserved: 'Not observed',
  beforeStart: 'Before history starts',
  coverageUnknown: 'Coverage unknown',
  changes: 'Changes',
  undatedChanges: 'Found after a gap, time unknown',
  keyToStrip: 'Key to the time axis',
  timeOptions: 'Time options',
  listOfFacts: 'The time axis as a list',
  coverageTable: 'Coverage',
  busiestTable: 'Busiest times',
  columnRange: 'Time',
  columnState: 'State',
  columnLength: 'Length',
  columnNote: 'Note',
  columnChanges: 'Changes',
  showAsList: 'Show as a list',
  hideList: 'Hide the list',
  reading: 'Reading…',
  readingCoverage: 'Reading…',
  coverageNotRead: 'Not read',
  /** The sentence of the strip whose coverage could not be read: its accessible name and its tip, since the strip draws two words. */
  coverageNotReadDetail:
    'Which times were observed could not be read. What happened in them is unknown, not absent.',
  tryAgain: 'Try again',
  goToStart: 'Go to start',
  hideStrip: 'Hide the time axis',
  showStrip: 'Show the time axis',
  compare: 'Compare',
  window: 'Window',
  timeA: 'Time A',
  timeB: 'Time B',
  time: 'Time',
  windowStart: 'Window start',
  windowEnd: 'Window end',
  releaseToRead: 'release to read',
  enterToRead: 'Enter to read',
  outsideRange: 'Outside the range shown.',
  outsideShort: 'Outside range',
  gapsBetween: 'Gaps between',
  historyStarts: 'History starts',
  unavailable: 'Unavailable',
} as const;

/** `1 gap`, `2 gaps`. */
export const counted = (count: number, noun: string): string =>
  `${count} ${noun}${count === 1 ? '' : 's'}`;
