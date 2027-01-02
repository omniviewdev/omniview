import type { GraphSceneNode } from './engine';
import { SEVERITY_PRESENTATION } from '../../signals/severity';
import { countText } from '../Count/Count';
import type { StatusRole } from '../Status';
import type {
  CanvasNode,
  GraphChip,
  GraphMark,
  GraphNodeState,
  GraphNoun,
  GraphNouns,
} from './types';

// The words of the graph canvas that are the part's own: its tools, the headings of its list, and the plain sentences a screen reader hears, in the product's voice (plain sentences, sentence case, no storage terms), kept
// in the kit as the time parts keep theirs. A string a caller should own is a prop and never a word here: what the things are called is `nouns`, the name of the graph is `label`, the name of a kind is its `label`, and
// a node's state with its time is its `stateLabel`.

/** The words in force for one graph. Counts come in as numbers so that a word can take its plural. */
export type Words = {
  readonly tools: string;
  /** The list of the tones of the lines, with what they mean. */
  readonly lines: string;
  readonly layout: string;
  readonly layoutRings: string;
  /** The structured layout (`flow`): ranks, lanes and frames from a lens. */
  readonly layoutStructure: string;
  readonly lens: string;
  readonly groupBy: string;
  readonly direction: string;
  readonly directionRight: string;
  readonly directionDown: string;
  readonly zoomIn: string;
  readonly zoomOut: string;
  readonly fit: string;
  readonly fitFlow: string;
  readonly tidy: string;
  readonly rearrange: string;
  /** The total in the status line, the count on a parent and the action that makes room. */
  readonly waiting: (count: number) => string;
  readonly waitingPill: (count: number) => string;
  readonly showWaiting: (count: number, parentLabel?: string) => string;
  /** The command on the edge of the view that brings a selection back into view. */
  readonly offscreen: (label: string) => string;
  /** Said of the node the graph is about, after its name. */
  readonly centre: string;
  readonly selected: string;
  /** What a "+N" pill stands for: "3 more connections". */
  readonly more: (count: number) => string;
  /** The status line's count of connections that the layout draws back against its ranks to close a cycle: "2 connections loop back". */
  readonly cycles: (count: number) => string;
  /** The label of a ring when the caller gives none: "1 step", "2 steps". */
  readonly ring: (step: number) => string;
  /** Generic names when a group cannot disclose metadata about all its members. */
  readonly frame: string;
  readonly frameToggle: (label: string, collapsed: boolean) => string;
  /** The command that closes an opened stack or docked set again. */
  readonly restack: (count: string, docked: boolean) => string;
  readonly frameMembers: (count: number) => string;
  readonly inFrame: (path: string) => string;
  readonly boundary: string;
  readonly boundaries: string;
  readonly boundaryLimit: string;
  readonly hiddenBoundary: (label: string) => string;
  /** A split boundary names the number of separate outlines in every tag. */
  readonly boundaryTag: (label: string, parts: number) => string;
  /**
   * A connection of a node, read from that node: `direction` is `out` when the node is where it starts and `in` when it is where it ends, `other` is the kind and name of the node at the other end. It puts the node
   * first for `out` ("Owns Service checkout") and the other node first for `in` ("Service checkout owns"), so the node being read is the one the sentence is about in both. A connection that is not `directed` has no sense to read it by: it says the same from either end ("Connected to Service checkout, owns").
   * A `weak` connection says so after the rest ("Owns Service checkout, weak").
   */
  readonly connection: (
    label: string | undefined,
    direction: 'out' | 'in',
    other: string,
    directed: boolean,
    weak: boolean,
  ) => string;
  /** Said of a removed node: it has nothing to open. */
  readonly noLive: (kind: string) => string;
  /** The list's action on a node that may be opened. */
  readonly open: string;
  readonly listResource: string;
  readonly listKind: string;
  readonly listGroup: string;
  readonly listParents: (labels: readonly string[]) => string;
  readonly listLane: (label: string) => string;
  readonly listBoundaries: (labels: readonly string[]) => string;
  readonly collapsedGroup: (path: string, count: number) => string;
  readonly stackOf: (count: number) => string;
  readonly dockedTo: (label: string | undefined) => string;
  readonly notDrawn: string;
  readonly listState: string;
  readonly listWaiting: string;
  readonly listConnections: string;
  /** The list's connections cell for a node that has none. */
  readonly noConnections: string;
  /** The line of a graph's list view: how many nodes and connections it holds. */
  readonly listSummary: (nodes: number, edges: number) => string;
  readonly firstPage: string;
  readonly previousPage: string;
  readonly nextPage: string;
  readonly lastPage: string;
  readonly atStart: string;
  readonly atEnd: string;
  readonly listPage: (page: number, total: number) => string;
  /** Which of a single row's connections appear on this page. */
  readonly listRange: (first: number, last: number, total: number) => string;
  /** What a node's state is called when the caller gave no `stateLabel`. */
  readonly state: Readonly<Record<GraphNodeState, string>>;
  readonly activity: Readonly<Record<NonNullable<CanvasNode['activity']>, string>>;
  /** What a mark is called in words. */
  readonly mark: Readonly<Record<GraphMark, string>>;
  readonly retry: string;
  /** What the busy bar of a graph that is being read is called. */
  readonly loading: string;
  /** The switch between the picture and the list, and its two options. */
  readonly view: string;
  readonly viewGraph: string;
  readonly viewList: string;
};

/** An English noun is plural unless there is exactly one. */
const plural = (count: number, one: string, many: string): string => (count === 1 ? one : many);

/** What a connection that something inferred and nothing declared is called. */
const WEAK = 'weak';

/** A connection read from one of its ends, as `Words.connection` says it before it says that it is weak. */
function sentence(
  label: string | undefined,
  direction: 'out' | 'in',
  other: string,
  directed: boolean,
): string {
  const named = label === undefined || label.trim() === '' ? undefined : label;
  if (!directed) {
    return named === undefined ? `Connected to ${other}` : `Connected to ${other}, ${named}`;
  }

  if (named === undefined) {
    return direction === 'out' ? `Connected to ${other}` : `${other} connected`;
  }

  return direction === 'out'
    ? `${named.charAt(0).toUpperCase()}${named.slice(1)} ${other}`
    : `${other} ${named}`;
}

const waiting = (count: number): string => `${String(count)} waiting`;
const waitingPill = (count: number): string => `+${waiting(count)}`;

/** The words that do not depend on what the things are called. */
export const WORDS: Omit<
  Words,
  'more' | 'cycles' | 'listResource' | 'listConnections' | 'listSummary'
> = {
  tools: 'Graph tools',
  lines: 'Lines',
  layout: 'Layout',
  layoutRings: 'Rings',
  layoutStructure: 'Structure',
  lens: 'Lens',
  groupBy: 'Group by',
  direction: 'Direction',
  directionRight: 'Right',
  directionDown: 'Down',
  zoomIn: 'Zoom in',
  zoomOut: 'Zoom out',
  fit: 'Fit and tidy',
  fitFlow: 'Fit',
  tidy: 'Tidy',
  rearrange: 'Re-arrange',
  waiting,
  waitingPill,
  showWaiting: (count, parentLabel) =>
    `${waitingPill(count)}${parentLabel === undefined ? '' : ` for ${parentLabel}`}. Tidy to make room`,
  offscreen: (label) => `Show selection: ${label}`,
  centre: 'centre',
  selected: 'Selected',
  ring: (step) => `${String(step)} ${plural(step, 'step', 'steps')}`,
  frame: 'Frame',
  frameToggle: (label, collapsed) => `${collapsed ? 'Expand' : 'Collapse'} ${label}`,
  restack: (count, docked) => `${docked ? 'Dock' : 'Stack'} ${count} again`,
  frameMembers: (count) => `${String(count)} ${plural(count, 'member', 'members')}`,
  inFrame: (path) => `in ${path}`,
  boundary: 'Boundary',
  boundaries: 'Boundaries',
  boundaryLimit: 'Hide a boundary to show another. Up to three can be shown.',
  hiddenBoundary: (label) => `${label} (hidden)`,
  boundaryTag: (label, parts) => (parts > 1 ? `${label} · ${String(parts)} parts` : label),
  connection: (label, direction, other, directed, weak) => {
    const said = sentence(label, direction, other, directed);
    return weak ? `${said}, ${WEAK}` : said;
  },
  noLive: (kind) => `No current ${kind} to open`,
  open: 'Open',
  listKind: 'Kind',
  listGroup: 'Group',
  listParents: (labels) => `${plural(labels.length, 'Parent', 'Parents')}: ${labels.join(', ')}`,
  listLane: (label) => `Lane: ${label}`,
  listBoundaries: (labels) =>
    `${plural(labels.length, WORDS.boundary, WORDS.boundaries)}: ${labels.join(', ')}`,
  collapsedGroup: (path, count) => `Collapsed group: ${path} (${WORDS.frameMembers(count)})`,
  stackOf: (count) => `Stack of ${String(count)}`,
  dockedTo: (label) => (label === undefined ? 'Docked' : `Docked to ${label}`),
  notDrawn: 'Not drawn: graph limit',
  listState: 'State',
  listWaiting: 'Waiting for space',
  firstPage: 'First page',
  previousPage: 'Previous page',
  nextPage: 'Next page',
  lastPage: 'Last page',
  atStart: 'Already on the first page',
  atEnd: 'Already on the last page',
  listPage: (page, total) => `Page ${String(page)} of ${String(total)}`,
  listRange: (first, last, total) => `${String(first)}–${String(last)} of ${String(total)}`,
  noConnections: 'None',
  state: {
    present: 'Exists',
    removed: 'Removed',
    'last-seen': 'Last seen',
    unknown: 'Not observed',
    unavailable: 'Not shown yet',
    group: 'Left out',
  },
  activity: {
    progress: 'In progress',
    healthy: 'Healthy',
    attention: 'Needs attention',
    error: 'Error',
  },
  mark: { added: 'Added', removed: 'Removed', changed: 'Changed' },
  retry: 'Try again',
  loading: 'Reading the graph',
  view: 'View',
  viewGraph: 'Graph',
  viewList: 'List',
};

const STATUS_LABELS: Readonly<Record<StatusRole, string>> = {
  ...WORDS.activity,
  running: 'Running',
  stopped: 'Stopped',
  info: 'Information',
};

export function statusRoleLabel(role: StatusRole): string {
  return STATUS_LABELS[role];
}

/** Keep the source word intact and say what its glyph means. */
export function nodeStatusLabel({ label, role }: NonNullable<CanvasNode['status']>): string {
  if (role === undefined) {
    return label;
  }

  const meaning = statusRoleLabel(role);
  const source = label.trim();
  if (source === '') {
    return meaning;
  }

  return source.toLowerCase() === meaning.toLowerCase() ? label : `${label} (${meaning})`;
}

/** The words of a fold's members. Without a role it says only how many were observed: of the others nothing is known, so "0 with problems" would vouch for them. */
export function statusRollupLabel({
  role,
  affected,
  moving,
  total,
  observed,
}: NonNullable<GraphSceneNode['rollup']>): string {
  const problems =
    moving === undefined
      ? `${String(affected)} of ${String(total)} not healthy`
      : `${String(moving)} of ${String(total)} in progress`;
  const seen = `${String(observed)} of ${String(total)} observed`;
  return role === undefined ? seen : observed < total ? `${problems}, ${seen}` : problems;
}

export function statusRollupDescription(rollup: NonNullable<GraphSceneNode['rollup']>): string {
  const label = statusRollupLabel(rollup);
  return rollup.role === undefined || rollup.moving !== undefined
    ? label
    : `${statusRoleLabel(rollup.role)}, ${label}`;
}

/** The caller's reason, unless one of the `said` words is already the whole of it. */
export function unsaidReason(
  reason: string | undefined,
  ...said: ReadonlyArray<string | undefined>
): string | undefined {
  return reason === undefined || reason === '' || said.includes(reason) ? undefined : reason;
}

export function statusFailuresLabel(count: number): string {
  return `${String(count)} ${plural(count, 'failure', 'failures')} below`;
}

/** The full chip and its note, without repeating text supplied as its own tip. */
export function chipLabel({ text, tip }: GraphChip): string {
  if (tip === undefined) {
    return text;
  }

  const note = tip.trim();
  return note === '' || note === text.trim() ? text : `${text} (${tip})`;
}

export function moreChipsLabel(count: number): string {
  return `${String(count)} more ${plural(count, 'chip', 'chips')}`;
}

type Findings = NonNullable<CanvasNode['findings']>;

/** What a badge of findings is of. With a step of the severity scale it is read "Error findings: 3". */
export const FINDINGS_NOUN = 'findings';

/** The count is for all findings, not just those at the highest severity. The step is said as the severity scale says it everywhere. */
export function findingsLabel({ count, severity }: Findings): string {
  return `${String(count)} ${plural(count, 'finding', 'findings')} (highest severity: ${lowerFirst(SEVERITY_PRESENTATION[severity].word)})`;
}

const upperFirst = (text: string): string => `${text.charAt(0).toUpperCase()}${text.slice(1)}`;

/** The noun for a count: the singular for exactly one, the plural for every other count, zero included. */
const named = (count: number, noun: GraphNoun): string => plural(count, noun.noun, noun.plural);

/** The words in force for a graph whose things are called `nouns`: the part's own, and the ones made from the caller's nouns. */
export function wordsFor({ node, edge }: GraphNouns): Words {
  return {
    ...WORDS,
    more: (count) => `${String(count)} more ${named(count, edge)}`,
    cycles: (count) =>
      `${countText(count)} ${named(count, edge)} ${plural(count, 'loops', 'loop')} back`,
    listResource: upperFirst(node.noun),
    listConnections: upperFirst(edge.plural),
    listSummary: (nodes, edges) =>
      `${String(nodes)} ${named(nodes, node)} and ${String(edges)} ${named(edges, edge)}`,
  };
}

/** A word in the middle of a sentence: "Removed Dec 4" becomes "removed Dec 4", and "DNS" stays "DNS". */
export function lowerFirst(text: string): string {
  const first = text.charAt(0);
  const second = text.charAt(1);
  return first !== '' &&
    first === first.toUpperCase() &&
    first !== first.toLowerCase() &&
    (second === '' || second === second.toLowerCase())
    ? first.toLowerCase() + text.slice(1)
    : text;
}
