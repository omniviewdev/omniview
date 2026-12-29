/**
 * The text of a masked field of several lines, as the field draws it and as the part edits it. A masked textarea cannot hold the secret: what a
 * textarea holds is its value in the accessibility tree (Chromium reports it as the field's value; a password field reports none), and a CSS mask
 * is paint only. So the field holds a bullet for each UTF-16 unit of the secret and the line breaks, which gives the person the shape of what they
 * typed (and a caret, a selection and scrolling that work), and the secret itself is held by the part, outside the page. An offset of the bullets is the
 * same offset in the secret, so a selection in one is a selection in the other.
 */
export const BULLET = '•';

/** What the field holds for `secret`: a bullet for each unit, and the line breaks themselves. */
export function bulletsOf(secret: string): string {
  let out = '';
  for (let index = 0; index < secret.length; index += 1) {
    out += secret.charCodeAt(index) === 10 ? '\n' : BULLET;
  }

  return out;
}

const isHigh = (code: number) => code >= 0xd800 && code < 0xdc00;
const isLow = (code: number) => code >= 0xdc00 && code < 0xe000;

/** `secret` with [from, to) replaced by `text`, where neither end splits a surrogate pair. Returns the new secret and where the caret goes. */
export function replaceRange(
  secret: string,
  from: number,
  to: number,
  text: string,
): { readonly secret: string; readonly caret: number } {
  let start = Math.max(0, Math.min(from, secret.length));
  let end = Math.max(start, Math.min(to, secret.length));
  if (start > 0 && isLow(secret.charCodeAt(start)) && isHigh(secret.charCodeAt(start - 1))) {
    start -= 1;
  }

  if (end < secret.length && isLow(secret.charCodeAt(end)) && isHigh(secret.charCodeAt(end - 1))) {
    end += 1;
  }

  return { secret: secret.slice(0, start) + text + secret.slice(end), caret: start + text.length };
}

const space = (text: string, index: number) => /\s/.test(text.charAt(index));

/**
 * The range a deletion takes out of `secret` for the `inputType` of a `beforeinput` event, from the selection [start, end]: the selection when there is
 * one, else a unit, a word or a line on the side the type names. `undefined` for a type that deletes nothing here.
 */
export function deletionRange(
  secret: string,
  start: number,
  end: number,
  inputType: string,
): readonly [number, number] | undefined {
  if (start !== end) {
    return [start, end];
  }

  const at = start;
  if (inputType === 'deleteContentBackward') {
    return at > 0 ? [at - 1, at] : undefined;
  }

  if (inputType === 'deleteContentForward') {
    return at < secret.length ? [at, at + 1] : undefined;
  }

  if (inputType === 'deleteWordBackward') {
    let from = at;
    while (from > 0 && space(secret, from - 1)) {
      from -= 1;
    }

    while (from > 0 && !space(secret, from - 1)) {
      from -= 1;
    }

    return from < at ? [from, at] : undefined;
  }

  if (inputType === 'deleteWordForward') {
    let to = at;
    while (to < secret.length && space(secret, to)) {
      to += 1;
    }

    while (to < secret.length && !space(secret, to)) {
      to += 1;
    }

    return to > at ? [at, to] : undefined;
  }

  if (inputType === 'deleteSoftLineBackward' || inputType === 'deleteHardLineBackward') {
    const from = secret.charAt(at - 1) === '\n' ? at - 1 : secret.lastIndexOf('\n', at - 1) + 1;
    return from < at ? [from, at] : undefined;
  }

  if (inputType === 'deleteSoftLineForward' || inputType === 'deleteHardLineForward') {
    const found = secret.indexOf('\n', at);
    const to = found === at ? at + 1 : found === -1 ? secret.length : found;
    return to > at ? [at, to] : undefined;
  }

  return undefined;
}
