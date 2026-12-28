/** How much text a multi-line field holds: the lines it has and the bytes of its UTF-8 form, the unit a host limit is written in. */
export type TextSize = {
  /** The lines of the text: a text that ends in a line break does not have an empty last line. Empty text has none. */
  readonly lines: number;
  readonly bytes: number;
};

/** Counts `text` in one pass, without encoding it: a lone surrogate is three bytes, as the encoder writes it (U+FFFD). */
export function textSize(text: string): TextSize {
  let bytes = 0;
  let breaks = 0;
  for (let index = 0; index < text.length; index += 1) {
    const code = text.charCodeAt(index);
    if (code < 0x80) {
      bytes += 1;
      if (code === 10) {
        breaks += 1;
      }
    } else if (code < 0x800) {
      bytes += 2;
    } else if (
      code >= 0xd800 &&
      code < 0xdc00 &&
      index + 1 < text.length &&
      (text.charCodeAt(index + 1) & 0xfc00) === 0xdc00
    ) {
      bytes += 4;
      index += 1;
    } else {
      bytes += 3;
    }
  }

  return { lines: text === '' ? 0 : text.endsWith('\n') ? breaks : breaks + 1, bytes };
}

/** A text as a textarea holds it: every line ending is one line feed. */
export const normalised = (text: string): string =>
  text.replaceAll('\r\n', '\n').replaceAll('\r', '\n');

const count = (value: number) => value.toLocaleString('en-US');

/** The size line of a field: "3 lines, 1,204 bytes", or "3 lines, 1,204 of 65,536 bytes" against a limit, and "…, 4,464 over" past it. */
export function describeSize({ lines, bytes }: TextSize, maxBytes: number | undefined): string {
  const words = `${count(lines)} ${lines === 1 ? 'line' : 'lines'}`;
  if (maxBytes === undefined) {
    return `${words}, ${count(bytes)} ${bytes === 1 ? 'byte' : 'bytes'}`;
  }

  return `${words}, ${count(bytes)} of ${count(maxBytes)} bytes${bytes > maxBytes ? `, ${count(bytes - maxBytes)} over` : ''}`;
}

/**
 * Whether a paste of `text` over [from, to) of `current` would take the text past `maxBytes`, and if so the words that say it: the size of the paste, what the
 * text would be, and by how much it would pass. A paste that would is refused whole and never cut, because a key or a certificate that lost its end is worse than
 * none. `undefined` when it fits. Line endings count as the one line feed a textarea holds.
 */
export function pasteRefusal(
  current: string,
  from: number,
  to: number,
  text: string,
  maxBytes: number | undefined,
): string | undefined {
  if (maxBytes === undefined) {
    return undefined;
  }

  const pasted = textSize(normalised(text)).bytes;
  const result = textSize(current).bytes - textSize(current.slice(from, to)).bytes + pasted;
  return result > maxBytes
    ? `Paste refused: ${count(pasted)} ${pasted === 1 ? 'byte' : 'bytes'} would make ${count(result)} of ${count(maxBytes)} bytes, ${count(result - maxBytes)} over. Nothing was pasted.`
    : undefined;
}
