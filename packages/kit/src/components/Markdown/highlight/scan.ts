import { MOST_IN_LINE, MOST_PIECES } from '../engine/limits';
import { rulesOf, type Role, type Rule } from './languages';

export type Token = { readonly role: Role | undefined; readonly text: string };
/** Tokens that are drawn together. One that is whole stays the same object while the code grows. */
export type Run = {
  readonly start: number;
  readonly end: number;
  readonly tokens: readonly Token[];
};
/** Reads code that can grow at its end. */
export type Scan = { readonly read: (code: string) => readonly Run[] };

const RUN = 64;
const compiled = new Map<readonly Rule[], RegExp>();

/** One pattern for all rules, tried in order, and then a character that is nothing. */
function patternOf(rules: readonly Rule[]): RegExp {
  let pattern = compiled.get(rules);
  if (pattern === undefined) {
    pattern = new RegExp(`${rules.map(([source]) => `(${source})`).join('|')}|\\s+|[^\\s]`, 'gm');
    compiled.set(rules, pattern);
  }

  return pattern;
}

function roleOf(rules: readonly Rule[], match: RegExpExecArray, text: string): Role | undefined {
  for (let index = 0; index < rules.length; index += 1) {
    if (match[index + 1] !== undefined) {
      const role = rules[index]![1];
      return typeof role === 'function'
        ? role(match[0], text, match.index, match.index + match[0].length)
        : role;
    }
  }

  return undefined;
}

/** How many coloured pieces the last line of some runs has so far. */
function colouredAtEnd(runs: readonly Run[]): number {
  let coloured = 0;
  for (const { tokens } of runs.toReversed()) {
    for (const { role, text } of tokens.toReversed()) {
      coloured += role === undefined ? 0 : 1;
      if (text.includes('\n') || coloured >= MOST_IN_LINE) {
        return coloured;
      }
    }
  }

  return coloured;
}

/** The colouring of one piece of code, or undefined for a language that is not known. */
export function scanOf(language: string): Scan | undefined {
  const rules = rulesOf(language);
  if (rules === undefined) {
    return undefined;
  }

  const pattern = patternOf(rules);
  let code: string | undefined;
  let runs: readonly Run[] = [];
  return {
    read(text) {
      if (text === code) {
        return runs;
      }

      // The last line can read otherwise once there is more of it; what stands before it cannot.
      const line = code !== undefined && text.startsWith(code) ? code.lastIndexOf('\n') : 0;
      const next = runs.filter(({ end }) => end <= line);
      let start = next.at(-1)?.end ?? 0;
      let tokens: Token[] = [];
      let plain = '';
      const flush = () => {
        if (plain !== '') {
          tokens.push({ role: undefined, text: plain });
          plain = '';
        }
      };

      const close = (end: number) => {
        flush();
        if (tokens.length > 0) {
          next.push({ start, end, tokens });
          tokens = [];
          start = end;
        }
      };

      let inLine = colouredAtEnd(next);
      const isFull = () => next.length * RUN >= MOST_PIECES;
      let at = start;
      pattern.lastIndex = at;
      while (!isFull()) {
        const match = pattern.exec(text);
        if (match === null) {
          break;
        }

        const role = roleOf(rules, match, text);
        at = pattern.lastIndex;
        if (match[0].includes('\n')) {
          inLine = 0;
        }

        if (role === undefined || inLine >= MOST_IN_LINE) {
          plain += match[0];
        } else {
          inLine += 1;
          flush();
          tokens.push({ role, text: match[0] });
          if (tokens.length >= RUN) {
            close(at);
          }
        }
      }

      if (isFull()) {
        plain = text.slice(at);
      }

      close(text.length);
      code = text;
      runs = next;
      return runs;
    },
  };
}
