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
  versions: 'Versions of the resource',
  version: 'Version details',
  advanced: 'Statements over the history',
  catalogue: 'What is recorded',
} as const;

export const CONNECTION = {
  label: 'Connection',
  placeholder: 'Choose a connection',
  recording: 'Recording',
  notRecording: 'Not recording',
  starting: 'Starting to record',
  recordingSome: (recorded: number, meant: number): string => `Recording ${recorded} of ${meant} kinds`,
  unrecordable: 'Nothing can be recorded',
  withoutAccess: 'Nothing can be recorded with this connection’s access',
  waiting: 'Recording when connected',
  none: 'No connection records history.',
} as const;

/** The label of the switch of the finder that includes the resources that were removed: the sentence that tells where to find it names it. */
const INCLUDE_REMOVED = 'Include removed resources';

export const FINDER = {
  kind: 'Kind',
  kindPlaceholder: 'Choose a kind',
  name: 'Find by name',
  results: 'Matching resources',
  reading: 'Reading…',
  chooseKind: 'Choose a kind to find a resource of it by name.',
  includeRemoved: INCLUDE_REMOVED,
  /** What the finder finds, said for the time the page shows and for whether it includes the resources that were removed: matched by the start of the name, byte for byte. With the removed ones in, a short name can take several reads, which the finder makes by itself and says. */
  help: (past: boolean, removed: boolean): string => {
    const stand = past ? 'existed at the time shown' : 'exist now';
    const gone = past ? 'the ones that had been removed by then' : 'the ones that were removed';
    return removed
      ? `Finds the resources that ${stand} and ${gone}, by the start of their name. A resource removed before the history started is not found. With a short name the search can take several reads: it goes on by itself, and says when it stops.`
      : `Finds the resources that ${stand}, by the start of their name. Turn on “${INCLUDE_REMOVED}” to find ${gone} too.`;
  },
  none: 'No resource of this kind matches.',
  /** The same, while the page shows a past time: the resources that existed then are what the search looks through. */
  noneAt: (moment: string): string => `No resource of this kind matched at ${moment}.`,
  showMore: 'Show more',
  keepLooking: 'Keep looking',
  limit: 'More resources match than are listed. Type more of the name to narrow the search.',
  looking: (pages: number): string => `Still looking… ${plural(pages, 'page', 'pages')} read, and the history has not looked through everything yet.`,
  scan: (pages: number): string => (pages > 1 ? `The search read ${plural(pages, 'page', 'pages')} and stopped before it had looked through all of them.` : 'The search stopped before it had looked through all of them.'),
  partial: 'Part of this kind was not observed at this time, so a resource that exists may be missing from the list. That is unknown, not absent.',
  beforeStart: (start: string): string => `History starts on ${start}. Nothing is known of earlier times, so no resource is found.`,
  removedBeforeStart: (start: string): string => `History starts on ${start}. A resource that was removed before then is not found.`,
  removedAt: (when: string): string => `Removed ${when}`,
  /** How a resource that did not exist at the time that was read stands now, in a few words for its row. */
  removedWord: (state: GraphHistoryNodeState): string => (state === 'live' ? 'removed, back now' : state === 'historical' ? 'removed, replaced' : 'removed'),
  /** The same in a sentence for the tip of its row. */
  removedTip: (state: GraphHistoryNodeState, when: string): string => `Removed ${when}. ${state === 'live' ? 'It exists now as the same object.' : state === 'historical' ? 'Its name holds another object now.' : 'It doesn’t exist now.'}`,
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
      return 'Stopped: this connection can’t read it';
    case 'incomplete':
      return 'Listed in part: not read until the whole list is';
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

/** The views of the page: what each is called on the strip that chooses between them. */
export const VIEWS = {
  label: 'Views of the graph',
  explore: 'Explore',
  history: 'History',
  advanced: 'Advanced',
} as const;

export const HISTORY = {
  /** What the toolbar says the versions are of. */
  of: (kind: string, name: string): string => `Versions of ${kind} ${name}`,
  list: (resource: string): string => `Versions of ${resource}, newest first`,
  compare: (resource: string): string => `Compare versions of ${resource}`,
  chooseResource: { icon: 'history', title: 'Choose a resource', hint: 'Find a resource by name, or open one in the graph, and the versions of it that were recorded are listed here, newest first.' },
  noVersions: { title: 'No versions were recorded', text: 'Omniview has no record of this resource. Its kind may not be recorded, or it was never seen while the connection was watched.' },
  /** The headline of a row of the list, from what began the version and what changed in it. */
  firstRecorded: 'First recorded',
  returned: 'Back after it was removed',
  recreated: 'Recreated as another object',
  changed: 'Changed',
  changedLabels: 'Labels changed',
  changedDetails: 'Details changed',
  changedBoth: 'Labels and details changed',
  removed: 'Removed',
  noLongerListed: 'No longer listed',
  /** The chips of a row: what changed in a fact of the details, and in a label. */
  chip: {
    added: (key: string): string => `${key} added`,
    removed: (key: string): string => `${key} removed`,
    changed: (key: string, from: string, to: string): string => `${key} ${from} → ${to}`,
    changedKey: (key: string): string => `${key} changed`,
  },
  chipLabel: {
    added: (key: string): string => `Label ${key} added`,
    removed: (key: string): string => `Label ${key} removed`,
    changedKey: (key: string): string => `Label ${key} changed`,
  },
  chipLabels: (count: number): string => `Labels ${String(count)}`,
  chipByName: (count: number): string => `By name only ${String(count)}`,
  chipDetails: (count: number): string => `Details ${String(count)}`,
  /** Why nothing was observed, as a stretch of the list says it: the host knows only that the kind of the resource was not observed. */
  gapReason: 'Omniview was not watching this kind of resource.',
  groupDetails: 'Details',
  groupLabels: 'Labels',
  /** The ends of a comparison. */
  earlierVersion: 'Earlier version',
  thisVersion: 'This version',
  lastVersion: 'Last version',
  removedEnd: 'Removed',
  /** An end of a comparison that was found after a gap has no time of its own: its label says so instead. */
  foundAfterGap: (label: string): string => `${label}, found after a gap`,
  /** What stands in the place of the value of a label that the history holds by its key alone. */
  byNameOnly: 'Recorded by name only',
  /** What the banners over the list say. */
  moreFailed: 'More versions couldn’t be read',
  scan: 'The history did not read every gap in what it observed for these versions, so a version drawn at a time may have been found after a gap.',
  gapsFailed: 'The gaps in what was observed couldn’t be read, so none is drawn in the list. That is unknown, not absent.',
  gapsCut: 'More gaps exist than are drawn, so some are missing from the list.',
  /** The pane of one version. */
  pane: {
    empty: { title: 'No version chosen', hint: 'Choose a version in the list to see what was recorded in it and what changed from the one before.' },
    began: 'Began',
    ended: 'Ended',
    removedAt: 'Removed',
    current: 'Not ended: this is the current version.',
    endedBecause: 'Ended because',
    statusCurrent: 'Current version',
    statusEnded: 'Earlier version',
    statusRemoved: 'Removed',
    undatedTitle: 'Time unknown',
    undatedBegan: (from: string, to: string): string => `Omniview noticed this version only after a gap in what it watched. It began some time between ${from} and ${to}.`,
    undatedRemoved: (from: string, to: string): string => `Omniview noticed the removal only after a gap in what it watched. It happened some time between ${from} and ${to}.`,
    firstTitle: 'The first version recorded',
    firstHint: 'Nothing was recorded before it, so there is nothing to compare it with.',
    unread: 'The version before this one has not been read yet, so it can’t be compared.',
    loadOlder: 'Load earlier versions',
    sensitive: 'This kind of resource is sensitive: only its identity and its relationships are recorded, so there are no labels or details to compare.',
    relationships: 'A version does not hold the relationships of the resource, so none is compared here. Show the graph at this time to see what it was joined to.',
    showGraph: 'Show the graph at this time',
    showGraphBeforeRemoval: 'Show the graph just before it was removed',
    recordedTitle: 'Recorded in this version',
    removedNothing: 'Nothing was recorded in a removal: the version before it is the last that holds anything.',
  },
} as const;

/** The comparison of the graph at two times, a mode of Explore. */
export const COMPARE = {
  toggle: 'Compare two times',
  /** The name of the strip that chooses the two times. */
  range: 'The two times to compare',
  window: 'Compared',
  list: (a: string, b: string): string => `Changes between ${a} and ${b}`,
  /** The chips of a change to a relationship. */
  chipJoined: 'Joined',
  chipLeft: 'Left',
  chipChanged: 'Changed',
  gapReason: 'Omniview was not watching some of these resources.',
  /** The ends of the comparison of one resource: the earlier time, and the later one (now when the page follows it). */
  endA: 'Earlier time',
  endB: 'Later time',
  endNow: 'Later time: now',
  /** What a mark says of the resource it is on, in a word. */
  mark: { added: 'Added', removed: 'Removed', changed: 'Changed' },
  beforeStart: 'A time before the history starts is a time nothing is known of: what is at the other time only is not marked as added or removed.',
  counts: {
    added: (count: number): string => `${String(count)} added`,
    removed: (count: number): string => `${String(count)} removed`,
    changed: (count: number): string => `${String(count)} changed`,
  },
  legend: { added: 'Added: not there at the earlier time', removed: 'Removed: not there at the later time', changed: 'Changed between the two times' },
  /** What every comparison says of what it compares, once, in a line of its own where it is shown: the limit of the read of the changes, with the rest behind a button. The person can close it for good. */
  note: {
    message: 'Only what is around the centre at the earlier time or at the later one is compared.',
    more: 'More',
    details: 'A resource that was joined to it only for a while between them is not here, and a change to it is not listed.',
    dismiss: 'Dismiss this note',
  },
  changesCut: 'The history gave the first changes of this window and not all of them, so a resource drawn without a mark may have changed.',
  undated: 'A change that was found after a gap has no time of its own: its row says between which moments it happened.',
  gaps: (count: number): string => `${plural(count, 'stretch', 'stretches')} of this window ${count === 1 ? 'was' : 'were'} not observed. What changed in ${count === 1 ? 'it' : 'them'} is unknown, not absent.`,
  unknown: (count: number): string =>
    `${plural(count, 'resource', 'resources')} ${count === 1 ? 'is' : 'are'} drawn as last known, with no mark: what ${count === 1 ? 'it is' : 'they are'} was not observed or not recorded at the earlier or at the later time, so whether ${count === 1 ? 'it was' : 'they were'} there is unknown.`,
  coverageFailed: 'What was observed in this window couldn’t be read, so no gap in it is listed. That is unknown, not absent.',
  failed: 'The comparison couldn’t be read',
  empty: {
    observed: { title: 'Nothing changed between these times', text: 'Everything around the centre was observed in the whole window, and nothing was added, removed or changed.' },
    unknown: { title: 'No change was found between these times', text: 'That is not the same as nothing changed: see what was not observed, or not read, in the window.' },
  },
  pane: {
    empty: { title: 'Nothing selected', hint: 'Choose a resource on the graph or a change in the list to see how it stands at the two times.' },
    added: 'Added: it was not there at the earlier time.',
    removed: 'Removed: it was not there at the later time.',
    changed: 'Changed between the two times.',
    unchanged: 'No change to it was found between the two times.',
    unknown: 'Not marked: what it is was not observed or not recorded at one of the two times, so whether it was there is unknown.',
    versionsFailed: 'The two versions couldn’t be read, so nothing is compared.',
    versionsMissing: 'It has no version at one of the two times, so there is nothing to compare.',
  },
} as const;

export const RECORDED = {
  title: 'What is recorded',
  kinds: 'Kinds',
  partial: 'Recorded as its resources are met: what was never listed can’t be ruled out.',
  unrecorded: 'Relationships not recorded',
  nothing: 'Nothing is recorded of this connection yet.',
  /** What the section says of the older details of a kind: the labels and facts recorded of it before its plugin declared it sensitive. They stay readable in the history until a person removes them, which is why the section says so. */
  older: {
    title: 'Older details',
    /** Said where a time is not known: the history was written before Omniview kept a record of how it recorded the kind. */
    beforeUnknown: 'Omniview kept a record of it',
    awaiting: (kind: string): string => `Older details of ${kind} are still in the history. Choose in Settings, under Resource history, whether to remove them.`,
    awaitingUnknown: (kind: string): string => `Older details of ${kind} may still be in the history: Omniview cannot tell. Choose in Settings, under Resource history, whether to remove them.`,
    removing: (kind: string, before: string): string => `Details of ${kind} recorded before ${before} are being removed.`,
    removed: (kind: string, before: string, on: string): string => `Details of ${kind} recorded before ${before} were removed on ${on}.`,
    /** A removal that was stopped removed some versions' details already: they stay removed, and only the rest is kept. */
    kept: (kind: string, before: string, removed: number): string =>
      removed === 0
        ? `Details of ${kind} recorded before ${before} are kept, by your choice.`
        : `Details of ${kind} recorded before ${before} are kept, by your choice, except ${plural(removed, 'version', 'versions')} that lost ${removed === 1 ? 'its' : 'their'} details before the removal was stopped.`,
  },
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
  keyUnresolved: 'Referred to, not recorded',
  keyHidden: 'More connections: click to show',
  steps: (count: number): string => plural(count, 'step', 'steps'),
  label: (parts: { readonly resources: number; readonly relationships: number; readonly centre: string; readonly steps: number; readonly when: string }): string =>
    `Graph, ${plural(parts.resources, 'resource', 'resources')} and ${plural(parts.relationships, 'relationship', 'relationships')}, centred on ${parts.centre}. ${plural(parts.steps, 'step', 'steps')}. ${parts.when}`,
  showingNow: 'Showing now.',
  showingAt: (moment: string): string => `As it was at ${moment}.`,
  /** What the canvas says of a comparison: the two times, the later of which may be now. */
  showingBetween: (earlier: string, later: string): string => `Compared: as it was at ${earlier}, and ${later}.`,
  showingNowLater: 'as it is now',
  showingAtLater: (moment: string): string => `as it was at ${moment}`,
  listIs: 'The same resources and relationships as a list.',
} as const;

export const BANNER = {
  ignored: (names: readonly string[]): string => `The link named ${names.join(' and ')} that Omniview couldn’t read, so ${names.length === 1 ? 'it was' : 'they were'} left out.`,
  pastTitle: (moment: string): string => `As it was at ${moment}`,
  pastMessage: 'This is a past state of the graph, not what is there now.',
  goneTitle: 'This resource was removed',
  goneMessage: (when: string): string => `It was removed ${when}. What is drawn is what was recorded of it: it can’t be opened live.`,
  goneUnknown: 'It no longer exists. What is drawn is what was recorded of it. When it was removed couldn’t be read.',
  replacedTitle: 'This name holds another object now',
  replacedMessage: 'The resource drawn here was replaced: its name is another object now. What is drawn is what was recorded of the earlier one.',
  unresolvedTitle: 'Only referred to at this time',
  unresolvedMessage: 'A relationship names this resource at this time, and the history holds no state of it: it was not listed yet, or never. What is drawn around it is what the relationships say.',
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
export const ignoredWord = (name: string): string =>
  name === 'resource' ? 'a resource' : name === 'at' ? 'a time' : name === 'depth' ? 'a number of steps' : name === 'view' ? 'a view' : name === 'compare' ? 'a time to compare with' : name;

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
  notRecorded: 'Not recorded',
  unresolvedTitle: 'Not recorded at this time',
  unresolvedMessage: 'A relationship names this resource at this time, but the history holds no state of it: it was not listed yet, or never. Its labels and details are not known.',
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
  withoutAccess: {
    icon: 'triangle-alert',
    title: (name: string): string => `Nothing of ${name} can be recorded with its access`,
    hint: 'Recording is on, but this connection can’t read any kind of its resources, so the host records nothing with it, and shows nothing that other connections to the same system recorded. Each kind is listed with its state. This page asks again every few seconds.',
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
  /** What a resource that only a relationship names says in the same two places: the history holds no state of it at the time shown, and its name stands now as it stands. */
  unresolved: {
    sublabel: 'not recorded',
    label: (state: GraphHistoryNodeState): string => `Referred to by a relationship, and not recorded at this time. ${state === 'live' ? 'Something of that name exists now' : 'Nothing of that name exists now'}`,
  },
} as const;

/** The name of an identity dimension as a label: `region` is `Region`. */
export const dimensionLabel = (dimension: string): string => `${dimension.charAt(0).toUpperCase()}${dimension.slice(1)}`;

// ---- The Advanced view ----

/** The statement a person runs over what was recorded, and what came of it. A statement only reads. */
export const STATEMENT = {
  landmark: 'Statement',
  editor: 'Write a statement',
  results: 'Result of the statement',
  table: 'Rows of the answer',
  footer: 'Statement result',
  footerEnd: 'Statement read',
  run: 'Run',
  cancel: 'Cancel',
  readOnly: 'Read-only',
  readOnlyTip: 'A statement only reads. Nothing run here changes what was recorded.',
  emptyReason: 'Write a statement to run it.',
  nothingRunning: 'No statement is running.',
  at: {
    label: 'Time to read',
    now: 'Reads as of now',
    live: 'Now',
    shown: (moment: string): string => `As of ${moment}`,
  },
  idle: { icon: 'code', title: 'Ask the history a question', hint: 'Write a statement over what was recorded, or start from an example, and run it with the button or with Command or Control and Enter. A statement only reads: it can’t change anything.' },
  running: 'Running the statement…',
  cancelled: { icon: 'circle-minus', title: 'The statement was cancelled', hint: 'Nothing was read.', again: 'Run again' },
  denied: { icon: 'lock', title: 'This window can’t run statements', hint: 'Running a statement is not allowed in this window. The other views of the page still work.' },
  failed: { title: 'The statement couldn’t be run', retry: 'Run again', whatValue: 'Running the statement' },
  unreadable: { icon: 'triangle-alert', title: 'The answer can’t be shown', hint: 'The history answered, but not in a form Omniview can read, so none of it is drawn. Nothing is known about what it held.' },
  version: (version: number): { readonly icon: 'triangle-alert'; readonly title: string; readonly hint: string } => ({
    icon: 'triangle-alert',
    title: 'The answer is in a form this version doesn’t know',
    hint: `The history answered in form ${String(version)}, which this version of Omniview can’t read, so none of it is drawn. Update Omniview so that it and the history agree.`,
  }),
  beforeStart: (start: string): { readonly icon: 'clock'; readonly title: string; readonly hint: string; readonly action: string } => ({
    icon: 'clock',
    title: 'No history for this time',
    hint: `History starts on ${start}. The statement was asked to read an earlier time, so there is nothing to read.`,
    action: 'Read now',
  }),
  refused: {
    title: 'The statement was refused',
    place: (line: number, column: number): string => `Line ${String(line)}, character ${String(column)}.`,
    placeLine: (line: number): string => `Line ${String(line)}.`,
  },
  tooLong: { title: 'The statement is too long', detail: (kib: number): string => `A statement is at most 16 KiB. This one is ${String(kib)} KiB.` },
  changed: 'The statement was changed after it ran. What follows is the answer to the statement as it was.',
  noRows: { icon: 'list-filter', title: 'No rows', complete: 'The statement ran, and nothing matched.', incomplete: 'Nothing was found in what could be read. The answer is not complete, so something may match.' },
  footerRows: (count: number): { readonly value: string; readonly label: string } => ({ value: String(count), label: count === 1 ? 'row' : 'rows' }),
  complete: 'Complete: nothing left out',
  cutShort: 'Some are left out',
  partialShort: 'Part of it was not observed',
  limitShort: 'Held back by the statement’s own limit',
  unsure: 'Not known to be complete',
  asOf: (moment: string): string => `As of ${moment}`,
  readNow: (moment: string): string => `Now, ${moment}`,
  timeUnknown: 'The time it read is not known',
  note: {
    cutTitle: 'Some of the answer is left out',
    partialTitle: 'Part of what was read was not observed',
    partial: (kinds: readonly string[], others: boolean): string => `${kinds.join(', ')}${others ? ' and others' : ''} ${kinds.length === 1 && !others ? 'was' : 'were'} not observed for part of the time the statement reads, so rows may be missing: that is unknown, not absent.`,
    partialUnnamed: 'Some of what the statement reads was not observed for part of the time it reads, so rows may be missing: that is unknown, not absent.',
    limitTitle: 'The statement’s own limit applies',
    limit: 'The statement says LIMIT, and it held back more rows. Raise it or take it away to see them.',
    instantTitle: 'The time shown was not applied',
    ignored: (moment: string): string => `This statement reads the state now, so it doesn’t take the time shown, ${moment}.`,
    overridden: (moment: string): string => `The statement says AS OF ${moment}, which takes the place of the time shown.`,
    /** A label of the statement is the name this page gives a kind, and the history names the kind by its token: `tokens` are written as a statement writes them. */
    kindTitle: 'The history names kinds by their tokens',
    kind: (name: string, tokens: readonly string[], others: boolean): string =>
      tokens.length === 1 && !others
        ? `The statement says “${name}”, which is how this page names a kind. A statement names it by its token, ${tokens.join('')}.`
        : `The statement says “${name}”, which is how this page names more than one kind. A statement names one by its token: ${tokens.join(', ')}${others ? ' and others' : ''}.`,
    use: (token: string): string => `Use ${token}`,
  },
  // The history names the bound that stopped a read, and a step on the way to the answer has bounds of its own: an answer short of its own limit on rows was cut by one of those, and is not said to have reached a limit it did not.
  cut: (cause: string, answer: { readonly rows: number; readonly limit: number }): string => {
    switch (cause) {
      case 'rows':
        return answer.rows >= answer.limit ? `The answer reached its limit of ${plural(answer.limit, 'row', 'rows')}, and more exist.` : 'A step of the statement stopped at its limit on rows, and more qualified, so rows that match may be missing. Narrow the statement to read them.';
      case 'nodes':
        return 'The statement reads more resources than one read holds.';
      case 'edges':
        return 'More relationships exist than one read holds.';
      case 'fan_out':
        return 'A resource has more connections than are followed.';
      case 'depth':
        return 'The statement follows connections only so far, and there are more beyond.';
      case 'scan':
        return 'The read stopped at its time limit before it had looked through everything.';
      default:
        return 'The read was cut by a limit.';
    }
  },
} as const;

/** What a cell of the answer says when it is not a value of its own. */
export const CELL = {
  none: 'No value',
  noLabel: 'No such label',
  withheld: 'Recorded by name only',
  withheldTip: 'The resource carries this label, and the history doesn’t record its value.',
  unknown: 'A value this version can’t show',
  yes: 'true',
  no: 'false',
  notRecorded: 'Referred to by a relationship, and not recorded at this time',
  relationship: (from: string, words: string, to: string): string => `${from} ${words} ${to}`,
  path: (names: readonly string[]): string => names.join(' → '),
  list: (items: readonly string[]): string => `[${items.join(', ')}]`,
  map: (entries: ReadonlyArray<readonly [string, string]>): string => `{${entries.map(([key, value]) => `${key}: ${value}`).join(', ')}}`,
  /** A resource by its kind and its name: what a sentence calls it. */
  resource: (kind: string, name: string): string => `${kind} ${name}`,
  /** Where a resource is, after its name: the values of its scope, in brackets, which the cell of a resource and a sentence that holds two say alike. */
  place: (place: string): string => `(${place})`,
  /** What the cell of a resource says after its name, muted: its kind, and where it is. */
  kindAt: (kind: string, place: string): string => (place === '' ? kind : `${kind} (${place})`),
  /** The whole address of a resource, as the tip of its cell says it, a line each. */
  address: {
    kind: (token: string): string => `Kind: ${token}`,
    place: (dimension: string, value: string): string => `${dimensionLabel(dimension)}: ${value}`,
  },
} as const;

/** What the history holds, as the pane beside the statement lists it. */
export const CATALOGUE = {
  loading: 'Reading what is recorded…',
  failed: { title: 'What is recorded couldn’t be read', retry: 'Try again' },
  stale: 'What is recorded couldn’t be read again. This is the list that was read before.',
  note: 'Counts are for now.',
  examples: 'Examples',
  kinds: 'Kinds',
  relationships: 'Relationships',
  labelKeys: 'Label keys',
  none: 'Nothing of this kind is recorded yet.',
  cut: (shown: number): string => `The list holds the first ${String(shown)}: more are recorded.`,
  partial: 'Part of what is recorded was not observed, so a count may be low: that is unknown, not absent.',
  notRecorded: (words: readonly string[]): string => `Not recorded yet: ${words.join(', ')}.`,
  example: {
    some: { title: 'Some resources', detail: 'Any 25, with a link to each' },
    list: (kind: string): { readonly title: string; readonly detail: string } => ({ title: `List ${kind}`, detail: 'Name and place' }),
    joined: (kind: string): { readonly title: string; readonly detail: string } => ({ title: `What ${kind} is joined to`, detail: 'Each relationship, and what is at its other end' }),
    relationship: (word: string): { readonly title: string; readonly detail: string } => ({ title: `Resources joined by “${word}”`, detail: 'The two ends of each' }),
    label: (kind: string, key: string): { readonly title: string; readonly detail: string } => ({ title: `${kind} with the label “${key}”`, detail: 'Name, place and value' }),
  },
} as const;
