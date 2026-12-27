import { expect, it } from 'vitest';
import written from '../backend/pkg/apperror/testdata/unseen.json?raw';
import { visibleText } from './ConsentDetails';

type Case = { readonly name?: string; readonly runes: readonly number[]; readonly unseen: readonly number[] };

/** The places of the characters of a case that the window marks, each read between two that it does not. */
const marked = ({ runes }: Case) => runes.flatMap((rune, at) => {
  const between = `a${String.fromCodePoint(rune)}a`;
  return visibleText(between) === between ? [] : [at];
});

// The file is written by the host's test (backend/pkg/apperror): what the host spells and what the window marks are one set.
it('marks what the host spells, in the cases by hand and in those drawn from its seed', () => {
  const { cases, drawn } = JSON.parse(written) as { readonly cases: readonly Case[]; readonly drawn: readonly Case[] };
  expect(drawn.length).toBeGreaterThan(0);

  for (const one of [...cases, ...drawn]) {
    expect({ name: one.name, runes: one.runes, marked: marked(one) }).toEqual({ name: one.name, runes: one.runes, marked: one.unseen });
  }
});
