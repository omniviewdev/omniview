import type { BadgeProps, StatusSummaryItem } from '@omniviewdev/kit';
import type { GraphHistoryCatalog, GraphHistoryCatalogEntry } from '@omniviewdev/runtime/models';
import { BANNER, CATALOGUE, causeName, FAILURE, limitsName, relationshipTitle, relationshipWord, STATEMENT, STATUS_LINE } from '../words';
import type { Carrier } from './carriers';
import { pairsOf, type Join, type Pair } from './joins';
import { STATEMENT_ROWS, type GraphSnapshot } from './model';
import { kindHintsOf, quoted, withToken } from './names';
import type { Say } from './present';
import type { Problem } from './problem';

// What the Advanced view says, as data the views draw: the examples and the lists of what is recorded for the pane beside the statement, what the page notes about an answer (cut, partial, a time that was not applied, a statement that changed after it
// ran) as marks with a name and a sentence, the line under the result, and the facts of a failure. All pure, like `present.ts`: every state of the view is a case here and is tested here.

// ---- What is recorded, and examples to start from ----

/** A statement the person can start from: its name, and the text of it. */
export type Example = { readonly id: string; readonly title: string; readonly text: string };

const mostOf = (entries: readonly GraphHistoryCatalogEntry[]): GraphHistoryCatalogEntry | undefined =>
  entries.reduce<GraphHistoryCatalogEntry | undefined>((best, entry) => (best === undefined || entry.count > best.count || (entry.count === best.count && entry.name < best.name) ? entry : best), undefined);

/** The most numerous of the pairs of kinds that a relationship joins, the first by name when they are as numerous. */
const mostJoin = (pairs: readonly Pair[]): Pair | undefined =>
  pairs.reduce<Pair | undefined>((best, pair) => (best === undefined || pair.count > best.count || (pair.count === best.count && `${pair.type}/${pair.from}/${pair.to}` < `${best.type}/${best.from}/${best.to}`) ? pair : best), undefined);

/**
 * Where the examples that follow relationships start: the join with the most relationships of the most numerous relationship (any join when the history names none of it), from the end that holds the fewer resources, so that the statement
 * reads all of them: the history reads a statement from at most a hundred resources of the kind it starts from, and a kind that is numerous and mostly unjoined (the configuration maps of a cluster) would read nothing. Nothing when the history
 * has told of no join: the examples are then only the ones that need none.
 */
function startOf(catalog: GraphHistoryCatalog, joins: readonly Pair[]): { readonly type: string; readonly start: string; readonly other: string } | undefined {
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
function carrierOf(catalog: GraphHistoryCatalog, carriers: readonly Carrier[]): { readonly kind: string; readonly key: string } | undefined {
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
 * relationship between two kinds, and the most numerous label key from a kind that carries it. A statement that filters by the name of a relationship is fine; none filters or orders by a relationship's label, which the history refuses. Each is
 * bounded by its own `LIMIT`.
 */
export function examplesOf(catalog: GraphHistoryCatalog, joins: readonly Join[], carriers: readonly Carrier[], kindName: (type: string) => string): readonly Example[] {
  const examples: Example[] = [{ id: 'some', ...CATALOGUE.example.some, text: 'MATCH (n) RETURN n LIMIT 25' }];
  const kind = mostOf(catalog.types);
  if (kind !== undefined) {
    examples.push({ id: 'list', ...CATALOGUE.example.list(kindName(kind.name)), text: `MATCH (n:${quoted(kind.name)}) RETURN n.name AS name, n.scope AS scope LIMIT 50` });
  }

  const joined = startOf(catalog, pairsOf(joins));
  if (joined !== undefined) {
    examples.push(
      { id: 'joined', ...CATALOGUE.example.joined(kindName(joined.start)), text: `MATCH (a:${quoted(joined.start)})-[r]-(b) RETURN a.name AS resource, type(r) AS relationship, b.kind AS kind, b.name AS other LIMIT 50` },
      { id: 'relationship', ...CATALOGUE.example.relationship(relationshipWord(joined.type)), text: `MATCH (a:${quoted(joined.start)})-[r:${quoted(joined.type)}]-(b:${quoted(joined.other)}) RETURN r LIMIT 50` },
    );
  }

  const carried = carrierOf(catalog, carriers);
  if (carried !== undefined) {
    examples.push({
      id: 'label',
      ...CATALOGUE.example.label(kindName(carried.kind), carried.key),
      text: `MATCH (n:${quoted(carried.kind)}) WHERE n.labels.${quoted(carried.key)} IS NOT NULL RETURN n.name AS name, n.scope AS scope, n.labels.${quoted(carried.key)} AS value LIMIT 50`,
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

const rowOf = (entry: GraphHistoryCatalogEntry, title: string): CatalogueRow => ({ id: entry.name, title, detail: title.toLowerCase() === entry.name.toLowerCase() ? undefined : entry.name, count: entry.count });

/** The pane beside the statement: what the history holds now, in lists a person looks a name up in. */
export function catalogueOf(catalog: GraphHistoryCatalog, joins: readonly Join[], carriers: readonly Carrier[], state: GraphSnapshot): Catalogue {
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
  readonly id: 'changed' | 'cut' | 'partial' | 'limit' | 'instant' | `kind:${string}`;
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
  const { view, catalog, text, changed } = state.advanced;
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

export function statementNotesOf(state: GraphSnapshot, say: Say): readonly StatementNote[] {
  const { view, sent, changed } = state.advanced;
  const notes: StatementNote[] = [];
  if (changed && view.kind !== 'idle' && view.kind !== 'running' && view.kind !== 'cancelled') {
    notes.push({ id: 'changed', tone: 'info', title: STATEMENT.marks.changed.label, message: STATEMENT.marks.changed.description });
  }

  if (view.kind !== 'ready') {
    return notes;
  }

  const { meta } = view.envelope;
  notes.push(...kindNotesOf(state));
  if (meta.cut.length > 0) {
    const answer = { rows: view.envelope.rows.length, limit: meta.maxRows ?? STATEMENT_ROWS };
    notes.push({ id: 'cut', tone: 'warning', title: limitsName(unique(meta.cut.map(causeName))), message: unique(meta.cut.map((cause) => STATEMENT.cut(cause, answer))).join(' ') });
  }

  if (meta.partial || meta.unobserved.length > 0) {
    const kinds = unique(meta.unobserved.map((population) => state.kindName(population.kind)));
    const listed = kinds.slice(0, MOST_KINDS);
    const others = kinds.length > listed.length || meta.unobservedTotal > meta.unobserved.length;
    notes.push({
      id: 'partial',
      tone: 'warning',
      title: listed.length === 0 ? STATEMENT.note.partialTitle : BANNER.notObserved(listed, others),
      message: listed.length === 0 ? STATEMENT.note.partialUnnamed : STATEMENT.note.partial(listed, others),
    });
  }

  if (meta.limitReached) {
    notes.push({ id: 'limit', tone: 'info', title: STATEMENT.note.limitTitle, message: STATEMENT.note.limit });
  }

  // The time shown is a parameter of the request: the statement may read another (its own `AS OF`), or none (a procedure that reads a window), and the answer says which instant applied.
  const asked = sent?.at ?? '';
  if (asked !== '') {
    if (meta.live) {
      notes.push({ id: 'instant', tone: 'info', title: STATEMENT.note.instantTitle, message: STATEMENT.note.ignored(say.moment(asked)) });
    } else if (meta.asOf !== '' && meta.asOf !== asked) {
      notes.push({ id: 'instant', tone: 'info', title: STATEMENT.note.instantTitle, message: STATEMENT.note.overridden(say.moment(meta.asOf)) });
    }
  }

  return notes;
}

/**
 * The line under the result, with no sentence: how many rows (`5+` when a limit cut them, in the warning tone, with what cut it as its tip), a mark for what the answer may get wrong (partly observed; the statement's own limit, as the number it held the answer to) or, when it leaves out nothing, that it is complete or not known to be,
 * then, when a time of the answer is only a bound (a resource or a relationship found after a gap, or a bare instant that the answer says is one), the tilde of a range with the number of rows that hold one, the time it was read as of, a mark when the time shown was not applied, and how long the read took. A mark is a glyph with a name, and its sentence is its tip.
 */
export function statementFooterOf(state: GraphSnapshot, say: Say): { readonly start: readonly StatusSummaryItem[]; readonly end: readonly StatusSummaryItem[] } {
  const { view } = state.advanced;
  if (view.kind !== 'ready') {
    return { start: [], end: [] };
  }

  const { meta, rows } = view.envelope;
  const notes = statementNotesOf(state, say);
  const noted = (id: StatementNote['id']): StatementNote | undefined => notes.find((note) => note.id === id);
  const count = STATEMENT.footerRows(rows.length);
  const cut = noted('cut');
  const partial = noted('partial');
  const limit = noted('limit');
  const marks: BadgeProps[] = [];
  if (partial !== undefined) {
    marks.push({ icon: 'circle-half', tone: 'warning', label: partial.title, description: partial.message });
  }

  if (limit !== undefined) {
    // The number the statement's own LIMIT held the answer to: the rows it has.
    marks.push({ icon: 'sliders-horizontal', count: rows.length, label: limit.title, description: limit.message });
  }

  if (marks.length === 0 && cut === undefined) {
    marks.push(meta.complete ? { icon: 'circle-check', ...STATEMENT.marks.complete } : { icon: 'circle-dashed', tone: 'warning', ...STATEMENT.marks.unsure });
  }

  // One mark for the times that are only bounds, with the number of rows that hold a resource or a relationship with one. A cell that is a bare instant can’t carry the mark, so the answer says so as a whole (`boundedInstants`): the mark then has no number
  // when no row is counted. It follows the mark of completeness: that nothing was left out is still true.
  const { boundedRows } = view.envelope;
  if (boundedRows > 0 || meta.boundedInstants) {
    const description = [boundedRows > 0 ? STATEMENT.marks.ranges.rows : '', meta.boundedInstants ? STATEMENT.marks.ranges.instants : ''].filter((sentence) => sentence !== '').join(' ');
    marks.push({ range: true, ...(boundedRows > 0 ? { count: boundedRows } : {}), label: STATEMENT.marks.ranges.label, description });
  }

  // A cut is the count itself, `5+` in the warning tone, with the name of the bound for a tip: a glyph beside it would say the same again.
  const more = meta.cut.length > 0 || meta.limitReached;
  const total: StatusSummaryItem = { value: more ? `${count.value}+` : count.value, label: count.label, ...(cut === undefined ? {} : { tone: 'warning' as const, detail: cut.title }) };
  const start: StatusSummaryItem[] = [total, ...marks.map((badge): StatusSummaryItem => ({ badge }))];
  const asOf = meta.asOf === '' ? undefined : say.moment(meta.asOf);
  const end: StatusSummaryItem[] = [];
  if (meta.live) {
    end.push({ text: asOf === undefined ? STATEMENT.at.live : STATEMENT.readNow(asOf), tone: 'muted' });
  } else if (asOf === undefined) {
    end.push({ badge: { icon: 'circle-dashed', tone: 'warning', ...STATEMENT.marks.timeUnknown } });
  } else {
    end.push({ text: STATEMENT.asOf(asOf), tone: 'muted' });
  }

  const instant = noted('instant');
  if (instant !== undefined) {
    end.push({ badge: { icon: 'clock', label: instant.title, description: instant.message } });
  }

  end.push({ text: STATUS_LINE.readIn(view.took), tone: 'muted' });
  return { start, end };
}

/** What the person who reports a failed statement needs: what failed, why in the host's words, which connection, which request. */
export function failureRowsOf(problem: Problem, connection: string): ReadonlyArray<{ readonly label: string; readonly value: string; readonly mono?: boolean }> {
  return [
    { label: FAILURE.what, value: STATEMENT.failed.whatValue },
    { label: FAILURE.why, value: problem.detail === '' ? problem.title : problem.detail },
    ...(connection === '' ? [] : [{ label: FAILURE.connection, value: connection }]),
    ...(problem.requestId === undefined ? [] : [{ label: FAILURE.request, value: problem.requestId, mono: true }]),
  ];
}
