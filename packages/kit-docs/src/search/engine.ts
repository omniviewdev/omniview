/**
 * The search engine, as plain functions: how a record is tokenized, how a query is read, and how the hits of the two index
 * shards become groups. The build (`scripts/searchIndex.ts`) writes the shards with these options, the dialog and the golden
 * tests read them with the same ones: MiniSearch does not store its tokenizer, so both sides must pass the same.
 * Nothing here touches React or the DOM.
 */
import MiniSearch, {
  type AsPlainObject,
  type Options,
  type SearchOptions,
  type SearchResult,
} from 'minisearch';

export type SearchKind =
  | 'component'
  | 'example'
  | 'prop'
  | 'export'
  | 'token'
  | 'icon'
  | 'theme'
  | 'guide'
  | 'usage';

export const KINDS: readonly SearchKind[] = [
  'component',
  'example',
  'prop',
  'export',
  'token',
  'icon',
  'theme',
  'guide',
  'usage',
];

export type ShardName = 'core' | 'api';

/** Which records each shard holds: `core` is what the dialog needs to open, `api` loads on the first keystroke. */
export const SHARD_KINDS = {
  core: ['component', 'example', 'token', 'icon', 'theme', 'guide'],
  api: ['prop', 'export', 'usage'],
} as const satisfies Record<ShardName, readonly SearchKind[]>;

/** What a shard stores of a record. The keys are short: the shards are budgeted in bytes. */
export type Stored = {
  /** Kind of record. */
  readonly k: SearchKind;
  /** Its name, as the row shows it. */
  readonly n: string;
  /** The part it belongs to, by public name; for a guide, the page it belongs to. */
  readonly p?: string;
  /** The words after the name: what an export belongs to, a theme's scheme. */
  readonly s?: string;
  /** One line of detail: a caption, a type, the start of a guide's section. */
  readonly d?: string;
  /** What else the target needs: a component's import when it is not the part's name, an export's kind, a theme's id, a guide's address. */
  readonly a?: string;
  /** How many parts use a token. */
  readonly u?: number;
  /** A component or an export of a subpath: the subpath it is imported from. */
  readonly f?: string;
};

/** A record as the build writes it: what is stored, plus the words that are indexed and not kept. */
export type SearchDoc = Stored & {
  readonly id: number;
  /** Other exact names for the record: a part's barrel exports, an example's export name, a theme's id. */
  readonly alias?: string;
  /** Words people use for it (`content/search.ts`, `content/icon-tags.ts`), expanded at index time so that a query stays plain. */
  readonly keywords?: string;
  /** Everything else worth matching. */
  readonly text?: string;
};

export type Hit = Stored & { readonly id: number; readonly score: number; readonly exact: boolean };

// MiniSearch would index `to` and `the`: a query of English words should not need them in the record.
const STOP = /^(?:a|an|and|as|at|by|for|in|is|it|of|on|or|the|to|with)$/;

/** `DataTable` as `Data Table`, `onRowActivate` as `on Row Activate`. */
const splitHumps = (text: string) =>
  text.replace(/([a-z\d])([A-Z])/g, '$1 $2').replace(/([A-Z]+)([A-Z][a-z])/g, '$1 $2');

/** Words, with `-` and `_` kept inside them: `--ov-accent`, `arrow-down` and `use_theme` are one token to `processTerm`, which splits them. */
export const tokenize = (text: string) => text.split(/[^\p{L}\p{N}_-]+/u).filter(Boolean);

/**
 * A token becomes its words: `arrow-down` is `arrow` and `down`, `--ov-selection-active` is `selection` and `active` (the `--ov-` prefix is on every
 * token and tells nothing). A name written in camel case, as a component's is, also keeps itself whole when it is indexed, so that `datatable`
 * finds `DataTable`; a query is always its words, so a typed `DataTable` is `data` and `table`.
 */
export function processTerm(term: string, field?: string): string[] | null {
  const words = splitHumps(term.replace(/^--ov-/i, '').replace(/^[-_]+|[-_]+$/g, ''))
    .split(/[-_\s]+/)
    .map((word) => word.toLowerCase())
    .filter(Boolean);
  const terms = new Set<string>();
  if (field !== undefined && words.length > 1 && !/[-_]/.test(term)) terms.add(words.join(''));
  for (const word of words)
    if (!STOP.test(word) && (word.length > 1 || /\d/.test(word))) terms.add(word);
  return terms.size > 0 ? [...terms] : null;
}

const KIND_BOOST: Readonly<Record<SearchKind, number>> = {
  component: 3,
  example: 1.5,
  prop: 1.2,
  export: 1.2,
  token: 1,
  icon: 1,
  theme: 1,
  guide: 1,
  usage: 0.6,
};

const defaultSearch = {
  // A name counts four times a word in a summary; the names a part is also known by count three, the synonyms two.
  boost: { name: 4, alias: 3, keywords: 2, text: 1 },
  prefix: true,
  combineWith: 'AND',
  boostDocument: (_id: number, _term: string, stored?: Record<string, unknown>) =>
    KIND_BOOST[stored?.k as SearchKind] ?? 1,
} satisfies SearchOptions;

const INDEXED = ['name', 'alias', 'keywords', 'text'];

export const indexOptions: Options<SearchDoc> = {
  idField: 'id',
  fields: INDEXED,
  storeFields: ['k', 'n', 'p', 's', 'd', 'a', 'u', 'f'],
  // The name is the stored `n`, kept once to keep the shards small. A usage tip is its own text, so it has no name to count twice.
  // Only a component keeps the whole of its camel-case name; the words of every other record are cut apart here, so that none of them adds a term of its own.
  extractField: (doc, field): unknown => {
    if (!INDEXED.includes(field)) return (doc as Record<string, unknown>)[field];
    const value: unknown =
      field === 'name'
        ? doc.k === 'usage'
          ? undefined
          : doc.n
        : (doc as Record<string, unknown>)[field];
    return typeof value === 'string' && !(doc.k === 'component' && field === 'name')
      ? splitHumps(value)
      : value;
  },
  tokenize,
  processTerm,
  searchOptions: defaultSearch,
};

export type GroupId =
  | 'components'
  | 'examples'
  | 'api'
  | 'tokens'
  | 'icons'
  | 'themes'
  | 'guides'
  | 'usage';

/** The groups of the dialog, in their fixed order. */
export const GROUPS: readonly {
  readonly id: GroupId;
  readonly label: string;
  readonly kinds: readonly SearchKind[];
}[] = [
  { id: 'components', label: 'Components', kinds: ['component'] },
  { id: 'examples', label: 'Examples', kinds: ['example'] },
  { id: 'api', label: 'Props & API', kinds: ['prop', 'export'] },
  { id: 'tokens', label: 'Tokens', kinds: ['token'] },
  { id: 'icons', label: 'Icons', kinds: ['icon'] },
  { id: 'themes', label: 'Themes', kinds: ['theme'] },
  { id: 'guides', label: 'Guides', kinds: ['guide'] },
  { id: 'usage', label: 'Usage', kinds: ['usage'] },
];

export type ScopeId =
  | 'all'
  | 'components'
  | 'examples'
  | 'api'
  | 'tokens'
  | 'icons'
  | 'themes'
  | 'guides';

/** The scope chips. Guides cover the tips of a part's usage too. */
export const SCOPES: readonly {
  readonly id: ScopeId;
  readonly label: string;
  readonly kinds: readonly SearchKind[];
}[] = [
  { id: 'all', label: 'All', kinds: GROUPS.flatMap(({ kinds }) => kinds) },
  { id: 'components', label: 'Components', kinds: ['component'] },
  { id: 'examples', label: 'Examples', kinds: ['example'] },
  { id: 'api', label: 'Props & API', kinds: ['prop', 'export'] },
  { id: 'tokens', label: 'Tokens', kinds: ['token'] },
  { id: 'icons', label: 'Icons', kinds: ['icon'] },
  { id: 'themes', label: 'Themes', kinds: ['theme'] },
  { id: 'guides', label: 'Guides', kinds: ['guide', 'usage'] },
];

const PREFIXES: Readonly<Record<string, { kinds: readonly SearchKind[]; scope: ScopeId }>> = {
  p: { kinds: ['prop'], scope: 'api' },
  api: { kinds: ['export'], scope: 'api' },
  t: { kinds: ['token'], scope: 'tokens' },
  i: { kinds: ['icon'], scope: 'icons' },
  e: { kinds: ['example'], scope: 'examples' },
};

export type ParsedQuery = {
  /** What is searched for, without a scope prefix. */
  text: string;
  /** The scope a prefix (`p:`, `t:`, `i:`, `e:`, `api:`) asked for. It beats the chip. */
  prefix?: { kinds: readonly SearchKind[]; scope: ScopeId };
  /** `token`: `--ov-…`; `identifier`: a camelCase name (`useTheme`, `onRowActivate`); else `plain`. */
  shape: 'token' | 'identifier' | 'plain';
};

export function parseQuery(raw: string): ParsedQuery {
  const match = /^\s*(p|t|i|e|api):\s*/i.exec(raw);
  const prefix = match ? PREFIXES[match[1].toLowerCase()] : undefined;
  const text = (match ? raw.slice(match[0].length) : raw).trim();
  const shape = text.startsWith('--')
    ? 'token'
    : /^[a-z]+[A-Z]\w*$/.test(text)
      ? 'identifier'
      : 'plain';
  return { text, ...(prefix ? { prefix } : {}), shape };
}

/** The order of the groups for a query: the same, unless the query says what it is. */
export function groupOrder(shape: ParsedQuery['shape']): readonly GroupId[] {
  const first: GroupId | undefined =
    shape === 'token' ? 'tokens' : shape === 'identifier' ? 'api' : undefined;
  const ids = GROUPS.map(({ id }) => id);
  return first ? [first, ...ids.filter((id) => id !== first)] : ids;
}

export type Shards = Partial<Record<ShardName, MiniSearch<SearchDoc>>>;

// A shard is MiniSearch's own serialization laid out for the wire: ids are the positions of the documents, so there is no id table;
// a document's stored fields are one row; and the postings of a term are runs of ids, as differences, with the frequencies only when
// one is not 1. `loadShard` puts back what `MiniSearch.loadJS` wants.
type Row = [
  kind: number,
  name: string,
  part?: string,
  detail?: string,
  subtitle?: string,
  anchor?: string,
  used?: number,
];
type Run = [field: number, ids: number[], frequencies?: number[]];
type Wire = { v: number[]; l: number[][]; s: Row[]; t: [term: string, ...runs: Run[]][] };

export function encodeShard(index: MiniSearch<SearchDoc>): string {
  const plain = index.toJSON();
  const count = plain.documentCount;
  const wire: Wire = { v: plain.averageFieldLength, l: [], s: [], t: [] };
  for (let id = 0; id < count; id++) {
    if (plain.documentIds[id] !== id)
      throw new Error(
        `Shard ids must be the positions of the documents; document ${id} has id ${String(plain.documentIds[id])}`,
      );
    wire.l.push(plain.fieldLength[id]);
    const stored = plain.storedFields[id] as Stored;
    const row: Row = [
      KINDS.indexOf(stored.k),
      stored.n,
      stored.p ?? '',
      stored.d ?? '',
      stored.s ?? '',
      stored.a ?? '',
      stored.u ?? 0,
    ];
    while (row.length > 2 && (row.at(-1) === '' || row.at(-1) === 0)) row.pop();
    wire.s.push(row);
  }
  for (const [term, fields] of plain.index) {
    wire.t.push([
      term,
      ...Object.entries(fields).map(([field, postings]): Run => {
        const ids = Object.keys(postings)
          .map(Number)
          .sort((a, b) => a - b);
        const frequencies = ids.map((id) => postings[id]);
        const deltas = ids.map((id, at) => id - (ids[at - 1] ?? 0));
        return frequencies.every((frequency) => frequency === 1)
          ? [Number(field), deltas]
          : [Number(field), deltas, frequencies];
      }),
    ]);
  }
  return JSON.stringify(wire);
}

export function loadShard(json: string): MiniSearch<SearchDoc> {
  const wire: Wire = JSON.parse(json);
  const count = wire.s.length;
  const plain: AsPlainObject = {
    documentCount: count,
    nextId: count,
    documentIds: Object.fromEntries(wire.s.map((_, id) => [id, id])),
    fieldIds: Object.fromEntries(indexOptions.fields.map((field, id) => [field, id])),
    fieldLength: Object.fromEntries(wire.l.map((lengths, id) => [id, lengths])),
    averageFieldLength: wire.v,
    storedFields: Object.fromEntries(
      wire.s.map(([kind, n, p, d, s, a, u], id) => [
        id,
        {
          k: KINDS[kind],
          n,
          ...(p ? { p } : {}),
          ...(s ? { s } : {}),
          ...(d ? { d } : {}),
          ...(a ? { a } : {}),
          ...(u ? { u } : {}),
        },
      ]),
    ),
    dirtCount: 0,
    index: wire.t.map(([term, ...runs]) => [
      term,
      Object.fromEntries(
        runs.map(([field, deltas, frequencies]) => {
          let id = 0;
          return [
            field,
            Object.fromEntries(deltas.map((delta, at) => [(id += delta), frequencies?.[at] ?? 1])),
          ];
        }),
      ),
    ]),
    serializationVersion: 2,
  };
  return MiniSearch.loadJS<SearchDoc>(plain, indexOptions);
}

const normalize = (text: string) => text.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, '');

// What a name can only mean one thing of, in order of what a person most likely wants. A prop or an example of the same name sits in many parts.
const PINNABLE: readonly SearchKind[] = ['component', 'export', 'token', 'icon', 'theme'];

export type Outcome = {
  parsed: ParsedQuery;
  /** The record whose name is the query, when there is one. */
  top?: Hit;
  /** Non-empty groups in display order. `hits` leave out the top hit; `count` does not. */
  groups: { id: GroupId; label: string; hits: Hit[]; count: number }[];
  /** Every record found, the top hit included. */
  total: number;
  /** A shard the scope needs is not loaded yet. */
  pending: boolean;
};

// Hits of one score stay in the order the build wrote them: a scope with nothing typed lists in that order.
const compareHits = (a: Hit, b: Hit) => Number(b.exact) - Number(a.exact) || b.score - a.score;

/**
 * The records of the loaded shards that `kinds` allows and `text` matches. A name, a token or a camelCase identifier is looked for
 * in names only: its words are in a hundred summaries. A typo is forgiven (one edit in a word of five letters or more) only when
 * nothing else matches, so that the near misses never outrank what was typed.
 */
function collect(
  shards: Shards,
  parsed: ParsedQuery,
  kinds: ReadonlySet<SearchKind>,
  fuzzy: boolean,
) {
  const found: Hit[] = [];
  let pending = false;
  const key = normalize(parsed.text);
  for (const name of Object.keys(SHARD_KINDS) as ShardName[]) {
    if (!SHARD_KINDS[name].some((kind) => kinds.has(kind))) continue;
    const index = shards[name];
    if (!index) {
      pending = true;
      continue;
    }
    const filter = (result: SearchResult) => kinds.has(result.k);
    // With nothing typed a scope lists everything it has, in the order the build wrote it.
    const results = parsed.text
      ? index.search(parsed.text, {
          filter,
          ...(parsed.shape === 'plain' ? {} : { fields: ['name', 'alias'] }),
          ...(fuzzy ? { fuzzy: (term: string) => (term.length >= 5 ? 1 : false) } : {}),
        })
      : index.search(MiniSearch.wildcard, { filter, boostDocument: undefined });
    for (const result of results) {
      const stored = result as unknown as Stored & { id: number; score: number };
      found.push({ ...stored, exact: key !== '' && normalize(stored.n) === key });
    }
  }
  return { found, pending };
}

/** `scope` is the chip; a prefix in the query overrides it. */
export function search(shards: Shards, query: string, scope: ScopeId = 'all'): Outcome {
  const parsed = parseQuery(query);
  const kinds = new Set(parsed.prefix?.kinds ?? SCOPES.find(({ id }) => id === scope)!.kinds);
  let { found, pending } = collect(shards, parsed, kinds, false);
  if (found.length === 0 && parsed.text) found = collect(shards, parsed, kinds, true).found;
  found.sort(compareHits);

  const exact = found.filter((hit) => hit.exact);
  const pinned = exact
    .filter((hit) => PINNABLE.includes(hit.k))
    .sort((a, b) => PINNABLE.indexOf(a.k) - PINNABLE.indexOf(b.k) || compareHits(a, b));
  // An identifier names one thing, so a prop of that name (`onRowActivate`) is the hit if only one part has it.
  const top =
    pinned[0] ?? (parsed.shape === 'identifier' && exact.length === 1 ? exact[0] : undefined);
  const groups = groupOrder(parsed.shape).flatMap((id) => {
    const group = GROUPS.find((candidate) => candidate.id === id)!;
    const members = found.filter((hit) => group.kinds.includes(hit.k));
    return members.length
      ? [
          {
            id,
            label: group.label,
            hits: members.filter((hit) => hit !== top),
            count: members.length,
          },
        ]
      : [];
  });
  return { parsed, ...(top && parsed.text ? { top } : {}), groups, total: found.length, pending };
}

/** Names close to what was typed, for a query that found nothing. */
export function suggest(shards: Shards, query: string, limit = 3): string[] {
  const { text } = parseQuery(query);
  if (!text) return [];
  const names = new Map<string, number>();
  for (const index of Object.values(shards)) {
    if (!index) continue;
    const filter = (result: SearchResult) => PINNABLE.includes(result.k);
    for (const result of index.search(text, {
      fields: ['name'],
      combineWith: 'OR',
      prefix: true,
      fuzzy: 0.3,
      maxFuzzy: 3,
      filter,
    })) {
      const name = (result as unknown as Stored).n;
      names.set(name, Math.max(names.get(name) ?? 0, result.score));
    }
  }
  return [...names]
    .sort((a, b) => b[1] - a[1])
    .slice(0, limit)
    .map(([name]) => name);
}

/** The words of a query as they appear in a name or a caption, longest first, for marking what matched. */
export function matchTerms(text: string): string[] {
  const terms = new Set<string>();
  for (const word of tokenize(text)) {
    terms.add(word.toLowerCase());
    for (const term of processTerm(word) ?? []) terms.add(term);
  }
  return [...terms].filter((term) => term.length > 1).sort((a, b) => b.length - a.length);
}

export type Segment = { readonly text: string; readonly hit: boolean };

/** `text` cut at the places where one of `terms` (from `matchTerms`) starts or stops. */
export function highlight(text: string, terms: readonly string[]): Segment[] {
  const lower = text.toLowerCase();
  const marked = new Array<boolean>(text.length).fill(false);
  for (const term of terms) {
    for (let at = lower.indexOf(term); at >= 0; at = lower.indexOf(term, at + term.length))
      marked.fill(true, at, at + term.length);
  }
  const segments: { text: string; hit: boolean }[] = [];
  for (let index = 0; index < text.length; index++) {
    const last = segments.at(-1);
    if (last?.hit === marked[index]) last.text += text[index];
    else segments.push({ text: text[index], hit: marked[index] });
  }
  return segments;
}
