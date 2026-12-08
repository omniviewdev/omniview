import type { GraphHistoryDetails, GraphHistoryEndReason, GraphHistoryNodeState, GraphHistoryTypeState } from '@omniviewdev/runtime/models';

// The Graph page's words (docs/ui-next/AGENTS.md: strings live in `words.ts` per area). Plain sentences in sentence case. Time is "found after a gap", "not observed", "history starts", and never a storage term. A failed read is said in the
// page with a way to ask again, in the host's own words, and is never drawn as an empty graph. "Nothing was observed" and "observed, and nothing changed" are different sentences. No sentence holds a number the page did not read.

/** What the tab and the palette call the page. */
export const PAGE = 'Graph';

/** What the tab says for a route: the page, and the resource it is about when it names one. */
export const pageTitle = (resource: string | undefined): string => (resource === undefined ? PAGE : `${PAGE} · ${resource}`);

/** Why the window does not offer the page: asked of a route that names it in a build with no graph history. */
// graph-history: remove at publication
export const NOT_IN_THIS_BUILD = 'Resource history is not in this version of Omniview.';

const plural = (count: number, one: string, many: string): string => `${String(count)} ${count === 1 ? one : many}`;

export const LANDMARK = {
  explorer: 'Find and filter',
  canvas: 'Graph of resources',
  inspector: 'Details',
  status: 'Graph status',
  statusEnd: 'Graph read',
  toolbar: 'Graph view',
} as const;

export const CONNECTION = {
  label: 'Connection',
  placeholder: 'Choose a connection',
  recording: 'Recording',
  notRecording: 'Not recording',
  starting: 'Starting to record',
  unrecordable: 'Nothing can be recorded',
  waiting: 'Recording when connected',
  none: 'No connection records history.',
} as const;

export const FINDER = {
  kind: 'Kind',
  kindPlaceholder: 'Choose a kind',
  name: 'Find by name',
  results: 'Matching resources',
  reading: 'Reading…',
  chooseKind: 'Choose a kind to find a resource of it by name.',
  /** What the finder finds, said for the time the page shows: the resources that exist then and no others, matched by the start of their name. One that had been removed by then is not listed, and is reached from the graph of what it was joined to. */
  helpNow: 'Finds the resources that exist now, by the start of their name. A resource that was removed is not found here: reach it from the graph of what it was joined to.',
  helpThen: 'Finds the resources that existed at the time shown, by the start of their name. A resource that had been removed by then is not found here: reach it from the graph of what it was joined to.',
  none: 'No resource of this kind matches.',
  showMore: 'Show more',
  keepLooking: 'Keep looking',
  limit: 'More resources match than are listed. Type more of the name to narrow the search.',
  scan: 'The search stopped before it had looked through all of them.',
  partial: 'Part of this kind was not observed at this time, so a resource that exists may be missing from the list. That is unknown, not absent.',
  beforeStart: (start: string): string => `History starts on ${start}. Nothing is known of earlier times, so no resource is found.`,
  failed: 'The resources couldn’t be listed.',
  moreFailed: 'The next resources couldn’t be listed.',
  noKinds: 'No kind of this connection is recorded yet.',
  retry: 'Try again',
  partialKind: 'Recorded as its resources are met',
} as const;

export const FILTERS = {
  show: 'Show on the graph',
  label: 'Filters',
  kinds: 'Kinds',
  relationships: 'Relationships',
  notRecordedYet: 'Not recorded yet',
  notRecordedReason: 'This kind of relationship is not recorded, so no line of it can be drawn.',
  showRemoved: 'Show removed resources',
} as const;

/** What the host does with a kind of the connection, in a few words. */
export const typeStateWord = (state: GraphHistoryTypeState): string => {
  switch (state) {
    case 'recording':
      return 'Recording';
    case 'starting':
      return 'Starting';
    case 'interrupted':
      return 'Interrupted, trying again';
    case 'stopped':
      return 'Stopped';
    case 'noEnvironment':
      return 'Not recorded: no identity that outlives the connection';
    case 'overLimit':
      return 'Not recorded: more kinds than are recorded for one connection';
    case 'unsupportedScope':
      return 'Not recorded: its resources can’t be listed by scope';
  }
};

/** What the host keeps of the labels and the facts of the resources of a kind it follows, in a few words. */
export const detailsWord = (details: GraphHistoryDetails): string => {
  switch (details) {
    case 'recorded':
      return 'Labels and details';
    case 'undeclared':
      return 'Labels, and details as of the last recorded change';
    case 'sensitive':
      return 'Identity and relationships only';
  }
};

export const RECORDED = {
  title: 'What is recorded',
  kinds: 'Kinds',
  partial: 'Recorded as its resources are met: what was never listed can’t be ruled out.',
  unrecorded: 'Relationships not recorded',
  nothing: 'Nothing is recorded of this connection yet.',
} as const;

export const TOOLBAR = {
  steps: 'Steps',
  stepsLabel: 'Steps from the centre',
  view: 'Show as',
  centredOn: (kind: string, name: string): string => `Centred on ${kind} ${name}`,
  stepOption: (count: number): string => plural(count, 'step', 'steps'),
} as const;

export const AXIS = {
  label: 'Time axis',
  backToLive: 'Back to live',
  startOfHistory: 'Go to start of history',
  chooseResource: 'Choose a resource to see when it changed',
  preset24h: '24 h',
  preset7d: '7 d',
  presetAll: 'All',
  /** The button of all the history while it is younger than a week: it says how much that is. */
  presetAllSince: (span: string): string => `All · ${span}`,
  /** What the axis says after "Following now" while the graph is read again on a timer: the read is as old as it says, and it is asked again about every half minute, because the host has no event for a recorded change yet. */
  following: (ago: string, seconds: number): string => `updated ${ago} · checks about every ${String(seconds)} s`,
} as const;

export const CANVAS = {
  find: { title: 'Find a resource', hint: 'Choose a kind and search by name. The graph shows what the resource is connected to, now or at any time that was recorded.' },
  noRecord: { title: 'No history of this resource', hint: 'Omniview has no record of it at this time. It may not have existed yet, or its kind may not have been recorded. Move the time, or go back to live.' },
  noRecordNow: { title: 'No history of this resource', hint: 'Omniview has recorded nothing about it. Its kind may not be recorded, or it was never seen while the connection was watched.' },
  beforeStart: (start: string): { readonly title: string; readonly hint: string } => ({ title: 'No history for this time', hint: `History starts on ${start}. Move the time forward to then or later.` }),
  failed: 'Graph history couldn’t be read',
  nodes: { noun: 'resource', plural: 'resources' },
  edges: { noun: 'relationship', plural: 'relationships' },
  key: 'Key',
  keyExists: 'Exists',
  keyRemoved: 'Removed: dashed, no live link',
  keyLastSeen: 'Last seen before a gap',
  keyHidden: 'More connections: click to show',
  steps: (count: number): string => plural(count, 'step', 'steps'),
  label: (parts: { readonly resources: number; readonly relationships: number; readonly centre: string; readonly steps: number; readonly when: string }): string =>
    `Graph, ${plural(parts.resources, 'resource', 'resources')} and ${plural(parts.relationships, 'relationship', 'relationships')}, centred on ${parts.centre}. ${plural(parts.steps, 'step', 'steps')}. ${parts.when}`,
  showingNow: 'Showing now.',
  showingAt: (moment: string): string => `As it was at ${moment}.`,
  listIs: 'The same resources and relationships as a list.',
} as const;

export const BANNER = {
  ignored: (names: readonly string[]): string => `The link named ${names.join(' and ')} that Omniview couldn’t read, so ${names.length === 1 ? 'it was' : 'they were'} left out.`,
  pastTitle: (moment: string): string => `As it was at ${moment}`,
  pastMessage: 'This is a past state of the graph, not what is there now.',
  gapTitle: 'Nothing was watching at this time',
  gapMessage: (lastKnown: string, from: string, to: string): string => `The last known state is shown, from ${lastKnown}. Nothing was observed from ${from} to ${to}, so what changed in between is not known.`,
  beforeStartTitle: (start: string): string => `History starts on ${start}`,
  beforeStartMessage: 'Nothing is known about earlier times.',
  staleTitle: 'The latest read failed',
  staleMessage: (ago: string): string => `The graph is as it was read ${ago}.`,
  partialTitle: 'Part of this view was not observed.',
  partialMessage: (kinds: readonly string[], others: boolean): string => {
    const one = kinds.length === 1 && !others;
    return `${kinds.join(', ')}${others ? ' and others' : ''} ${one ? 'was' : 'were'} not observed at this time. ${one ? 'It is' : 'They are'} drawn as last seen and may have changed: unknown, not absent.`;
  },
  truncatedTitle: (shown: number): string => `Showing ${plural(shown, 'resource', 'resources')}.`,
  truncatedMessage: 'Some are left out. Show fewer steps, hide kinds or start from a more specific resource to see the rest.',
  changesFailed: 'The changes in this range couldn’t be read. The bars are not drawn, because nothing is known about them.',
  changesScan: 'The history did not read every gap in what it observed for this range, so a change drawn at a time may have happened earlier: it may have been found only after a gap.',
  tooManyGaps: 'There are too many gaps in this range to draw them. Choose a shorter range.',
  unitsCut: 'The graph holds more kinds and places than one read of what was observed can name, so the bands cover part of it.',
  fewerSteps: (steps: number): string => `Show ${plural(steps, 'step', 'steps')}`,
  moreStepsTitle: (steps: number): string => `More beyond ${plural(steps, 'step', 'steps')}`,
  moreStepsMessage: 'Everything within these steps is shown. Some resources are connected further out.',
  moreSteps: (steps: number): string => `Show ${plural(steps, 'step', 'steps')}`,
  retry: 'Try again',
  settings: 'Choose what is recorded',
} as const;

/** What a link parameter that could not be read was about, in a few words. */
export const ignoredWord = (name: string): string => (name === 'resource' ? 'a resource' : name === 'at' ? 'a time' : name === 'depth' ? 'a number of steps' : name);

/** What a bound that cut a read means, in a sentence. */
export const causeWord = (cause: string, depth: number): string => {
  switch (cause) {
    case 'depth':
      return `There are more connections beyond ${plural(depth, 'step', 'steps')}.`;
    case 'nodes':
      return 'The graph has more resources than one read holds.';
    case 'edges':
      return 'More relationships exist than one read holds.';
    case 'fanOut':
      return 'A resource has more connections than are followed.';
    case 'rows':
      return 'The read reached its limit.';
    case 'scan':
      return 'The read stopped at its time limit before it was complete.';
    default:
      return 'The read was cut by a limit.';
  }
};

export const STATUS_LINE = {
  resources: (count: number): { readonly value: string; readonly label: string } => ({ value: String(count), label: count === 1 ? 'resource' : 'resources' }),
  relationships: (count: number): { readonly value: string; readonly label: string } => ({ value: String(count), label: count === 1 ? 'relationship' : 'relationships' }),
  shown: (shown: number, read: number): string => `${String(shown)} of ${String(read)} shown`,
  stepsFrom: (steps: number, centre: string): string => `${plural(steps, 'step', 'steps')} from ${centre}`,
  nothingJoined: 'Nothing is joined to it',
  nothingJoinedThen: 'Nothing was joined to it at this time',
  complete: (limit: number): string => `Nothing left out (limit ${String(limit)})`,
  cut: (limit: number): string => `Some are left out (limit ${String(limit)} reached)`,
  moreBeyond: (steps: number): string => `Complete to ${plural(steps, 'step', 'steps')}, more beyond`,
  cutEdges: 'Some relationships are left out',
  cutFanOut: 'Some connections are not followed',
  cutRows: 'The read reached its limit',
  cutScan: 'The read stopped at its time limit',
  cutOther: 'Some are left out',
  updated: (ago: string): string => `Updated ${ago}`,
  refreshing: 'Updating…',
  asOf: (moment: string): string => `As of ${moment}`,
  readIn: (ms: number): string => `Read in ${String(ms)} ms`,
  noChanges: 'Observed, and no changes in this range',
  nothingObserved: 'Nothing was observed in this range',
  changesCut: 'The bars cover the earlier part of the range',
} as const;

export const INSPECTOR = {
  empty: { title: 'Nothing selected', hint: 'Select a resource or a relationship on the graph to see what was recorded about it.' },
  kind: 'Kind',
  name: 'Name',
  labels: 'Labels',
  noLabels: 'No labels are recorded.',
  withheldLabels: 'These labels are recorded by name only: their values are not kept.',
  withheldList: 'Labels recorded by name only',
  recorded: 'Recorded details',
  noDetails: 'No details are recorded for this resource.',
  undeclaredDetails: 'The plugin does not say which details to follow, so these are the details as of the last recorded change.',
  sensitive: 'This kind of resource is sensitive: only its identity and its relationships are recorded, with no labels and no details.',
  relationships: 'Relationships',
  noRelationships: 'No relationships are drawn for this resource.',
  unrecorded: (types: readonly string[]): string => `Relationships of these kinds are not recorded: ${types.join(', ')}.`,
  loading: 'Reading what was recorded…',
  failed: 'What was recorded about it couldn’t be read.',
  failedWhy: 'The read of its versions failed. The rest of what is drawn was read separately.',
  absent: 'Omniview has no record of this resource at this time.',
  moreDetails: (count: number): string => `${plural(count, 'more detail is', 'more details are')} recorded and not listed here.`,
  moreItems: (count: number): string => `and ${String(count)} more`,
  retry: 'Try again',
  close: 'Close details',
  began: 'Recorded since',
  /** A time the host noticed only after a gap in what it observed: it lies some time between the start of the gap and the moment the host noticed it. */
  between: (from: string, to: string): string => `some time between ${from} and ${to}`,
  betweenValue: (from: string, to: string): string => `Some time between ${from} and ${to}`,
  timesScan: 'The history did not read every gap in what it observed for this answer, so a time here may be when a change was found after a gap, not when it happened.',
  ended: 'Until',
  removedTitle: 'Removed',
  removedMessage: (moment: string): string => `This resource no longer exists. It was removed ${moment}.`,
  lastSeenTitle: 'Last known state',
  lastSeenMessage: 'This resource’s kind was not observed at this time. What is shown is the last state that was recorded.',
  from: 'From',
  to: 'To',
  since: 'Since',
  until: 'Until',
  stateExists: 'Exists',
  stateEnded: 'Ended',
  lastKnown: 'Last known',
  replaced: 'Replaced',
  relationship: 'Relationship',
  edgeTitle: (source: string, word: string, target: string): string => `${source} ${word} ${target}`,
  edgeEnded: (moment: string): string => `This relationship ended ${moment}.`,
  endedChange: 'Ended by a change',
} as const;

export const ACCESS = {
  loading: 'Reading what is recorded…',
  choose: { icon: 'network', title: 'Choose a connection', hint: 'History is recorded for these connections. Choose one to see how its resources and the relationships between them changed.' },
  nothingRecorded: {
    icon: 'history',
    title: 'History is off for every connection',
    hint: 'Turn it on for a connection to record how its resources and their relationships change, so you can look back at them. History starts when you turn it on. Earlier changes can’t be recovered.',
    action: 'Choose what is recorded',
  },
  noneConnected: { icon: 'unplug', title: 'No connection that records history is connected', hint: 'Connect one to see how its resources and relationships changed. What was recorded before is read while the connection is connected.' },
  unreadable: { icon: 'triangle-alert', title: 'The connections couldn’t be listed', hint: 'History is read for a connection of this window, and the list of them could not be read.' },
  off: {
    icon: 'history',
    title: (name: string): string => `History is off for ${name}`,
    hint: 'Turn it on to record how resources and their relationships change, so you can look back in time. History starts when you turn it on. Earlier changes can’t be recovered.',
    turnOn: 'Turn on history',
    turningOn: 'Turning on history',
    choose: 'Choose what is recorded',
    memoryTitle: 'Memory',
    memory: 'While history is on, Omniview keeps the watched kinds of this connection in memory for as long as the connection is open.',
    failedTitle: 'History couldn’t be turned on',
    failed: 'The setting could not be saved. Try again, or choose what is recorded in Settings.',
  },
  file: { icon: 'triangle-alert', title: 'History can’t be used on this computer', hint: 'The file that holds it couldn’t be opened. Nothing was changed. Omniview tries again each time it starts.' },
  // graph-history: remove at publication
  notInBuild: { icon: 'history', title: 'Resource history isn’t in this version of Omniview', hint: 'This version doesn’t include resource history, so there is nothing to show.' },
  notConnected: {
    icon: 'unplug',
    title: (name: string): string => `${name} isn’t connected`,
    hint: 'History is read while the connection is connected. Connect it to see how its resources changed.',
  },
  starting: { icon: 'clock', title: 'Nothing recorded yet', hint: 'History starts when the connection has finished its first read. Earlier changes can’t be shown. This page asks again every few seconds.' },
  unrecordable: {
    icon: 'triangle-alert',
    title: (name: string): string => `Nothing of ${name} can be recorded yet`,
    hint: 'Recording is on, but the host can’t record any kind of this connection, so history can’t start. Each kind is listed with the reason. History starts when one of them can be recorded. This page asks again every few seconds.',
    kinds: 'Kinds of this connection',
  },
  failed: { title: 'Graph history couldn’t be read', retry: 'Try again' },
  unnamed: 'This connection',
} as const;

/** The details of a failed read, for a person who reports it. */
export const FAILURE = {
  title: 'Details',
  what: 'What failed',
  why: 'Why',
  request: 'Request',
  connection: 'Connection',
  readingAccess: 'Reading what the connection records',
  readingGraph: (name: string, steps: number): string => `Reading the neighbourhood of ${name}, ${plural(steps, 'step', 'steps')}`,
} as const;

/** The words of a node's end: why a version of a resource ended. */
export const endReasonWord = (reason: GraphHistoryEndReason): string => {
  switch (reason) {
    case '':
      return 'Current';
    case 'changed':
      return 'Changed';
    case 'removed':
      return 'Removed';
    case 'recreated':
      return 'Recreated as another object';
    case 'absent':
      return 'No longer listed';
  }
};

// ---- Relationships ----

/** What each relationship type the SDK names reads like on a line, from its source to its target. */
const LINE_WORDS: Readonly<Record<string, string>> = {
  owns: 'owns',
  runs_on: 'runs on',
  uses: 'uses',
  exposes: 'exposes',
  manages: 'manages',
  member_of: 'member of',
  selects: 'selects',
};

/** The word on the line of a relationship, in the sense it is declared: it reads from the source to the target. A type this build has no word for is its own token, with spaces for underscores. */
export const relationshipWord = (type: string): string => LINE_WORDS[type] ?? type.replaceAll('_', ' ');

/** The same word as a name in a list of filters: capitalised. */
export const relationshipTitle = (type: string): string => {
  const word = relationshipWord(type);
  return `${word.charAt(0).toUpperCase()}${word.slice(1)}`;
};

const OUTGOING: Readonly<Record<string, string>> = { owns: 'Owns', runs_on: 'Runs on', uses: 'Uses', exposes: 'Exposes', manages: 'Manages', member_of: 'Member of', selects: 'Selects' };
const INCOMING: Readonly<Record<string, string>> = { owns: 'Owned by', runs_on: 'Running here', uses: 'Used by', exposes: 'Exposed by', manages: 'Managed by', member_of: 'Members', selects: 'Selected by' };

/** A relationship read from the resource that is selected: `Owns` when it is the source, `Owned by` when it is the target. */
export const relationshipSense = (type: string, direction: 'out' | 'up'): string => {
  const known = (direction === 'out' ? OUTGOING : INCOMING)[type];
  return known ?? (direction === 'out' ? relationshipTitle(type) : `${relationshipTitle(type)} (incoming)`);
};

// ---- States of a resource ----

export const stateWords = {
  /** The second line of a node that is not simply there. */
  sublabel: (state: GraphHistoryNodeState, unobserved: boolean): string => (unobserved ? 'not observed' : state === 'historical' ? 'replaced since' : 'removed since'),
  /** What the list's State column and a screen reader say of a node. */
  label: (state: GraphHistoryNodeState, unobserved: boolean): string => {
    if (unobserved) {
      return state === 'live' ? 'Not observed at this time: this is the last state that was recorded' : 'Not observed at this time: this is the last state that was recorded. It has been removed since';
    }

    return state === 'historical' ? 'Replaced since: the name is another object now' : 'No longer exists';
  },
} as const;

/** The name of an identity dimension as a label: `region` is `Region`. */
export const dimensionLabel = (dimension: string): string => `${dimension.charAt(0).toUpperCase()}${dimension.slice(1)}`;
