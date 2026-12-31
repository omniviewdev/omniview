// The words of Settings' Resource history page. The page itself carries names, numbers, times and labels of a few words and no sentence: what a mark means, what a button does and what is not known are said here, and stand in a tip
// (on hover and on keyboard focus), in an accessible description, in a confirm dialog shown when a person acts, or in the guide. Plain functions and constants, so a test reads them and nothing else.

import type { GraphHistoryRemovalFailure } from '@omniviewdev/runtime/models';
import { ACCESS } from '../../../graph/words';

/** The titles of the page's sections: at most three words. */
export const SECTION = {
  connections: 'Recorded connections',
  older: 'Older details',
  disk: 'Free disk space',
  notListed: 'Not listed',
} as const;

/** The guide: the one place the page explains itself, behind the info mark of its title. Each row is a mark of the page and what it means. */
export const GUIDE = {
  label: 'About resource history',
  recording: 'Recording',
  recordingRows: {
    what: 'The host records how the resources of a connection and their relationships change while it is connected, so that you can look back at them.',
    all: 'All: every connection is recorded while it is connected, except the ones you turn off.',
    chosen: 'Chosen: only the connections you turn on are recorded.',
    access:
      'A connection is recorded, and read, only as far as its own access reaches: a kind of resource it cannot read is left out.',
    notListed:
      'Not listed: no plugin lists the connection now. It stays here until you turn it off.',
    removed:
      'Removed connection: the connection was removed, and what it recorded is still in the history. Clear history is in its menu, and the row goes when that history is cleared. Its switch, when it has one, is still on: recording goes on if the connection comes back, until you turn it off.',
    noAccess:
      'No access: recording is on, but the connection can’t read any kind of its resources, so the host records nothing with it.',
    cannotRecord:
      'Can’t record: recording is on, but the host can’t record any kind of the connection, so history can’t start.',
  },
  recordingNotes: {
    off: 'In Chosen, nothing is recorded until you turn a connection on.',
    shown:
      'Of the kinds it can read it shows everything recorded of them, including what other connections to the same system recorded and what was recorded before its own access began.',
  },
  older: 'Older details',
  olderRows: {
    sensitive:
      'Sensitive: a plugin can mark a type of resource sensitive. Omniview then records only its identity and relationships, and what it recorded before is listed here.',
    awaiting:
      'Awaiting choice: the older details are still in the history and can be read there. Nothing is removed until you choose.',
    removing:
      'Removing: a little at a time while Omniview runs, and after a restart. Stopping keeps what is not removed yet.',
    waiting:
      'Waiting: the removal begins as soon as no connection to the history records details of the type.',
    paused: 'Paused: the removal could not go on. It tries again, and Retry asks at once.',
    removed:
      'Removed: labels and recorded details are gone. Identity, times and relationships stay.',
    onDisk: 'Removed, not compacted: the history’s files may still hold them until you compact.',
    kept: 'Kept: the older details stay readable in the history. You can still remove them.',
    unknown:
      'Not known: Omniview cannot tell whether older details exist, because the history was written before it kept a record of how it recorded each type.',
    shared: 'Same history: a choice here is a choice for the connections shown beside it.',
  },
  clear: 'Clear history',
  clearRows: {
    clearing:
      'Clearing: everything recorded of the history is being deleted, a little at a time. Nothing is read from it, and nothing is recorded into it, until it is done.',
    paused:
      'Clearing paused: the clearing could not go on. It tries again, and Retry asks at once. Once it has failed several times, Stop leaves the history partly deleted.',
    stopped:
      'Partly cleared: the clearing was stopped. What it had deleted stays deleted, and what was left stays in the history.',
    cleared:
      'Cleared: the history holds only what was recorded since. Recording goes on if it is on.',
    onDisk:
      'Cleared, not compacted: the history’s files may still hold what was deleted until you compact.',
    shared:
      'Also clears for: a choice to clear is a choice for the connections the question names, because they have the same history.',
    more: 'More: the small button of a row opens what can be done to its history. Clear history is there.',
    lost: 'Record lost: the host could not read what it had recorded of your choices and moved it aside. Choices about older details and clearings that were under way may have been lost.',
  },
  usage: 'Size limit',
  usageRows: {
    gauge:
      'Size: what a connection’s history uses of its size limit, which is the limit of each connection. Past it, the oldest history of that connection is deleted first.',
    kept: 'The days the limit keeps, estimated from how much the history holds over the days it holds. Shown after two days.',
    near: 'Near limit: the connection’s history is over 80% of its limit, or would reach it within 14 days at that rate.',
    at: 'At limit: the oldest history of the connection is being deleted to stay under the limit.',
    over: 'Over limit: what the connection has now is more than its limit, and nothing older is left to delete. Raise the limit.',
    resources:
      'Resources: how many a connection has now, and its share of all that are counted. Read while it is connected.',
    since: 'Since: the day the connection’s own history begins.',
    size: 'Connections that read the same cluster or account share one history, and show the same size. Turn a connection off, or clear its history, to free room.',
  },
  disk: 'Free disk space',
  diskRows: {
    deletes:
      'The host deletes history past the days it is kept, a little at a time, and the history deletes the oldest of a connection past its size limit. The room that leaves is reused by what is recorded next.',
  },
  diskNotes: {
    compact:
      'Compacting gives it back to the disk. It needs free disk space of up to twice the size of the history’s file, can take minutes, and pauses recording while it runs.',
  },
} as const;

/** Everything the older details of one connection say in a tip or a description. */
export const OLDER = {
  /** The name of a group of rows that are of one connection. */
  groupOf: (connection: string): string => `Older details of ${connection}`,
  /** The kind of a type's chip, and what it says. */
  sensitive: 'Only identity and relationships are recorded.',
  sensitiveLabel: 'Sensitive',
  unknownLabel: 'Not known',
  unknown:
    'The history may hold older details. Omniview cannot tell: it was written before Omniview kept a record of how it recorded each type.',
  sameHistory: 'Same history',
  sameHistoryDetail: 'A choice here is a choice for these connections too.',
  earlier: 'Earlier history',
  earlierDetail:
    'The older details are in the history this connection used before: it records into another one now.',
  removed: 'removed',
  state: {
    awaiting: 'Awaiting choice',
    removing: 'Removing',
    waiting: 'Waiting',
    paused: 'Paused',
    removed: 'Removed',
    kept: 'Kept',
  },
  /** The one word beside the mark of a row: what its glyph says, for a person who does not know the glyph yet. */
  word: {
    awaiting: 'Choose',
    removing: 'Removing',
    waiting: 'Waiting',
    paused: 'Paused',
    removed: 'Removed',
    kept: 'Kept',
  },
  /** What the time beside a row is, by the state of the row. */
  time: {
    awaiting: 'Details recorded before this time are the older details.',
    kept: 'When you chose.',
    removed: 'When the removal ended.',
  },
  /** The detail of a state's mark: what it means, as a tip and as a description. A line is a sentence. */
  awaiting: (before: string): string =>
    `${before === '' ? 'Details recorded earlier' : `Details recorded before ${before}`} are still in the history and can be read there.\nNothing is removed until you choose.`,
  removing:
    'Labels and details of older versions are being removed, a little at a time while Omniview runs and after a restart.\nStopping keeps what is not removed yet readable.',
  waiting:
    'Nothing has been removed yet. The removal begins as soon as no connection to this history records details of these types, then goes on a little at a time.\nStopping keeps the older details readable.',
  paused: (failure: GraphHistoryRemovalFailure): string =>
    `${FAILURES[failure]}\nStopping keeps what is not removed yet readable.`,
  done: (on: string, versions: string, compacted: boolean): string =>
    `${on === '' ? '' : `On ${on}, `}${versions} lost their labels and details.\n${compacted ? 'The removed details are gone from the history’s files too.' : 'They may stay in the history’s files until it is compacted.'}`,
  kept: (on: string, partial: string | undefined): string =>
    `You chose${on === '' ? '' : ` on ${on}`} to keep the ${partial === undefined ? '' : 'rest of the '}older labels and details. ${partial === undefined ? 'They stay' : `${partial} The rest stay`} readable in the history.\nYou can still remove them.`,
  /** `5,000 versions already lost their labels and details and stay removed.` */
  keptPartial: (versions: string, n: number): string =>
    `${versions} already ${n === 1 ? 'lost its' : 'lost their'} labels and details and ${n === 1 ? 'stays' : 'stay'} removed.`,
  versions: (n: number): string =>
    `${n.toLocaleString('en-US')} ${n === 1 ? 'version' : 'versions'}`,
  /** The names of the buttons of a row. */
  remove: 'Remove',
  keep: 'Keep',
  stop: 'Stop',
  retry: 'Retry',
  compact: 'Compact',
  /** Why a button of a row cannot be pressed: a description, not drawn. */
  busy: 'Another choice is being saved.',
  /** The name of the bar of a removal under way. */
  progress: 'Removing older details',
  /** What a button of a row does and to what, for assistive technology: the same word on every row is told apart by it. */
  describe: (verb: string, names: string, connection: string): string =>
    `${verb} older details of ${names} of ${connection}`,
} as const;

const FAILURES: Readonly<Record<GraphHistoryRemovalFailure, string>> = {
  unavailable: 'The history is not available right now. The removal goes on when it is.',
  limit: 'The history has no room to go on, so the removal paused. It goes on when there is room.',
  timedOut: 'A step took too long. The removal tries again.',
  failed: 'A step failed. The removal tries again.',
};

/** The one banner of the older details, and the way a read that failed is told. */
export const OLDER_PROBLEM = {
  changed: { title: 'Older details changed', text: 'Nothing was changed.' },
  retry: { title: 'Not retried' },
  dismiss: 'Dismiss',
  listFailed: 'Can’t list older details',
  listFailedDetail:
    'Whether the history holds details of a type now marked sensitive is not known.',
  retryList: 'Retry',
  stale: 'Out of date',
  staleDetail: 'The list could not be refreshed. What is shown may be out of date.',
} as const;

/** The confirm dialogs of a choice: what is deleted and what stays, in two short lines; what keeping leaves readable; what stopping keeps. */
export const CHOICE = {
  failed: 'The choice could not be saved.',
  also: 'Also for',
  connection: 'Connection',
  removedConnection: 'Removed connection',
  remove: {
    title: 'Remove older details',
    confirm: 'Remove',
    message: 'Deletes the labels and recorded details of those older versions.',
    stays: 'Identity, times and relationships stay.',
  },
  keep: {
    title: 'Keep older details',
    confirm: 'Keep',
    message: 'Older details of a type now marked sensitive stay readable in the history.',
    stays: 'Nothing new is recorded with details either way.',
  },
  stop: {
    title: 'Stop removing',
    confirm: 'Stop',
    message: 'The older details that are not removed yet stay readable in the history.',
    stays: 'What was removed stays removed.',
  },
} as const;

const CLEAR_FAILURES: Readonly<Record<GraphHistoryRemovalFailure, string>> = {
  unavailable: 'The history is not available right now. The clearing goes on when it is.',
  limit: 'The history has no room to go on, so the clearing paused. It goes on when there is room.',
  timedOut: 'A step took too long. The clearing tries again.',
  failed: 'A step failed. The clearing tries again.',
};

/** Everything the clearing of a history says in a tip or a description, and the confirm dialogs of its choices: what is deleted and that it cannot be undone, in two short lines, and what a stop leaves, in two. */
export const CLEAR = {
  /** The item of a row's menu that opens the dialog. */
  item: 'Clear history',
  /** The one small control of a row that opens its menu: its accessible name, which tells the same control of one row from another's, and its tip. */
  more: (connection: string): string => `More about ${connection}`,
  moreTip: 'More',
  /** The name of the menu a row's control opens. */
  menu: (connection: string): string => `Recorded history of ${connection}`,
  retry: 'Retry',
  stop: 'Stop',
  deleted: 'deleted',
  progress: 'Clearing history',
  also: 'Also clears for',
  alsoStops: 'Also stops for',
  /** Why a button of a row cannot be pressed: a description, not drawn. */
  busy: 'Another choice is being saved.',
  state: {
    clearing: 'Clearing',
    paused: 'Paused',
    stopping: 'Stopping',
    stopped: 'Partly cleared',
    cleared: 'Cleared',
    onDisk: 'Cleared, not compacted',
  },
  time: 'When the clearing ended.',
  timeStopped: 'When the clearing was stopped.',
  /** What a button does and to what, for assistive technology: the same word on every row is told apart by it. */
  describe: (verb: string, connection: string): string =>
    `${verb} the recorded history of ${connection}`,
  describeStop: (connection: string): string =>
    `Stop clearing the recorded history of ${connection}`,
  /** The detail of a state's mark: what it means, as a tip and as a description. A line is a sentence. */
  clearing:
    'Everything recorded of this history is being deleted, a little at a time while Omniview runs and after a restart.\nNothing is read from it, and nothing is recorded into it, until that is done. Then recording goes on if it is on.',
  paused: (failure: GraphHistoryRemovalFailure): string =>
    `${CLEAR_FAILURES[failure]}\nNothing is read from the history, or recorded into it, until it is cleared.`,
  stopping:
    'The clearing is being stopped, and the history stays closed until it has been told.\nThen it is read as far as it was cleared, and recording goes on if it is on.',
  stopped: (on: string, records: string, compacted: boolean): string =>
    `${on === '' ? '' : `On ${on}, `}the clearing was stopped with ${records} deleted from the history. What was left stays in the history.\n${compacted ? 'What was deleted is gone from the history’s files too.' : 'What was deleted may stay in the history’s files until it is compacted.'}`,
  done: (on: string, records: string, compacted: boolean): string =>
    `${on === '' ? '' : `On ${on}, `}${records} deleted from the history.\n${compacted ? 'They are gone from the history’s files too.' : 'They may stay in the history’s files until it is compacted.'}`,
  records: (n: number): string => `${n.toLocaleString('en-US')} ${n === 1 ? 'record' : 'records'}`,
  dialog: {
    title: 'Clear history',
    confirm: 'Clear',
    message: 'Deletes everything recorded in this history: resources, relationships and coverage.',
    /** The connection has more than one history: the dialog says how many. */
    many: (histories: number): string =>
      `Deletes everything recorded in these ${String(histories)} histories: resources, relationships and coverage.`,
    cannotUndo: 'This cannot be undone.',
  },
  stopDialog: {
    title: 'Stop clearing',
    confirm: 'Stop',
    message: 'The history is left partly deleted.',
    untouched: 'Nothing was deleted yet, so the history is left as it was.',
    stays: 'What was deleted stays deleted, and what is left is read again.',
  },
  /** The mark of the Recorded connections section when the host could not read its record: the tip says when, and what may be gone. */
  lost: {
    label: 'Record lost',
    detail: (on: string): string =>
      `${on === '' ? 'The' : `On ${on}, the`} host could not read what it had recorded of your choices, and moved it aside.\nChoices about older details and clearings that were under way may have been lost.`,
  },
} as const;

/** The one banner of a choice to clear, and the words of its dismissal. */
export const CLEAR_PROBLEM = {
  changed: { title: 'History changed', text: 'Nothing was cleared.' },
  retry: { title: 'Not retried' },
  dismiss: 'Dismiss',
} as const;

/** The connections list: a state of the list is a glyph and a few words, and the rest is a tip. */
export const CONNECTIONS = {
  loading: 'Loading',
  // Not "No connections": the build guard of scripts/ui-flavour.test.mjs reads that as a word of a plugin's own list.
  empty: 'Nothing to record',
  recordedFailed: 'Can’t read the list',
  recordedFailedDetail: 'The recorded connections are unavailable.',
  listFailed: 'Can’t list connections',
  listFailedDetail: 'The list of connections is unavailable.',
  retry: 'Retry',
  notListed: 'Not listed',
  notListedDetail: 'No plugin lists this connection now. It can be turned off here.',
  removed: 'Removed',
  removedDetail:
    'The connection was removed. What it recorded is still in the history, and Clear history is in its menu. When its switch is on, it records again if the connection comes back.',
  /** A recorded connection that records nothing, worded as the Graph page words its state: its own access reads no kind of it, or the host cannot record the kinds it reads. The word is drawn; the sentence is a tip and a description. */
  noAccess: {
    word: 'No access',
    detail:
      'Recording is on, but this connection can’t read any kind of its resources, so the host records nothing with it.',
  },
  cannotRecord: {
    word: 'Can’t record',
    detail:
      'Recording is on, but the host can’t record any kind of this connection, so history can’t start.',
  },
  /** The history as a whole records nothing, named as the Graph page names it. One sentence for both causes, a file that could not be opened and one found damaged in use, and what the history provider does with a damaged one. */
  file: {
    word: ACCESS.file.title,
    detail:
      'Nothing is recorded now. The history file can’t be used. A damaged file is set aside when Omniview quits or starts, and a new history begins. The old one is kept for up to 30 days.',
  },
  notInBuild: {
    word: ACCESS.notInBuild.title,
    detail: `Nothing is recorded now. ${ACCESS.notInBuild.description}`,
  },
  saveFailed: 'Not saved',
  saveFailedFallback: 'The recorded connections could not be saved.',
  unavailable: 'Unavailable',
  /** Why the switches of the connections are drawn off, and cannot be pressed, while the whole history is off: its own switch, above them, is the one way to turn it on. */
  historyOff: 'History is off. Turn on Enabled, above, to choose what is recorded.',
  groupOf: (plugin: string): string => `Connections of ${plugin}`,
  toggle: (name: string): string => `Record history of ${name}`,
  toggleUnlisted: (connection: string, plugin: string): string =>
    `Record history of ${connection} of ${plugin}`,
  unlistedGroup: 'Recorded connections no plugin lists',
  removedGroup: 'Removed connections',
} as const;

/** The mode control of the connections list: one setting with two values. A tip is a name of at most three words; what each does is in the guide. */
export const RECORD = {
  label: 'Record',
  all: { label: 'All', tip: 'Every connection' },
  chosen: { label: 'Chosen', tip: 'Only chosen' },
} as const;

/** How full each connection's history is, and what it holds: numbers and marks, and no sentence. A tip is a name of at most three words, and the sentences are the guide's. */
export const USAGE = {
  /** The name of the meter of a connection's history against its size limit, and of the figure when the host sets no limit. */
  size: 'Size',
  used: 'Used',
  near: 'Near limit',
  at: 'At limit',
  over: 'Over limit',
  /** The tip of the days the limit keeps. */
  kept: 'Days kept',
  resources: 'Resources',
  since: 'Since',
  /** The share of the resources that are counted, beside the count. */
  share: 'Share',
  /** The dash of a figure the host does not say: a connection that is not connected has no count and no start. */
  notKnown: 'Not known',
} as const;

/** The compaction row: two numbers beside the button, and a tip for what the numbers are. */
export const COMPACTION = {
  button: 'Compact',
  retry: 'Retry',
  mark: 'Compact the history',
  needs: 'needs',
  free: 'free',
  noFile: 'No file yet',
  noFileDetail: 'The history has no file yet, so there is nothing to compact.',
  nothing: 'Nothing to compact',
  /** What the two numbers are. */
  numbers: (file: string, needed: string): string =>
    `The history’s file is ${file}.\nCompacting needs free disk space of up to twice that, ${needed}, and can take minutes: recording pauses while it runs.`,
  unreadFile:
    'The size of the history’s file could not be read.\nCompacting needs free disk space of up to twice that, and can take minutes: recording pauses while it runs.',
  unknownFree: 'How much is free on the disk that holds the history is not known.',
  short: (free: string, needed: string): string =>
    `Only ${free} is free on the disk that holds the history, and compacting may need up to ${needed}.`,
  notEnough: 'Not enough room',
  running: 'Compacting',
  runningDetail: 'The history is being compacted.',
  done: 'Compacted',
  doneDetail: 'The history was compacted.',
  failed: 'Not compacted',
  failedDetail: 'The history could not be compacted. It is as it was.',
  confirm: {
    title: 'Compact history',
    confirm: 'Compact',
    stops: 'If it runs out of room it stops, and the history is as it was.',
  },
} as const;
