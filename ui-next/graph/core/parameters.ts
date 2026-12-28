import type { GraphDiagnostic } from '@omniviewdev/runtime/models';
import { STATEMENT } from '../words';
import { tokensOf } from './names';

/** The spelling of each value in the tab. The host gets the JSON values, not these drafts. */
export type Drafts = Readonly<Record<string, string>>;
export type Parameter = { readonly name: string; readonly start: number };
const NONE: readonly Parameter[] = [];
const PARAMETER_BYTES = 16 * 1024;

/** First use in the statement. A dollar in a string, a comment or a backtick name is not a parameter. */
export function parametersOf(text: string): readonly Parameter[] {
  if (!text.includes('$')) {
    return NONE;
  }

  const seen = new Set<string>();
  const parameters: Parameter[] = [];
  for (const { kind, value, start } of tokensOf(text)) {
    if (kind === 'other' && value.startsWith('$') && value.length > 1 && !seen.has(value)) {
      seen.add(value);
      parameters.push({ name: value.slice(1), start });
    }
  }

  return parameters;
}

/** A name like `constructor` must be bound by the person, never by the prototype. */
export const draftOf = (drafts: Drafts, name: string): string =>
  Object.hasOwn(drafts, name) ? (drafts[name] ?? '') : '';

type Bindings =
  | { readonly ok: true; readonly params?: Readonly<Record<string, unknown>> }
  | { readonly ok: false; readonly diagnostic: GraphDiagnostic; readonly parameter?: string };

/** The same place a diagnostic of the host uses: line and column in code points, starting at one. */
function refused(text: string, { name, start }: Parameter, message: string): Bindings {
  const lines = text.slice(0, start).split('\n');
  const line = lines.length;
  const column = Array.from(lines.at(-1) ?? '').length + 1;
  return {
    ok: false,
    parameter: name,
    diagnostic: {
      message,
      line,
      column,
      endLine: line,
      endColumn: column + 1 + Array.from(name).length,
    },
  };
}

class UnsafeInteger extends RangeError {}

/** A transport would replace infinity with null or silently send a different integer. Inspect nested values too. */
function checkedValue(_key: string, value: unknown): unknown {
  if (typeof value === 'number') {
    if (!Number.isFinite(value)) {
      throw new SyntaxError(STATEMENT.parameters.json);
    }

    if (Number.isInteger(value) && !Number.isSafeInteger(value)) {
      throw new UnsafeInteger();
    }
  }

  return value;
}

function parseDraft(
  json: string,
):
  | { readonly ok: true; readonly value: unknown }
  | { readonly ok: false; readonly message: (name: string) => string } {
  try {
    return { ok: true, value: JSON.parse(json, checkedValue) as unknown };
  } catch (error) {
    if (!(error instanceof SyntaxError || error instanceof RangeError)) {
      throw error;
    }

    return {
      ok: false,
      message:
        error instanceof UnsafeInteger ? STATEMENT.parameters.unsafe : STATEMENT.parameters.invalid,
    };
  }
}

/** Bound the tab's overflow, not the text being edited. When escapes or whitespace alone exceed the allowance,
 * keep each complete value independently. A missing or unfinished sibling must not discard another value. */
export function keptDrafts(
  drafts: Drafts,
  entries: ReadonlyArray<readonly [string, string]>,
): Drafts {
  if (entries.reduce((size, [, json]) => size + json.length, 0) <= PARAMETER_BYTES) {
    return drafts;
  }

  const kept = Object.create(null) as Record<string, string>;
  let remaining = PARAMETER_BYTES;
  for (const [name, json] of entries) {
    const parsed = parseDraft(json);
    if (parsed.ok) {
      const compact = JSON.stringify(parsed.value);
      if (compact.length <= remaining) {
        kept[name] = compact;
        remaining -= compact.length;
      }
    }
  }

  // Incomplete drafts can use the space left by the complete ones.
  for (const [name, json] of entries) {
    if (!Object.hasOwn(kept, name) && json.length <= remaining) {
      kept[name] = json;
      remaining -= json.length;
    }
  }

  return kept;
}

/** Bind only the names this text uses. Measure the object as it will be sent, including the keys and JSON punctuation. */
export function bindingsOf(
  text: string,
  drafts: Drafts,
  parameters = parametersOf(text),
): Bindings {
  if (parameters.length === 0) {
    return { ok: true };
  }

  const params = Object.create(null) as Record<string, unknown>;
  for (const parameter of parameters) {
    const { name } = parameter;
    const json = draftOf(drafts, name);
    if (json.trim() === '') {
      return refused(text, parameter, STATEMENT.parameters.missing(name));
    }

    const parsed = parseDraft(json);
    if (!parsed.ok) {
      return refused(text, parameter, parsed.message(name));
    }

    params[name] = parsed.value;
  }

  if (new TextEncoder().encode(JSON.stringify(params)).length > PARAMETER_BYTES) {
    return { ok: false, diagnostic: { message: STATEMENT.parameters.tooLong, line: 0, column: 0 } };
  }

  return { ok: true, params };
}
