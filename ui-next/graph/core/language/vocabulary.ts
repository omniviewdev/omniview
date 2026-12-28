// What the history's statement language is made of, as plain data: its functions, its procedures, the properties of a node and of a relationship, the facets of the catalog. It is read from the language's own documentation, and it is what the highlighting
// and the completion are made from. A name here is the language's word and is never translated; the page's words are `words.ts`.

/** A function or a procedure: its name, the arguments it takes as they are written after it, and the text that takes its place when it is completed, as a template (the caret goes where `$0` is) when it is not `name($0)`. */
export type Callable = {
  readonly name: string;
  readonly arguments: string;
  readonly snippet?: string;
};

/** The functions of a statement. `count` stands alone in a `RETURN`, or beside `type(r)`; the others return a value for a row. */
export const FUNCTIONS: readonly Callable[] = [
  { name: 'type', arguments: '(r)' },
  { name: 'elementId', arguments: '(n)' },
  { name: 'id', arguments: '(n)' },
  { name: 'labels', arguments: '(n)' },
  { name: 'length', arguments: '(p)' },
  { name: 'nodes', arguments: '(p)' },
  { name: 'relationships', arguments: '(p)' },
  { name: 'count', arguments: '(n)' },
  { name: 'now', arguments: '()', snippet: 'now()' },
  { name: 'duration', arguments: "('PT1H')", snippet: "duration('${1:PT1H}')" },
  { name: 'shortestPath', arguments: '(path)' },
];

/** The prefix of every procedure a `CALL` names. */
export const PREFIX = 'graph';

/** The procedures, with what they take: a node, roots, the options of a walk, the ends of a window of time. */
export const PROCEDURES: readonly Callable[] = [
  { name: 'history', arguments: '(node, from, to)' },
  { name: 'changes', arguments: '(roots, options, from, to)' },
  { name: 'diff', arguments: '(roots, options, a, b)' },
  { name: 'neighbours', arguments: '(roots, options)' },
  { name: 'traverse', arguments: '(roots, options)' },
  { name: 'coverage', arguments: '(populations, from, to)' },
  { name: 'catalog', arguments: '(options)' },
  { name: 'find', arguments: '(options)' },
];

/** What `graph.catalog` lists, by its `facet` option. */
export const FACETS: readonly string[] = ['populations', 'edgeTypes', 'labelKeys'];

/** The properties of a node a condition of a pattern may test and a row may return. `labels.<key>` and `attrs.<path>` go on with a key and a path. */
export const TESTABLE: readonly string[] = ['kind', 'scope', 'name', 'labels', 'attrs'];

/** The properties of a node a row may return and a condition of a pattern may not test (`keys` can only be tested with `IN`: `'ip:10.4.7.21' IN n.keys`). */
export const RETURN_ONLY: readonly string[] = [
  'keys',
  'valid_from',
  'valid_to',
  'end_reason',
  'incarnation',
  'event_time',
  'end_event_time',
  'source_revision',
  'stub',
];

/** The properties of a relationship a row may return. None of them can be tested or ordered by. */
export const EDGE_PROPERTIES: readonly string[] = ['label', 'origin', 'valid_from', 'valid_to'];

/** What the columns that a procedure yields are, when they are the one or the other of the two things a statement can read a property of. */
export const COLUMNS: Readonly<Record<string, 'node' | 'rel'>> = {
  node: 'node',
  root: 'node',
  via: 'node',
  version: 'node',
  before: 'node',
  after: 'node',
  edge: 'rel',
};

/** The functions by the name a statement writes them with, in any case: the language reads a word as a keyword or a function without regard to case. */
export const FUNCTION_NAMES: ReadonlySet<string> = new Set(
  FUNCTIONS.map((one) => one.name.toLowerCase()),
);
