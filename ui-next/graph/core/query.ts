import type { GraphCatalogResult, GraphCatalogEntry } from '@omniviewdev/runtime/models';
import {
  BANNER,
  CATALOGUE,
  causeName,
  FAILURE,
  limitsName,
  relationshipTitle,
  relationshipWord,
  STATEMENT,
} from '../words';
import type { Carrier } from './carriers';
import { rawOffset } from './diagnostic';
import { pairsOf, type Join, type Pair } from './joins';
import type { GraphSnapshot } from './model';
import { kindHintsOf, quoted, tokensOf, withToken } from './names';
import type { Problem } from './problem';
import { STATEMENT_PAGE } from './statement';
import type { QueryState } from './types';
import { compareText } from '../../shell/core/values';

// The examples and the lists of what is recorded, the notes about an answer (cut, partial, a kind named by its label), what the toolbar says of a statement edited since it ran and the facts of a failure.
// The marks that need to read clauses of the statement belong to the editor (`language/display.ts`).

// ---- What is recorded, and examples to start from ----

/** A statement the person can start from: its name, and the text of it. */
export type Example = { readonly id: string; readonly title: string; readonly text: string };

const mostOf = (entries: readonly GraphCatalogEntry[]): GraphCatalogEntry | undefined =>
  entries.reduce<GraphCatalogEntry | undefined>(
    (best, entry) =>
      best === undefined ||
      entry.count > best.count ||
      (entry.count === best.count && entry.name < best.name)
        ? entry
        : best,
    undefined,
  );

/** The most numerous of the pairs of kinds that a relationship joins, the first by name when they are as numerous. */
const mostJoin = (pairs: readonly Pair[]): Pair | undefined =>
  pairs.reduce<Pair | undefined>(
    (best, pair) =>
      best === undefined ||
      pair.count > best.count ||
      (pair.count === best.count &&
        `${pair.type}/${pair.from}/${pair.to}` < `${best.type}/${best.from}/${best.to}`)
        ? pair
        : best,
    undefined,
  );

/**
 * Where the examples that follow relationships start: the join with the most relationships of the most numerous relationship (any join when the history names none of it), from the end that holds the fewer resources, so that the statement
 * reads all of them: the history reads a statement from at most a hundred resources of the kind it starts from, and a kind that is numerous and mostly unjoined (the configuration maps of a cluster) would read nothing. Nothing when the history
 * has told of no join: the examples are then only the ones that need none.
 */
function startOf(
  catalog: GraphCatalogResult,
  joins: readonly Pair[],
): { readonly type: string; readonly start: string; readonly other: string } | undefined {
  const named = mostOf(catalog.relationships)?.name;
  const ofIt = joins.filter((join) => join.type === named);
  const join = mostJoin(ofIt.length > 0 ? ofIt : joins);
  if (join === undefined) {
    return undefined;
  }

  const size = (kind: string): number =>
    catalog.types.find((entry) => entry.name === kind)?.count ?? Number.POSITIVE_INFINITY;
  return size(join.to) < size(join.from)
    ? { type: join.type, start: join.to, other: join.from }
    : { type: join.type, start: join.from, other: join.to };
}

/**
 * Where the example of a label starts: a kind that carries a label key, so that the statement reads resources that carry it. A statement that filters by a label key reads resources and filters them after, and the history reads only the first of a
 * numerous kind: a statement that starts from no kind may read none that carries the key, which is what the example did on a large history. So it starts from the kind whose resources most carry the key (the largest part of the kind, then the most of
 * them, then the first by name; a kind the list of kinds does not hold has no known size and is the least a part), of the most numerous key that some kind is known to carry: the next when the history names no kind of the first, since a list that was
 * cut may leave one out. Nothing when the history has told of no kind that carries a key it lists, for the example would read nothing, or might.
 */
function carrierOf(
  catalog: GraphCatalogResult,
  carriers: readonly Carrier[],
): { readonly kind: string; readonly key: string } | undefined {
  const sizes = new Map(catalog.types.map((entry) => [entry.name, entry.count]));
  const part = (carrier: Carrier): number => {
    const size = sizes.get(carrier.kind) ?? 0;
    return size === 0 ? 0 : carrier.count / size;
  };

  const better = (carrier: Carrier, held: Carrier): boolean => {
    const [mine, theirs] = [part(carrier), part(held)];
    return (
      mine > theirs ||
      (mine === theirs &&
        (carrier.count > held.count || (carrier.count === held.count && carrier.kind < held.kind)))
    );
  };

  const keys = [...catalog.labelKeys].sort(
    (a, b) => b.count - a.count || compareText(a.name, b.name),
  );
  for (const { name } of keys) {
    const best = carriers
      .filter((carrier) => carrier.key === name && carrier.count > 0)
      .reduce<Carrier | undefined>(
        (held, carrier) => (held === undefined || better(carrier, held) ? carrier : held),
        undefined,
      );
    if (best !== undefined) {
      return { kind: best.kind, key: name };
    }
  }

  return undefined;
}

/**
 * Statements to start from, made from what the history holds so that each of them reads something that is there: some resources of any kind, the most numerous kind, a kind that is joined and what it is joined to, the most numerous
 * relationship between two kinds, and the most numerous label key from a kind that carries it. A statement that filters by the name of a relationship is fine; none filters or orders by a relationship's label, which the history refuses. None of them
 * has a `LIMIT` of its own, except the one that starts from no kind (which the history refuses without one): a `LIMIT` in an example would make the footer of its answer read as a cut that the page made, and the page size is the bound of the others.
 */
export function examplesOf(
  catalog: GraphCatalogResult,
  joins: readonly Join[],
  carriers: readonly Carrier[],
  kindName: (type: string) => string,
): readonly Example[] {
  const examples: Example[] = [
    { id: 'some', ...CATALOGUE.example.some, text: 'MATCH (n) RETURN n LIMIT 25' },
  ];
  const kind = mostOf(catalog.types);
  if (kind !== undefined) {
    examples.push({
      id: 'list',
      ...CATALOGUE.example.list(kindName(kind.name)),
      text: `MATCH (n:${quoted(kind.name)}) RETURN n.name AS name, n.scope AS scope`,
    });
  }

  const joined = startOf(catalog, pairsOf(joins));
  if (joined !== undefined) {
    examples.push(
      {
        id: 'joined',
        ...CATALOGUE.example.joined(kindName(joined.start)),
        text: `MATCH (a:${quoted(joined.start)})-[r]-(b) RETURN a.name AS resource, type(r) AS relationship, b.kind AS kind, b.name AS other`,
      },
      {
        id: 'relationship',
        ...CATALOGUE.example.relationship(relationshipWord(joined.type)),
        text: `MATCH (a:${quoted(joined.start)})-[r:${quoted(joined.type)}]-(b:${quoted(joined.other)}) RETURN r`,
      },
    );
  }

  const carried = carrierOf(catalog, carriers);
  if (carried !== undefined) {
    examples.push({
      id: 'label',
      ...CATALOGUE.example.label(kindName(carried.kind), carried.key),
      text: `MATCH (n:${quoted(carried.kind)}) WHERE n.labels.${quoted(carried.key)} IS NOT NULL RETURN n.name AS name, n.scope AS scope, n.labels.${quoted(carried.key)} AS value`,
    });
  }

  return examples;
}

/** One name the history holds, with how many of it, as a row of the pane: the name as the page says it, and the token the statement names it by when that is another. */
export type CatalogueRow = {
  readonly id: string;
  readonly title: string;
  readonly detail: string | undefined;
  readonly count: number;
};

export type Catalogue = {
  readonly kinds: readonly CatalogueRow[];
  readonly relationships: readonly CatalogueRow[];
  readonly labelKeys: readonly CatalogueRow[];
  readonly examples: readonly Example[];
  /** What the lists leave out or may get wrong, as marks: a list that was cut, a population that was not observed, and the relationships that are not recorded. `title` is the name of the mark, `message` its sentence, `count` the number it holds. */
  readonly notes: ReadonlyArray<{
    readonly id: 'cut' | 'partial' | 'unrecorded';
    readonly tone: 'info' | 'warning';
    readonly title: string;
    readonly message: string;
    readonly count?: number;
  }>;
};

const byTitle = (a: CatalogueRow, b: CatalogueRow): number =>
  a.title.localeCompare(b.title) || a.id.localeCompare(b.id);

const rowOf = (entry: GraphCatalogEntry, title: string): CatalogueRow => ({
  id: entry.name,
  title,
  detail: title.toLowerCase() === entry.name.toLowerCase() ? undefined : entry.name,
  count: entry.count,
});

/** The pane beside the statement: what the history holds now, in lists a person looks a name up in. */
export function catalogueOf(
  catalog: GraphCatalogResult,
  joins: readonly Join[],
  carriers: readonly Carrier[],
  state: GraphSnapshot,
): Catalogue {
  const notes: Array<Catalogue['notes'][number]> = [];
  if (catalog.truncation.truncated) {
    const shown = Math.max(
      catalog.types.length,
      catalog.relationships.length,
      catalog.labelKeys.length,
    );
    notes.push({
      id: 'cut',
      tone: 'warning',
      title: CATALOGUE.marks.cut,
      message: CATALOGUE.cut(shown),
      count: shown,
    });
  }

  if (catalog.coverage.partial) {
    notes.push({
      id: 'partial',
      tone: 'warning',
      title: CATALOGUE.marks.partial,
      message: CATALOGUE.partial,
    });
  }

  const unrecorded =
    state.access.kind === 'ready' ? (state.access.recording.unrecordedRelationships ?? []) : [];
  if (unrecorded.length > 0) {
    notes.push({
      id: 'unrecorded',
      tone: 'info',
      title: CATALOGUE.marks.notRecorded,
      message: CATALOGUE.notRecorded(unrecorded.map(relationshipWord)),
      count: unrecorded.length,
    });
  }

  return {
    kinds: catalog.types.map((entry) => rowOf(entry, state.kindName(entry.name))).sort(byTitle),
    relationships: catalog.relationships
      .map((entry) => rowOf(entry, relationshipTitle(entry.name)))
      .sort(byTitle),
    labelKeys: catalog.labelKeys.map((entry) => rowOf(entry, entry.name)).sort(byTitle),
    examples: examplesOf(catalog, joins, carriers, state.kindName),
    notes,
  };
}

// ---- The title of a statement tab ----

/** How much of a statement is read to find its first word, and the most characters of the title: a statement of kilobytes is a title of one line. */
const TITLE_SCAN = 512;
const TITLE_CHARS = 28;

/** The first words of a statement, for the name of its tab: from its first word (comments and space before it do not count), on one line, cut with an ellipsis. Empty when the text holds no statement. It is the person's text: it is drawn as text and nothing else. */
export function titleOf(text: string): string {
  const [first] = tokensOf(text.slice(0, TITLE_SCAN));
  if (first === undefined) {
    return '';
  }

  const line = text.slice(first.start, TITLE_SCAN).replaceAll(/\s+/gu, ' ').trim();
  const letters = Array.from(line);
  return letters.length > TITLE_CHARS
    ? `${letters
        .slice(0, TITLE_CHARS - 1)
        .join('')
        .trimEnd()}…`
    : line;
}

// ---- What the page says of an answer ----

/**
 * What the page notes about the answer, as a mark over it: a note has a tone, a `title` that is the name of its mark and a `message` that is its sentence (the tip), and none is a word of the implementation. `offers` are what it offers to do about it: each is a statement to put in the editor in place of the one that is there,
 * and none runs by itself.
 */
export type StatementNote = {
  readonly id: 'cut' | 'partial' | `kind:${string}`;
  readonly tone: 'info' | 'warning';
  readonly title: string;
  readonly message: string;
  readonly offers?: ReadonlyArray<{ readonly label: string; readonly text: string }>;
};

const unique = (items: readonly string[]): string[] => [...new Set(items)];

/** How many kinds a note about what was not observed, or about the kinds that share a name, names before it says "and others". */
const MOST_KINDS = 5;

/** The most commands a note holds: a notice holds at most two. */
const MOST_OFFERS = 2;

/**
 * The notes about a name of a kind that the statement writes as the page says it, when nothing was read and the text is the one that ran: a statement names a kind by its token, and what the history names each by is said, with the statement as it
 * would read with that token in place of the name. None while what is recorded is not read, for the page then knows no kind to name.
 */
function kindNotesOf(state: GraphSnapshot): StatementNote[] {
  const { view, catalog, text, changed, sent } = state.query;
  if (
    view.kind !== 'ready' ||
    view.envelope.rows.length > 0 ||
    changed ||
    catalog.kind !== 'ready'
  ) {
    return [];
  }

  // What was run is the statement that was sent: the labels of the others in the text are not what read nothing, and are not rewritten.
  const from = sent?.within === undefined ? 0 : rawOffset(text, sent.within.start);
  const to =
    sent?.within === undefined
      ? text.length
      : rawOffset(text, sent.within.start + sent.text.length);
  const ran = text.slice(from, to);
  const kinds = catalog.catalog.types.map((entry) => ({
    token: entry.name,
    name: state.kindName(entry.name),
  }));
  return kindHintsOf(ran, kinds).map((hint): StatementNote => {
    const tokens = hint.kinds.map((kind) => quoted(kind.token));
    const listed = tokens.slice(0, MOST_KINDS);
    const note = {
      id: `kind:${hint.label}`,
      tone: 'info',
      title: STATEMENT.note.kindTitle,
      message: STATEMENT.note.kind(hint.label, listed, tokens.length > listed.length),
    } as const;
    return hint.kinds.length > MOST_OFFERS
      ? note
      : {
          ...note,
          offers: hint.kinds.map((kind) => ({
            label: STATEMENT.note.use(quoted(kind.token)),
            text: `${text.slice(0, from)}${withToken(ran, hint, kind.token)}${text.slice(to)}`,
          })),
        };
  });
}

/** What the page notes about the shown answer: the bound that cut it, what was not observed, and the kinds that a label of the statement names by another name. Nothing while no answer is shown. */
export function statementNotesOf(state: GraphSnapshot): readonly StatementNote[] {
  const { view, sent } = state.query;
  if (view.kind !== 'ready') {
    return [];
  }

  const { meta } = view.envelope;
  const notes: StatementNote[] = [...kindNotesOf(state)];
  if (meta.truncated.length > 0) {
    const answer = {
      rows: view.envelope.rows.length,
      limit: meta.maxRows ?? sent?.rows ?? STATEMENT_PAGE,
    };
    notes.push({
      id: 'cut',
      tone: 'warning',
      title: limitsName(unique(meta.truncated.map(causeName))),
      message: unique(meta.truncated.map((cause) => STATEMENT.cut(cause, answer))).join(' '),
    });
  }

  if (meta.partial || meta.unobservedTotal > 0 || meta.unobserved.length > 0) {
    const kinds = unique(meta.unobserved.map((population) => state.kindName(population.type)));
    const listed = kinds.slice(0, MOST_KINDS);
    const others = kinds.length > listed.length || meta.unobservedTotal > meta.unobserved.length;
    notes.push({
      id: 'partial',
      tone: 'warning',
      title: listed.length === 0 ? STATEMENT.note.partialTitle : BANNER.notObserved(listed, others),
      message:
        listed.length === 0
          ? STATEMENT.note.partialUnnamed
          : STATEMENT.note.partial(listed, others),
    });
  }

  return notes;
}

// ---- A statement that was edited since it ran ----

/** The text in the editor was edited since the answer that is shown was asked for: the answer is drawn dimmed, the toolbar says so with a pencil, and Run is the way on. Not while nothing is shown, for nothing is out of date then. */
export function isEdited(query: QueryState): boolean {
  return (
    query.changed &&
    query.view.kind !== 'idle' &&
    query.view.kind !== 'running' &&
    query.view.kind !== 'cancelled'
  );
}

/** Run is the main command of the toolbar while there is something new to run: text that was edited since it ran, and text that has not run yet. While a run is in flight it is the run that is the main command (Cancel is offered beside it). */
export function runIsPrimary(query: QueryState): boolean {
  return query.view.kind === 'running' || query.changed || (!query.ran && query.text.trim() !== '');
}

/** Whether an example that is chosen would take the place of text that has not run: it holds something, and it was edited since it ran or has never run. The page asks before it does; text that ran is in the result beside it, and is not asked about. */
export function replacesUnrun(query: QueryState): boolean {
  // A run of one statement, or of a selection, ran that part: the rest of the text has not run.
  const partOnly = query.sent?.within !== undefined && query.sent.within.text !== query.sent.text;
  return query.text.trim() !== '' && (!query.ran || query.changed || partOnly);
}

/** What the person who reports a failed statement needs: what failed, why in the host's words, which connection, which request. */
export function failureRowsOf(
  problem: Problem,
  connection: string,
  explain = false,
): ReadonlyArray<{ readonly label: string; readonly value: string; readonly code?: boolean }> {
  return [
    {
      label: FAILURE.what,
      value: explain ? STATEMENT.planFailed.whatValue : STATEMENT.failed.whatValue,
    },
    { label: FAILURE.why, value: problem.detail === '' ? problem.title : problem.detail },
    ...(connection === '' ? [] : [{ label: FAILURE.connection, value: connection }]),
    ...(problem.requestId === undefined
      ? []
      : [{ label: FAILURE.request, value: problem.requestId, code: true }]),
  ];
}
