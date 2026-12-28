import { analyse } from './context';

/** Format the clauses the grammar found, not words that happen to spell them.
 * Leave other line breaks alone: they can end a comment or change lookahead.
 * Even an unfinished string, name or comment keeps its trailing whitespace. */
export function formatStatement(text: string): string {
  let result = '';
  let end = 0;
  let keyword = false;
  for (const token of analyse(text).tokens) {
    const word = text.slice(token.start, token.end);
    const next = token.role === 'keyword';
    const written = next ? word.toUpperCase() : word;
    if (end > 0) {
      if (next && written === 'AND') {
        result += '\n  ';
      } else if (
        next &&
        token.before.clause !== token.after.clause &&
        token.after.clause !== 'asOf'
      ) {
        result += '\n';
      } else {
        const gap = text.slice(end, token.start);
        if (/[\r\n]/u.test(gap)) {
          result += gap;
        } else if (gap !== '' || (keyword && word === '(')) {
          result += ' ';
        }
      }
    }

    result += written;
    keyword = next;
    end = token.end;
  }

  return result;
}
