import { expect, it } from 'vitest';
import written from '../backend/pkg/apperror/testdata/unseen.json?raw';
import { drawnText } from '../ui-next/consent/words';
import { visibleText } from './ConsentDetails';

type Case = {
  readonly name?: string;
  readonly runes: readonly number[];
  readonly unseen: readonly number[];
};

/** The places of the characters of a case that are marked, each read between two that are not. */
const marked = (draw: (text: string) => string, { runes }: Case) =>
  runes.flatMap((rune, at) => {
    const between = `a${String.fromCodePoint(rune)}a`;
    return draw(between) === between ? [] : [at];
  });

// The file is written by the host's test (backend/pkg/apperror): what the host spells and what the consent window and the actions' dialogs mark are one set.
it.each([
  ['the consent window', (text: string) => visibleText(text)],
  ['the dialogs', drawnText],
] as const)('marks what the host spells: %s', (_, draw) => {
  const { cases, drawn } = JSON.parse(written) as {
    readonly cases: readonly Case[];
    readonly drawn: readonly Case[];
  };
  expect(drawn.length).toBeGreaterThan(0);

  for (const one of [...cases, ...drawn]) {
    expect({ name: one.name, runes: one.runes, marked: marked(draw, one) }).toEqual({
      name: one.name,
      runes: one.runes,
      marked: one.unseen,
    });
  }
});
