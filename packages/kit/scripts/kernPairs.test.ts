import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { KERNED, NAME_CHARACTERS } from '../src/components/DataTable/faceWidths';
import { widenedPairs } from './kernPairs';

const face = async (name: string) =>
  readFile(path.resolve(import.meta.dirname, `../fonts/Inter-${name}.latin.woff2`));

describe("the pairs a table's column widths add", () => {
  it('are every pair of name characters the shipped UI faces set further apart, and no other', async () => {
    const found = new Set<string>();
    for (const name of ['Regular', 'SemiBold']) {
      for (const pair of widenedPairs(await face(name), NAME_CHARACTERS)) {
        found.add(pair);
      }
    }

    expect([...KERNED].sort()).toEqual([...found].sort());
  });
});
