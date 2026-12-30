// Tags and links at the end of a text that is still being written. What can still become one is held back, so that its address does not show as
// words. It has to look like one all the way, and has a length: words behind a `<` or a bracket are shown soon.
import { targetEnd } from './targets';

/** The characters of a title, a value or a name that can be waited for. */
export const LONGEST_HELD = 300;
/** The names without a value that a tag has before it is taken for words, such as `a <b and c is`. */
const MOST_BARE = 2;

/** 'held': it can still become one. A number: it is closed there. Undefined: it is none. */
export type Unfinished = 'held' | number | undefined;

const SPACE = /\s*/y;
const NAME = /[a-z_:][\w:.-]*/iy;
const EQUALS = /\s*=\s*/y;
/** An address or a mailbox in angle brackets, as far as it is written. */
const AUTOLINK = /<(?:[a-z][a-z\d+.-]{1,31}:|[\w.!#$%&'*+/=?^{|}~-]+@)[^\s<>]*/iy;
/** What an address is written with, however long it is, such as the data of a picture. */
const ADDRESS = /[!-~]*/y;
const BARE_VALUE = /[^\s"'=<>`]+/y;

/** The place behind a pattern that begins at `at`, or `at` when it does not. */
function behind(pattern: RegExp, text: string, at: number): number {
  const here = new RegExp(pattern);
  here.lastIndex = at;
  return here.test(text) ? here.lastIndex : at;
}

/** Reads the tag, the comment or the address that begins with the `<` at `start`. */
export function tagAt(text: string, start: number): Unfinished {
  if (text[start + 1] === '!') {
    // Nothing of a comment is drawn, so all of it waits.
    const close = text.startsWith('<!--', start) ? text.indexOf('-->', start + 2) : -1;
    return close >= 0
      ? close + 3
      : /^<!-{0,2}$|^<!--/.test(text.slice(start, start + 4))
        ? 'held'
        : undefined;
  }

  const address = behind(AUTOLINK, text, start);
  if (address > start) {
    return address === text.length ? 'held' : text[address] === '>' ? address + 1 : undefined;
  }

  let at = start + (text[start + 1] === '/' ? 2 : 1);
  if (at === text.length) {
    return 'held';
  }

  let named = behind(/[a-z][a-z\d-]*/iy, text, at);
  if (named === at) {
    return undefined;
  }

  for (let bare = 0; bare <= MOST_BARE;) {
    at = behind(SPACE, text, named);
    if (at === text.length || text.startsWith('/', at)) {
      return at >= text.length - 1 ? 'held' : text[at + 1] === '>' ? at + 2 : undefined;
    }

    if (text[at] === '>') {
      return at + 1;
    }

    const name = at;
    named = behind(NAME, text, at);
    // Each stands behind a space.
    if (named === name || !/\s/.test(text.charAt(name - 1))) {
      return undefined;
    }

    if (named === text.length) {
      return 'held';
    }

    at = behind(EQUALS, text, named);
    if (at === named) {
      bare += 1;
      continue;
    }

    const quote = text.charAt(at);
    if (quote === '"' || quote === "'") {
      const close = text.indexOf(quote, at + 1);
      if (close < 0) {
        const isAddress = /^(?:src|href)$/i.test(text.slice(name, name + 5).replace(/\W.*$/s, ''));
        return text.length - at <= LONGEST_HELD ||
          (isAddress && behind(/\S*/y, text, at) === text.length)
          ? 'held'
          : undefined;
      }

      named = close + 1;
    } else {
      named = behind(BARE_VALUE, text, at);
      if (named === text.length) {
        return 'held';
      }

      if (named === at) {
        return undefined;
      }
    }
  }

  return undefined;
}

/** Reads the address and the title of a link, in brackets that open at `start`. */
export function linkAt(text: string, start: number): Unfinished {
  let at = behind(SPACE, text, start + 1);
  if (text[at] === '<') {
    const end = behind(/[^<>\n]*/y, text, at + 1);
    if (end === text.length) {
      return behind(/\S*/y, text, at) === end || end - at <= LONGEST_HELD ? 'held' : undefined;
    }

    if (text[end] !== '>') {
      return undefined;
    }

    at = end + 1;
  } else {
    at = targetEnd(text, at);
  }

  const next = behind(SPACE, text, at);
  if (next === text.length) {
    return next - start <= LONGEST_HELD || behind(ADDRESS, text, start) >= at ? 'held' : undefined;
  }

  if (text[next] === ')') {
    return next;
  }

  const quote = text.charAt(next);
  if (next === at || !/["'(]/.test(quote)) {
    return undefined;
  }

  const close = text.indexOf(quote === '(' ? ')' : quote, next + 1);
  if (close < 0) {
    return text.length - next <= LONGEST_HELD ? 'held' : undefined;
  }

  const end = behind(SPACE, text, close + 1);
  return end === text.length ? 'held' : text[end] === ')' ? end : undefined;
}
