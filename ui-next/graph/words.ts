import { relationWords, type SceneWords, type VersionWords } from '@omniviewdev/runtime/api';
import type {
  GraphHistoryDetails,
  GraphEndReason,
  GraphHistoryNodeState,
  GraphHistoryTypeState,
} from '@omniviewdev/runtime/models';

// The Graph page's words (docs/ui-next/AGENTS.md: strings live in `words.ts` per area). Plain sentences in sentence case. Time is "found after a gap", "not observed", "history starts", and never a storage term. A failed read is said in the
// page with a way to ask again, in the host's own words, and is never drawn as an empty graph. "Nothing was observed" and "observed, and nothing changed" are different sentences. No sentence holds a number the page did not read.

// The words the window needs before the body is loaded (the page's name, what a tab says, why it is not offered) are `pageWords.ts`.

const plural = (count: number, one: string, many: string): string =>
  `${String(count)} ${count === 1 ? one : many}`;

/** A count with its thousands set apart, the same in every locale: `1,000`. */
export const grouped = (count: number): string => count.toLocaleString('en-US');

/** A mark of the page: its name, which is its accessible name and the whole of its tip (a tip is a name), and the sentence behind it, which a screen reader reads and nothing draws. */
export type Mark = { readonly label: string; readonly description: string };

/** The control that opens and closes the details pane. Not the pane's own name: "Details" is also the disclosure of a failed read. */
export const DETAILS_PANE = 'Details pane';
/** The same control while the closed pane holds what the person should know of. */
export const DETAILS_HIDDEN = {
  selection: 'Details pane: selection',
  failed: 'Details pane: failed',
} as const;

export const LANDMARK = {
  explorer: 'Find and filter',
  canvas: 'Graph of resources',
  inspector: 'Details',
  status: 'Graph status',
  statusEnd: 'Graph read',
  toolbar: 'Graph view',
  history: 'Resource history',
  version: 'Version details',
  query: 'Statements over the history',
  catalogue: 'What is recorded',
} as const;

export const CONNECTION = {
  label: 'Connection',
  placeholder: 'Choose a connection',
  recording: 'Recording',
  notRecording: 'Not recording',
  starting: 'Starting',
  /** How many of the kinds the host means to record are recorded: the numbers say it, and the Legend says what they count. */
  recordingSome: (recorded: number, meant: number): string =>
    `Recording ${String(recorded)}/${String(meant)}`,
  unrecordable: 'Can’t record',
  withoutAccess: 'No access',
  waiting: 'Recording when connected',
  /** Why the chooser has nothing to choose: its reason, a name. */
  none: 'None recorded',
} as const;

export const FINDER = {
  kind: 'Kind',
  kindPlaceholder: 'Choose a kind',
  /** The history finds a resource by the start of its ID. A row says what its plugin calls it. */
  name: 'Find by ID',
  results: 'Matching resources',
  reading: 'Reading…',
  none: 'No matching ID',
  showMore: 'Show more',
  keepLooking: 'Keep looking',
  failed: 'List failed',
  moreFailed: 'Next page failed',
  noKinds: 'No kinds recorded',
  retry: 'Try again',
  /** The marks over the list of what was found: the label is the name and the whole of the tip, the description the sentence behind it for assistive technology. */
  marks: {
    beforeStart: (start: string): Mark => ({
      label: `History starts ${start}`,
      description: 'Nothing is known of earlier times, so no resource is found.',
    }),
    removedBeforeStart: (start: string): Mark => ({
      label: `History starts ${start}`,
      description: 'A resource that was removed before then is not found.',
    }),
    partial: {
      label: 'Partly observed',
      description:
        'Part of this kind was not observed at this time, so a resource that exists may be missing from the list. That is unknown, not absent.',
    },
    limit: {
      label: 'More matches',
      description:
        'More resources match than are listed. Type more of the ID to narrow the search.',
    },
    looking: (pages: number): Mark => ({
      label: 'Still looking',
      description: `${plural(pages, 'page', 'pages')} read, and the history has not looked through everything yet.`,
    }),
    scan: (pages: number): Mark => ({
      label: 'Cut short',
      description:
        pages > 1
          ? `The search read ${plural(pages, 'page', 'pages')} and stopped before it had looked through all of them.`
          : 'The search stopped before it had looked through all of them.',
    }),
  },
  /** The mark of a resource that did not exist at the time that was read, by how its name stands now: its name, which is also the tip of its row (the time is in the row), and the sentence behind it. */
  removedMark: (state: GraphHistoryNodeState, when: string): Mark => ({
    label: state === 'live' ? 'Back now' : state === 'historical' ? 'Replaced' : 'Removed',
    description: `Removed ${when}. ${state === 'live' ? 'It exists now as the same object.' : state === 'historical' ? 'Its name holds another object now.' : 'It doesn’t exist now.'}`,
  }),
  /** The mark of a resource that existed at the time that was read and has changed since. */
  sinceMark: (state: GraphHistoryNodeState): Mark => ({
    label: state === 'historical' ? 'Replaced since' : 'Removed since',
    description: stateWordsDetail(state),
  }),
} as const;

function stateWordsDetail(state: GraphHistoryNodeState): string {
  return state === 'historical'
    ? 'Replaced since: the name is another object now'
    : 'No longer exists';
}

export const FILTERS = {
  show: 'Filters',
  label: 'Filters',
  kinds: 'Kinds',
  relationships: 'Relationships',
  notRecorded: 'Not recorded',
  notRecordedReason: 'This kind of relationship is not recorded, so no line of it can be drawn.',
  showRemoved: 'Show removed resources',
} as const;

/** What the host does with a kind of the connection, in a sentence: what a screen reader reads after the name of the mark of the state (`typeStateLabel`). */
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

/** The name of the mark of what the host does with a kind: the glyph says the rest, and this is its accessible name and the whole of its tip. The three kinds that are not recorded say why in their name, so that the same glyph is not three states. */
export const typeStateLabel = (state: GraphHistoryTypeState): string => {
  switch (state) {
    case 'recording':
      return 'Recording';
    case 'starting':
      return 'Starting';
    case 'interrupted':
      return 'Interrupted';
    case 'stopped':
      return 'No access';
    case 'incomplete':
      return 'Partly listed';
    case 'noEnvironment':
      return 'No stable identity';
    case 'overLimit':
      return 'Over kind limit';
    case 'unsupportedScope':
      return 'No scope listing';
  }
};

/** The name of the mark of what the host keeps of the resources of a kind: none for the common case, where labels and details are both kept. */
export const detailsLabel = (details: GraphHistoryDetails): string | undefined =>
  details === 'recorded' ? undefined : details === 'undeclared' ? 'As last changed' : 'Sensitive';

/** The views of the page: what each is called on the strip that chooses between them. */
export const VIEWS = {
  label: 'Views of the graph',
  explore: 'Explore',
  history: 'History',
  query: 'Query',
} as const;

export const HISTORY = {
  list: (resource: string): string => `Versions of ${resource}, newest first`,
  compare: (resource: string): string => `Compare versions of ${resource}`,
  chooseResource: { icon: 'history', title: 'Choose a resource' },
  noVersions: 'No versions',
  /** The headline of a row of the list, from what began the version: what changed in it is the chips. */
  firstRecorded: 'First recorded',
  returned: 'Returned',
  recreated: 'Replaced',
  changed: 'Changed',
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
  /** Why nothing was observed, as the name of a gap in the list says it for assistive technology: the host knows only that the kind of the resource was not observed. The tip of a gap is its name and its times. */
  gapReason: 'Omniview was not watching this kind of resource.',
  groupDetails: 'Details',
  groupLabels: 'Labels',
  /** The ends of a comparison. */
  earlierVersion: 'Earlier version',
  thisVersion: 'This version',
  lastVersion: 'Last version',
  removedEnd: 'Removed',
  /** What stands in the place of the value of a label that the history holds by its key alone. */
  byNameOnly: 'Value not kept',
  /** What the banner over the list says. */
  moreFailed: 'Versions not read',
  gapsFailedTitle: 'Gaps not read',
  gapsFailed:
    'The gaps in what was observed couldn’t be read, so none is drawn in the list. That is unknown, not absent.',
  /** What the list could not say, as marks beside the name of the resource: a label, which is the whole of the tip, and the sentence behind it. */
  marks: {
    scan: {
      label: 'Times approximate',
      description:
        'The history did not read every gap in what it observed for these versions, so a version drawn at a time may have been found after a gap.',
    },
    gapsCut: {
      label: 'Gaps cut',
      description: 'More gaps exist than are drawn, so some are missing from the list.',
    },
  },
  actions: {
    title: 'Actions',
    list: 'Action runs',
    unavailable: 'No recorded identity',
    reading: 'Reading actions',
    empty: 'No action runs',
    failed: 'Actions not read',
    moreFailed: 'More actions not read',
    refreshFailed: 'Actions not refreshed',
    refresh: 'Refresh actions',
    more: 'Load more actions',
    retry: 'Retry actions',
    person: 'Person',
    agent: (label: string): string => (label === '' ? 'Agent' : `Agent · ${label}`),
    automation: (label: string): string => (label === '' ? 'Automation' : `Automation · ${label}`),
    unknownActor: '—',
    finished: (at: string): string => `Finished ${at}`,
    removed: (id: string): string => `${id} (no longer offered)`,
    target: 'Target',
    affected: 'Affected',
    uncertain: 'Uncertain effect',
    incomplete: 'Incomplete evidence',
    outcome: {
      succeeded: 'Succeeded',
      failed: 'Failed',
      cancelled: 'Cancelled',
      denied: 'Denied',
      unknown: 'Unknown',
      skipped: 'Skipped',
    },
  },
  /** The pane of one version. */
  pane: {
    empty: 'No version chosen',
    began: 'Began',
    ended: 'Ended',
    removedAt: 'Removed',
    endedBecause: 'Ended because',
    statusCurrent: 'Current version',
    statusEnded: 'Earlier version',
    statusRemoved: 'Removed',
    /** The tip of the `~` after a fact whose change was found only after a gap: when it began, written as the lists write a time that is a range. */
    undatedBegan: (from: string, to: string): string => `Began ~ ${from} \u2013 ${to}`,
    /** What stands where no comparison is drawn: a glyph with a name, and the sentence behind it for assistive technology. */
    marks: {
      first: {
        label: 'First version',
        description: 'Nothing was recorded before it, so there is nothing to compare it with.',
      },
      sensitive: {
        label: 'Sensitive kind',
        description:
          'This kind of resource is sensitive: only its identity and its relationships are recorded, so there are no labels or details to compare.',
      },
      unread: {
        label: 'Not read',
        description: 'The version before this one has not been read yet, so it can’t be compared.',
      },
    },
    loadOlder: 'Load earlier',
    showGraph: 'Show graph',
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
  /** What a mark says of the resource it is on, in a word. `replaced` is for a resource whose name held one object at the earlier time and holds another at the later one: the canvas has no mark of its own for it and draws the mark of a change. */
  mark: { added: 'Added', removed: 'Removed', changed: 'Changed', replaced: 'Replaced' },
  /** The sentence behind the mark that says a time is before the history starts, for assistive technology. */
  beforeStart:
    'A time before the history starts is a time nothing is known of: what is at the other time only is not marked as added or removed.',
  counts: {
    added: (count: number): string => `${String(count)} added`,
    removed: (count: number): string => `${String(count)} removed`,
    changed: (count: number): string => `${String(count)} changed`,
    replaced: (count: number): string => `${String(count)} replaced`,
  },
  /** What the key says of the marks of a comparison: their names. */
  legend: { added: 'Added', removed: 'Removed', changed: 'Changed' },
  /** The marks beside the counts of the changes: the label is the name and the whole of the tip, and the sentence behind it is for assistive technology. */
  marks: {
    changesCut: 'Changes partial',
    gaps: 'Gaps in window',
    unknown: 'Not known',
    undated: 'Times unknown',
  },
  changesCut:
    'The history gave the first changes of this window and not all of them, so a resource drawn without a mark may have changed.',
  undated:
    'A change that was found after a gap has no time of its own: its row says between which moments it happened.',
  gaps: (count: number): string =>
    `${plural(count, 'stretch', 'stretches')} of this window ${count === 1 ? 'was' : 'were'} not observed. What changed in ${count === 1 ? 'it' : 'them'} is unknown, not absent.`,
  unknown: (count: number): string =>
    `${plural(count, 'resource', 'resources')} ${count === 1 ? 'is' : 'are'} drawn as last known, with no mark: what ${count === 1 ? 'it is' : 'they are'} was not observed or not recorded at the earlier or at the later time, so whether ${count === 1 ? 'it was' : 'they were'} there is unknown.`,
  coverageFailedTitle: 'Coverage not read',
  coverageFailed:
    'What was observed in this window couldn’t be read, so no gap in it is listed. That is unknown, not absent.',
  failed: 'The comparison couldn’t be read',
  /** The title of the list of changes when there are none: whether everything was seen is its glyph, and what that means is the Legend's. */
  empty: { observed: 'Nothing changed', unknown: 'No change found', links: 'Only links changed' },
  pane: {
    empty: { icon: 'target', title: 'Nothing selected' },
    added: 'Added: it was not there at the earlier time.',
    removed: 'Removed: it was not there at the later time.',
    changed: 'Changed between the two times.',
    replaced: 'Replaced: its name holds another object now.',
    unchanged: 'No change to it was found between the two times.',
    unchangedLabel: 'No change',
    unknown:
      'Not marked: what it is was not observed or not recorded at one of the two times, so whether it was there is unknown.',
    unknownLabel: 'Unknown',
    versionsFailed: 'The two versions couldn’t be read, so nothing is compared.',
    versionsMissing: 'It has no version at one of the two times, so there is nothing to compare.',
    versionsMissingLabel: 'No version',
  },
} as const;

export const RECORDED = {
  title: 'What is recorded',
  kinds: 'Kinds',
  unrecorded: 'Relationships not recorded',
  nothing: 'Nothing recorded',
  /** The mark of a kind that is recorded as its resources are met. */
  partial: {
    label: 'Recorded as met',
    description: 'Recorded as its resources are met: what was never listed can’t be ruled out.',
  },
  /** What the section says of the older details of a kind: the labels and facts recorded of it before its plugin declared it sensitive. They stay readable in the history until a person removes them, which is why the section says so. */
  older: {
    /** The names of the mark of each state of them. */
    label: { awaiting: 'Older details', removing: 'Removing', removed: 'Removed', kept: 'Kept' },
    /** Said where a time is not known: the history was written before Omniview kept a record of how it recorded the kind. */
    beforeUnknown: 'Omniview kept a record of it',
    awaiting: (kind: string): string =>
      `Older details of ${kind} are still in the history. Choose in Settings, under Resource history, whether to remove them.`,
    awaitingUnknown: (kind: string): string =>
      `Older details of ${kind} may still be in the history: Omniview cannot tell. Choose in Settings, under Resource history, whether to remove them.`,
    removing: (kind: string, before: string): string =>
      `Details of ${kind} recorded before ${before} are being removed.`,
    removed: (kind: string, before: string, on: string): string =>
      `Details of ${kind} recorded before ${before} were removed on ${on}.`,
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
  automatic: 'Automatic',
  group: {
    auto: 'Default',
    none: 'None',
    scope: 'Scope',
    kind: 'Kind',
    connection: 'Connection',
    plugin: 'Plugin',
  },
  stepOption: (count: number): string => plural(count, 'step', 'steps'),
  /** The choice of which links that keys make the graph follows. `strong` is what the host follows when nothing is chosen. */
  linksLabel: 'Links',
  links: { off: 'None', strong: 'Sure', all: 'Sure and probable' },
} as const;

/** The choices come from the resources in view. An empty list does not establish that a measure is unavailable. */
export const MEASURES = {
  title: 'Live measures',
  label: (selection: string): string => `Live measures: ${selection}`,
  off: 'Off',
  catalog: 'From catalog',
  automatic: 'Automatic',
  empty: 'None listed',
  notListed: 'Not listed',
  missing: (id: string): string => `${id} (not listed)`,
} as const;

/**
 * The first open of Explore, with nothing centred: the map of the kinds of a connection and the cards beside it. A kind is its name and a count, a relationship its word and a count, a fact of the connection its value: nothing here is a sentence. A mark says its name, and the
 * sentence behind it is its accessible description.
 */
export const SCHEMA = {
  /** The accessible name of the map: never drawn. */
  label: (kinds: number, relationships: number): string =>
    `Map of ${plural(kinds, 'kind', 'kinds')} and ${plural(relationships, 'relationship', 'relationships')}. Showing now.`,
  nouns: {
    node: { noun: 'kind', plural: 'kinds' },
    edge: { noun: 'relationship', plural: 'relationships' },
  },
  /** A count, with its thousands separated. */
  count: (count: number): string => count.toLocaleString('en-US'),
  /** The word on the line of a relationship, and how many of it there are (`atLeast`: at least so many). */
  joined: (word: string, count: number, atLeast = false): string =>
    `${word} ${count.toLocaleString('en-US')}${atLeast ? '+' : ''}`,
  /** The node that stands for the kinds the map leaves out, and what it says of itself. */
  more: (count: number): string => `+${count.toLocaleString('en-US')}`,
  moreState: 'Kinds left out',
  referred: 'Not recorded',
  /** The word of the outer ring: the kinds that are joined to no kind the centre reaches. */
  unjoined: 'Not joined',
  /** The word of the last ring of joined kinds when kinds that are farther from the centre are on it too. */
  further: '2+ steps',
  /** The key of the map: what each sample of a node and a line means. */
  key: {
    kind: 'Kind',
    starting: 'Starting',
    referred: 'Not recorded',
    joined: 'Relationship',
    undirected: 'Sense not known',
    itself: 'Joined to itself',
  },
  /** The line under the map: what it holds, in numbers. */
  status: {
    kinds: (count: number): { readonly value: string; readonly label: string } => ({
      value: count.toLocaleString('en-US'),
      label: count === 1 ? 'kind' : 'kinds',
    }),
    types: (count: number): { readonly value: string; readonly label: string } => ({
      value: count.toLocaleString('en-US'),
      label: count === 1 ? 'relationship type' : 'relationship types',
    }),
  },
  /** The marks of that line: the label is the name, which is the whole of the tip, and the description the sentence behind it, which assistive technology reads and the page does not draw. */
  marks: {
    cut: {
      label: 'Not all listed',
      description:
        'The history lists the first thousand of each, and more are recorded, so a count may be low.',
    },
    partial: {
      label: 'Partly observed',
      description:
        'Part of what is recorded was not observed, so a count may be low: that is unknown, not absent.',
    },
    /** The same mark and name when it is only which way some relationships read that the history did not look long enough to know. */
    senses: {
      label: 'Partly observed',
      description:
        'The history stopped looking before it knew which way some relationships read, so their lines have no head.',
    },
    joinsUnread: {
      label: 'Joins not read',
      description:
        'How the kinds are joined could not be read, so no relationship is drawn. That is unknown, not absent.',
    },
  },
  /** The banner of a map that was read again and the read failed. */
  staleDetail: 'The latest read failed. The map is as it was before.',
  failure: 'Reading what is recorded',
  /** The card of the connection, shown when nothing is chosen on the map. */
  connection: {
    since: 'Since',
    sinceValue: (moment: string, age: string): string => `${moment} · ${age}`,
    kinds: 'Kinds',
    resources: 'Resources',
    relationships: 'Relationships',
    disk: 'Disk',
    updates: 'Updates',
    recent: 'Recent',
    /** The glyph and the word of how soon the history writes, as the setting says them in Settings. */
    live: { icon: 'activity', label: 'Live' },
    economy: { icon: 'hard-drive', label: 'Economy' },
  },
  /** The card of a kind, shown when one is chosen on the map. */
  kind: {
    token: 'Token',
    copyToken: 'token',
    count: 'Count',
    relationships: 'Relationships',
    labelKeys: 'Label keys',
    resources: 'Resources',
    close: 'Close',
    copied: 'Copied to the clipboard.',
    copyFailed: 'Couldn’t copy. The clipboard isn’t available here.',
    /** The mark of a part of the card that could not be read: unknown, not none. */
    notRead: {
      label: 'Not read',
      description: 'It could not be read, so none is listed. That is unknown, not absent.',
    },
    /** The glyph before a relationship of the kind, by which end of it the kind is. */
    out: 'Starts here',
    in: 'Ends here',
    none: 'Sense not known',
  },
} as const;

export const AXIS = {
  label: 'Time axis',
  backToLive: 'Back to live',
  startOfHistory: 'Go to start',
  /** Why the strip is off: a name, which is its tip and its accessible name. */
  chooseResource: 'Choose a resource',
  preset24h: '24 h',
  preset7d: '7 d',
  presetAll: 'All',
  /** The button of all the history while it is younger than a week: it says how much that is. */
  presetAllSince: (span: string): string => `All · ${span}`,
  /** What follows the name of the live dot in its tip while the page follows now and the host tells it when the history changes: the moment what is drawn is as of. The axis draws the dot and the word Live and nothing more. */
  followingTip: (moment: string): string => `Updated ${moment}`,
} as const;

export const CANVAS = {
  find: { icon: 'waypoints', title: 'Find a resource' },
  noRecord: { icon: 'circle-dashed', title: 'Not recorded' },
  beforeStart: (start: string): { readonly icon: 'history'; readonly title: string } => ({
    icon: 'history',
    title: `History starts ${start}`,
  }),
  failed: 'Read failed',
  nodes: { noun: 'resource', plural: 'resources' },
  edges: { noun: 'relationship', plural: 'relationships' },
  key: 'Key',
  keyExists: 'Exists',
  keyRemoved: 'Removed',
  keyLastSeen: 'Last seen',
  keyLastKnown: 'Last known state',
  keyGap: 'Time not observed',
  keyUnresolved: 'Only referenced',
  keyStub: 'Not readable',
  keyHidden: 'More connections',
  steps: (count: number): string => plural(count, 'step', 'steps'),
  label: (parts: {
    readonly resources: number;
    readonly relationships: number;
    readonly centre: string;
    readonly steps: number;
    readonly when: string;
  }): string =>
    `Graph, ${plural(parts.resources, 'resource', 'resources')} and ${plural(parts.relationships, 'relationship', 'relationships')}, centred on ${parts.centre}. ${plural(parts.steps, 'step', 'steps')}. ${parts.when}`,
  showingNow: 'Showing now.',
  showingAt: (moment: string): string => `As it was at ${moment}.`,
  /** What the canvas says of a comparison: the two times, the later of which may be now. */
  showingBetween: (earlier: string, later: string): string =>
    `Compared: as it was at ${earlier}, and ${later}.`,
  showingNowLater: 'as it is now',
  showingAtLater: (moment: string): string => `as it was at ${moment}`,
  listIs: 'The same resources and relationships as a list.',
} as const;

export const BANNER = {
  ignoredTitle: 'Link partly read',
  /** The description of the banner for a link that named what the page could not read. */
  ignored: (names: readonly string[]): string =>
    `The link named ${names.join(' and ')} that Omniview couldn’t read, so ${names.length === 1 ? 'it was' : 'they were'} left out.`,
  /** The description of the banner for a past time: its title is the time. */
  pastDetail: 'This is a past state of the graph, not what is there now.',
  /** The sentence behind the warning banner of a time inside a stretch nobody observed. */
  gap: (lastKnown: string, from: string, to: string): string =>
    `The last known state is shown, from ${lastKnown}. Nothing was observed from ${from} to ${to}, so what changed in between is not known.`,
  /** The sentence behind the warning banner of a time before the history starts. */
  beforeStart: (start: string): string =>
    `History starts on ${start}. Nothing is known about earlier times.`,
  /** What the banner of a time before the history starts says beside the time: when it starts. */
  startsAt: (start: string): string => `History starts ${start}`,
  staleTitle: 'Read failed',
  staleDetail: (moment: string): string =>
    `The latest read failed. The graph is as it was at ${moment}.`,
  /** What the banner of a read that failed says beside its title: the moment the graph is as of. */
  asOf: (moment: string): string => `As of ${moment}`,
  changesFailedTitle: 'Changes not read',
  changesFailed:
    'The changes in this range couldn’t be read. The bars are not drawn, because nothing is known about them.',
  retry: 'Try again',
  settings: 'Open settings',
  /** The sentences of the marks that say what the page used to say in a banner. */
  goneUnknown:
    'It no longer exists. What is drawn is what was recorded of it. When it was removed couldn’t be read.',
  goneKnown: (when: string): string =>
    `It was removed ${when}. What is drawn is what was recorded of it: it can’t be opened live.`,
  replaced:
    'The resource drawn here was replaced: its name is another object now. What is drawn is what was recorded of the earlier one.',
  unresolved:
    'A relationship names this resource at this time, and the history holds no state of it: it was not listed yet, or never. What is drawn around it is what the relationships say.',
  partial: (kinds: readonly string[], others: boolean): string => {
    const one = kinds.length === 1 && !others;
    return `${kinds.join(', ')}${others ? ' and others' : ''} ${one ? 'was' : 'were'} not observed at this time. ${one ? 'It is' : 'They are'} drawn as last seen and may have changed: unknown, not absent.`;
  },
  /** What a banner or a mark says of the kinds that were not observed: their names (values, not words), and a sign that there are more. */
  notObserved: (kinds: readonly string[], others: boolean): string =>
    `Not observed: ${kinds.join(', ')}${others ? ' \u2026' : ''}`,
} as const;

/** What a link parameter that could not be read was about, in a few words. */
export const ignoredWord = (name: string): string =>
  name === 'resource'
    ? 'a resource'
    : name === 'at'
      ? 'a time'
      : name === 'depth'
        ? 'a number of steps'
        : name === 'view'
          ? 'a view'
          : name === 'compare'
            ? 'a time to compare with'
            : name;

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

/** The name of a bound that cut a read, for a tip: the hub names the bounds of a statement as it names those of every other read. */
export const causeName = (cause: string): string => {
  switch (cause) {
    case 'depth':
      return 'Depth limit';
    case 'nodes':
      return 'Node limit';
    case 'edges':
      return 'Edge limit';
    case 'fanOut':
      return 'Fan-out limit';
    case 'rows':
      return 'Row limit';
    case 'scan':
      return 'Scan limit';
    default:
      return 'Limit';
  }
};

/** The name of the limits that cut a read, for a tip of at most three words: the first, and how many more. */
export const limitsName = (names: readonly string[]): string =>
  `${names[0] ?? causeName('')}${names.length > 1 ? ` +${String(names.length - 1)}` : ''}`;

export const STATUS_LINE = {
  resources: (
    count: number,
    atLeast = false,
  ): { readonly value: string; readonly label: string } => ({
    value: `${String(count)}${atLeast ? '+' : ''}`,
    label: count === 1 ? 'resource' : 'resources',
  }),
  relationships: (
    count: number,
    atLeast = false,
  ): { readonly value: string; readonly label: string } => ({
    value: `${String(count)}${atLeast ? '+' : ''}`,
    label: count === 1 ? 'relationship' : 'relationships',
  }),
  shown: (shown: number, read: number): { readonly value: string; readonly label: string } => ({
    value: `${String(shown)}/${String(read)}`,
    label: 'shown',
  }),
  /** The marks of the line: the label is the name and the whole of the tip, the description the sentence the line does not draw, for assistive technology. */
  marks: {
    cut: (names: readonly string[], cause: string): Mark => ({
      label: limitsName(names),
      description: `${cause} Show fewer steps, hide kinds or start from a more specific resource to see the rest.`,
    }),
    moreBeyond: (steps: number): Mark => ({
      label: 'More beyond',
      description: `Everything within ${plural(steps, 'step', 'steps')} is shown. Some resources are connected further out.`,
    }),
    partial: (kinds: readonly string[], others: boolean): string =>
      kinds.length === 0 ? 'Partly observed' : BANNER.notObserved(kinds, others),
    beforeStart: (start: string): Mark => ({
      label: `History starts ${start}`,
      description: 'Nothing is known about earlier times.',
    }),
    linksIndexing: {
      label: 'Links incomplete',
      description: 'The links that some connections make are not all known now.',
    },
    unresolved: 'Only referenced',
    replaced: 'Replaced',
    gone: (when: string | undefined): string =>
      when === undefined ? 'Removed' : `Removed ${when}`,
    noChanges: { label: 'No changes', description: 'Observed, and no changes in this range.' },
    nothingObserved: { label: 'Not observed', description: 'Nothing was observed in this range.' },
    changesCut: {
      label: 'Bars partial',
      description: 'The bars cover the earlier part of the range.',
    },
    changesScan: {
      label: 'Times approximate',
      description:
        'The history did not read every gap in what it observed for this range, so a change drawn at a time may have happened earlier: it may have been found only after a gap.',
    },
    tooManyGaps: {
      label: 'Gaps not drawn',
      description: 'There are too many gaps in this range to draw them. Choose a shorter range.',
    },
    unitsCut: {
      label: 'Bands partial',
      description:
        'The graph holds more kinds and places than one read of what was observed can name, so the bands cover part of it.',
    },
    updating: { label: 'Updating', description: 'The graph is being read again.' },
  },
} as const;

/** What the mark of a reference says when no page of the window shows the resource it names: the reference stays and opens nothing. */
export const NO_PAGE = 'No page';

export const INSPECTOR = {
  empty: { icon: 'target', title: 'Nothing selected' },
  kind: 'Kind',
  id: 'ID',
  name: 'Name',
  labels: 'Labels',
  withheldList: 'Recorded by name only',
  recorded: 'Recorded details',
  relationships: 'Relationships',
  loading: 'Reading…',
  failed: 'Read failed',
  /** The description of the notice of a read that failed: what failed, and what did not. */
  failedWhy: 'The read of its versions failed. The rest of what is drawn was read separately.',
  moreItems: (count: number): string => `and ${String(count)} more`,
  retry: 'Try again',
  close: 'Close details',
  began: 'Recorded since',
  /** A time the host noticed only after a gap in what it observed: it lies some time between the start of the gap and the moment the host noticed it. */
  between: (from: string, to: string): string => `some time between ${from} and ${to}`,
  betweenValue: (from: string, to: string): string => `~ ${from} – ${to}`,
  ended: 'Until',
  /** The marks of the details: the label is the name and the whole of the tip, the description the sentence behind it for assistive technology. */
  marks: {
    absent: {
      label: 'Not recorded',
      description: 'Omniview has no record of this resource at this time.',
    },
    sensitive: {
      label: 'Sensitive',
      description:
        'This kind of resource is sensitive: only its identity and its relationships are recorded, with no labels and no details.',
    },
    withheld: {
      label: 'Value not kept',
      description: 'These labels are recorded by name only: their values are not kept.',
    },
    undeclared: {
      label: 'As last changed',
      description:
        'The plugin does not say which details to follow, so these are the details as of the last recorded change.',
    },
    moreDetails: (count: number): Mark => ({
      label: 'More details',
      description: `${plural(count, 'more detail is', 'more details are')} recorded and not listed here.`,
    }),
    unrecordedRelationships: (types: readonly string[]): Mark => ({
      label: `Not recorded: ${types.join(', ')}`,
      description: `Relationships of these kinds are not recorded: ${types.join(', ')}.`,
    }),
    timesScan: {
      label: 'Times approximate',
      description:
        'The history did not read every gap in what it observed for this answer, so a time here may be when a change was found after a gap, not when it happened.',
    },
    detailsWithheld: {
      label: 'Details not shown',
      description:
        'This resource is of another connection, and this page does not know what that connection keeps of its details, so none are shown.',
    },
    stub: {
      label: 'Not readable',
      description:
        'A link reaches a resource that this window may not read: only the kind of it is known. It has no name, details or page here.',
    },
    unresolved: {
      label: 'Only referenced',
      description:
        'A relationship names this resource at this time, but the history holds no state of it: it was not listed yet, or never. Its labels and details are not known.',
    },
    lastSeen: {
      label: 'Last known',
      description:
        'This resource’s kind was not observed at this time. What is shown is the last state that was recorded.',
    },
    /** `when` is the time as a row writes it (`Dec 4, 14:24`, or `~ Dec 4, 14:00 – Dec 4, 14:30` when it is a bound): the name. `sentence` is the same as a sentence reads it. */
    removed: (when: string, sentence: string): Mark => ({
      label: `Removed ${when}`,
      description: `This resource no longer exists. It was removed ${sentence}.`,
    }),
    edgeEnded: (moment: string): Mark => ({
      label: `Ended ${moment}`,
      description: `This relationship ended ${moment}.`,
    }),
  },
  notRecorded: 'Not recorded',
  onlyReferenced: 'Only referenced',
  from: 'From',
  to: 'To',
  since: 'Since',
  until: 'Until',
  /** What a person is told of an end of a relationship that the window may not read: its kind, and that it is not readable. */
  stubNamed: (kind: string): string => `${kind}, not readable`,
  stateExists: 'Exists',
  stateEnded: 'Ended',
  removedTitle: 'Removed',
  lastKnown: 'Last known',
  replaced: 'Replaced',
  relationship: 'Relationship',
  edgeTitle: (source: string, word: string, target: string): string =>
    `${source} ${word} ${target}`,
  endedChange: 'Ended by a change',
} as const;

/**
 * What a card on the canvas and the inspector both say of a resource or a relationship: one list of facts, made once (`disclosure.ts`), in these words. `severity` is the kit's word for a step of the scale, and the page never spells one itself.
 * No sentence holds a number the page did not read.
 */
export const DISCLOSURE = {
  status: 'Status',
  recordedStatus: 'Recorded status',
  since: (moment: string): string => `since ${moment}`,
  findings: 'Findings',
  /** What the kit's badge of a step of the scale says it is of: `Warning findings`. */
  findingsName: 'findings',
  findingCount: (count: number, severity: string): string =>
    `${plural(count, 'finding', 'findings')} · ${severity}`,
  facts: 'Facts',
  relationships: 'Relationships',
  relationCount: (sense: string, count: number): string => `${sense} ${String(count)}`,
  strength: 'Strength',
  strong: 'Sure',
  weak: 'Probable',
  origin: 'Source',
  origins: { stored: 'Recorded', keys: 'From keys', live: 'Live' },
  sense: 'Direction',
  senses: { forward: 'Forward', inverse: 'Reverse', symmetric: 'Both ways' },
  whyLinked: 'Why linked',
  reason: 'Reason',
  reasons: {
    stored: 'Declared by a resource and recorded',
    keys: 'Joined by keys',
    live: 'Read from the connection as it is now',
  },
  joinedBy: 'Joined by',
  rule: 'Rule',
  loading: INSPECTOR.loading,
  failed: INSPECTOR.failed,
  unavailable: 'Explanation unavailable',
  cardLabel: (name: string): string => `${name}, details`,
} as const;

/** The screens of a page that has no graph to draw because the history cannot be read for the connection: a glyph, a title and at most one action, and no tip. The `description` is the sentence the screen does not draw, for assistive technology. */
export const ACCESS = {
  loading: 'Reading…',
  choose: {
    icon: 'network',
    title: 'Choose a connection',
    description:
      'History is recorded for these connections. Choose one to see how its resources and the relationships between them changed.',
  },
  nothingRecorded: {
    icon: 'history',
    title: 'History is off',
    description:
      'Turn it on for a connection to record how its resources and their relationships change, so you can look back at them. History starts when you turn it on. Earlier changes can’t be recovered.',
    action: 'Open settings',
  },
  noneConnected: {
    icon: 'unplug',
    title: 'None connected',
    description:
      'Connect a connection that records history to see how its resources and relationships changed. What was recorded before is read while the connection is connected.',
  },
  unreadable: {
    icon: 'triangle-alert',
    title: 'Connections not listed',
    description:
      'History is read for a connection of this window, and the list of them could not be read.',
  },
  off: {
    icon: 'history',
    title: 'History is off',
    description:
      'Turn it on to record how resources and their relationships change, so you can look back in time. History starts when you turn it on. Earlier changes can’t be recovered.',
    turnOn: 'Turn on',
    failedTitle: 'Not saved',
    failed: 'The setting could not be saved. Try again, or choose what is recorded in Settings.',
  },
  offWhole: {
    icon: 'history',
    title: 'History is off',
    description:
      'History is turned off for every connection. Turn on Enabled in the Resource history settings to record how resources and their relationships change, so you can look back in time. History starts when you turn it on. Earlier changes can’t be recovered.',
  },
  file: {
    icon: 'triangle-alert',
    title: 'History unavailable',
    description:
      'The file that holds it couldn’t be opened. Nothing was changed. Omniview tries again each time it starts.',
  },
  notInBuild: {
    icon: 'history',
    title: 'Not in this build',
    description: 'This version doesn’t include resource history, so there is nothing to show.',
  },
  notConnected: {
    icon: 'unplug',
    title: 'Not connected',
    description:
      'History is read while the connection is connected. Connect it to see how its resources changed.',
    connect: 'Connect',
    connecting: 'Connecting',
    failedTitle: 'Could not connect',
    failed: 'The connection did not start. Nothing was changed.',
  },
  starting: {
    icon: 'clock',
    title: 'Starting',
    description:
      'History starts when the connection has finished its first read. Earlier changes can’t be shown. This page reads again when the host says what it records has changed.',
  },
  clearing: {
    icon: 'loader-circle',
    title: 'Clearing',
    description:
      'A person chose to clear this history. Nothing is read from it until the host has deleted what was recorded, a little at a time. Then recording goes on. This page reads again when the host says what it records has changed.',
  },
  unrecordable: {
    icon: 'triangle-alert',
    title: 'Can’t record',
    description:
      'Recording is on, but the host can’t record any kind of this connection, so history can’t start. Each kind is listed with the reason. History starts when one of them can be recorded. This page reads again when the host says what it records has changed.',
    kinds: 'Kinds of this connection',
  },
  withoutAccess: {
    icon: 'triangle-alert',
    title: 'No access',
    description:
      'Recording is on, but this connection can’t read any kind of its resources, so the host records nothing with it, and shows nothing that other connections to the same system recorded. Each kind is listed with its state. This page reads again when the host says what it records has changed.',
    kinds: 'Kinds of this connection',
  },
  failed: { title: 'Read failed', retry: 'Try again' },
  unnamed: 'This connection',
} as const;

/**
 * The Legend of the Graph page: one sheet, behind the overflow menu of each view, with a row for each mark: the mark as it is drawn and its name (at most three words, the same as its tip). A line of at most eight words follows the name only where the name does not
 * explain the mark: a legend of a line for each mark reads as a manual. The surfaces and the tips say no sentence.
 */
export const LEGEND = {
  /** The overflow button of a view's toolbar: its name and its tip. */
  more: 'More',
  /** The menu item and the title of the Legend sheet. */
  title: 'Legend',
  time: 'Time',
  graph: 'Graph',
  recorded: 'Recorded',
  query: 'Query',
  rows: {
    planCost: { name: 'Plan cost' },
    previewCut: { name: 'Preview cut' },
    copyFailed: { name: 'Copy failed' },
    notObserved: { name: 'Not observed', line: 'What changed then is unknown.' },
    range: { name: 'Times are ranges', line: 'Found after a gap.' },
    start: { name: 'History starts' },
    live: { name: 'Live' },
    removed: { name: 'Removed' },
    gapFrame: { name: 'Time not observed' },
    lastSeen: { name: 'Last seen', line: 'Seen before a gap.' },
    referenced: { name: 'Only referenced', line: 'Nothing of it is recorded.' },
    probableLink: { name: 'Probable link' },
    notReadable: { name: 'Not readable' },
    linksIncomplete: { name: 'Links incomplete' },
    partial: { name: 'Partly observed', line: 'What is missing is unknown.' },
    compared: { name: 'Added, removed, changed' },
    replaced: { name: 'Replaced', line: 'Its name is another object.' },
    back: { name: 'Back now', line: 'It exists again, the same object.' },
    notRecorded: { name: 'Not recorded' },
    byName: { name: 'Value not kept', line: 'Only the label’s name is recorded.' },
    sensitive: { name: 'Sensitive', line: 'Identity and relationships only.' },
    recording: { name: 'Recording' },
    cantShow: { name: 'Can’t show', line: 'A value this version can’t show.' },
    noValue: { name: 'No value' },
    maybeIncomplete: { name: 'Maybe incomplete' },
    senseNotKnown: { name: 'Sense not known' },
    joinedToItself: { name: 'Joined to itself' },
    atLeast: { name: 'At least' },
    limitReached: { name: 'Limit reached' },
  },
} as const;

/** The details of a failed read, for a person who reports it. */
export const FAILURE = {
  title: 'Details',
  what: 'What failed',
  why: 'Why',
  request: 'Request',
  connection: 'Connection',
  readingAccess: 'Reading what the connection records',
  readingGraph: (name: string, steps: number): string =>
    `Reading the neighbourhood of ${name}, ${plural(steps, 'step', 'steps')}`,
} as const;

/** The words of a node's end: why a version of a resource ended. */
export const endReasonWord = (reason: GraphEndReason): string => {
  switch (reason) {
    case '':
      return 'Current';
    case 'changed':
      return 'Changed';
    case 'removed':
      return 'Removed';
    case 'recreated':
      return HISTORY.recreated;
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

/** The word on the line of a relationship, in the sense it is declared: it reads from the source to the target. A type this build has no word for, as a plugin's own, is its name. */
export const relationshipWord = (type: string): string => LINE_WORDS[type] ?? relationWords(type);

/** The same word as a name in a list of filters: capitalised. */
export const relationshipTitle = (type: string): string => {
  const word = relationshipWord(type);
  return `${word.charAt(0).toUpperCase()}${word.slice(1)}`;
};

const OUTGOING: Readonly<Record<string, string>> = {
  owns: 'Owns',
  runs_on: 'Runs on',
  uses: 'Uses',
  exposes: 'Exposes',
  manages: 'Manages',
  member_of: 'Member of',
  selects: 'Selects',
};
const INCOMING: Readonly<Record<string, string>> = {
  owns: 'Owned by',
  runs_on: 'Running here',
  uses: 'Used by',
  exposes: 'Exposed by',
  manages: 'Managed by',
  member_of: 'Members',
  selects: 'Selected by',
};

/** A relationship read from the resource that is selected: `Owns` when it is the source, `Owned by` when it is the target. */
export const relationshipSense = (type: string, direction: 'out' | 'up'): string => {
  const known = (direction === 'out' ? OUTGOING : INCOMING)[type];
  return (
    known ??
    (direction === 'out' ? relationshipTitle(type) : `${relationshipTitle(type)} (incoming)`)
  );
};

// ---- States of a resource ----

export const stateWords = {
  /** What the list's State column and a screen reader say of a node: its state, in a name. */
  label: (state: GraphHistoryNodeState, unobserved: boolean): string => {
    if (unobserved) {
      return state === 'live' ? 'Last known' : 'Last known, removed';
    }

    return state === 'historical' ? 'Replaced since' : 'Removed';
  },
  /** What a resource that only a relationship names says in the same two places: the history holds no state of it at the time shown. */
  unresolved: 'Only referenced',
  /** What a resource that a link reaches and this window may not read says in the same two places: it is a kind and nothing more. */
  stub: 'Not readable',
} as const;

/** What a resource leads to and this connection does not have: in the card, its tip, the list and the inspector. It says what the host knows and no more. */
export const MISSING = {
  label: 'Not found',
  description: 'Nothing in this connection has this name. It may be deleted, or belong elsewhere.',
} as const satisfies Mark;

/** What a scene of the page says in words. The runtime draws the scene and says none. */
export const SCENE_WORDS: SceneWords = {
  relationship: relationshipWord,
  stateLabel: (state, unobserved, unresolved) =>
    unresolved ? stateWords.unresolved : stateWords.label(state, unobserved),
  stub: stateWords.stub,
  missing: { label: MISSING.label, detail: MISSING.description },
  chips: {
    restarts: (count) => plural(count, 'restart', 'restarts'),
    ready: (count, desired) =>
      desired === undefined
        ? `${String(count)} ready`
        : `${String(count)}/${String(desired)} ready`,
    age: (seconds) =>
      seconds < 60 ? `Age ${String(seconds)} s` : `Age ${String(Math.floor(seconds / 60))} min`,
  },
};

/** What the rows and the comparisons of versions say in words. The runtime makes them and says none. */
export const VERSION_WORDS: VersionWords = { ...HISTORY, compare: COMPARE };

/** The name of an identity dimension as a label: `region` is `Region`. */
export const dimensionLabel = (dimension: string): string =>
  `${dimension.charAt(0).toUpperCase()}${dimension.slice(1)}`;

// ---- The Query view ----

type Count = { readonly value: string; readonly label: string };

export const RESULT_GRAPH = {
  reset: 'Reset',
  group: 'Not drawn',
  ring: (number: number): string => `Ring ${String(number)}`,
  cut: 'Walk limited',
  select: (row: number): string => `Select row ${String(row)}`,
  count: (shown: number, total: number, name: Count): Count =>
    shown === total ? name : { value: `${String(shown)} of ${name.value}`, label: name.label },
  summary: (nodes: Count, edges: Count): string =>
    `${nodes.value} ${nodes.label}, ${edges.value} ${edges.label}`,
  label: (summary: string): string => `${LANDMARK.canvas}, ${summary}`,
} as const;

/** The statement a person runs over what was recorded, and what came of it. A statement only reads. */
export const STATEMENT = {
  landmark: 'Statement',
  editor: 'Write a statement',
  results: 'Result of the statement',
  tools: 'Result tools',
  table: 'Rows of the answer',
  explain: 'Explain',
  explaining: 'Explaining…',
  explainAgain: 'Explain again',
  explainNow: 'Explain now',
  planFailed: { title: 'Explain failed', whatValue: 'Explaining the statement' },
  explainChord: (run: string): string => (run === '⌘↵' ? '⇧⌘↵' : `Shift+${run}`),
  parameters: {
    label: 'Parameters',
    name: (name: string): string => `$${name}`,
    json: 'JSON',
    missing: (name: string): string => `Missing $${name}`,
    invalid: (name: string): string => `Invalid JSON: $${name}`,
    unsafe: (name: string): string => `Unsafe integer: $${name}`,
    tooLong: 'Parameters over 16 KiB',
  },
  view: {
    label: 'Result view',
    table: 'Table',
    graph: 'Result graph',
    plan: 'Plan',
    raw: 'Raw',
    notRun: 'Not run',
    noResources: 'No resources',
  },
  cost: {
    label: LEGEND.rows.planCost.name,
    rounds: 'rounds',
    operations: 'operations',
    anchors: 'anchors',
    rows: 'rows',
  },
  raw: 'Raw JSON',
  previewCut: LEGEND.rows.previewCut.name,
  copy: 'Copy',
  copyTSV: 'Copy TSV',
  copyScope: 'All, source order',
  copyJSON: 'Copy JSON',
  copied: 'Copied',
  copyFailed: LEGEND.rows.copyFailed.name,
  loading: 'Loading…',
  columns: 'Columns',
  footer: 'Statement result',
  footerEnd: 'Statement read',
  run: 'Run',
  cancel: 'Cancel',
  readOnly: 'Read-only',
  /** Why Run does nothing: a name, which is its description. */
  emptyReason: 'Empty statement',
  /** The statement tabs of a Graph tab: a name for each is the first words of its statement, which is the person's own text. */
  tabs: {
    label: 'Statements',
    untitled: 'New statement',
    add: 'New statement',
    close: (title: string): string => `Close ${title}`,
    full: 'Twelve statements are open',
    ownTime: 'Names its own time',
  },
  /** The statements run in this window, as a menu, and what the person may do with the list. */
  recent: {
    label: 'Recent statements',
    none: 'No statements run yet',
    here: 'Open here',
    elsewhere: 'Open in a new tab',
    clear: 'Clear recent statements',
  },
  at: {
    label: 'Time to read',
    live: 'Now',
    shown: (moment: string): string => `As of ${moment}`,
    /** The time the statement names itself, with its AS OF: the name that is the tip of the chip that shows it in place of the control. */
    own: 'Set by statement',
  },
  // The states of the result are a glyph and a title, and no tip: the sentence of each is `description`, what a screen reader reads after its title.
  idle: {
    icon: 'code',
    title: 'Run a statement',
    description:
      'Write a statement over what was recorded, or start from an example, and run it with the button or with Command or Control and Enter. A statement only reads: it can’t change anything.',
  },
  running: 'Running…',
  cancelled: {
    icon: 'circle-minus',
    title: 'Cancelled',
    description: 'The statement was cancelled. Nothing was read.',
    again: 'Run again',
  },
  denied: {
    icon: 'lock',
    title: 'Not allowed',
    description:
      'Running a statement is not allowed in this window. The other views of the page still work.',
  },
  failed: { title: 'Run failed', retry: 'Run again', whatValue: 'Running the statement' },
  unreadable: {
    icon: 'triangle-alert',
    title: 'Answer unreadable',
    description:
      'The history answered, but not in a form Omniview can read, so none of it is drawn. Nothing is known about what it held.',
  },
  version: {
    icon: 'triangle-alert',
    title: 'Unknown answer form',
    description: 'This version of Omniview can’t read the statement answer.',
  },
  beforeStart: (
    start: string,
  ): {
    readonly icon: 'history';
    readonly title: string;
    readonly description: string;
    readonly action: string;
  } => ({
    icon: 'history',
    title: `History starts ${start}`,
    description: 'The statement was asked to read an earlier time, so there is nothing to read.',
    action: 'Read now',
  }),
  refused: {
    title: 'Refused',
    place: (line: number, column: number): string => `Line ${String(line)}:${String(column)}.`,
    placeLine: (line: number): string => `Line ${String(line)}.`,
  },
  tooLong: {
    title: 'Over 16 KiB',
    detail: (kib: number): string =>
      `A statement is at most 16 KiB. This one is ${String(kib)} KiB.`,
  },
  /** An answer with no rows: nothing matched, or what could be read held nothing and the answer is not known complete, which is drawn as that and not as a sentence. */
  noRows: {
    complete: {
      icon: 'list-filter',
      title: 'No match',
      description: 'The statement ran, and nothing matched.',
    },
    incomplete: {
      icon: 'circle-dashed',
      title: 'Maybe incomplete',
      description:
        'Nothing was found in what could be read. The answer is not complete, so something may match.',
    },
  },
  /** The count of the footer: its thousands set apart, and `+` when something cut the rows and more exist. */
  footerRows: (
    count: number,
    atLeast: boolean,
  ): { readonly value: string; readonly label: string } => ({
    value: `${grouped(count)}${atLeast ? '+' : ''}`,
    label: count === 1 && !atLeast ? 'row' : 'rows',
  }),
  /** How many rows a run is asked for: the label is the name of the control and its tip, and an option says its rows. */
  pageSize: { label: 'Page size', option: (rows: number): string => `${grouped(rows)} per page` },
  /** Asks for the next step of rows: the name of the button, and the reason it does nothing once the steps are used up. */
  more: { label: 'Load more', maximum: 'Maximum reached' },
  /** The tip of the statement's own LIMIT in the footer, which selects the clause in the editor. */
  limit: 'Select clause',
  /** The dialog that asks before an example replaces a statement that was edited and has not run: a dialog may hold words. */
  replace: {
    title: 'Replace statement',
    message: 'The statement was edited and has not run.',
    confirm: 'Replace',
  },
  /** How long a read took, in the line under the result. */
  took: (ms: number): string => (ms >= 1_000 ? `${(ms / 1_000).toFixed(1)} s` : `${String(ms)} ms`),
  /** The marks of an answer that are not a note: a glyph with a name, which is the whole of its tip, and the sentence behind it for assistive technology. */
  marks: {
    /** The statement was edited after it ran: a pencil in the toolbar with this name, and the sentence behind it for assistive technology. */
    edited: {
      label: 'Edited',
      description:
        'The statement was edited after it ran. What follows is the answer to the statement as it was.',
    },
    unsure: {
      label: 'Maybe incomplete',
      description: 'It is not known whether the answer is complete.',
    },
    /** The mark under the result of an answer that holds times that are only bounds: `rows` says what a counted row has, `instants` what the cells of bare instants can’t say. */
    ranges: {
      label: 'Times are ranges',
      rows: 'A resource or a relationship in these rows was found after a gap in what was observed, so its time is known only to lie between two moments.',
      instants:
        'Some time in the cells of this answer was found after a gap in what was observed. A cell of a time can’t say which, and when it happened lies earlier.',
    },
  },
  asOf: (moment: string): string => `As of ${moment}`,
  readNow: (moment: string): string => `Now, ${moment}`,
  // What the page notes about an answer: `…Title` is the name of the mark, which is the whole of its tip, and the sentence is for assistive technology.
  note: {
    partialTitle: 'Partly observed',
    partial: (kinds: readonly string[], others: boolean): string =>
      `${kinds.join(', ')}${others ? ' and others' : ''} ${kinds.length === 1 && !others ? 'was' : 'were'} not observed for part of the time the statement reads, so rows may be missing: that is unknown, not absent.`,
    partialUnnamed:
      'Some of what the statement reads was not observed for part of the time it reads, so rows may be missing: that is unknown, not absent.',
    /** A label of the statement is the name this page gives a kind, and the history names the kind by its token: `tokens` are written as a statement writes them. The title is the tip of the button that puts the token in. */
    kindTitle: 'Kind token',
    kind: (name: string, tokens: readonly string[], others: boolean): string =>
      tokens.length === 1 && !others
        ? `The statement says “${name}”, which is how this page names a kind. A statement names it by its token, ${tokens.join('')}.`
        : `The statement says “${name}”, which is how this page names more than one kind. A statement names one by its token: ${tokens.join(', ')}${others ? ' and others' : ''}.`,
    use: (token: string): string => `Use ${token}`,
  },
  // The history names the bound that stopped a read, and a step on the way to the answer has bounds of its own: an answer short of its own limit on rows was cut by one of those, and is not said to have reached a limit it did not. The sentence is for assistive technology; the name of the bound (`causeName`) is the tip.
  cut: (cause: string, answer: { readonly rows: number; readonly limit: number }): string => {
    switch (cause) {
      case 'rows':
        return answer.rows >= answer.limit
          ? `The answer reached its limit of ${plural(answer.limit, 'row', 'rows')}, and more exist.`
          : 'A step of the statement stopped at its limit on rows, and more qualified, so rows that match may be missing. Narrow the statement to read them.';
      case 'nodes':
        return 'The statement reads more resources than one read holds.';
      case 'edges':
        return 'More relationships exist than one read holds.';
      case 'fanOut':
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
  noLabel: 'No label',
  withheld: 'Recorded by name only',
  unknown: 'A value this version can’t show',
  unknownMark: { label: 'Can’t show', description: 'A value this version can’t show.' },
  withheldMark: {
    label: 'Value not kept',
    description: 'The resource carries this label, and the history doesn’t record its value.',
  },
  yes: 'true',
  no: 'false',
  relationship: (from: string, words: string, to: string): string => `${from} ${words} ${to}`,
  path: (names: readonly string[]): string => names.join(' → '),
  list: (items: readonly string[]): string => `[${items.join(', ')}]`,
  map: (entries: ReadonlyArray<readonly [string, string]>): string =>
    `{${entries.map(([key, value]) => `${key}: ${value}`).join(', ')}}`,
  /** A resource by its kind and its name: what a sentence calls it. */
  resource: (kind: string, name: string): string => `${kind} ${name}`,
  /** Where a resource is, after its name: the values of its scope, in brackets, which the cell of a resource and a sentence that holds two say alike. */
  place: (place: string): string => `(${place})`,
  /** What the tip of the cell of a resource says: the token the history names its kind by, which a statement names it with. The rest of its address is in the cell. */
  kindToken: (token: string): string => `Kind: ${token}`,
  /**
   * A resource or a relationship whose time is only a bound: the history noticed it after a gap in what it observed, so the state began (or ended) some time between the start of the gap and the moment it was noticed. The mark beside a cell is a
   * tilde, as in the lists; this is its name (what it says of the cell's own state), which is its tip. `some` names the mark of a cell that holds several, a list or a path.
   */
  range: {
    began: (after: string, by: string): string => `Began ~ ${after} \u2013 ${by}`,
    ended: (after: string, by: string): string => `Ended ~ ${after} \u2013 ${by}`,
    some: 'Times are ranges',
    description: 'Found after a gap in what was observed, so the time is not known more closely.',
  },
} as const;

/** What the history holds, as the pane beside the statement lists it. */
export const CATALOGUE = {
  loading: 'Reading…',
  failed: {
    title: 'Not read',
    description: 'What is recorded couldn’t be read.',
    retry: 'Try again',
  },
  stale: {
    label: 'Out of date',
    description: 'What is recorded couldn’t be read again. This is the list that was read before.',
  },
  examples: 'Examples',
  kinds: 'Kinds',
  relationships: 'Relationships',
  labelKeys: 'Label keys',
  none: 'None recorded',
  cut: (shown: number): string => `The list holds the first ${String(shown)}: more are recorded.`,
  partial:
    'Part of what is recorded was not observed, so a count may be low: that is unknown, not absent.',
  notRecorded: (words: readonly string[]): string => `Not recorded yet: ${words.join(', ')}.`,
  /** The names of the marks above the lists, which are the whole of their tips: the sentence of each is for assistive technology. */
  marks: { cut: 'Cut', partial: 'Partly observed', notRecorded: 'Not recorded' },
  example: {
    some: { title: 'Some resources' },
    list: (kind: string): { readonly title: string } => ({ title: `List ${kind}` }),
    joined: (kind: string): { readonly title: string } => ({ title: `Joins of ${kind}` }),
    relationship: (word: string): { readonly title: string } => ({
      title: `Resources joined by “${word}”`,
    }),
    label: (kind: string, key: string): { readonly title: string } => ({
      title: `${kind} label “${key}”`,
    }),
  },
} as const;

/** What the statement editor offers at the caret. An offer is a name, a number and a glyph, and nothing else is said: these are the names of the two times that a statement may be read as of and that the page knows. */
export const LANGUAGE = {
  time: { shown: 'Shown', start: 'History starts' },
  format: 'Format',
  testable: 'Testable',
  membership: 'Testable (IN)',
  returnOnly: 'Return only',
  problems: 'Problems',
  problem: (line: number, column: number, code: string) =>
    line < 1 ? code : `${String(line)}:${String(Math.max(1, column))} ${code}`,
  addLimit: 'Add LIMIT',
  useIn: 'Use IN',
} as const;
