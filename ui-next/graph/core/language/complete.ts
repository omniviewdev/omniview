import type { EditorCompletionItem, EditorCompletionRequest, VisualRef } from '@omniviewdev/kit';
import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { LANGUAGE } from '../../words';
import type { Carrier } from '../carriers';
import type { Join } from '../joins';
import { quoted } from '../names';
import {
  analyse,
  contextAt,
  type Analysis,
  type Binding,
  type Context,
  type Spot,
} from './context';
import { keywordsAfter, top, wantsValue, type Position } from './grammar';
import {
  EDGE_PROPERTIES,
  FACETS,
  FUNCTIONS,
  PREFIX,
  PROCEDURES,
  RETURN_ONLY,
  TESTABLE,
  type Callable,
} from './vocabulary';

// What the editor offers at the caret, from what the Query view already holds: the kinds of the history with the names their plugin gives them and how many there are, the types of relationships and which kinds they join, the label keys and which kinds carry
// them, and the two instants the page knows. Nothing is read to offer it, and nothing is offered that is not in memory: a name is a name the history holds, a property is one the language has. An item is a name, a number and a glyph: no sentence. The caret says what
// is offered (`context.ts`); this makes the items of it, in the order a person would look in.

/** What the page holds that a statement is written from. */
export type Vocabulary = {
  /** The kinds the history holds: the token a statement names a kind by, the name its plugin gives it, and how many resources of it there are. */
  readonly kinds: ReadonlyArray<{
    readonly token: string;
    readonly name: string;
    readonly count: number;
  }>;
  /** The types of relationships the history holds, with how many of each. */
  readonly types: ReadonlyArray<{ readonly token: string; readonly count: number }>;
  readonly labelKeys: ReadonlyArray<{ readonly key: string; readonly count: number }>;
  /** Which kinds each type joins. */
  readonly joins: ReadonlyArray<Pick<Join, 'type' | 'from' | 'to' | 'count'>>;
  /** Which label keys each kind carries. */
  readonly carriers: readonly Carrier[];
  /** The provider of the connection's kinds, which the glyph of each is the plugin's for; empty while it is not known. */
  readonly provider: string;
  /** The time the page shows when it is a past one, and where the history starts: instants as the page holds them, in decimal microseconds. */
  readonly shown: string | undefined;
  readonly start: string | undefined;
};

export const NOTHING: Vocabulary = {
  kinds: [],
  types: [],
  labelKeys: [],
  joins: [],
  carriers: [],
  provider: '',
  shown: undefined,
  start: undefined,
};

const byName = (a: string, b: string): number => a.localeCompare(b);
const sameName = (a: string, b: string): boolean => a.toLowerCase() === b.toLowerCase();

/** The text that goes in the place of the word being typed when it is a name: in backticks when it is typed bare, inside the ones that are there otherwise (a backtick of the name written twice), closing them when they are not closed. */
function written(spot: Spot, name: string, bare: string = quoted(name)): string {
  const inner = name.replaceAll('`', '``');
  return spot.quote === 'none' ? bare : spot.quote === 'inside' ? inner : `${inner}${spot.mark}`;
}

const glyphOf = (fallback: NonNullable<VisualRef['fallback']>): VisualRef => ({ fallback });

/** The token of the kind a statement names with `label`: the token when it is one, else the one kind the page gives that name (ignoring case), else the label as it is written, which no kind has. */
function tokenOf(vocabulary: Vocabulary, label: string | undefined): string | undefined {
  if (label === undefined || vocabulary.kinds.some((kind) => kind.token === label)) {
    return label;
  }

  const named = vocabulary.kinds.filter((kind) => sameName(kind.name, label));
  return named.length === 1 ? named[0]?.token : label;
}

function kindItems(vocabulary: Vocabulary, spot: Spot): EditorCompletionItem[] {
  return vocabulary.kinds
    .toSorted((a, b) => byName(a.name, b.name) || byName(a.token, b.token))
    .map((kind): EditorCompletionItem => ({
      label: kind.name,
      ...(sameName(kind.name, kind.token) ? {} : { detail: kind.token }),
      description: String(kind.count),
      kind: 'class',
      insert: written(spot, kind.token),
      filter: `${kind.name} ${kind.token}`,
      start: spot.start,
      end: spot.end,
      glyph:
        vocabulary.provider === ''
          ? glyphOf('box')
          : { type: typeVisualKey(vocabulary.provider, kind.token), fallback: 'box' },
    }));
}

/** The types of relationships, those that join the kinds at the ends of the relationship first (both ends before one), the most numerous first in each group. */
function typeItems(
  vocabulary: Vocabulary,
  spot: Spot,
  ends: { readonly left: string | undefined; readonly right: string | undefined },
): EditorCompletionItem[] {
  const [left, right] = [tokenOf(vocabulary, ends.left), tokenOf(vocabulary, ends.right)];
  const counts = new Map(vocabulary.types.map((type) => [type.token, type.count]));
  const listed = new Set(counts.keys());
  const reach = new Map<string, number>();
  for (const join of vocabulary.joins) {
    // A type the list of types does not hold (a list that was cut) is still one the history holds: it is as numerous as the relationships that join kinds.
    if (!listed.has(join.type)) {
      counts.set(join.type, (counts.get(join.type) ?? 0) + join.count);
    }

    const both =
      left !== undefined &&
      right !== undefined &&
      ((join.from === left && join.to === right) || (join.from === right && join.to === left));
    const one =
      (left !== undefined && (join.from === left || join.to === left)) ||
      (right !== undefined && (join.from === right || join.to === right));
    reach.set(join.type, Math.max(reach.get(join.type) ?? 0, both ? 2 : one ? 1 : 0));
  }

  return [...counts]
    .toSorted(
      ([a, x], [b, y]) => (reach.get(b) ?? 0) - (reach.get(a) ?? 0) || y - x || byName(a, b),
    )
    .map(([token, count]): EditorCompletionItem => ({
      label: token,
      description: String(count),
      kind: 'type',
      insert: written(spot, token),
      start: spot.start,
      end: spot.end,
      glyph: glyphOf('waypoints'),
    }));
}

/** The label keys of the kind a variable stands for, when the history has said which kinds carry which keys; the keys of every kind otherwise. */
function labelKeyItems(
  vocabulary: Vocabulary,
  spot: Spot,
  label: string | undefined,
): EditorCompletionItem[] {
  const kind = tokenOf(vocabulary, label);
  const carried =
    kind === undefined ? [] : vocabulary.carriers.filter((carrier) => carrier.kind === kind);
  const keys =
    carried.length > 0
      ? carried.map((carrier) => ({ key: carrier.key, count: carrier.count }))
      : vocabulary.labelKeys;
  return keys
    .toSorted((a, b) => b.count - a.count || byName(a.key, b.key))
    .map((one): EditorCompletionItem => ({
      label: one.key,
      description: String(one.count),
      kind: 'field',
      insert: written(spot, one.key),
      start: spot.start,
      end: spot.end,
      glyph: glyphOf('bookmark'),
    }));
}

const propertyItem = (name: string, spot: Spot): EditorCompletionItem => ({
  label: name,
  kind: 'property',
  insert: name,
  start: spot.start,
  end: spot.end,
  glyph: glyphOf('columns'),
});

/**
 * The properties of what a variable stands for. A node has all of them to return and some to test in a condition; a relationship has a few to return and none to test. A variable of no pattern is a node when it is a column a procedure yields as one, a
 * relationship when it is one, and a node (the likelier) when it is neither.
 */
function propertyItems(
  spot: Spot,
  binding: Binding | undefined,
  where: boolean,
): EditorCompletionItem[] {
  if (binding?.kind === 'rel') {
    return where ? [] : EDGE_PROPERTIES.map((name) => propertyItem(name, spot));
  }

  const names = where ? [...TESTABLE, 'keys'] : [...TESTABLE, ...RETURN_ONLY];
  return names.map((name) => propertyItem(name, spot));
}

const callableItem = (
  one: Callable,
  spot: Spot,
  label: string = one.name,
): EditorCompletionItem => ({
  label,
  detail: one.arguments,
  kind: 'method',
  insert: label,
  start: spot.start,
  end: spot.end,
});

/** The instant of the page (decimal microseconds since the epoch) as a string of a statement, as the history reads one; none for a text that is no instant after 1970. */
function instantText(instant: string | undefined): string | undefined {
  const micros = Number(instant);
  const date = new Date(Math.floor(micros / 1000));
  return instant === undefined || !(micros > 0) || Number.isNaN(date.getTime())
    ? undefined
    : `'${date.toISOString().replace('.000Z', 'Z')}'`;
}

function timeItems(vocabulary: Vocabulary, spot: Spot, duration: boolean): EditorCompletionItem[] {
  if (duration) {
    return [
      {
        label: 'duration',
        detail: "('PT1H')",
        kind: 'function',
        insert: "duration('${1:PT1H}')",
        snippet: true,
        start: spot.start,
        end: spot.end,
      },
    ];
  }

  const items: EditorCompletionItem[] = [
    {
      label: 'now()',
      kind: 'function',
      insert: 'now()',
      filter: 'now',
      start: spot.start,
      end: spot.end,
    },
  ];
  const shown = instantText(vocabulary.shown);
  if (shown !== undefined) {
    items.push({
      label: shown,
      detail: LANGUAGE.time.shown,
      kind: 'constant',
      insert: shown,
      start: spot.start,
      end: spot.end,
      glyph: glyphOf('clock'),
    });
  }

  const start = instantText(vocabulary.start);
  if (start !== undefined && start !== shown) {
    items.push({
      label: start,
      detail: LANGUAGE.time.start,
      kind: 'constant',
      insert: start,
      start: spot.start,
      end: spot.end,
      glyph: glyphOf('history'),
    });
  }

  return items;
}

const keywordItem = (word: string, spot: Spot): EditorCompletionItem => ({
  label: word,
  kind: 'keyword',
  // A word that is followed by a name or a time opens the list again when it is taken.
  insert: word === 'AS OF' || word === 'CALL' ? `${word} ` : word,
  ...(word === 'AS OF' || word === 'CALL' ? { retrigger: true } : {}),
  start: spot.start,
  end: spot.end,
});

/** The statements a person starts from: a node and what it is joined to, as a template with the places to fill in. */
const SNIPPETS: ReadonlyArray<{ readonly label: string; readonly insert: string }> = [
  { label: 'MATCH RETURN', insert: 'MATCH (${1:n}:${2:Kind}) RETURN ${1:n} LIMIT ${3:25}' },
  {
    label: 'MATCH -[]- RETURN',
    insert: 'MATCH (${1:a})-[${2:r}]-(${3:b}) RETURN ${1:a}, ${2:r}, ${3:b} LIMIT ${4:50}',
  },
];

/** Whether a pattern's node may begin here: the words that start one are `shortestPath` alone. */
const atPattern = (position: Position): boolean =>
  position.clause === 'match' && position.frames.length === 0;

function wordItems(analysis: Analysis, position: Position, spot: Spot): EditorCompletionItem[] {
  const items: EditorCompletionItem[] = keywordsAfter(position).map((word) =>
    keywordItem(word, spot),
  );
  if (position.prev === 'start') {
    items.push(
      ...SNIPPETS.map((snippet): EditorCompletionItem => ({
        label: snippet.label,
        kind: 'snippet',
        insert: snippet.insert,
        snippet: true,
        start: spot.start,
        end: spot.end,
      })),
    );
    return items;
  }

  const frame = top(position);
  // A value is not what a name is offered for after the words that take a number, a column or a word of the grammar.
  if (
    !wantsValue(position) ||
    frame === 'node' ||
    frame === 'rel' ||
    position.clause === 'asOfAs' ||
    position.clause === 'limit' ||
    position.clause === 'yield'
  ) {
    return items;
  }

  const functions = atPattern(position)
    ? FUNCTIONS.filter((one) => one.name === 'shortestPath')
    : FUNCTIONS;
  if (!atPattern(position)) {
    for (const [name, binding] of analysis.bindings) {
      items.push({
        label: name,
        ...(binding.kind === 'node' && binding.label !== undefined
          ? { detail: binding.label }
          : {}),
        kind: 'variable',
        insert: name,
        start: spot.start,
        end: spot.end,
      });
    }
  }

  items.push(
    ...functions.map((one): EditorCompletionItem => ({
      label: one.name,
      detail: one.arguments,
      kind: 'function',
      insert: one.snippet ?? `${one.name}($0)`,
      snippet: true,
      start: spot.start,
      end: spot.end,
    })),
  );
  if (!atPattern(position)) {
    items.push(
      ...['true', 'false', 'null'].map((word): EditorCompletionItem => ({
        label: word,
        kind: 'constant',
        insert: word,
        start: spot.start,
        end: spot.end,
      })),
    );
  }

  return items;
}

/** The characters whose typing opens the list, and the contexts it is opened for: a character does not open a list of anything else. */
const OPENS: Readonly<Record<string, ReadonlyArray<Context['kind']>>> = {
  '.': ['property', 'labelKey', 'procedure'],
  ':': ['label', 'type', 'facet'],
  '|': ['type'],
  ' ': ['time', 'procedure'],
};

/** The characters that open the list of the statement language. */
export const TRIGGERS: readonly string[] = Object.keys(OPENS);

function itemsOf(
  vocabulary: Vocabulary,
  analysis: Analysis,
  context: Context,
): EditorCompletionItem[] {
  switch (context.kind) {
    case 'none':
      return [];
    case 'label':
      return kindItems(vocabulary, context.spot);
    case 'type':
      return typeItems(vocabulary, context.spot, context);
    case 'labelKey':
      return labelKeyItems(vocabulary, context.spot, context.label);
    case 'property':
      return propertyItems(context.spot, context.binding, context.where);
    case 'mapKey':
      return TESTABLE.map((name) => propertyItem(name, context.spot));
    case 'procedure':
      return PROCEDURES.map((one) =>
        callableItem(one, context.spot, context.qualified ? `${PREFIX}.${one.name}` : one.name),
      );
    case 'facet':
      return FACETS.map((facet): EditorCompletionItem => ({
        label: facet,
        kind: 'constant',
        insert: written(context.spot, facet, `'${facet}'`),
        start: context.spot.start,
        end: context.spot.end,
      }));
    case 'time':
      return timeItems(vocabulary, context.spot, context.duration);
    case 'words':
      return wordItems(analysis, context.position, context.spot);
  }
}

/** What is offered at the caret of `request`: the items the grammar expects there, made of `vocabulary`, in the order to list them. */
export function completeStatement(
  vocabulary: Vocabulary,
  request: EditorCompletionRequest,
): readonly EditorCompletionItem[] {
  const analysis = analyse(request.text);
  const context = contextAt(analysis, request.offset);
  const opens =
    request.trigger === undefined
      ? undefined
      : Object.hasOwn(OPENS, request.trigger)
        ? OPENS[request.trigger]
        : [];
  if (
    opens !== undefined &&
    !(
      opens.includes(context.kind) &&
      (request.trigger !== ' ' || context.kind !== 'procedure' || context.qualified)
    )
  ) {
    return [];
  }

  return itemsOf(vocabulary, analysis, context);
}
