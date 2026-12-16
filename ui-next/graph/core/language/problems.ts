import type { GraphDiagnostic } from '@omniviewdev/runtime/models';
import { LANGUAGE, STATEMENT } from '../../words';
import { utf16Column } from '../diagnostic';
import { kindHintsOf, quoted, withToken, type KindName } from '../names';
import { fixOf } from './fixes';

export type StatementProblem = {
  readonly code: string;
  readonly line: number;
  readonly column: number;
  /** UTF-16 offset in the draft (before its line endings were normalised for the host). */
  readonly offset: number | undefined;
  readonly fixes: ReadonlyArray<{ readonly label: string; readonly apply: () => string }>;
};

function caretAt(text: string, line: number, column: number): number {
  let start = 0;
  for (const end of text.matchAll(/\r\n?|\n/gu)) {
    if (line === 1) {
      break;
    }

    start = end.index + end[0].length;
    line -= 1;
  }

  return start + utf16Column(text.slice(start), column) - 1;
}

/** One row for the compiler's first fault. Only on success can a display name
 * be all that stands between the statement and the kind it meant to read. */
export function problemFor(text: string, diagnostic: GraphDiagnostic | null, kinds: readonly KindName[]): StatementProblem | undefined {
  if (diagnostic !== null) {
    const { line, column } = diagnostic;
    const code = diagnostic.code === undefined || diagnostic.code === '' ? STATEMENT.refused.title : diagnostic.code;
    const offset = line < 1 ? undefined : caretAt(text, line, column);
    const replacement = fixOf(text, code, offset ?? 0);
    const label = code === 'NO_ANCHOR' ? LANGUAGE.addLimit : LANGUAGE.useIn;
    return { code, line, column, offset, fixes: replacement === undefined ? [] : [{ label, apply: () => replacement }] };
  }

  const hint = kinds.length === 0 ? undefined : kindHintsOf(text, kinds)[0];
  const first = hint?.at[0];
  if (hint === undefined || first === undefined) {
    return undefined;
  }

  const before = text.slice(0, first.start).split(/\r\n?|\n/u);
  return {
    code: STATEMENT.note.kindTitle,
    line: before.length,
    column: Array.from(before.at(-1) ?? '').length + 1,
    offset: first.start,
    fixes: hint.kinds.map(({ token }) => ({ label: STATEMENT.note.use(quoted(token)), apply: () => withToken(text, hint, token) })),
  };
}
