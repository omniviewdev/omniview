/** What a stored value is read as: the text to show, what a copy puts on the clipboard, and its size in bytes when the bytes are known. */
export type Read = {
  /** The text to show. Absent: the bytes are not text, and the part says their size instead of showing them. */
  readonly text: string | undefined;
  /** What Copy writes: the text when there is text, else the value as it was given (base64). */
  readonly copy: string;
  /** The bytes the value is made of, when it was given as base64 and decodes. */
  readonly bytes: number | undefined;
};

/** How a value is given: as the text itself, or as base64 of its bytes. */
export type SensitiveValueEncoding = 'text' | 'base64';

const UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB'] as const;

/** A size in bytes in the units of a computer's memory: whole bytes under a kibibyte, then one decimal that is dropped when it is zero ("32 B", "1.5 KiB", "1 MiB"). */
export function bytesText(bytes: number): string {
  if (bytes < 1024) {
    return `${String(Math.trunc(bytes))} B`;
  }

  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024;
    unit += 1;
  }

  // One decimal can round a number up to 1024, which the next unit writes as 1.
  let shown = Math.round(value * 10) / 10;
  if (shown >= 1024 && unit < UNITS.length - 1) {
    shown = Math.round((shown / 1024) * 10) / 10;
    unit += 1;
  }

  return `${String(shown)} ${UNITS[unit] ?? 'B'}`;
}

/** The bytes a base64 text stands for, or nothing when it is not base64. */
function bytesOf(encoded: string): Uint8Array | undefined {
  try {
    return Uint8Array.from(atob(encoded), (character) => character.charCodeAt(0));
  } catch {
    return undefined;
  }
}

/**
 * Whether a text holds only what a person reads: no control character but the tab and the line breaks (C0, DEL and C1), and no bidirectional control (embeddings, overrides and isolates): those reorder what the
 * screen shows, so that it would not be what Copy writes.
 */
function isReadable(text: string): boolean {
  for (let index = 0; index < text.length; index += 1) {
    const code = text.charCodeAt(index);
    if (code < 0x20 ? code !== 0x09 && code !== 0x0a && code !== 0x0d : (code >= 0x7f && code <= 0x9f) || (code >= 0x202a && code <= 0x202e) || (code >= 0x2066 && code <= 0x2069)) {
      return false;
    }
  }

  return true;
}

/** The text that bytes are, when they are UTF-8 and readable; a byte order mark is kept, so that what is copied is the stored bytes. */
function textOf(bytes: Uint8Array): string | undefined {
  try {
    const text = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(bytes);
    return isReadable(text) ? text : undefined;
  } catch {
    return undefined;
  }
}

/**
 * What a value that was asked for is, to show and to copy. As text it is itself. As base64 it is the bytes the text stands for: shown when they are readable UTF-8 text, and otherwise not shown, with its size said instead
 * and the base64 text as what a copy writes (the bytes are not text, so there is no text to copy). A string that is not base64 has no bytes to count and is copied as it came.
 */
export function readValue(value: string, encoding: SensitiveValueEncoding): Read {
  if (encoding === 'text') {
    return { text: value, copy: value, bytes: undefined };
  }

  const bytes = bytesOf(value);
  if (bytes === undefined) {
    return { text: undefined, copy: value, bytes: undefined };
  }

  const text = textOf(bytes);
  return text === undefined ? { text: undefined, copy: value, bytes: bytes.length } : { text, copy: text, bytes: bytes.length };
}
