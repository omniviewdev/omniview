import { mkdtemp, readFile, rm, stat, utimes } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { writeIfChanged } from './writeIfChanged.ts';

let directory = '';

beforeEach(async () => {
  directory = await mkdtemp(path.join(os.tmpdir(), 'kit-write-if-changed-'));
});

afterEach(async () => {
  await rm(directory, { recursive: true, force: true });
});

/** A time long before any write of this run, so that a write is told from no write by the modification time alone. */
const LONG_AGO = new Date('2001-01-01T00:00:00Z');

describe('writeIfChanged', () => {
  it('creates the file, and the directories above it, that is not there', async () => {
    const file = path.join(directory, 'generated', 'tokens.css');

    await writeIfChanged(file, ':root {}\n');

    expect(await readFile(file, 'utf8')).toBe(':root {}\n');
  });

  it('writes a file that holds something else', async () => {
    const file = path.join(directory, 'index.ts');
    await writeIfChanged(file, 'export {};\n');

    await writeIfChanged(file, 'export const next = 1;\n');

    expect(await readFile(file, 'utf8')).toBe('export const next = 1;\n');
  });

  it('does not touch a file that already holds the content (the negative control: a write moves the modification time)', async () => {
    const file = path.join(directory, 'index.ts');
    await writeIfChanged(file, 'export {};\n');
    await utimes(file, LONG_AGO, LONG_AGO);

    await writeIfChanged(file, 'export {};\n');
    expect((await stat(file)).mtime).toEqual(LONG_AGO);

    await writeIfChanged(file, 'export const next = 1;\n');
    expect((await stat(file)).mtime.getTime()).toBeGreaterThan(LONG_AGO.getTime());
  });
});
