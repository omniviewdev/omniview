import { describe, expect, it } from 'vitest';
import { card, set } from './cardTesting';
import {
  answered,
  earlierOf,
  linksIn,
  linkUnder,
  NO_DRAFT,
  problemOf,
  sayAgain,
  stepsOf,
  tagsIn,
  valueIn,
  withField,
  withLink,
  withoutLink,
  withoutTag,
  withTag,
  withWord,
} from './cardDraft';

// What the person changes of a card (cardDraft.ts): the steps that are sent, and nothing else of the card.

const AT = 'acme/a';
const steps = (...of: Parameters<typeof stepsOf>) => stepsOf(...of).map(({ step }) => step);

describe('the draft of a card', () => {
  it('sends only what differs, each with the revision that the person saw when they began', () => {
    const seen = card({ note: set('red', 3), owner: set('Ann', 4) });
    let draft = withField(seen, NO_DRAFT, 'note', 'blue');
    const now = card({ note: set('green', 7), owner: set('Bob', 8) });
    draft = withField(now, draft, 'note', 'amber');

    expect(steps(now, draft, AT)).toEqual([
      { do: 'set', at: AT, field: 'note', value: 'amber', was: 3 },
    ]);
    expect(valueIn(now, draft, 'note')).toBe('amber');
    expect(valueIn(now, draft, 'owner')).toBe('Bob');
    expect(steps(now, withField(now, draft, 'note', 'green'), AT)).toEqual([]);
    expect(steps(now, withField(now, NO_DRAFT, 'owner', '  Bob '), AT)).toEqual([]);
    expect(steps(now, withField(now, NO_DRAFT, 'owner', ' '), AT)).toEqual([
      { do: 'clear', at: AT, field: 'owner', was: 8 },
    ]);
  });

  it('makes a new word and uses it in one change', () => {
    const draft = withWord(card(), NO_DRAFT, { id: 'w1', label: ' Live ', production: true });
    expect(steps(card(), draft, AT)).toEqual([
      { do: 'putWord', field: 'w1', value: { label: 'Live', production: true }, was: 0 },
      { do: 'set', at: AT, field: 'environment', value: 'w1', was: 0 },
    ]);
    expect(problemOf(card(), draft)).toBeUndefined();
  });

  it('says what a new word lacks', () => {
    expect(problemOf(card(), withWord(card(), NO_DRAFT, { id: 'w1', label: '' }))).toBe(
      'Name the environment',
    );
    expect(problemOf(card(), withWord(card(), NO_DRAFT, { id: 'w1', label: 'Live' }))).toBe(
      'Say if it counts as production',
    );
    expect(
      problemOf(
        card(),
        withWord(card(), NO_DRAFT, { id: 'w1', label: 'STAGING', production: false }),
      ),
    ).toBe('This environment is there already');
  });

  it('adds and takes away tags one at a time, whatever the letters are', () => {
    const now = card({
      tags: [
        { text: 'Payments', revision: 2 },
        { text: 'eu', revision: 2 },
      ],
    });
    let draft = withTag(now, NO_DRAFT, 'payments');
    expect(steps(now, draft, AT)).toEqual([]);
    draft = withoutTag(now, withTag(now, draft, ' new '), 'EU');
    expect(tagsIn(now, draft).map(({ text }) => text)).toEqual(['Payments', 'new']);
    expect(steps(now, draft, AT)).toEqual([
      { do: 'dropTag', at: AT, value: 'eu' },
      { do: 'addTag', at: AT, value: 'new' },
    ]);
    expect(steps(now, withTag(now, withoutTag(now, draft, 'new'), 'eu'), AT)).toEqual([]);
  });

  it('makes, changes and takes away links, and leaves a blank one out', () => {
    const now = card({
      links: [
        { id: 'l1', title: 'Runbook', address: 'https://a.example', revision: 4 },
        { id: 'l2', title: '', address: 'https://b.example', revision: 4 },
      ],
    });
    let draft = withLink(now, NO_DRAFT, {
      id: 'l1',
      title: 'Runbook',
      address: 'https://c.example',
    });
    draft = withLink(now, withoutLink(now, draft, 'l2'), {
      id: 'new:1',
      title: 'Board',
      address: 'https://d.example',
    });
    draft = withLink(now, draft, { id: 'new:2', title: ' ', address: '' });
    expect(linksIn(now, draft).map(({ id }) => id)).toEqual(['l1', 'new:1', 'new:2']);
    expect(steps(now, draft, AT)).toEqual([
      { do: 'dropLink', at: AT, field: 'l2', was: 4 },
      {
        do: 'putLink',
        at: AT,
        field: 'l1',
        value: { title: 'Runbook', address: 'https://c.example' },
        was: 4,
      },
      { do: 'putLink', at: AT, value: { title: 'Board', address: 'https://d.example' } },
    ]);
    expect(problemOf(now, withLink(now, draft, { id: 'new:2', title: 'x', address: '' }))).toBe(
      'A link needs an address',
    );
  });

  it('takes the answer of the person where another window wrote', () => {
    const now = card({ environment: set('staging', 7) });
    const draft = withField(
      card({ environment: set('testing', 3) }),
      NO_DRAFT,
      'environment',
      'production',
    );
    expect(steps(now, answered(draft, 'environment', 'mine', 7), AT)).toEqual([
      { do: 'set', at: AT, field: 'environment', value: 'production', was: 7 },
    ]);
    expect(steps(now, answered(draft, 'environment', 'theirs', 7), AT)).toEqual([]);

    const links = card({
      links: [{ id: 'l1', title: 'x', address: 'https://a.example', revision: 4 }],
    });
    const changed = withLink(links, NO_DRAFT, {
      id: 'l1',
      title: 'x',
      address: 'https://c.example',
    });
    expect(steps(links, answered(changed, linkUnder('l1'), 'mine', 9), AT)[0]).toMatchObject({
      was: 9,
    });
    expect(steps(links, answered(changed, linkUnder('l1'), 'theirs', 9), AT)).toEqual([]);
  });

  it('says again, or takes away, what was said of an earlier system', () => {
    const now = card({
      environment: set('production', 3, { doubt: 'replaced' }),
      owner: set('Ann', 4, { doubt: 'replaced' }),
      note: set('red', 2),
      tags: [
        { text: 'eu', revision: 2, doubt: 'replaced' },
        { text: 'new', revision: 6 },
      ],
    });
    expect(earlierOf(now, NO_DRAFT)).toEqual(['environment', 'owner', 'tags']);
    const kept = sayAgain(now, NO_DRAFT, true);
    expect(earlierOf(now, kept)).toEqual([]);
    expect(steps(now, kept, AT)).toEqual([
      { do: 'set', at: AT, field: 'environment', value: 'production', was: 3 },
      { do: 'set', at: AT, field: 'owner', value: 'Ann', was: 4 },
      { do: 'addTag', at: AT, value: 'eu' },
    ]);
    expect(steps(now, sayAgain(now, NO_DRAFT, false), AT)).toEqual([
      { do: 'clear', at: AT, field: 'environment', was: 3 },
      { do: 'clear', at: AT, field: 'owner', was: 4 },
      { do: 'dropTag', at: AT, value: 'eu' },
    ]);
  });

  it('keeps what was said again when the person picks another word and then the first', () => {
    const now = card({ environment: set('production', 3, { doubt: 'replaced' }) });
    const away = withField(now, sayAgain(now, NO_DRAFT, true), 'environment', 'staging');
    expect(steps(now, withField(now, away, 'environment', 'production'), AT)).toEqual([
      { do: 'set', at: AT, field: 'environment', value: 'production', was: 3 },
    ]);
    const unasked = withField(
      now,
      withField(now, NO_DRAFT, 'environment', 'staging'),
      'environment',
      'production',
    );
    expect(earlierOf(now, unasked), 'nothing was said of it').toEqual(['environment']);
  });

  it('sends a link that another window removed or changed with what was seen, and takes the answer', () => {
    const seen = card({
      links: [{ id: 'l1', title: 'x', address: 'https://a.example', revision: 4 }],
    });
    const edited = withLink(seen, NO_DRAFT, { id: 'l1', title: 'x', address: 'https://b.example' });
    expect(steps(card(), edited, AT)).toEqual([
      {
        do: 'putLink',
        at: AT,
        field: 'l1',
        value: { title: 'x', address: 'https://b.example' },
        was: 4,
      },
    ]);
    expect(steps(card(), answered(edited, linkUnder('l1'), 'mine', 0), AT)[0]).toMatchObject({
      field: 'l1',
      was: 0,
    });
    expect(steps(card(), answered(edited, linkUnder('l1'), 'theirs', 0), AT)).toEqual([]);

    const now = card({
      links: [{ id: 'l1', title: 'x', address: 'https://c.example', revision: 6 }],
    });
    const removed = withoutLink(seen, NO_DRAFT, 'l1');
    expect(steps(now, removed, AT)).toEqual([{ do: 'dropLink', at: AT, field: 'l1', was: 4 }]);
    expect(steps(now, answered(removed, linkUnder('l1'), 'mine', 6), AT)[0]).toMatchObject({
      was: 6,
    });
    expect(linksIn(now, answered(removed, linkUnder('l1'), 'theirs', 6))).toHaveLength(1);
    expect(
      steps(seen, withLink(seen, NO_DRAFT, { id: 'l1', title: '', address: '' }), AT),
      'one that is emptied is taken off',
    ).toEqual([{ do: 'dropLink', at: AT, field: 'l1', was: 4 }]);
  });
});
