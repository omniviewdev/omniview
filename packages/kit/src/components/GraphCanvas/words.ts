import type { GraphWords } from './types';

// The words of the graph canvas that are the part's own: its tools, its list's headings, and the plain sentences a screen reader hears. The words of the data (names, kinds, states with their times, the word on a line) are
// the caller's and never pass through here. Sentence case, plain words, no storage terms.

// An English noun is plural unless there is exactly one.
const plural = (count: number, one: string, many: string): string => (count === 1 ? one : many);

export const DEFAULT_WORDS: GraphWords = {
  tools: 'Zoom and fit',
  zoomIn: 'Zoom in',
  zoomOut: 'Zoom out',
  fit: 'Fit to window',
  centre: 'centre',
  selected: 'Selected',
  more: (count) => `${String(count)} more ${plural(count, 'connection', 'connections')}`,
  ring: (step) => `${String(step)} ${plural(step, 'step', 'steps')}`,
  connection: (label, direction, other) => {
    if (label === undefined || label.trim() === '') {
      return direction === 'out' ? `Connected to ${other}` : `${other} connected`;
    }

    return direction === 'out' ? `${label.charAt(0).toUpperCase()}${label.slice(1)} ${other}` : `${other} ${label}`;
  },
  noLive: (kind) => `No current ${kind} to open`,
  open: 'Open',
  listResource: 'Resource',
  listKind: 'Kind',
  listState: 'State',
  listConnections: 'Connections',
  noConnections: 'None',
  listSummary: (nodes, edges) => `${String(nodes)} ${plural(nodes, 'resource', 'resources')} and ${String(edges)} ${plural(edges, 'connection', 'connections')}`,
  state: {
    present: 'Exists',
    removed: 'Removed',
    'last-seen': 'Last seen',
    unknown: 'Not observed',
    unavailable: 'Not shown yet',
    group: 'Left out',
  },
  mark: { added: 'Added', removed: 'Removed', changed: 'Changed' },
  retry: 'Try again',
  loading: 'Reading the graph',
  viewLabel: 'View',
  viewGraph: 'Graph',
  viewList: 'List',
};

/** The words in force: the defaults with the caller's changes over them. A word the caller left `undefined` is the default's. */
export function wordsOf(overrides: Partial<GraphWords> | undefined): GraphWords {
  if (overrides === undefined) {
    return DEFAULT_WORDS;
  }

  const merged: Record<string, unknown> = { ...DEFAULT_WORDS };
  for (const [key, value] of Object.entries(overrides)) {
    if (value !== undefined) {
      merged[key] = value;
    }
  }

  return merged as GraphWords;
}

/** A word in the middle of a sentence: "Removed Dec 4" becomes "removed Dec 4", and "DNS" stays "DNS". */
export function lowerFirst(text: string): string {
  const first = text.charAt(0);
  const second = text.charAt(1);
  return first !== '' && first === first.toUpperCase() && first !== first.toLowerCase() && (second === '' || second === second.toLowerCase()) ? first.toLowerCase() + text.slice(1) : text;
}
