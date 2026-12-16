import type { BadgeProps, LinkTarget } from '@omniviewdev/kit';
import type { ResourceAddress } from '@omniviewdev/runtime/models';
import { paramsOf, RECORDED_AUTHORITY } from '../route';
import { CELL, relationshipWord } from '../words';
import { boundsIn, type Cell, type Envelope, type EnvelopeEdge, type EnvelopeEnd, type EnvelopeNode } from './envelope';
import type { Say } from './present';

// The rows of an answer as the table draws them: the plain text of a cell (what the column is measured by, what a screen reader and a sort read), the sort key of a cell, and the address a link to a resource of the answer names. A cell that holds no
// value says why in its own words and is never drawn as empty: a label recorded by name only, a value the page cannot show, no value at all.

export type ResultRow = { readonly key: string; readonly cells: readonly Cell[] };

/** What a cell needs to say itself: the page's way of saying a kind and a time. */
export type Reading = { readonly kindName: (type: string) => string; readonly say: Say };

export const rowsOf = (envelope: Envelope): readonly ResultRow[] => envelope.rows.map((cells, index) => ({ key: String(index), cells }));

/** The dimensions and values of a scope key, as the host writes one: pairs in order of dimension, escaped as in a URL query. */
function scopeOf(scope: string): Array<{ dimension: string; value: string }> {
  return [...new URLSearchParams(scope)].map(([dimension, value]) => ({ dimension, value }));
}

/** Where a resource is, compactly: the values of its scope in order of dimension, joined as the finder joins them. Nothing for a resource that is in no scope. */
export function placeOf(scope: string): string {
  return scopeOf(scope)
    .map((entry) => entry.value)
    .filter((value) => value !== '')
    .join(' / ');
}

/** A resource by its kind, its name and its place: what a cell, a list and a relationship call it. */
function nameOf(end: EnvelopeEnd, read: Reading): string {
  const name = CELL.resource(read.kindName(end.kind), end.name);
  const place = placeOf(end.scope);
  return place === '' ? name : `${name} ${CELL.place(place)}`;
}

/** A relationship as a cell says it: the resource it starts from, the words, and the resource it ends at. */
export type Sentence = { readonly from: EnvelopeEnd; readonly words: string; readonly to: EnvelopeEnd };

/**
 * How a relationship reads, in one sense and in one set of words. When the resource that holds it declared words for it (its label), it reads in those words, from the resource that holds it to the one it names, which is the sense they were
 * written in: a relationship whose type reads from the owner to the owned reads "Gadget owned by Widget" in the words of the Gadget that declared it, and "Widget owns Gadget" in the words of the Widget. With no words it reads in the sense of its
 * type, from the resource it reads from to the one it reads to (the other way round when it was stored in the other sense), by the word the page has for the type. The words are never said beside the word of the type: that is the same
 * relationship said twice, and one of the two the wrong way round.
 */
export function sentenceOf(edge: EnvelopeEdge): Sentence {
  const words = edge.label.trim();
  if (words !== '') {
    return { from: edge.from, words, to: edge.to };
  }

  const [from, to] = edge.inverse ? [edge.to, edge.from] : [edge.from, edge.to];
  return { from, words: relationshipWord(edge.type), to };
}

/** What a cell says in plain text. A list and a map say their members the same way. */
export function cellText(cell: Cell, read: Reading): string {
  switch (cell.tag) {
    case 'null':
      return CELL.none;
    case 'string':
    case 'int':
    case 'float':
    case 'json':
      return cell.text;
    case 'bool':
      return cell.value ? CELL.yes : CELL.no;
    case 'time':
      return read.say.moment(cell.instant);
    case 'withheld':
      return CELL.withheld;
    case 'list':
      return CELL.list(cell.items.map((item) => cellText(item, read)));
    case 'map':
      return CELL.map(cell.entries.map(([key, value]) => [key, cellText(value, read)] as const));
    case 'node':
      return nameOf(cell.node, read);
    case 'edge': {
      const { from, words, to } = sentenceOf(cell.edge);
      return CELL.relationship(nameOf(from, read), words, nameOf(to, read));
    }

    case 'path':
      return CELL.path(cell.nodes.map((node) => node.name));
    case 'unknown':
      return CELL.unknown;
  }
}

/** Whether a column is of numbers, instants and nothing else but missing values, and holds one: it sorts as numbers. */
export function isNumeric(envelope: Envelope, column: number): boolean {
  let held = false;
  for (const row of envelope.rows) {
    const tag = row[column]?.tag;
    if (tag === 'null') {
      continue;
    }

    if (tag !== 'int' && tag !== 'float' && tag !== 'time') {
      return false;
    }

    held = true;
  }

  return held;
}

/** The value a column sorts by: a missing value, and one that is recorded by name only, has none and is last either way. */
export function sortKeyOf(cell: Cell, numeric: boolean, read: Reading): string | number | undefined {
  if (cell.tag === 'null' || cell.tag === 'withheld') {
    return undefined;
  }

  if (numeric) {
    return cell.tag === 'time' ? Number(cell.instant) : cell.tag === 'int' || cell.tag === 'float' ? Number(cell.text) : undefined;
  }

  return cellText(cell, read);
}

/** The address of a resource of an answer, as the host names resources. The history carries no authority (the reads of the Graph page ask the connection's plugin for the one that is current: `RECORDED_AUTHORITY` stands in the route), and names the kind by its type token. */
export function addressOf(node: EnvelopeNode, provider: string): ResourceAddress | undefined {
  if (provider === '') {
    return undefined;
  }

  return { provider, authority: RECORDED_AUTHORITY, type: node.kind, scope: scopeOf(node.scope), id: node.name };
}

/**
 * The mark of a cell that holds a resource or a relationship whose time is only a bound: a tilde, as the lists draw one, with the range as its name (what the cell's own state says: it began, or ended, some time between two moments), which is the whole of its tip, and the
 * reason for assistive technology. A cell that holds several (a list, a map, a path) says how many carry one. None for a cell that holds none: a time that was seen as it happened is drawn as it always was.
 */
export function rangeMarkOf(cell: Cell, read: Reading): BadgeProps | undefined {
  const bounds = cell.tag === 'node' ? cell.node.bounds : cell.tag === 'edge' ? cell.edge.bounds : [];
  if (bounds.length > 0) {
    return { range: true, label: bounds.map((bound) => CELL.range[bound.end](read.say.moment(bound.after), read.say.moment(bound.by))).join(', '), description: CELL.range.description };
  }

  const count = boundsIn(cell);
  return count === 0 ? undefined : { range: true, count, label: CELL.range.some, description: CELL.range.description };
}

/** What the tip of a cell says: the token the history names the kind of a resource by, which a statement names it with (the rest of what a resource is, its name, its kind and its place, is in the cell). None for a cell that says all it holds, and for a relationship, whose cell says both of its ends. */
export function tipOf(cell: Cell): string | undefined {
  return cell.tag === 'node' ? CELL.kindToken(cell.node.kind) : undefined;
}

/** Where a link to a resource of an answer goes. `asOf` is the instant the answer is as of: none for an answer that was read now. */
export type LinkContext = { readonly plugin: string; readonly connection: string; readonly provider: string; readonly asOf: string | undefined };

/**
 * Where a link to a resource of an answer goes. An answer that was read now names resources that exist now, and the page of the plugin that serves one shows it: the link names the resource, by its provider, its kind, its scope and its name, and the window finds the page
 * (`openResource`). It carries no authority: the history records none, and nothing a link opens reads with one. An answer as of an earlier instant names what existed then, which a page that shows what is there now may not show, so its link goes to the Explore view of the page,
 * centred on the resource at that instant. That route holds the resource as a key, which needs an authority, and `RECORDED_AUTHORITY` stands in its place: the reads of the page ask the plugin for the current one.
 */
export function linkOf(node: EnvelopeNode, context: LinkContext): LinkTarget | undefined {
  const resource = addressOf(node, context.provider);
  if (resource === undefined) {
    return undefined;
  }

  if (context.asOf === undefined) {
    const { provider, type, scope, id } = resource;
    return { resource: { plugin: context.plugin, connection: context.connection, reference: { address: { provider, type, scope, id } } } };
  }

  return { page: 'graph', params: paramsOf({ plugin: context.plugin, connection: context.connection, resource, at: context.asOf, depth: undefined, compare: undefined, view: 'explore' }) };
}
