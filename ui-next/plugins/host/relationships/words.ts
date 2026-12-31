import type { IconName, StatusRole } from '@omniviewdev/kit';
import { relationWords } from '@omniviewdev/runtime/api';
import type { GraphSkipReason } from '@omniviewdev/runtime/models';
import {
  CANVAS,
  causeName,
  causeWord,
  DISCLOSURE,
  INSPECTOR,
  limitsName,
  STATUS_LINE,
  stateWords,
} from '../../../graph/words';

// The Relationships section's words (docs/ui-next/AGENTS.md: strings live in a words file per area). The section says what it knows by marks: a glyph or a count with a name, and the sentence behind a mark is its accessible description, which nothing
// draws. What a mark is called is its name and the whole of its tip; no sentence stands in the section. Words about a relationship are the history's own vocabulary (the SDK's), said from the resource the section is about.

/** How a relationship reads from the resource the section is about: `out`, it reads to the others ("Uses"); `in`, the others read to it ("Used by"); `symmetric`, it reads both ways ("Same as"). */
export type Reading = 'out' | 'in' | 'symmetric';

type Words = { readonly out: string; readonly in: string };

/** The words of each core relationship of the vocabulary that reads one way. */
const WORDS: Readonly<Record<string, Words>> = {
  owns: { out: 'Owns', in: 'Owned by' },
  member_of: { out: 'Member of', in: 'Members' },
  runs_on: { out: 'Runs on', in: 'Running here' },
  uses: { out: 'Uses', in: 'Used by' },
  backed_by: { out: 'Backed by', in: 'Backs' },
  authenticates_with: { out: 'Authenticates with', in: 'Used to authenticate' },
  issued_by: { out: 'Issued by', in: 'Issuer of' },
  exposes: { out: 'Exposes', in: 'Exposed by' },
  selects: { out: 'Selects', in: 'Selected by' },
  manages: { out: 'Manages', in: 'Managed by' },
};

/** The one core relationship that reads both ways. */
const BOTH: Readonly<Record<string, string>> = { same_resource: 'Same as' };

/** The order the section draws the relationships in: what holds a resource and what it holds first, then what it needs, then what it offers, the one that reads both ways, and a plugin's own after them, by name. */
const ORDER: readonly string[] = [
  'owns',
  'member_of',
  'runs_on',
  'uses',
  'backed_by',
  'authenticates_with',
  'issued_by',
  'exposes',
  'selects',
  'manages',
  'same_resource',
];

/** Where a relationship stands among the ones the section draws. */
export const rankOf = (type: string): number => {
  const at = ORDER.indexOf(type);
  return at === -1 ? ORDER.length : at;
};

/** A plugin's own relation is `<plugin>.<name>`: the section says the name, in words. */
const nameOf = (type: string): string => {
  const name = relationWords(type);
  return `${name.charAt(0).toUpperCase()}${name.slice(1)}`;
};

/**
 * What a relationship is called from the resource the section is about, so that the name and the resources under it read as one sentence: "Owns" over the ones it owns, "Owned by" over its owners. The core relationships have the words of the vocabulary for each way. A relation of a
 * plugin's own has its name for the way it reads, and its name and that it is incoming for the other: the history keeps the words of the resource that holds a relationship and none of the plugin's for the other end, so the section has no sentence to say it with. A relation this
 * build has no words for is its own name.
 */
export function relationshipName(type: string, reading: Reading): string {
  if (reading === 'symmetric') {
    return Object.hasOwn(BOTH, type) ? (BOTH[type] ?? nameOf(type)) : nameOf(type);
  }

  const known = Object.hasOwn(WORDS, type) ? WORDS[type] : undefined;
  if (known !== undefined) {
    return known[reading];
  }

  return reading === 'out' ? nameOf(type) : `${nameOf(type)} (incoming)`;
}

/** A mark of the section: its glyph, and its name with the sentence behind it. */
export type MarkWords = {
  readonly icon: IconName;
  readonly label: string;
  readonly description: string;
};

/** The connection was not read, by the reason the host gives. */
const SKIPPED: Readonly<Record<GraphSkipReason, MarkWords>> = {
  notConnected: {
    icon: 'unplug',
    label: 'Not connected',
    description: 'The connection is not open, so it was not read.',
  },
  notObserved: {
    icon: 'unplug',
    label: 'Not read just now',
    description: 'The connection is not being read just now. It will be read when it is.',
  },
  neverRecorded: {
    icon: 'unplug',
    label: 'Not recorded',
    description: 'Nothing was recorded of the connection.',
  },
  notPermitted: {
    icon: 'unplug',
    label: 'Not permitted',
    description: 'The connection may not be read from here.',
  },
  capped: {
    icon: 'unplug',
    label: 'Not read: limit',
    description:
      'The read reached the most connections it covers before it came to the connection.',
  },
};

/** What the section's own marks say. */
export const MARKS = {
  live: {
    icon: 'radar',
    label: 'Live',
    description: 'Read from the connection as it is now.',
  } satisfies MarkWords,
  /** The bound that cut the read, by its name; what it cut is in the description. */
  cut: (causes: readonly string[]): MarkWords => ({
    icon: 'circle-half',
    label: limitsName(causes.map(causeName)),
    description: `${causes.map((cause) => causeWord(cause, 1)).join(' ')} Counts are at least what is shown.`,
  }),
  partial: {
    icon: 'eye-off',
    label: 'Partly observed',
    description:
      'Some of what can be related to this resource was not observed, so what is listed may be missing some.',
  } satisfies MarkWords,
  skipped: SKIPPED,
};

/** A kind of the connection that can hold relationships into the resource and that the section could not list: why. */
export type NotReadReason = 'refused' | 'pending' | 'unobserved';

/** The block of the kinds that were not read: its name, and what each reason says. */
export const NOT_READ = {
  title: 'Not read',
  reasons: {
    refused: {
      icon: 'ban',
      label: 'Refused',
      description:
        'The plugin refused to list this kind, so what it holds of this resource is not shown. Asking again does not help.',
    },
    pending: {
      icon: 'hourglass',
      label: 'Not read yet',
      description:
        'This kind is not read yet, or not just now, so what it holds of this resource is not shown yet.',
    },
    unobserved: {
      icon: 'eye-off',
      label: 'Not observed',
      description: 'This kind was not observed, so what it holds of this resource is not shown.',
    },
  } satisfies Readonly<Record<NotReadReason, MarkWords>>,
};

/** The block of the kinds that a bound cut from what is listed: how many there are of each. */
export const LEFT_OUT = {
  title: 'Not all shown',
  of: ({
    total,
    atLeast,
    shown,
  }: {
    readonly total: number;
    readonly atLeast: boolean;
    readonly shown: number;
  }): string =>
    `${String(total)}${atLeast ? '+' : ''} in all, ${shown === 0 ? 'none' : String(shown)} shown`,
  unknown: 'How many there are is not known.',
  /** The host could not count everything: a kind can be missing here. */
  more: 'The count is not complete, so there can be more.',
} as const;

/** The state of a resource that a relationship names, as a mark on its row. */
export type RowState = 'only-referenced' | 'not-found' | 'removed' | 'replaced' | 'last-known';

export const ROW_MARKS: Readonly<Record<RowState, MarkWords>> = {
  'only-referenced': {
    icon: 'circle-dashed',
    label: stateWords.unresolved,
    description: 'A relationship names it, and nothing is recorded of what it is yet.',
  },
  'not-found': {
    icon: 'circle-minus',
    label: 'Not found',
    description: 'A relationship names it, and nothing of that name exists now.',
  },
  removed: { icon: 'trash', label: 'Removed', description: 'It no longer exists.' },
  replaced: {
    icon: 'replace',
    label: 'Replaced',
    description: 'Its name holds another object now.',
  },
  'last-known': {
    icon: 'clock',
    label: 'Last known',
    description: 'What is shown of it is what was last observed.',
  },
};

/** What the mark of a row says when the window has no page that shows its resource: the row names it and opens nothing. */
export const NO_PAGE = 'No page';

/** The menu of a row's actions, and what it says while it has none to offer. */
export const ACTIONS = {
  of: (name: string) => `Actions of ${name}`,
  reading: 'Reading…',
  changed: 'This resource changed. Open it to act on it.',
  gone: 'This resource is gone.',
  denied: 'You have no access to this resource.',
  offline: 'This connection is not connected. Connect it to act on this resource.',
  unreadable: 'The actions of this resource could not be read.',
  open: 'Open this resource to act on it.',
  openAction: 'Open the resource to run this action.',
  none: 'This resource has no actions.',
} as const;

/** What a state means, in a word: the kind of trouble or of health, and not the plugin's own word for it, which may be an earlier one. */
export const STATES: Readonly<Record<StatusRole, string>> = {
  healthy: 'Healthy',
  running: 'Running',
  progress: 'In progress',
  attention: 'Needs attention',
  error: 'Error',
  stopped: 'Stopped',
  info: 'Information',
};

export const GRAPH = {
  view: 'Relationship view',
  open: 'Open in Graph',
  selected: 'Selected resource',
  nouns: { node: CANVAS.nodes, edge: CANVAS.edges },
  label: (centre: string, nodes: number, edges: number): string =>
    `Relationship graph, centred on ${centre}. One step up and one down. Showing ${String(nodes)} resources and ${String(edges)} ${edges === 1 ? 'relationship' : 'relationships'}.`,
} as const;

/** What the graph of a page's own object says in a tab of the page (`ObjectGraph.tsx`). */
export const OBJECT_GRAPH = {
  /** The words of a graph with nothing in it, where the page's plugin gives none. */
  empty: 'Nothing related',
  waiting: {
    title: 'Not read yet',
    hint: 'This kind is not read yet. The graph is drawn when it is.',
  },
  unlisted: {
    title: 'Not listed yet',
    hint: 'What is recorded of this connection does not have this resource.',
    /** What came of the ask to list it. One that is kept says its time by a mark. */
    listing: 'It is being listed now.',
    none: 'There was nothing to list: the connection is not connected, or it keeps this kind current itself.',
  },
  /** The object stands alone, and that is not known to be all: why. */
  alone: {
    pending: {
      title: 'Nothing recorded yet',
      hint: 'Some of what can be related to this resource is not read yet.',
    },
    unread: {
      title: 'Not everything could be read',
      hint: 'Nothing related was found in what was read.',
    },
    unmatched: {
      title: 'Refers to something not found',
      hint: 'This resource refers to an ID that nothing you can open has.',
    },
  },
  missing: { title: 'This resource is gone', hint: 'It is no longer where this page found it.' },
  outside: 'No graph of this kind',
  failed: 'Couldn’t read the graph',
} as const;

export const MORE = {
  show: (count: number): string => `Show all ${String(count)}`,
  fewer: 'Show fewer',
};

/** How sure a link that keys made is: a sure one is an identity both ends hold, a probable one is evidence (a shared address, a profile name). */
export type RowLinkStrength = 'strong' | 'weak';

/**
 * What a row that keys made says of how it matched: the popover that says why, and the marks of how sure the link is. The words are the Graph page's (`DISCLOSURE`, which the inspector and the card's disclosure say), so that one link is called one thing wherever it is read: `Why linked`,
 * `Joined by`, `Reason`, `Rule`, `Strength`, `Sure` and `Probable`.
 */
export const LINKS = {
  why: DISCLOSURE.whyLinked,
  /** The name of the trigger of the popover: it says the key too, so that what a person hears holds the text they see on it, and no two rows say the same. */
  whyOf: (key: string): string => `${DISCLOSURE.whyLinked}: ${key}`,
  probable: {
    icon: 'circle-help',
    label: DISCLOSURE.weak,
    description: 'Only a shared value ties it to this resource: evidence, and no proof.',
  } satisfies MarkWords,
  /** The sentence the popover of a probable link says in the open, as well as its strength. */
  probableSentence: 'Probable: a shared value suggests it; not proof',
  conflict: {
    icon: 'triangle-alert',
    label: 'Conflict',
    description: 'The resources that are one thing disagree on another identity they hold.',
  } satisfies MarkWords,
  /** The labels of what the popover says of one link. */
  parts: {
    reason: DISCLOSURE.reason,
    key: DISCLOSURE.joinedBy,
    value: 'Value',
    also: 'And',
    rule: DISCLOSURE.rule,
    strength: DISCLOSURE.strength,
    since: INSPECTOR.since,
  },
  reason: DISCLOSURE.reasons.keys,
  strength: { strong: DISCLOSURE.strong, weak: DISCLOSURE.weak } satisfies Readonly<
    Record<RowLinkStrength, string>
  >,
};

/** A resource that a link reaches and that the caller may not read: its plugin's mark and its kind are all that is said of it. The words are the Graph page's: the title of the block, and the mark of each row. */
export const STUBS = {
  title: stateWords.stub,
  mark: { icon: 'eye-off', ...INSPECTOR.marks.stub } satisfies MarkWords,
};

/**
 * The state of the host's index of the keys that links are made from: some of it is not all listed (`building`), the last list failed or left some out, or it is as of the time of its last list, for a type that nothing keeps current. A connection is never named: what is said is
 * that the links are not all known, or are as of a time.
 */
export type IndexState = 'building' | 'failed' | 'as-of';

/** What the section says of the index of keys, and of the person's ask to list again. `Links incomplete` is the Graph page's word for the same fact of a read. */
export const INDEX = {
  states: {
    building: { icon: 'loader-circle', ...STATUS_LINE.marks.linksIndexing } satisfies MarkWords,
    failed: {
      icon: 'triangle-alert',
      label: STATUS_LINE.marks.linksIndexing.label,
      description:
        'The links that some connections make are not all known now: the last list of their keys failed or left some out.',
    } satisfies MarkWords,
    'as-of': {
      icon: 'history',
      label: 'Links as of',
      description:
        'The keys of some connections are listed when they connect and when asked, so their links are as of this time.',
    } satisfies MarkWords,
  } satisfies Readonly<Record<IndexState, MarkWords>>,
  /** In place of `Links as of` where the resources themselves are as of the lists. */
  asOf: {
    icon: 'history',
    label: 'As of',
    description:
      'Some kinds here are listed when their connection connects and when asked, so what is shown of them is as of this time.',
  } satisfies MarkWords,
  unmatched: {
    icon: 'unplug',
    label: 'Points elsewhere',
    description:
      'Some resources here, in this resource’s neighbourhood, refer to an ID that nothing you can open has. Counted, not named.',
  } satisfies MarkWords,
  refresh: 'Refresh links',
  /** The host lists a connection at most once in an interval, and keeps what is asked sooner until it ends. */
  scheduled: {
    icon: 'hourglass',
    label: 'Lists again at',
    description:
      'The connection was listed moments ago, or is being listed. It lists again at this time.',
  } satisfies MarkWords,
  failed: {
    icon: 'triangle-alert',
    label: 'Refresh failed',
    description: 'A connection could not be asked to list its links again. Try again.',
  } satisfies MarkWords,
};

const HINTS: Readonly<Record<string, string>> = {
  TIMEOUT: 'The graph read timed out. Retry after connection startup.',
  UNAVAILABLE: 'Check the connection and resource discovery, then retry.',
  CONNECTION_NOT_STARTED: 'Start the connection, then retry.',
  CONNECTION_ERROR: 'Check the connection and retry.',
  OWNER_UNAVAILABLE: 'Check that the plugin is running.',
  CERTIFICATE_ERROR: 'Check the certificate configured for this connection.',
  RESOURCE_LIMIT: 'The graph read reached a resource limit.',
};

/** A kind that the hub has no live relationships for. It does not say that there are none, nor that nothing is read of the kind: its keys may still link it. */
export const OUTSIDE = 'Omniview has no live relationships for this kind.';

export const FAILED = {
  title: 'Couldn’t read relationships',
  message: (code: string, detail: string, reason?: string): string => {
    const hint = !reason && Object.hasOwn(HINTS, code) ? HINTS[code] : undefined;
    const sentence =
      hint && detail === 'This data cannot be reached right now.'
        ? hint
        : [detail, hint].filter(Boolean).join(' ');
    return [sentence, code, reason].filter(Boolean).join(' · ');
  },
  retry: 'Retry',
  /** What is said of an object that the hub did not find, when its reference names no incarnation: the hub may know it when it is asked again. */
  notFound: 'The hub did not find this object.',
};
