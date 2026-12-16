import type { BadgeProps, StatusSummaryItem } from '@omniviewdev/kit';
import { instantOfWire } from '@omniviewdev/runtime/api';
import type { GraphCatalogResult, GraphCatalogEntry } from '@omniviewdev/runtime/models';
import { BANNER, CATALOGUE, causeName, FAILURE, limitsName, relationshipTitle, relationshipWord, STATEMENT } from '../words';
import type { Carrier } from './carriers';
import { pairsOf, type Join, type Pair } from './joins';
import { asOfOf, limitOf } from './language/clauses';
import type { GraphSnapshot } from './model';
import { kindHintsOf, quoted, withToken } from './names';
import type { Say } from './present';
import type { Problem } from './problem';
import { moreRowsOf, STATEMENT_PAGE, STATEMENT_SIZES, type More } from './statement';
import type { QueryState } from './types';

// What the Query view says, as data the views draw: the examples and the lists of what is recorded for the pane beside the statement, what the page notes about an answer (cut, partial, a kind named by its label) as marks with a name and a sentence, the footer under the result
// (the count, what the statement's own LIMIT held, what Load more can do, the time and how long it took), what the toolbar says of a statement that was edited since it ran, and the facts of a failure. All pure, like `present.ts`: every state of the view is a case here and is tested here.

// ---- What is recorded, and examples to start from ----

/** A statement the person can start from: its name, and the text of it. */
export type Example = { readonly id: string; readonly title: string; readonly text: string };

const mostOf = (entries: readonly GraphCatalogEntry[]): GraphCatalogEntry | undefined =>
  entries.reduce<GraphCatalogEntry | undefined>((best, entry) => (best === undefined || entry.count > best.count || (entry.count === best.count && entry.name < best.name) ? entry : best), undefined);

/** The most numerous of the pairs of kinds that a relationship joins, the first by name when they are as numerous. */
const mostJoin = (pairs: readonly Pair[]): Pair | undefined =>
  pairs.reduce<Pair | undefined>((best, pair) => (best === undefined || pair.count > best.count || (pair.count === best.count && `${pair.type}/${pair.from}/${pair.to}` < `${best.type}/${best.from}/${best.to}`) ? pair : best), undefined);

/**
 * Where the examples that follow relationships start: the join with the most relationships of the most numerous relationship (any join when the history names none of it), from the end that holds the fewer resources, so that the statement
 * reads all of them: the history reads a statement from at most a hundred resources of the kind it starts from, and a kind that is numerous and mostly unjoined (the configuration maps of a cluster) would read nothing. Nothing when the history
 * has told of no join: the examples are then only the ones that need none.
 */
function startOf(catalog: GraphCatalogResult, joins: readonly Pair[]): { readonly type: string; readonly start: string; readonly other: string } | undefined {
  const named = mostOf(catalog.relationships)?.name;
  const ofIt = joins.filter((join) => join.type === named);
  const join = mostJoin(ofIt.length > 0 ? ofIt : joins);
  if (join === undefined) {
    return undefined;
  }

  const size = (kind: string): number => catalog.types.find((entry) => entry.name === kind)?.count ?? Number.POSITIVE_INFINITY;
  return size(join.to) < size(join.from) ? { type: join.type, start: join.to, other: join.from } : { type: join.type, start: join.from, other: join.to };
}

/**
 * Where the example of a label starts: a kind that carries a label key, so that the statement reads resources that carry it. A statement that filters by a label key reads resources and filters them after, and the history reads only the first of a
 * numerous kind: a statement that starts from no kind may read none that carries the key, which is what the example did on a large history. So it starts from the kind whose resources most carry the key (the largest part of the kind, then the most of
 * them, then the first by name; a kind the list of kinds does not hold has no known size and is the least a part), of the most numerous key that some kind is known to carry: the next when the history names no kind of the first, since a list that was
 * cut may leave one out. Nothing when the history has told of no kind that carries a key it lists, for the example would read nothing, or might.
 */
function carrierOf(catalog: GraphCatalogResult, carriers: readonly Carrier[]): { readonly kind: string; readonly key: string } | undefined {
  const sizes = new Map(catalog.types.map((entry) => [entry.name, entry.count]));
  const part = (carrier: Carrier): number => {
    const size = sizes.get(carrier.kind) ?? 0;
    return size === 0 ? 0 : carrier.count / size;
  };

  const better = (carrier: Carrier, held: Carrier): boolean => {
    const [mine, theirs] = [part(carrier), part(held)];
    return mine > theirs || (mine === theirs && (carrier.count > held.count || (carrier.count === held.count && carrier.kind < held.kind)));
  };

  const keys = [...catalog.labelKeys].sort((a, b) => b.count - a.count || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  for (const { name } of keys) {
    const best = carriers.filter((carrier) => carrier.key === name && carrier.count > 0).reduce<Carrier | undefined>((held, carrier) => (held === undefined || better(carrier, held) ? carrier : held), undefined);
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
export function examplesOf(catalog: GraphCatalogResult, joins: readonly Join[], carriers: readonly Carrier[], kindName: (type: string) => string): readonly Example[] {
  const examples: Example[] = [{ id: 'some', ...CATALOGUE.example.some, text: 'MATCH (n) RETURN n LIMIT 25' }];
  const kind = mostOf(catalog.types);
  if (kind !== undefined) {
    examples.push({ id: 'list', ...CATALOGUE.example.list(kindName(kind.name)), text: `MATCH (n:${quoted(kind.name)}) RETURN n.name AS name, n.scope AS scope` });
  }

  const joined = startOf(catalog, pairsOf(joins));
  if (joined !== undefined) {
    examples.push(
      { id: 'joined', ...CATALOGUE.example.joined(kindName(joined.start)), text: `MATCH (a:${quoted(joined.start)})-[r]-(b) RETURN a.name AS resource, type(r) AS relationship, b.kind AS kind, b.name AS other` },
      { id: 'relationship', ...CATALOGUE.example.relationship(relationshipWord(joined.type)), text: `MATCH (a:${quoted(joined.start)})-[r:${quoted(joined.type)}]-(b:${quoted(joined.other)}) RETURN r` },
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
export type CatalogueRow = { readonly id: string; readonly title: string; readonly detail: string | undefined; readonly count: number };

export type Catalogue = {
  readonly kinds: readonly CatalogueRow[];
  readonly relationships: readonly CatalogueRow[];
  readonly labelKeys: readonly CatalogueRow[];
  readonly examples: readonly Example[];
  /** What the lists leave out or may get wrong, as marks: a list that was cut, a population that was not observed, and the relationships that are not recorded. `title` is the name of the mark, `message` its sentence, `count` the number it holds. */
  readonly notes: ReadonlyArray<{ readonly id: 'cut' | 'partial' | 'unrecorded'; readonly tone: 'info' | 'warning'; readonly title: string; readonly message: string; readonly count?: number }>;
};

const byTitle = (a: CatalogueRow, b: CatalogueRow): number => a.title.localeCompare(b.title) || a.id.localeCompare(b.id);

const rowOf = (entry: GraphCatalogEntry, title: string): CatalogueRow => ({ id: entry.name, title, detail: title.toLowerCase() === entry.name.toLowerCase() ? undefined : entry.name, count: entry.count });

/** The pane beside the statement: what the history holds now, in lists a person looks a name up in. */
export function catalogueOf(catalog: GraphCatalogResult, joins: readonly Join[], carriers: readonly Carrier[], state: GraphSnapshot): Catalogue {
  const notes: Array<Catalogue['notes'][number]> = [];
  if (catalog.truncation.truncated) {
    const shown = Math.max(catalog.types.length, catalog.relationships.length, catalog.labelKeys.length);
    notes.push({ id: 'cut', tone: 'warning', title: CATALOGUE.marks.cut, message: CATALOGUE.cut(shown), count: shown });
  }

  if (catalog.coverage.partial) {
    notes.push({ id: 'partial', tone: 'warning', title: CATALOGUE.marks.partial, message: CATALOGUE.partial });
  }

  const unrecorded = state.access.kind === 'ready' ? (state.access.recording.unrecordedRelationships ?? []) : [];
  if (unrecorded.length > 0) {
    notes.push({ id: 'unrecorded', tone: 'info', title: CATALOGUE.marks.notRecorded, message: CATALOGUE.notRecorded(unrecorded.map(relationshipWord)), count: unrecorded.length });
  }

  return {
    kinds: catalog.types.map((entry) => rowOf(entry, state.kindName(entry.name))).sort(byTitle),
    relationships: catalog.relationships.map((entry) => rowOf(entry, relationshipTitle(entry.name))).sort(byTitle),
    labelKeys: catalog.labelKeys.map((entry) => rowOf(entry, entry.name)).sort(byTitle),
    examples: examplesOf(catalog, joins, carriers, state.kindName),
    notes,
  };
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
  const { view, catalog, text, changed } = state.query;
  if (view.kind !== 'ready' || view.envelope.rows.length > 0 || changed || catalog.kind !== 'ready') {
    return [];
  }

  const kinds = catalog.catalog.types.map((entry) => ({ token: entry.name, name: state.kindName(entry.name) }));
  return kindHintsOf(text, kinds).map((hint): StatementNote => {
    const tokens = hint.kinds.map((kind) => quoted(kind.token));
    const listed = tokens.slice(0, MOST_KINDS);
    const note = { id: `kind:${hint.label}`, tone: 'info', title: STATEMENT.note.kindTitle, message: STATEMENT.note.kind(hint.label, listed, tokens.length > listed.length) } as const;
    return hint.kinds.length > MOST_OFFERS ? note : { ...note, offers: hint.kinds.map((kind) => ({ label: STATEMENT.note.use(quoted(kind.token)), text: withToken(text, hint, kind.token) })) };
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
    const answer = { rows: view.envelope.rows.length, limit: meta.maxRows ?? sent?.rows ?? STATEMENT_PAGE };
    notes.push({ id: 'cut', tone: 'warning', title: limitsName(unique(meta.truncated.map(causeName))), message: unique(meta.truncated.map((cause) => STATEMENT.cut(cause, answer))).join(' ') });
  }

  if (meta.partial || meta.unobserved.length > 0) {
    const kinds = unique(meta.unobserved.map((population) => state.kindName(population.type)));
    const listed = kinds.slice(0, MOST_KINDS);
    const others = kinds.length > listed.length || meta.unobservedTotal > meta.unobserved.length;
    notes.push({
      id: 'partial',
      tone: 'warning',
      title: listed.length === 0 ? STATEMENT.note.partialTitle : BANNER.notObserved(listed, others),
      message: listed.length === 0 ? STATEMENT.note.partialUnnamed : STATEMENT.note.partial(listed, others),
    });
  }

  return notes;
}

/** The line under the result, as the footer of the grid of a database tool is: what the answer holds and what can be done about it, and no sentence. */
export type StatementFooter = {
  /** The count of rows (`500+` when a bound cut them or the statement's own LIMIT held them), and a mark for each thing the answer may get wrong. */
  readonly start: readonly StatusSummaryItem[];
  /** The statement's own `LIMIT`, as it is written, whenever the statement that ran has one: a token that selects the clause in the editor. */
  readonly limit: string | undefined;
  /** The page size now chosen (the value of one of `sizes`) and the sizes there are. */
  readonly size: string;
  readonly sizes: ReadonlyArray<{ readonly value: string; readonly label: string }>;
  /** Load more: the next step of rows, or that the steps are used up. None when the rows are not what cut the answer: it is whole, or narrowing the statement is what shows more. */
  readonly more: More | undefined;
  /** The time the answer was read as of, and how long the read took. */
  readonly end: readonly StatusSummaryItem[];
};

/**
 * What the line under the result holds. The count says how many rows, with a `+` when more exist: when a bound of the history cut them (in the warning tone, with the name of the bound for its tip) or when the statement's own LIMIT held them (neutral: the LIMIT
 * is the person's own, and its token is beside the count). A mark follows for what the answer may get wrong, and none when it is complete: partly observed; maybe incomplete when it is not known to be complete and nothing says why; and, when a time of the answer is
 * only a bound (a resource or a relationship found after a gap, or a bare instant that the answer says is one), the tilde of a range with the number of rows that hold one. The time it read as of and how long it took are muted, at the other end. A mark is a glyph
 * with a name, and its sentence is for assistive technology. Nothing while no answer is shown.
 */
export function statementFooterOf(state: GraphSnapshot, say: Say): StatementFooter | undefined {
  const { view, sent, rows: size, rowLimit } = state.query;
  if (view.kind !== 'ready') {
    return undefined;
  }

  const { meta, rows } = view.envelope;
  const notes = statementNotesOf(state);
  const cut = notes.find((note) => note.id === 'cut');
  const partial = notes.find((note) => note.id === 'partial');
  const marks: BadgeProps[] = [];
  if (partial !== undefined) {
    marks.push({ icon: 'circle-half', tone: 'warning', label: partial.title, description: partial.message });
  }

  // Not known to be complete and nothing says why: a bound, a part that was not observed or the statement's own LIMIT each say what was left out already.
  if (!meta.complete && cut === undefined && partial === undefined && !meta.limitReached) {
    marks.push({ icon: 'circle-dashed', tone: 'warning', ...STATEMENT.marks.unsure });
  }

  // One mark for the times that are only bounds, with the number of rows that hold a resource or a relationship with one. A cell that is a bare instant can’t carry the mark, so the answer says so as a whole (`boundedInstants`): the mark then has no number
  // when no row is counted.
  const { boundedRows } = view.envelope;
  if (boundedRows > 0 || meta.boundedInstants) {
    const description = [boundedRows > 0 ? STATEMENT.marks.ranges.rows : '', meta.boundedInstants ? STATEMENT.marks.ranges.instants : ''].filter((sentence) => sentence !== '').join(' ');
    marks.push({ range: true, ...(boundedRows > 0 ? { count: boundedRows } : {}), label: STATEMENT.marks.ranges.label, description });
  }

  // A bound's cut is the count itself, `500+` in the warning tone, with the name of the bound for a tip: a glyph beside it would say the same again.
  const count = STATEMENT.footerRows(rows.length, meta.truncated.length > 0 || meta.limitReached);
  const total: StatusSummaryItem = { ...count, ...(cut === undefined ? {} : { tone: 'warning' as const, detail: cut.title }) };
  const asOf = meta.asOf === '' ? undefined : say.moment(meta.asOf);
  const end: StatusSummaryItem[] = [];
  if (meta.live) {
    end.push({ text: asOf === undefined ? STATEMENT.at.live : STATEMENT.readNow(asOf), tone: 'muted' });
  } else if (asOf !== undefined) {
    end.push({ text: STATEMENT.asOf(asOf), tone: 'muted' });
  }

  end.push({ text: STATEMENT.took(view.took), tone: 'muted' });
  return {
    start: [total, ...marks.map((badge): StatusSummaryItem => ({ badge }))],
    limit: sent === undefined ? undefined : limitOf(sent.text)?.text,
    size: String(size),
    sizes: STATEMENT_SIZES.filter((rows) => rowLimit === undefined || rows <= rowLimit).map((rows) => ({ value: String(rows), label: STATEMENT.pageSize.option(rows) })),
    more: moreRowsOf(view, sent, rowLimit),
    end,
  };
}

// ---- A statement that was edited since it ran ----

/** The text in the editor was edited since the answer that is shown was asked for: the answer is drawn dimmed, the toolbar says so with a pencil, and Run is the way on. Not while nothing is shown, for nothing is out of date then. */
export function isEdited(query: QueryState): boolean {
  return query.changed && query.view.kind !== 'idle' && query.view.kind !== 'running' && query.view.kind !== 'cancelled';
}

/** Run is the main command of the toolbar while there is something new to run: text that was edited since it ran, and text that has not run yet. While a run is in flight it is the run that is the main command (Cancel is offered beside it). */
export function runIsPrimary(query: QueryState): boolean {
  return query.view.kind === 'running' || query.changed || query.sent?.explain === true || (query.sent === undefined && query.text.trim() !== '');
}

/** Whether an example that is chosen would take the place of text that has not run: it holds something, and it was edited since it ran or has never run. The page asks before it does; text that ran is in the result beside it, and is not asked about. */
export function replacesUnrun(query: QueryState): boolean {
  return query.text.trim() !== '' && (query.sent === undefined || query.changed);
}

/** What the toolbar says of the time a statement names itself with an `AS OF`, in place of the control for the time: `written` is for what the page can’t read as a time (a parameter, a call), which it shows as the statement writes it. */
export type OwnTime = { readonly text: string; readonly written: boolean };

export function ownTimeOf(text: string, say: Say): OwnTime | undefined {
  const own = asOfOf(text);
  if (own === undefined) {
    return undefined;
  }

  const instant = own.literal === undefined ? undefined : instantOfWire(own.literal);
  if (instant !== undefined) {
    return { text: STATEMENT.at.shown(say.moment(instant)), written: false };
  }

  return /^now\(\s*\)$/iu.test(own.operand) ? { text: STATEMENT.at.live, written: false } : { text: own.text, written: true };
}

/** What the person who reports a failed statement needs: what failed, why in the host's words, which connection, which request. */
export function failureRowsOf(problem: Problem, connection: string, explain = false): ReadonlyArray<{ readonly label: string; readonly value: string; readonly mono?: boolean }> {
  return [
    { label: FAILURE.what, value: explain ? STATEMENT.planFailed.whatValue : STATEMENT.failed.whatValue },
    { label: FAILURE.why, value: problem.detail === '' ? problem.title : problem.detail },
    ...(connection === '' ? [] : [{ label: FAILURE.connection, value: connection }]),
    ...(problem.requestId === undefined ? [] : [{ label: FAILURE.request, value: problem.requestId, mono: true }]),
  ];
}
