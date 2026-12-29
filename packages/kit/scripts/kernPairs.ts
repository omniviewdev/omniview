import { brotliDecompressSync } from 'node:zlib';

// The pairs a font sets further apart than their two widths, read from the font file itself (WOFF2, its `cmap` and `GPOS`), for the
// test that holds the table's own list to the shipped faces. Only what `scripts/subset-fonts.ts` writes is read.

/** The tags WOFF2 names by number, as far as `loca`; a later table is not one this reads, and none is transformed. */
const KNOWN = [
  'cmap',
  'head',
  'hhea',
  'hmtx',
  'maxp',
  'name',
  'OS/2',
  'post',
  'cvt ',
  'fpgm',
  'glyf',
  'loca',
  'prep',
  'CFF ',
  'VORG',
  'EBDT',
  'EBLC',
  'gasp',
  'hdmx',
  'kern',
  'LTSH',
  'PCLT',
  'VDMX',
  'vhea',
  'vmtx',
  'BASE',
  'GDEF',
  'GPOS',
  'GSUB',
];

function tables(file: Uint8Array): Map<string, DataView> {
  const woff = Buffer.from(file.buffer, file.byteOffset, file.byteLength);
  const count = woff.readUInt16BE(12);
  const compressed = woff.readUInt32BE(20);
  let at = 48;
  const base128 = () => {
    let value = 0;
    let byte: number;
    do {
      byte = woff[at++]!;
      value = value * 128 + (byte & 0x7f);
    } while (byte & 0x80);
    return value;
  };
  const entries: Array<readonly [string, number]> = [];
  for (let index = 0; index < count; index += 1) {
    const flags = woff[at++]!;
    let tag = KNOWN[flags & 0x3f] ?? '';
    if ((flags & 0x3f) === 0x3f) {
      tag = woff.toString('latin1', at, at + 4);
      at += 4;
    }

    let length = base128();
    // `glyf` and `loca` are transformed unless their version says 3; no other table is unless it says so.
    const version = flags >> 6;
    if (tag === 'glyf' || tag === 'loca' ? version !== 3 : version !== 0) {
      length = base128();
    }

    entries.push([tag, length]);
  }

  const data = brotliDecompressSync(woff.subarray(at, at + compressed));
  let offset = data.byteOffset;
  return new Map(
    entries.map(([tag, length]) => {
      const view = new DataView(data.buffer, offset, length);
      offset += length;
      return [tag, view] as const;
    }),
  );
}

/** The glyph of each of `characters`, from the Unicode BMP subtable (format 4). */
function glyphsOf(cmap: DataView, characters: string): Map<number, string> {
  let table = -1;
  for (let index = 0; index < cmap.getUint16(2); index += 1) {
    const offset = cmap.getUint32(8 + index * 8);
    if (cmap.getUint16(offset) === 4) {
      table = offset;
    }
  }

  const segments = cmap.getUint16(table + 6) / 2;
  const ends = table + 14;
  const starts = ends + segments * 2 + 2;
  const deltas = starts + segments * 2;
  const ranges = deltas + segments * 2;
  const glyphs = new Map<number, string>();
  for (const character of characters) {
    const code = character.charCodeAt(0);
    for (let segment = 0; segment < segments; segment += 1) {
      const start = cmap.getUint16(starts + segment * 2);
      if (code < start || code > cmap.getUint16(ends + segment * 2)) {
        continue;
      }

      const range = cmap.getUint16(ranges + segment * 2);
      const delta = cmap.getUint16(deltas + segment * 2);
      const glyph =
        range === 0 ? code : cmap.getUint16(ranges + segment * 2 + range + (code - start) * 2);
      glyphs.set((glyph + delta) & 0xffff, character);
    }
  }

  return glyphs;
}

/** The glyphs of a coverage table, in the order of their index. */
function coverage(table: DataView, at: number): number[] {
  const format = table.getUint16(at);
  const count = table.getUint16(at + 2);
  const covered: number[] = [];
  for (let index = 0; index < count; index += 1) {
    if (format === 1) {
      covered.push(table.getUint16(at + 4 + index * 2));
    } else {
      const record = at + 4 + index * 6;
      for (let glyph = table.getUint16(record); glyph <= table.getUint16(record + 2); glyph += 1) {
        covered.push(glyph);
      }
    }
  }

  return covered;
}

function classes(table: DataView, at: number): Map<number, number> {
  const found = new Map<number, number>();
  if (table.getUint16(at) === 1) {
    const first = table.getUint16(at + 2);
    for (let index = 0; index < table.getUint16(at + 4); index += 1) {
      found.set(first + index, table.getUint16(at + 6 + index * 2));
    }
  } else {
    for (let index = 0; index < table.getUint16(at + 2); index += 1) {
      const record = at + 4 + index * 6;
      for (let glyph = table.getUint16(record); glyph <= table.getUint16(record + 2); glyph += 1) {
        found.set(glyph, table.getUint16(record + 4));
      }
    }
  }

  return found;
}

const bytes = (format: number) => {
  let count = 0;
  for (let bit = format; bit > 0; bit >>= 1) {
    count += bit & 1;
  }

  return count * 2;
};
/** The advance a value record of `format` adds, in font units. */
const advance = (table: DataView, at: number, format: number) =>
  format & 4 ? table.getInt16(at + bytes(format & 3)) : 0;

/** The pairs of `characters` the `kern` feature sets further apart, sorted. */
export function widenedPairs(woff: Uint8Array, characters: string): string[] {
  const font = tables(woff);
  const gpos = font.get('GPOS')!;
  const names = glyphsOf(font.get('cmap')!, characters);
  const features = gpos.getUint16(6);
  const lookups = gpos.getUint16(8);
  const kerning = new Set<number>();
  for (let index = 0; index < gpos.getUint16(features); index += 1) {
    const record = features + 2 + index * 6;
    const tag = String.fromCharCode(...[0, 1, 2, 3].map((byte) => gpos.getUint8(record + byte)));
    if (tag !== 'kern') {
      continue;
    }

    const feature = features + gpos.getUint16(record + 4);
    for (let each = 0; each < gpos.getUint16(feature + 2); each += 1) {
      kerning.add(gpos.getUint16(feature + 4 + each * 2));
    }
  }

  const widened = new Set<string>();
  for (const number of kerning) {
    const lookup = lookups + gpos.getUint16(lookups + 2 + number * 2);
    // In one lookup the first subtable that holds a pair decides it.
    const decided = new Set<string>();
    const decide = (first: number, second: number, value: number) => {
      const pair = `${names.get(first)}${names.get(second)}`;
      if (!decided.has(pair)) {
        decided.add(pair);
        if (value > 0) {
          widened.add(pair);
        }
      }
    };
    for (let index = 0; index < gpos.getUint16(lookup + 4); index += 1) {
      let table = lookup + gpos.getUint16(lookup + 6 + index * 2);
      // An extension holds the offset of the subtable itself.
      if (gpos.getUint16(lookup) === 9) {
        table += gpos.getUint32(table + 4);
      }

      const format = gpos.getUint16(table);
      const value = gpos.getUint16(table + 4);
      const other = gpos.getUint16(table + 6);
      const first = coverage(gpos, table + gpos.getUint16(table + 2));
      if (format === 1) {
        first.forEach((glyph, at) => {
          if (!names.has(glyph)) {
            return;
          }

          const set = table + gpos.getUint16(table + 10 + at * 2);
          const size = 2 + bytes(value) + bytes(other);
          for (let each = 0; each < gpos.getUint16(set); each += 1) {
            const record = set + 2 + each * size;
            const second = gpos.getUint16(record);
            if (names.has(second)) {
              decide(glyph, second, advance(gpos, record + 2, value));
            }
          }
        });
        continue;
      }

      const firstClass = classes(gpos, table + gpos.getUint16(table + 8));
      const secondClass = classes(gpos, table + gpos.getUint16(table + 10));
      const seconds = gpos.getUint16(table + 14);
      const size = bytes(value) + bytes(other);
      for (const glyph of first) {
        if (!names.has(glyph)) {
          continue;
        }

        for (const second of names.keys()) {
          const record =
            table +
            16 +
            ((firstClass.get(glyph) ?? 0) * seconds + (secondClass.get(second) ?? 0)) * size;
          decide(glyph, second, advance(gpos, record, value));
        }
      }
    }
  }

  return [...widened].sort();
}
