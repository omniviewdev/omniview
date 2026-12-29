import type { EditorCompletionRequest } from '@omniviewdev/kit';
import type { GraphCatalogResult, GraphHistoryRecording } from '@omniviewdev/runtime/models';
import { grouped, LANGUAGE, relationshipTitle, typeStateLabel } from '../../words';
import { pairsOf, type Join } from '../joins';
import { analyse, contextAt, type Analysis } from './context';
import { top } from './grammar';
import { adjacent, nameOf } from './lexer';
import {
  EDGE_PROPERTIES,
  FUNCTIONS,
  PREFIX,
  PROCEDURES,
  RETURN_ONLY,
  TESTABLE,
} from './vocabulary';

/** The columns of the host language, not of a standalone console. */
const CHANGES = 'entity, kind, at, before, after, edge';
const YIELDS: Readonly<Record<string, string>> = {
  history: 'version',
  changes: CHANGES,
  diff: CHANGES,
  neighbours: 'edge, node, root',
  traverse: 'node, depth, via',
  coverage: 'kind, scope, covered_from, covered_to, cut',
  find: 'node, removed',
  catalog: 'kind, scope, live, exact, covered, covered_since, last_batch_at, last_session',
};

type Procedure = {
  readonly label: string;
  readonly parameters: readonly string[];
  readonly detail: string;
};

function procedure(analysis: Analysis, index: number): Procedure | undefined {
  const { tokens, text } = analysis;
  const token = tokens[index];
  if (
    token?.role !== 'procedure' ||
    token.before.prev !== 'dot' ||
    contextAt(analysis, token.start + 1).kind !== 'procedure'
  ) {
    return undefined;
  }

  const name = nameOf(text, token);
  const found = PROCEDURES.find((one) => one.name === name);
  if (found === undefined) {
    return undefined;
  }

  let columns = YIELDS[name];
  if (name === 'catalog') {
    let facet = '';
    let sense = false;
    for (let i = index + 1; i < tokens.length; i += 1) {
      const key = tokens[i];
      if (key?.role !== 'key' || key.before.frames.length !== 2) {
        continue;
      }

      const colon = adjacent(tokens, i, 1);
      const value = tokens[adjacent(tokens, colon, 1)];
      if (value === undefined) {
        break;
      }

      const option = nameOf(text, key);
      if (option === 'facet' && value.kind === 'string') {
        facet = text.slice(value.start + 1, value.end - 1).toLowerCase();
      } else if (option === 'sense') {
        sense = nameOf(text, value).toLowerCase() === 'true';
      }
    }

    if (facet === 'edgetypes') {
      columns = `type, src_kind, dst_kind, count, exact${sense ? ', inverse' : ''}`;
    } else if (facet === 'labelkeys') {
      columns = 'kind, label, count, exact';
    }
  }

  return {
    label: `${PREFIX}.${name}${found.arguments}`,
    parameters: found.arguments.slice(1, -1).split(', '),
    detail: `YIELD ${columns}`,
  };
}

/** The active argument is a position in the outer call. Only a comma at that
 * depth counts: options and roots can themselves be arbitrarily rich values. */
export function signatureOf({ text, offset }: EditorCompletionRequest) {
  const analysis = analyse(text);
  let call: Procedure | undefined;
  let activeParameter = 0;
  let previous = -1;
  for (const [index, token] of analysis.tokens.entries()) {
    if (token.start >= offset) {
      break;
    }

    if (token.kind === 'comment') {
      continue;
    }

    if (token.kind === 'punct' && token.before.clause === 'call') {
      if (token.before.frames.length === 0 && text.charAt(token.start) === '(') {
        call = procedure(analysis, previous);
        activeParameter = 0;
      } else if (token.after.frames.length === 0) {
        call = undefined;
      } else if (token.before.frames.length === 1 && text.charAt(token.start) === ',') {
        activeParameter += 1;
      }
    }

    previous = index;
  }

  return call === undefined
    ? undefined
    : { ...call, activeParameter: Math.min(activeParameter, call.parameters.length - 1) };
}

type Help = {
  readonly kindName: (token: string) => string;
  readonly catalog: GraphCatalogResult | undefined;
  readonly recording: GraphHistoryRecording | undefined;
  readonly joins: readonly Join[];
};

/** Resolve names only in the role the grammar assigned to them and from this
 * editor's own catalog. Nothing here issues a read. */
export function hoverOf(help: Help, { text, offset }: EditorCompletionRequest) {
  const analysis = analyse(text);
  const index = analysis.tokens.findIndex((one) => one.start <= offset && offset < one.end);
  const token = analysis.tokens[index];
  if (token === undefined || token.open) {
    return undefined;
  }

  const { start, end } = token;
  const name = nameOf(text, token);
  const show = (...lines: string[]) => ({ start, end, lines });
  const { catalog, kindName } = help;
  switch (token.role) {
    case 'type': {
      if (top(token.before) === 'node') {
        const entry = catalog?.types.find((one) => one.name === name);
        const type = help.recording?.types.find((one) => one.type === name);
        if (entry === undefined && type === undefined) {
          return undefined;
        }

        const count = entry === undefined ? '—' : grouped(entry.count);
        return show(
          `${kindName(name)} · ${count} · ${type === undefined ? '—' : typeStateLabel(type.state)}`,
        );
      }

      const entry = catalog?.relationships.find((one) => one.name === name);
      const pairs = pairsOf(help.joins.filter((one) => one.type === name));
      if (entry === undefined && pairs.length === 0) {
        return undefined;
      }

      const lines = pairs
        .slice(0, 5)
        .map(
          (pair) =>
            `${kindName(pair.from)} — ${kindName(pair.to)} · ${grouped(pair.count)}${pair.exact ? '' : '+'}`,
        );
      if (pairs.length > lines.length) {
        lines.push(`+${grouped(pairs.length - lines.length)}`);
      }

      return show(
        `${relationshipTitle(name)}${entry === undefined ? '' : ` · ${grouped(entry.count)}`}`,
        ...lines,
      );
    }

    case 'property':
    case 'key': {
      const context = contextAt(analysis, start + 1);
      if (context.kind !== 'property' && context.kind !== 'mapKey') {
        return undefined;
      }

      const edge = context.kind === 'property' && context.binding?.kind === 'rel';
      const testable = !edge && TESTABLE.includes(name);
      if (!testable && !(edge ? EDGE_PROPERTIES : RETURN_ONLY).includes(name)) {
        return undefined;
      }

      // A YIELD filter reads the returned row, not the pattern's index.
      const use =
        testable || token.before.clause === 'yieldWhere'
          ? LANGUAGE.testable
          : name === 'keys'
            ? LANGUAGE.membership
            : LANGUAGE.returnOnly;
      return show(`${name} · ${use}`);
    }

    case 'function': {
      const lower = name.toLowerCase();
      const fn = FUNCTIONS.find((one) => one.name.toLowerCase() === lower);
      return fn === undefined ? undefined : show(`${fn.name}${fn.arguments}`);
    }

    case 'procedure': {
      const call = procedure(analysis, index);
      return call === undefined ? undefined : show(call.label, call.detail);
    }

    case 'comment':
    case 'keyword':
    case 'number':
    case 'operator':
    case 'parameter':
    case 'plain':
    case 'string':
    case 'variable':
      return undefined;
  }
}
