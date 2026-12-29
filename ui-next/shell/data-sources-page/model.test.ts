import { describe, expect, it } from 'vitest';
import { atTheAddress, standingOf } from './model';

describe('what is said of a source', () => {
  // Neutral: a source that was not read since Omniview started has nothing to tell a person.
  it('marks a source that was not read yet as neutral', () => {
    expect(
      standingOf({
        health: undefined,
        signsIn: true,
        tested: undefined,
        savedUntested: false,
        signInMissing: false,
      }),
    ).toEqual({ role: 'stopped', word: 'Not read yet' });
  });
});

describe('the plain HTTP switch at an address', () => {
  it('stands once, after the first address, where a form takes two', () => {
    const field = (name: string, type: string) => ({
      name,
      display: name,
      help: '',
      type,
      required: false,
      choices: [],
      example: '',
    });
    const offered = field('allow', 'boolean');

    expect(
      atTheAddress(
        [field('url', 'url'), field('backup', 'url'), field('allow', 'boolean')],
        offered,
      ).map((each) => each.name),
    ).toEqual(['url', 'allow', 'backup']);
  });
});
