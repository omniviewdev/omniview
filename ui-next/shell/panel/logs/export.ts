import type { LogTimestamps, LogViewRow, LogViewRows } from '@omniviewdev/kit';
import type { FileSink } from './save';

// Export (LOGS-MS 4.5, D12): the rows the Logs tool's Copy would write, as a file. Which rows: the kit's `LogViewControls.rows()`, which are the rows of the list as Copy writes them (the level filter and the sources the reader hides apply;
// a search narrows nothing; a marker row and the row of dropped lines are rows), the whole buffer and not the window, with what the ordering stage still holds let go first. Text is a line a row, as Copy writes it, in the clock the rows show;
// JSON is an object a line. Either file ends with a line feed. The write is a chunk of rows at a time with a turn of the event loop given up between two chunks: a chunk ends at a thousand rows or about a million characters, whichever comes first, and a
// row longer than that goes alone, so that a log of 100,000 lines is a hundred strings of a thousand rows and a log of lines of a mebibyte is a string of one line each, never one string of the lot in one task. Pure but for the sink and the turn the caller gives it.

export type ExportFormat = 'text' | 'json';

type ExportFormatInfo = {
  /** What the menu says. */
  readonly label: string;
  /** The extension of the file, with no dot. */
  readonly extension: string;
  /** The type of the file. */
  readonly type: string;
};

export const EXPORT_FORMATS: Readonly<Record<ExportFormat, ExportFormatInfo>> = {
  text: { label: 'Text', extension: 'log', type: 'text/plain;charset=utf-8' },
  json: { label: 'JSON lines', extension: 'jsonl', type: 'application/x-ndjson' },
};

/** The most rows written between two turns of the event loop: a thousand rows of ordinary lines is a string of about 150 KB and a millisecond or two of work. */
export const EXPORT_CHUNK_ROWS = 1000;

/**
 * About how many characters a chunk holds at most, when its rows are long: a chunk ends when the next row would take it past this, so that the work between two turns is bounded by what a row says and not by how many rows there are (a thousand
 * lines of a mebibyte are a gibibyte, which is more than an engine can make one string of: V8's longest is 512 Mi characters). A row longer than this is a chunk of its own, and the only one over it.
 */
export const EXPORT_CHUNK_CHARS = 1_000_000;

/** The most bytes (of UTF-8) of the session's title in the name of the file: with the time and the extension after it the name stays under the 255 bytes that a Linux file name and most file systems allow. */
const TITLE_MAX_BYTES = 200;

/** The names Windows keeps for devices: its stem is the part before the first dot, in any case, and with or without an extension. The superscript digits are the ones it also takes (and the rest of them, which cost nothing). */
const WINDOWS_DEVICE =
  /^(?:con|prn|aux|nul|(?:com|lpt)[0-9\u00B9\u00B2\u00B3\u2070\u2074-\u2079])(?:\.|$)/i;

const utf8Length = (point: string): number => {
  const code = point.codePointAt(0) ?? 0;
  if (code < 0x80) {
    return 1;
  }

  if (code < 0x800) {
    return 2;
  }

  return code < 0x10000 ? 3 : 4;
};

/** The first code points of the text that are at most this many bytes of UTF-8, never a part of one. */
function cutBytes(text: string, max: number): string {
  let bytes = 0;
  let end = 0;
  for (const point of text) {
    bytes += utf8Length(point);
    if (bytes > max) {
      break;
    }

    end += point.length;
  }

  return text.slice(0, end);
}

/**
 * The name of the file: the session's title, a dash, the UTC time of the export (`2026-12-02T03-01-02Z`, with dashes where the colons of the time are, which no file system takes in a name) and the extension of the format. The title keeps
 * its letters, marks and numbers of any script, dots, dashes and underscores; every other run of characters (a slash, a colon, a quote, a space, a control character, a mark that steers text) is one dash, and no dot or dash begins or ends it, so
 * the name cannot reach another folder. The title is cut to 200 bytes of UTF-8 at a code point, and one that Windows keeps as a device (`con`, `prn`, `aux`, `nul`, `com0` to `com9`, `lpt0` to `lpt9`, with or without an extension) has an underscore before
 * it. A title with nothing to keep is `logs`.
 */
export function exportFileName(title: string, at: Date, format: ExportFormat): string {
  const stamp = `${at.toISOString().slice(0, 19).replaceAll(':', '-')}Z`;
  const clean = title
    .normalize('NFC')
    .replace(/[^\p{L}\p{M}\p{N}._-]+/gu, '-')
    .replace(/-{2,}/g, '-')
    .replace(/^[-.]+|[-.]+$/g, '');
  const kept = cutBytes(WINDOWS_DEVICE.test(clean) ? `_${clean}` : clean, TITLE_MAX_BYTES).replace(
    /[-.]+$/,
    '',
  );
  return `${kept === '' ? 'logs' : kept}-${stamp}.${EXPORT_FORMATS[format].extension}`;
}

/**
 * A row of the JSON file: the time the feed gave the line, its level, its source and the full name of it, the values the listing gave it, and the text, in that order; what a row does not have (a line with no time or level, a row that names
 * no source) is null. The log engine's own rows (a line the feed flagged as its own, a marker, the row of dropped lines) have `origin: "system"` after the rest. One line: the text's line feeds are escaped, and so are the two separators
 * that some tools break a line at (U+2028, U+2029).
 */
export function jsonLine(row: LogViewRow): string {
  return JSON.stringify({
    time: row.time === '' ? null : row.time,
    level: row.level ?? null,
    source: row.source === '' ? null : row.source,
    label: row.label === '' ? null : row.label,
    labels: row.labels,
    text: row.text,
    ...(row.system ? { origin: 'system' } : {}),
  })
    .replaceAll('\u2028', '\\u2028')
    .replaceAll('\u2029', '\\u2029');
}

const plural = (count: number, word: string): string =>
  `${count.toLocaleString('en-US')} ${word}${count === 1 ? '' : 's'}`;

/** What the strip says while an export runs: how many lines it has, in what, and how far it is. */
export const exportingNote = (lines: number, format: ExportFormat, percent: number): string =>
  `Exporting ${plural(lines, 'line')} as ${format === 'json' ? 'JSON' : 'text'}… ${String(percent)}%`;

/** What the strip says when the file is whole: how many lines, and its name. */
export const exportedNote = (lines: number, name: string): string =>
  `Exported ${plural(lines, 'line')} as ${name}.`;

/** What the strip says when the file could not be saved, with the reason as one sentence. */
export function exportFailedNote(reason: string): string {
  const why = reason.trim().replace(/\.+$/, '');
  return why === '' ? 'Could not export the log.' : `Could not export the log: ${why}.`;
}

/** What a row of the text file adds to what it says (its text and the name of its source): the clock, the level padded to five, the separators and the line feed. */
const TEXT_ROW_CHARS = 24;
/** What an object of the JSON file adds to what its row says (the text, the source, the name, the time and the values of the dimensions): the keys, the quotes and the braces, and the line feed. */
const JSON_ROW_CHARS = 76;

/**
 * About how many characters the file of these rows will have, for a save route that has to know before it begins (see `SaveRoute`): the lengths of what each row says, plus a number for what its format puts around them, summed over every row without
 * making the text of one. An estimate: the file's own length is what it is when it is written.
 */
export function estimateChars(rows: LogViewRows, format: ExportFormat): number {
  let chars = 0;
  for (let from = 0; from < rows.length; from += EXPORT_CHUNK_ROWS) {
    for (const row of rows.read(from, from + EXPORT_CHUNK_ROWS)) {
      chars +=
        format === 'text'
          ? row.text.length + row.label.length + TEXT_ROW_CHARS
          : row.text.length +
            row.label.length +
            row.source.length +
            row.time.length +
            labelsChars(row.labels) +
            JSON_ROW_CHARS;
    }
  }

  return chars;
}

/** The characters the values of a source's dimensions make in the JSON file: each key and value in quotes, with the colon and the comma. */
function labelsChars(labels: Readonly<Record<string, string>>): number {
  let chars = 0;
  for (const [key, value] of Object.entries(labels)) {
    chars += key.length + value.length + 6;
  }

  return chars;
}

export type WriteRows = {
  /** The rows of the list, fixed (`LogViewControls.rows()`). */
  readonly rows: LogViewRows;
  readonly format: ExportFormat;
  /** The clock a text row carries: the one the rows show. */
  readonly timestamps: LogTimestamps;
  /** The file. */
  readonly sink: FileSink;
  /** Gives up the turn of the event loop. */
  readonly yieldTurn: () => Promise<void>;
  /** Told after each chunk how many rows are written of how many. */
  readonly onProgress?: ((done: number, total: number) => void) | undefined;
  /** The most rows of a chunk. */
  readonly chunk?: number | undefined;
  /** About the most characters of a chunk. */
  readonly chars?: number | undefined;
  /** Told when the file is no longer wanted (the session it is of went away): the write stops at the next chunk, saves nothing and lets go of what it took. */
  readonly signal?: AbortSignal | undefined;
};

/** The text of each row of the file, one row at a time: a text row as Copy writes it, an object of the JSON file for a row. The rows of the kit are read a window at a time (a row of the JSON file is made from the row it reads, which holds the strings it has), and a text row is asked for alone, so that no string is ever of more rows than one. */
function* piecesOf(
  rows: LogViewRows,
  format: ExportFormat,
  timestamps: LogTimestamps,
): Generator<string> {
  for (let from = 0; from < rows.length; from += EXPORT_CHUNK_ROWS) {
    const to = Math.min(rows.length, from + EXPORT_CHUNK_ROWS);
    if (format === 'text') {
      for (let index = from; index < to; index += 1) {
        yield rows.text(index, index + 1, timestamps);
      }
    } else {
      for (const row of rows.read(from, to)) {
        yield jsonLine(row);
      }
    }
  }
}

/** A part of the file, and how many rows of the log the file holds up to the end of it. */
type Chunk = { readonly part: string; readonly to: number };

/**
 * The parts of the file in order: each row's text is joined to the rows before it until the next one would take the part past `chars` characters or `limit` rows, and then the part is let go with its line feed at the end. A row that does not fit
 * the part it comes to starts the next one (which it fills alone when it is longer than `chars`); it was made once, and is not made again.
 */
function* chunksOf(pieces: Iterable<string>, limit: number, chars: number): Generator<Chunk> {
  let held: string[] = [];
  let size = 0;
  let done = 0;
  for (const piece of pieces) {
    if (held.length > 0 && (held.length >= limit || size + piece.length + 1 > chars)) {
      yield { part: `${held.join('\n')}\n`, to: done };
      held = [];
      size = 0;
    }

    held.push(piece);
    size += piece.length + 1;
    done += 1;
  }

  if (held.length > 0) {
    yield { part: `${held.join('\n')}\n`, to: done };
  }
}

/** Throws once the log has said that what it gave may no longer be shown: a file of it is given up, what was written of it too (`FileSink.abort`). */
function shown(rows: LogViewRows): void {
  if (rows.revoked()) {
    throw new Error('These logs may no longer be shown.');
  }
}

/**
 * Writes the rows to the sink a chunk at a time and ends the file. A turn of the event loop is given up between two chunks and not after the last. Each chunk's rows are let go of (`LogViewRows.release`) once the sink has the chunk, so that
 * a slow export holds only the rows it has still to write, and not the lines the view evicted since it began. The sink is told to let go when a write or the end fails, and the error is the caller's. Answers the name the file was saved
 * under, which the sink says (nothing when the person turned the file down at the end).
 */
export async function writeRows({
  rows,
  format,
  timestamps,
  sink,
  yieldTurn,
  onProgress,
  chunk = EXPORT_CHUNK_ROWS,
  chars = EXPORT_CHUNK_CHARS,
  signal,
}: WriteRows): Promise<string | undefined> {
  try {
    for (const { part, to } of chunksOf(piecesOf(rows, format, timestamps), chunk, chars)) {
      signal?.throwIfAborted();
      shown(rows);
      await sink.write(part);
      // The first `to` rows are in the sink now; the row at `to` has been read already (its part's text is made) and is let go of with the next part.
      rows.release(to);
      onProgress?.(to, rows.length);
      if (to < rows.length) {
        await yieldTurn();
      }
    }

    // The end of the file is where nothing is saved after the file was given up: the abort may have come while the last chunk was written, or while the turn was given up.
    signal?.throwIfAborted();
    shown(rows);
    return await sink.finish();
  } catch (error) {
    sink.abort();
    throw error;
  }
}
