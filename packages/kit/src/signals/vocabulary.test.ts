import { describe, expect, it } from 'vitest';
import {
  FIELD_TYPES,
  FRAME_KINDS,
  IDENTITY_SCOPES,
  LOG_ORIGINS,
  SEVERITIES,
  SIGNAL_STATUSES,
  TRUNCATION_CAUSES,
  UNIT_DIMENSIONS,
  UNITS,
} from './vocabulary';

/**
 * The words are generated from the Go SDK, and a Go test proves that the file is what the pinned SDK renders. This checks the
 * structure only: a list that repeats a word has two codes for it, and a unit that names a missing unit or dimension would format
 * as nothing.
 */
describe('signal vocabulary', () => {
  const lists: ReadonlyArray<readonly [string, readonly string[]]> = [
    ['UNITS', UNITS.map((unit) => unit.id)],
    ['UNIT_DIMENSIONS', UNIT_DIMENSIONS],
    ['SEVERITIES', SEVERITIES],
    ['FRAME_KINDS', FRAME_KINDS],
    ['FIELD_TYPES', FIELD_TYPES],
    ['SIGNAL_STATUSES', SIGNAL_STATUSES],
    ['IDENTITY_SCOPES', IDENTITY_SCOPES],
    ['TRUNCATION_CAUSES', TRUNCATION_CAUSES],
    ['LOG_ORIGINS', LOG_ORIGINS],
  ];

  it.each(lists)('%s holds no word twice and no empty word', (_name, words) => {
    expect(words.length).toBeGreaterThan(0);
    expect(new Set(words).size).toBe(words.length);
    expect(words.every((word) => word.length > 0)).toBe(true);
  });

  it('gives every unit a listed dimension', () => {
    const dimensions: readonly string[] = UNIT_DIMENSIONS;
    expect(UNITS.filter((unit) => !dimensions.includes(unit.dimension))).toEqual([]);
  });

  it('lets every unit that is a rate name a unit of the table to count it per', () => {
    const ids: readonly string[] = UNITS.map((unit) => unit.id);
    expect(UNITS.filter((unit) => unit.per !== null && !ids.includes(unit.per))).toEqual([]);
  });

  it('lists every dimension that a unit has', () => {
    expect(new Set<string>(UNITS.map((unit) => unit.dimension))).toEqual(
      new Set<string>(UNIT_DIMENSIONS),
    );
  });
});
