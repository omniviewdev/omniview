import type { LogViewRow, LogViewRows } from '@omniviewdev/kit';
import { describe, expect, it, vi } from 'vitest';
import {
  EXPORT_CHUNK_CHARS,
  EXPORT_CHUNK_ROWS,
  EXPORT_FORMATS,
  exportFailedNote,
  exportFileName,
  exportedNote,
  exportingNote,
  jsonLine,
  writeRows,
} from './export';
import type { FileSink } from './save';

// Export (LOGS-MS 4.5, D12): the rows Copy would write, written as a file in chunks. What is asserted here is the file's name, the words of its two formats, and how it is written: a chunk at a time, a turn of the event loop given up between
// two chunks, so that 100,000 lines never make one string in one task; and what is left of a write that fails. Pure: the rows are a stand-in for the kit's, and the sink is the test's.

const AT = new Date('2026-12-02T03:01:02.456Z');

/** What a line of the JSON file says, as plain data. */
const parse = (line: string): Record<string, unknown> => {
  const parsed: unknown = JSON.parse(line);
  if (typeof parsed !== 'object' || parsed === null) {
    throw new Error('a line of the JSON file is not an object');
  }

  return Object.fromEntries(Object.entries(parsed));
};

const row = (over: Partial<LogViewRow> = {}): LogViewRow => ({
  time: '2024-01-15T10:30:00.123Z',
  level: 'info',
  source: 'a',
  label: 'Orders A',
  labels: { unit: 'u1' },
  text: 'hello',
  system: false,
  ...over,
});

type Counted = LogViewRows & { readonly asked: Array<readonly [number, number]> };

/**
 * The rows of a log of `count` lines, made as the kit's are: a slice at a time, each line named by its number, and a row that was let go of (`release`, which says so in `log`) reads as no row, as the kit's does, so a writer that lets go of
 * a row it has not written loses it from the file.
 */
function fakeRows(count: number, log: string[] = []): Counted {
  const asked: Array<readonly [number, number]> = [];
  let released = 0;
  return {
    asked,
    length: count,
    lines: count,
    text: (from, to, timestamps = 'local') => {
      asked.push([from, to]);
      const first = Math.max(from, released);
      return Array.from(
        { length: Math.max(0, Math.min(to, count) - first) },
        (_, index) => `${timestamps} line ${String(first + index)}`,
      ).join('\n');
    },
    read: (from, to) => {
      asked.push([from, to]);
      const first = Math.max(from, released);
      return Array.from({ length: Math.max(0, Math.min(to, count) - first) }, (_, index) =>
        row({ text: `line ${String(first + index)}` }),
      );
    },
    release: (to) => {
      log.push(`release ${String(to)}`);
      released = Math.max(released, Math.min(to, count));
    },
    revoked: () => false,
  };
}

/** The rows of a log whose lines say the texts given: each is one row, the text of a row is the text it says, and a range is the rows of it joined by line feeds, as the kit's are. A row let go of reads as none, and `log` says each release. */
function sizedRows(texts: readonly string[], log: string[] = []): LogViewRows {
  let released = 0;
  return {
    length: texts.length,
    lines: texts.length,
    text: (from, to) => texts.slice(Math.max(from, released), to).join('\n'),
    read: (from, to) => texts.slice(Math.max(from, released), to).map((text) => row({ text })),
    release: (to) => {
      log.push(`release ${String(to)}`);
      released = Math.max(released, Math.min(to, texts.length));
    },
    revoked: () => false,
  };
}

/** A sink that keeps what it is given, in order, with the events that said how: a write, a turn given up, the end. */
function recorder(): {
  readonly sink: FileSink;
  readonly parts: string[];
  readonly events: string[];
  readonly yieldTurn: () => Promise<void>;
} {
  const parts: string[] = [];
  const events: string[] = [];
  return {
    parts,
    events,
    sink: {
      write: (part) => {
        parts.push(part);
        events.push('write');
      },
      finish: async () => {
        events.push('finish');
        return Promise.resolve('saved.log');
      },
      abort: () => {
        events.push('abort');
      },
    },
    yieldTurn: async () => {
      events.push('yield');
      return Promise.resolve();
    },
  };
}

describe('the name of the file', () => {
  it("is the session's title, the UTC time of the export and the extension of the format: .log for text, .jsonl for JSON", () => {
    expect(exportFileName('orders-api/app', AT, 'text')).toBe(
      'orders-api-app-2026-12-02T03-01-02Z.log',
    );
    expect(exportFileName('orders-api/app', AT, 'json')).toBe(
      'orders-api-app-2026-12-02T03-01-02Z.jsonl',
    );
  });

  it('is the time in UTC whatever the zone of the machine: the day does not move', () => {
    expect(exportFileName('x', new Date('2026-12-02T23:59:59.999Z'), 'text')).toBe(
      'x-2026-12-02T23-59-59Z.log',
    );
    expect(exportFileName('x', new Date('2026-12-03T00:00:00.000Z'), 'text')).toBe(
      'x-2026-12-03T00-00-00Z.log',
    );
  });

  it('is made of letters, numbers, dots, dashes and underscores only: a path, a quote, a colon or a space in the title is a dash', () => {
    expect(exportFileName('  my "unit": <a|b>?*  ', AT, 'text')).toBe(
      'my-unit-a-b-2026-12-02T03-01-02Z.log',
    );
    expect(exportFileName('a/b\\c:d', AT, 'text')).toBe('a-b-c-d-2026-12-02T03-01-02Z.log');
  });

  it('cannot reach another folder: no slash is left, and no dot or dash begins or ends the title', () => {
    expect(exportFileName('../../etc/passwd', AT, 'text')).toBe(
      'etc-passwd-2026-12-02T03-01-02Z.log',
    );
    expect(exportFileName('...hidden...', AT, 'text')).toBe('hidden-2026-12-02T03-01-02Z.log');
  });

  it('keeps the letters of any script, and drops the marks that steer text and what a control character is', () => {
    expect(exportFileName('Überprüfung Ω', AT, 'text')).toBe(
      'Überprüfung-Ω-2026-12-02T03-01-02Z.log',
    );
    expect(exportFileName('a\u202Eb\u0000c\nd', AT, 'text')).toBe(
      'a-b-c-d-2026-12-02T03-01-02Z.log',
    );
  });

  it('is `logs` when the title has nothing to keep', () => {
    expect(exportFileName('', AT, 'text')).toBe('logs-2026-12-02T03-01-02Z.log');
    expect(exportFileName('///', AT, 'json')).toBe('logs-2026-12-02T03-01-02Z.jsonl');
  });

  it('keeps a long title to 200 bytes of UTF-8, and the time and the extension after it', () => {
    const name = exportFileName('p'.repeat(300), AT, 'text');
    expect(name).toBe(`${'p'.repeat(200)}-2026-12-02T03-01-02Z.log`);
  });

  it('cuts at a code point and never inside one: a title of three-byte letters or of letters outside the basic plane is cut to the last whole one that fits in 200 bytes, so that the file name is under the 255 bytes of a Linux file name', () => {
    const bytes = (text: string): number => new TextEncoder().encode(text).length;
    const katakana = exportFileName('ポ'.repeat(120), AT, 'text');
    expect(katakana).toBe(`${'ポ'.repeat(66)}-2026-12-02T03-01-02Z.log`);
    expect(bytes(katakana)).toBeLessThanOrEqual(255);
    const astral = exportFileName('𝒜'.repeat(120), AT, 'json');
    expect(astral).toBe(`${'𝒜'.repeat(50)}-2026-12-02T03-01-02Z.jsonl`);
  });

  it('does not end the title with a dash or a dot that the cut left at its end', () => {
    expect(exportFileName(`${'p'.repeat(199)}-q`, AT, 'text')).toBe(
      `${'p'.repeat(199)}-2026-12-02T03-01-02Z.log`,
    );
  });

  it('puts an underscore before a title that Windows takes as a device, whatever its case, with an extension or not: con, prn, aux, nul, com0 to com9, lpt0 to lpt9 and their superscript-digit forms', () => {
    const stamp = '2026-12-02T03-01-02Z';
    for (const title of [
      'con',
      'CON',
      'Prn',
      'aux',
      'nul',
      'NUL.x',
      'nul.tar.gz',
      'com0',
      'com1',
      'COM9.txt',
      'lpt0',
      'lpt5',
      'LPT9',
      'com¹',
      'COM²',
      'lpt³',
      'com⁴',
      'lpt⁹',
    ]) {
      expect(exportFileName(title, AT, 'text')).toBe(`_${title}-${stamp}.log`);
    }
  });

  it('leaves a title alone that only begins like a device: its stem is not the device', () => {
    const stamp = '2026-12-02T03-01-02Z';
    for (const title of [
      'console',
      'com10',
      'com',
      'lpt',
      'nully',
      'auxiliary',
      'a.con',
      'x-nul',
      'com1x',
    ]) {
      expect(exportFileName(title, AT, 'text')).toBe(`${title}-${stamp}.log`);
    }
  });
});

describe('the formats', () => {
  it('say their words and what their file is: Text is a .log of text, JSON a .jsonl of JSON lines', () => {
    expect(
      Object.entries(EXPORT_FORMATS).map(([id, format]) => [id, format.label, format.extension]),
    ).toEqual([
      ['text', 'Text', 'log'],
      ['json', 'JSON lines', 'jsonl'],
    ]);
    expect(EXPORT_FORMATS.text.type).toMatch(/^text\/plain/);
    expect(EXPORT_FORMATS.json.type).toBe('application/x-ndjson');
  });
});

describe('a line of the JSON file', () => {
  it('is one object with the time, the level, the source, its full name, the values of its dimensions and the text, in that order', () => {
    const line = jsonLine(row());
    expect(parse(line)).toEqual({
      time: '2024-01-15T10:30:00.123Z',
      level: 'info',
      source: 'a',
      label: 'Orders A',
      labels: { unit: 'u1' },
      text: 'hello',
    });
    expect(Object.keys(parse(line))).toEqual([
      'time',
      'level',
      'source',
      'label',
      'labels',
      'text',
    ]);
  });

  it("says the log engine's own rows with the origin `system`, after the rest", () => {
    const parsed = parse(jsonLine(row({ system: true, text: 'resumed' })));
    expect(parsed.origin).toBe('system');
    expect(Object.keys(parsed).at(-1)).toBe('origin');
    expect(parse(jsonLine(row()))).not.toHaveProperty('origin');
  });

  it('says what a row does not have as null: no time, no level, no source, no name', () => {
    const parsed = parse(
      jsonLine(
        row({
          time: '',
          level: undefined,
          source: '',
          label: '',
          labels: {},
          text: '3 lines dropped',
          system: true,
        }),
      ),
    );
    expect(parsed).toEqual({
      time: null,
      level: null,
      source: null,
      label: null,
      labels: {},
      text: '3 lines dropped',
      origin: 'system',
    });
  });

  it('is a single line whatever the text holds: a line feed, a tab and a quote are escaped', () => {
    const line = jsonLine(row({ text: 'a\nb\t"c"\u2028d' }));
    expect(line).not.toMatch(/[\n\r]/);
    expect(parse(line).text).toBe('a\nb\t"c"\u2028d');
  });

  it('has neither of the two separators that some tools break a line at, in the text or in a name: they are written as escapes and read back as they were', () => {
    const line = jsonLine(
      row({ text: 'a\u2028b\u2029c', label: 'x\u2029y', labels: { unit: 'u\u2028' } }),
    );
    expect(line).not.toMatch(/[\u2028\u2029]/);
    expect(line).toContain('a\\u2028b\\u2029c');
    expect(parse(line)).toMatchObject({
      text: 'a\u2028b\u2029c',
      label: 'x\u2029y',
      labels: { unit: 'u\u2028' },
    });
  });
});

describe('the words of the strip', () => {
  it('says how far an export is, with how many lines it has and in what', () => {
    expect(exportingNote(100_000, 'json', 40)).toBe('Exporting 100,000 lines as JSON… 40%');
    expect(exportingNote(1, 'text', 0)).toBe('Exporting 1 line as text… 0%');
  });

  it('says what was exported and what the file is called', () => {
    expect(exportedNote(100_000, 'a-2026-12-02T03-01-02Z.log')).toBe(
      'Exported 100,000 lines as a-2026-12-02T03-01-02Z.log.',
    );
    expect(exportedNote(1, 'a.log')).toBe('Exported 1 line as a.log.');
  });

  it('says why an export did not happen, as one sentence', () => {
    expect(exportFailedNote('the browser refused the file')).toBe(
      'Could not export the log: the browser refused the file.',
    );
    expect(exportFailedNote('it ended.')).toBe('Could not export the log: it ended.');
    expect(exportFailedNote('')).toBe('Could not export the log.');
  });
});

describe('writing the rows', () => {
  it('gives up a file whose rows may no longer be shown, and finishes none of it', async () => {
    const rows = fakeRows(2500);
    const { sink, events, yieldTurn } = recorder();
    let revoked = false;
    const writing = writeRows({
      rows: { ...rows, revoked: () => revoked },
      format: 'text',
      timestamps: 'utc',
      sink,
      yieldTurn: async () => {
        revoked = true;
        await yieldTurn();
      },
    });

    await expect(writing).rejects.toThrow('may no longer be shown');
    expect(
      events.filter((event) => event === 'write' || event === 'finish' || event === 'abort').at(-1),
    ).toBe('abort');
    expect(events).not.toContain('finish');
  });

  it('writes a chunk of the text of the rows at a time, in the clock it is told, each part ending in a line feed, and ends the file once', async () => {
    const rows = fakeRows(2500);
    const { sink, parts, events, yieldTurn } = recorder();
    await writeRows({ rows, format: 'text', timestamps: 'utc', sink, yieldTurn });
    expect(EXPORT_CHUNK_ROWS).toBe(1000);
    // Every row is read once and in order, however the chunks ask the rows for them.
    expect(
      rows.asked.flatMap(([from, to]) =>
        Array.from({ length: to - from }, (_, index) => from + index),
      ),
    ).toEqual(Array.from({ length: 2500 }, (_, index) => index));
    expect(parts).toHaveLength(3);
    expect(parts.every((part) => part.endsWith('\n'))).toBe(true);
    expect(parts.join('').split('\n')).toHaveLength(2501);
    expect(parts[0]?.startsWith('utc line 0\nutc line 1\n')).toBe(true);
    expect(events.filter((event) => event === 'finish')).toHaveLength(1);
    expect(events.at(-1)).toBe('finish');
  });

  it('writes the JSON of the rows a line each, the same way', async () => {
    const rows = fakeRows(1500);
    const { sink, parts, yieldTurn } = recorder();
    await writeRows({ rows, format: 'json', timestamps: 'local', sink, yieldTurn });
    const lines = parts.join('').split('\n');
    expect(lines.pop()).toBe('');
    expect(lines).toHaveLength(1500);
    expect(parse(lines[1499] ?? '').text).toBe('line 1499');
  });

  it('gives up a turn of the event loop between two chunks, and not after the last: the work is never longer than a chunk', async () => {
    const { sink, events, yieldTurn } = recorder();
    await writeRows({ rows: fakeRows(2500), format: 'text', timestamps: 'local', sink, yieldTurn });
    expect(events).toEqual(['write', 'yield', 'write', 'yield', 'write', 'finish']);
  });

  it('is one write and no wait for a log that is one chunk or less', async () => {
    const { sink, events, yieldTurn } = recorder();
    await writeRows({ rows: fakeRows(3), format: 'json', timestamps: 'local', sink, yieldTurn });
    expect(events).toEqual(['write', 'finish']);
  });

  it('never makes a string of 100,000 lines in one task: a hundred parts, none of more than a chunk of rows, a turn given up after each', async () => {
    const rows = fakeRows(100_000);
    const { sink, parts, events, yieldTurn } = recorder();
    await writeRows({ rows, format: 'text', timestamps: 'local', sink, yieldTurn });
    expect(parts).toHaveLength(100);
    expect(Math.max(...parts.map((part) => part.split('\n').length - 1))).toBe(EXPORT_CHUNK_ROWS);
    expect(Math.max(...parts.map((part) => part.length))).toBeLessThan(EXPORT_CHUNK_ROWS * 40);
    expect(events.filter((event) => event === 'yield')).toHaveLength(99);
    expect(
      events.every(
        (event, index) =>
          (index % 2 === 0 ? event === 'write' : event === 'yield') || index === events.length - 1,
      ),
    ).toBe(true);
  });

  it('tells how far it is after each chunk: the rows written of all of them', async () => {
    const told: Array<readonly [number, number]> = [];
    const { sink, yieldTurn } = recorder();
    await writeRows({
      rows: fakeRows(2500),
      format: 'text',
      timestamps: 'local',
      sink,
      yieldTurn,
      onProgress: (done, total) => told.push([done, total]),
    });
    expect(told).toEqual([
      [1000, 2500],
      [2000, 2500],
      [2500, 2500],
    ]);
  });

  it('lets go of the rows it has written, a chunk at a time and when the sink has the chunk: the rows are told how far the file is, before the turn is given up', async () => {
    const { sink, events, yieldTurn } = recorder();
    await writeRows({
      rows: fakeRows(2500, events),
      format: 'text',
      timestamps: 'local',
      sink,
      yieldTurn,
    });
    expect(events).toEqual([
      'write',
      'release 1000',
      'yield',
      'write',
      'release 2000',
      'yield',
      'write',
      'release 2500',
      'finish',
    ]);
  });

  it('writes the whole file from rows that read as none once they were let go of: no row is let go of before it is written, in either format', async () => {
    const text = recorder();
    await writeRows({
      rows: fakeRows(2500),
      format: 'text',
      timestamps: 'utc',
      sink: text.sink,
      yieldTurn: text.yieldTurn,
    });
    const lines = text.parts.join('').split('\n');
    expect(lines.pop()).toBe('');
    expect(lines).toEqual(Array.from({ length: 2500 }, (_, index) => `utc line ${String(index)}`));
    const json = recorder();
    await writeRows({
      rows: fakeRows(2500),
      format: 'json',
      timestamps: 'local',
      sink: json.sink,
      yieldTurn: json.yieldTurn,
    });
    const objects = json.parts.join('').split('\n');
    expect(objects.pop()).toBe('');
    expect(objects.map((object) => parse(object).text)).toEqual(
      Array.from({ length: 2500 }, (_, index) => `line ${String(index)}`),
    );
  });

  it('lets go of nothing that a write did not take: the rows of the chunk that failed are as they were, and the caller has the error', async () => {
    const log: string[] = [];
    let writes = 0;
    const sink: FileSink = {
      write: () => {
        writes += 1;
        if (writes > 1) {
          throw new Error('the disk is full');
        }
      },
      finish: async () => Promise.resolve('saved.log'),
      abort: () => undefined,
    };
    await expect(
      writeRows({
        rows: fakeRows(5000, log),
        format: 'text',
        timestamps: 'local',
        sink,
        yieldTurn: async () => Promise.resolve(),
      }),
    ).rejects.toThrow('the disk is full');
    expect(log).toEqual(['release 1000']);
  });

  it("stops at a write that fails: the error is the caller's, nothing more is read or written, and the sink is told to let go", async () => {
    const rows = fakeRows(5000);
    const events: string[] = [];
    const sink: FileSink = {
      write: vi.fn(() => {
        events.push('write');
        if (events.length > 1) {
          throw new Error('the disk is full');
        }
      }),
      finish: async () => {
        events.push('finish');
        return Promise.resolve('saved.log');
      },
      abort: () => {
        events.push('abort');
      },
    };
    await expect(
      writeRows({
        rows,
        format: 'text',
        timestamps: 'local',
        sink,
        yieldTurn: async () => Promise.resolve(),
      }),
    ).rejects.toThrow('the disk is full');
    expect(events).toEqual(['write', 'write', 'abort']);
    // Nothing more is read once a write has failed: about two chunks of the five thousand rows were read, not all of them.
    expect(rows.asked.length).toBeLessThan(2100);
  });

  it("lets go of what it took when the file cannot be finished: the error is the caller's", async () => {
    const events: string[] = [];
    const sink: FileSink = {
      write: () => {
        events.push('write');
      },
      finish: async () => {
        throw new Error('the browser refused the file');
      },
      abort: () => {
        events.push('abort');
      },
    };
    await expect(
      writeRows({
        rows: fakeRows(10),
        format: 'text',
        timestamps: 'local',
        sink,
        yieldTurn: async () => Promise.resolve(),
      }),
    ).rejects.toThrow('the browser refused the file');
    expect(events).toEqual(['write', 'abort']);
  });

  it('answers the name the sink says the file was saved under, and nothing when the sink says none', async () => {
    const { sink, yieldTurn } = recorder();
    await expect(
      writeRows({ rows: fakeRows(10), format: 'text', timestamps: 'local', sink, yieldTurn }),
    ).resolves.toBe('saved.log');
    const turnedDown: FileSink = { ...sink, finish: async () => Promise.resolve(undefined) };
    await expect(
      writeRows({
        rows: fakeRows(10),
        format: 'json',
        timestamps: 'local',
        sink: turnedDown,
        yieldTurn,
      }),
    ).resolves.toBeUndefined();
  });
});

describe('the size of a chunk', () => {
  /** How many rows each part holds, as the lines of its text. */
  const rowsOf = (parts: readonly string[]): number[] =>
    parts.map((part) => part.split('\n').length - 1);

  it('ends a chunk at about a million characters when that comes before a thousand rows: a hundred lines of twenty thousand characters are three parts, none over the bound', async () => {
    const { sink, parts, yieldTurn } = recorder();
    await writeRows({
      rows: sizedRows(Array.from({ length: 100 }, () => 'x'.repeat(20_000))),
      format: 'text',
      timestamps: 'local',
      sink,
      yieldTurn,
    });
    expect(rowsOf(parts)).toEqual([49, 49, 2]);
    expect(Math.max(...parts.map((part) => part.length))).toBeLessThanOrEqual(EXPORT_CHUNK_CHARS);
  });

  it('ends a chunk of the JSON file at the same bound, and every part is whole lines of JSON', async () => {
    const { sink, parts, yieldTurn } = recorder();
    await writeRows({
      rows: sizedRows(Array.from({ length: 100 }, () => 'x'.repeat(20_000))),
      format: 'json',
      timestamps: 'local',
      sink,
      yieldTurn,
    });
    expect(parts.length).toBeGreaterThan(2);
    expect(Math.max(...parts.map((part) => part.length))).toBeLessThanOrEqual(EXPORT_CHUNK_CHARS);
    expect(rowsOf(parts).reduce((sum, count) => sum + count, 0)).toBe(100);
    for (const part of parts) {
      expect(part.endsWith('\n')).toBe(true);
      expect(
        part
          .split('\n')
          .filter(Boolean)
          .every((line) => parse(line).text !== undefined),
      ).toBe(true);
    }
  });

  it('ends a chunk at a thousand rows when the lines are short, as before: whichever comes first', async () => {
    const { sink, parts, yieldTurn } = recorder();
    await writeRows({
      rows: sizedRows(Array.from({ length: 2500 }, () => 'short')),
      format: 'text',
      timestamps: 'local',
      sink,
      yieldTurn,
    });
    expect(rowsOf(parts)).toEqual([EXPORT_CHUNK_ROWS, EXPORT_CHUNK_ROWS, 500]);
  });

  it('puts a line that is longer than the bound in a part of its own, between the parts of the short lines around it', async () => {
    const { sink, parts, yieldTurn } = recorder();
    const long = 'y'.repeat(EXPORT_CHUNK_CHARS + 500_000);
    await writeRows({
      rows: sizedRows(['a', 'b', 'c', long, 'd', 'e', 'f']),
      format: 'text',
      timestamps: 'local',
      sink,
      yieldTurn,
    });
    expect(parts).toEqual(['a\nb\nc\n', `${long}\n`, 'd\ne\nf\n']);
  });

  it('lets go of the rows of a part where the part ends, whatever its rows weigh: a line longer than the bound is let go of with its own part', async () => {
    const log: string[] = [];
    const { sink, yieldTurn } = recorder();
    const long = 'y'.repeat(EXPORT_CHUNK_CHARS + 500_000);
    await writeRows({
      rows: sizedRows(['a', 'b', 'c', long, 'd', 'e', 'f'], log),
      format: 'text',
      timestamps: 'local',
      sink,
      yieldTurn,
    });
    expect(log).toEqual(['release 3', 'release 4', 'release 7']);
  });

  it('writes a thousand lines of a mebibyte each without a string-length error: a part is one line, never the thousand of them', async () => {
    const { sink, parts, events, yieldTurn } = recorder();
    const line = 'z'.repeat(1_048_576);
    await writeRows({
      rows: sizedRows(Array.from({ length: 1000 }, () => line)),
      format: 'text',
      timestamps: 'local',
      sink,
      yieldTurn,
    });
    expect(parts).toHaveLength(1000);
    expect(Math.max(...parts.map((part) => part.length))).toBe(1_048_577);
    expect(events.filter((event) => event === 'yield')).toHaveLength(999);
  });
});
