import { advance, START, top, type FrameKind, type Position, type Role } from './grammar';
import { adjacent, lex, nameOf, nextOf, type LexToken } from './lexer';
import { COLUMNS } from './vocabulary';

// What a statement says that completion needs, read from the whole text with the same lexer and machine that colour it: what each piece is, which variable stands for a node of which kind (or for a relationship), and, for each relationship in a pattern, the
// kinds at its two ends. Then where the caret is: what is being typed and the kind of name the grammar expects there. All pure, and read from the text only: nothing is asked of anything else.

/** A piece of the text, what the grammar makes of it, and where the statement is before and after it. */
export type Classified = LexToken & {
  readonly role: Role;
  readonly before: Position;
  readonly after: Position;
};

/** What a pattern variable or procedure column stands for: a node (with its known kind) or a relationship. */
export type Binding =
  | { readonly kind: 'node'; readonly label: string | undefined }
  | { readonly kind: 'rel' };

/** A relationship of a pattern: where its brackets are (the end is the length of the text while they are not closed), and the labels of the nodes at its two ends, where they have one. */
export type Site = {
  readonly start: number;
  end: number;
  readonly left: string | undefined;
  right: string | undefined;
};

export type Analysis = {
  readonly text: string;
  readonly tokens: readonly Classified[];
  readonly bindings: ReadonlyMap<string, Binding>;
  readonly sites: readonly Site[];
};

/** What an open bracket has seen so far: the variable and the label of a node, the relationship that a `[` opened. */
type Facts = { readonly kind: FrameKind; variable?: string; label?: string; site?: Site };

const isName = (token: LexToken | undefined): token is LexToken =>
  token !== undefined && (token.kind === 'word' || token.kind === 'name');

const NODE: Binding = { kind: 'node', label: undefined };
const EDGE: Binding = { kind: 'rel' };

function columnOf(name: string): Binding | undefined {
  return Object.hasOwn(COLUMNS, name) ? (COLUMNS[name] === 'rel' ? EDGE : NODE) : undefined;
}

export function analyse(text: string): Analysis {
  const tokens: Classified[] = [];
  const bindings = new Map<string, Binding>();
  const sites: Site[] = [];
  const facts: Facts[] = [];
  let position = START;
  // The label of the node closed last in the pattern that is being read, and the relationship closed last, which waits for the node on its right.
  let lastLabel: string | undefined;
  let waiting: Site | undefined;
  const { tokens: pieces } = lex(text);
  for (const [index, piece] of pieces.entries()) {
    const before = position;
    const { role, position: after } = advance(before, {
      kind: piece.kind,
      text: text.slice(piece.start, piece.end),
      next: nextOf(text, pieces, index),
    });
    position = after;
    tokens.push({ ...piece, role, before, after });

    if (before.clause === 'yield' && before.prev === 'as' && isName(piece)) {
      const as = adjacent(pieces, index, -1);
      const source = pieces[adjacent(pieces, as, -1)];
      const binding = isName(source) ? columnOf(nameOf(text, source)) : undefined;
      if (binding !== undefined) {
        bindings.set(nameOf(text, piece), binding);
      }
    }

    const held = facts.at(-1);
    if (isName(piece) && held !== undefined && (held.kind === 'node' || held.kind === 'rel')) {
      if (role === 'variable' && before.prev === 'open') {
        held.variable = nameOf(text, piece);
      } else if (role === 'type' && held.kind === 'node') {
        held.label = nameOf(text, piece);
      }
    }

    if (after.frames.length > before.frames.length) {
      const kind = top(after);
      if (kind !== undefined) {
        const site: Site | undefined =
          kind === 'rel'
            ? { start: piece.start, end: text.length, left: lastLabel, right: undefined }
            : undefined;
        if (site !== undefined) {
          sites.push(site);
        }

        facts.push({ kind, ...(site === undefined ? {} : { site }) });
      }
    } else if (after.frames.length < before.frames.length) {
      const closed = facts.pop();
      if (closed?.kind === 'node') {
        // A node that names a variable bound before, and no kind, is of the kind it was bound to.
        const held = closed.variable === undefined ? undefined : bindings.get(closed.variable);
        const label = closed.label ?? (held?.kind === 'node' ? held.label : undefined);
        if (closed.variable !== undefined && label !== undefined) {
          bindings.set(closed.variable, { kind: 'node', label });
        } else if (closed.variable !== undefined && held === undefined) {
          bindings.set(closed.variable, NODE);
        }

        lastLabel = label;
        if (waiting !== undefined) {
          waiting.right = label;
          waiting = undefined;
        }
      } else if (closed?.kind === 'rel' && closed.site !== undefined) {
        if (closed.variable !== undefined) {
          bindings.set(closed.variable, EDGE);
        }

        closed.site.end = piece.end;
        waiting = closed.site;
      }
    }

    // Another part of the pattern, or another clause, starts with no node before it.
    if (
      role === 'keyword' ||
      (piece.kind === 'punct' && after.frames.length === 0 && text.charAt(piece.start) === ',')
    ) {
      lastLabel = undefined;
      waiting = undefined;
    }
  }

  return { text, tokens, bindings, sites };
}

/** How the caret stands to the name being typed: none (the editor is to put a name where there is none), inside a name in backticks that is closed (the closing backtick is there), inside one that is not, or in a string. */
export type Quote = 'none' | 'inside' | 'unclosed';

/** What a completion replaces: the units of the text from where the word being typed begins to where it ends, and how it is quoted. */
export type Spot = {
  readonly start: number;
  readonly end: number;
  readonly quote: Quote;
  readonly mark: string;
};

/** The kind of name the grammar expects at the caret, with what is known of where it is. */
export type Context =
  | { readonly kind: 'none' }
  /** The label of a node pattern: a kind. */
  | { readonly kind: 'label'; readonly spot: Spot }
  /** The type of a relationship, with the labels of the nodes at its ends that the pattern gives. */
  | {
      readonly kind: 'type';
      readonly spot: Spot;
      readonly left: string | undefined;
      readonly right: string | undefined;
    }
  /** A property of a variable: after `n.`. Only a MATCH condition restricts what may be tested; a YIELD condition reads the returned values. */
  | {
      readonly kind: 'property';
      readonly spot: Spot;
      readonly variable: string;
      readonly binding: Binding | undefined;
      readonly where: boolean;
    }
  /** A label key of a node: after `n.labels.`. */
  | { readonly kind: 'labelKey'; readonly spot: Spot; readonly label: string | undefined }
  /** The key of the map of a node pattern. */
  | { readonly kind: 'mapKey'; readonly spot: Spot }
  /** The name of a procedure: after `CALL`, or after `CALL graph.`. */
  | { readonly kind: 'procedure'; readonly spot: Spot; readonly qualified: boolean }
  /** The facet that `graph.catalog` lists. */
  | { readonly kind: 'facet'; readonly spot: Spot }
  /** The time of `AS OF`, or what follows a time and its `+` or `-`. */
  | { readonly kind: 'time'; readonly spot: Spot; readonly duration: boolean }
  /** Anything else: the words the grammar expects, the functions and the variables. */
  | { readonly kind: 'words'; readonly spot: Spot; readonly position: Position };

const at = (offset: number): Spot => ({ start: offset, end: offset, quote: 'none', mark: '' });

/** The names of a dotted chain that ends before the dot at `dot`: `n.labels` of `n.labels.`; none when what stands before the dot is no name. */
function chainBefore(analysis: Analysis, dot: number): readonly string[] {
  const names: string[] = [];
  let mark = dot;
  while (mark >= 0) {
    const index = adjacent(analysis.tokens, mark, -1);
    const token = analysis.tokens[index];
    if (!isName(token)) {
      return [];
    }

    names.unshift(nameOf(analysis.text, token));
    mark = adjacent(analysis.tokens, index, -1);
    const before = analysis.tokens[mark];
    if (
      before === undefined ||
      analysis.text.charAt(before.start) !== '.' ||
      before.kind !== 'punct'
    ) {
      return names;
    }
  }

  return names;
}

/** The context of a caret that is where the grammar is at `position`, with `previous` the index of the piece before the name being typed. */
function contextAfter(
  analysis: Analysis,
  position: Position,
  previous: number,
  spot: Spot,
  offset: number,
): Context {
  const frame = top(position);
  if (position.prev === 'colon' && frame === 'node') {
    return { kind: 'label', spot };
  }

  if ((position.prev === 'colon' || position.prev === 'pipe') && frame === 'rel') {
    const site = analysis.sites.find((one) => one.start < offset && offset <= one.end);
    return { kind: 'type', spot, left: site?.left, right: site?.right };
  }

  if (position.prev === 'colon' && frame === 'map' && position.clause === 'call') {
    const colon = adjacent(analysis.tokens, previous + 1, -1);
    const key = analysis.tokens[adjacent(analysis.tokens, colon, -1)];
    return isName(key) && nameOf(analysis.text, key) === 'facet'
      ? { kind: 'facet', spot }
      : { kind: 'none' };
  }

  if (position.prev === 'dot') {
    const chain = chainBefore(analysis, adjacent(analysis.tokens, previous + 1, -1));
    if (position.clause === 'call' && frame === undefined) {
      return chain.length === 1 && chain[0]?.toLowerCase() === 'graph'
        ? { kind: 'procedure', spot, qualified: false }
        : { kind: 'none' };
    }

    const [variable, ...path] = chain;
    if (variable === undefined) {
      return { kind: 'none' };
    }

    const binding = analysis.bindings.get(variable) ?? columnOf(variable);
    if (path.length === 0) {
      return { kind: 'property', spot, variable, binding, where: position.clause === 'where' };
    }

    return path.length === 1 && path[0] === 'labels' && binding?.kind !== 'rel'
      ? { kind: 'labelKey', spot, label: binding?.kind === 'node' ? binding.label : undefined }
      : { kind: 'none' };
  }

  if (position.clause === 'call' && frame === undefined && position.prev === 'clause') {
    return { kind: 'procedure', spot, qualified: true };
  }

  if (
    position.clause === 'asOf' &&
    frame === undefined &&
    (position.prev === 'clause' || position.prev === 'operator')
  ) {
    return { kind: 'time', spot, duration: position.prev === 'operator' };
  }

  if (
    frame === 'map' &&
    (position.prev === 'open' || position.prev === 'operator') &&
    position.frames.at(-2) === 'node'
  ) {
    return { kind: 'mapKey', spot };
  }

  return { kind: 'words', spot, position };
}

/** Whether the caret is inside the token it is in or at the end of: a comment, a string or a name is not left by typing at its end only when it is not closed (or is a line comment). */
function isInside(text: string, token: LexToken, offset: number): boolean {
  if (token.kind === 'comment') {
    return token.open || offset < token.end || text.startsWith('//', token.start);
  }

  return token.kind === 'string' || token.kind === 'name' ? token.open || offset < token.end : true;
}

/** What the grammar expects at `offset`, from the whole text: the name being typed, if one is, and what kind of name it is. */
export function contextAt(analysis: Analysis, offset: number): Context {
  const { text, tokens } = analysis;
  const found = tokens.findIndex((token) => token.start < offset && offset <= token.end);
  const token = tokens[found];
  if (token !== undefined && isInside(text, token, offset)) {
    if (token.kind === 'word') {
      return contextAfter(
        analysis,
        token.before,
        found - 1,
        { start: token.start, end: token.end, quote: 'none', mark: '' },
        offset,
      );
    }

    if (token.kind === 'name' || token.kind === 'string') {
      const mark = text.charAt(token.start);
      const spot: Spot = {
        start: token.start + 1,
        end: token.open ? token.end : token.end - 1,
        quote: token.open ? 'unclosed' : 'inside',
        mark,
      };
      const context = contextAfter(analysis, token.before, found - 1, spot, offset);
      return token.kind === 'name' || context.kind === 'facet' ? context : { kind: 'none' };
    }

    if (token.kind === 'punct' || token.kind === 'invalid') {
      return contextAfter(analysis, token.after, found, at(offset), offset);
    }

    // A comment, a number and a parameter being typed: nothing is offered.
    return { kind: 'none' };
  }

  // The caret is between pieces, or after a piece it is not in: where the statement is after the last piece before it.
  const before = tokens.findLastIndex((one) => one.end <= offset);
  return contextAfter(analysis, tokens[before]?.after ?? START, before, at(offset), offset);
}
