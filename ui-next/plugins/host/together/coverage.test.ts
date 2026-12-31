import { describe, expect, it } from 'vitest';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import type {
  UnionAnswer,
  UnionMember,
  UnionPart,
} from '../../../../packages/omniviewdev-runtime/src/viewdata/unionView';
import { coverageOf, standingOf, type CoverageInput } from './coverage';

const record = (key: string) => ({ key, addressKey: key }) as unknown as HostRecord;
const part = (
  connection: string,
  state: UnionMember['state'],
  rows = 0,
  over: Partial<UnionMember> & Partial<Pick<UnionPart, 'arrived' | 'arriving'>> = {},
): UnionPart => {
  const { arrived = state === 'ready' || state === 'stale', arriving = 0, ...member } = over;
  return {
    member: { connection, state, rows, complete: arrived, ...member },
    records: new Map(
      Array.from({ length: arrived ? rows : 0 }, (_, n) => [String(n), record(String(n))]),
    ),
    arrived,
    arriving,
  };
};

const NAMES: Readonly<Record<string, string>> = { eu: 'prod-eu', us: 'prod-us', st: 'staging' };
const whole = (parts: readonly UnionPart[], over: Partial<CoverageInput> = {}) =>
  coverageOf({
    parts,
    held: [],
    broken: new Map<string, string>(),
    nameOf: (key: string) => NAMES[key] ?? key,
    title: 'Items',
    nouns: { one: 'Item', other: 'Items' },
    reaches: { one: 'cluster', other: 'clusters' },
    clock: () => '02:14',
    app: 'Cloud',
    phase: 'ready',
    answer: { members: [], maxRows: 50_000 },
    ...over,
  });
const said = (parts: readonly UnionPart[], over: Partial<CoverageInput> = {}) => {
  const { count, say, state } = whole(parts, over);
  return [
    count.kind === 'none' ? undefined : `${String(count.rows)} ${count.other}`,
    say && [say.mark, say.text, say.act?.label].filter(Boolean).join(' | '),
    state && `${state.kind}: ${state.kind === 'empty' ? (state.title ?? '') : ''}`,
  ];
};

describe('what a list over several connections says at its count', () => {
  it('counts what all of them answered, and names one alone', () => {
    expect(said([part('eu', 'ready', 52), part('us', 'ready', 47)])).toEqual([
      '99 Items from 2 clusters',
      undefined,
      undefined,
    ]);
    expect(said([part('eu', 'ready', 52)])[0]).toBe('52 Items from prod-eu');
  });

  it.each([
    ['notConnected', 'attention | prod-us gives no rows: not connected | Connect'],
    ['connecting', 'progress | prod-us: connecting… | Stop'],
    ['needsSignIn', 'attention | prod-us gives no rows: needs sign-in | Sign in'],
    ['noAnswer', 'error | prod-us gives no rows: did not answer | Try again'],
    ['failed', 'error | prod-us gives no rows: could not be read | Try again'],
    ['denied', 'error | prod-us gives no rows: you may not list Items there'],
    ['tooLarge', 'attention | prod-us gives no rows: too large for this list | Why'],
    ['moved', 'attention | prod-us gives no rows: leads to another cluster now | Look'],
    ['accessLost', 'error | your access to prod-us ended | Try again'],
    ['removed', 'attention | prod-us was removed'],
    ['pluginOff', 'attention | prod-us gives no rows: the Cloud plugin is off'],
    ['kindNotServed', 'prod-us has no Items'],
    ['waiting', 'progress | Reading prod-us…'],
    ['reading', 'progress | Reading prod-us…'],
  ] as const)('says %s of one, with its own button', (state, words) => {
    expect(said([part('eu', 'ready', 52), part('us', state)])).toEqual([
      '52 Items from prod-eu',
      words,
      undefined,
    ]);
  });

  it('asks for a login where the access ended with it', () => {
    const lost = part('us', 'accessLost', 0, { code: 'UNAUTHORIZED' });
    expect(said([part('eu', 'ready', 1), lost])[1]).toBe(
      'error | your access to prod-us ended | Sign in',
    );
  });

  it('keeps the rows of one that fell silent, and says of when they are', () => {
    const since = '2026-12-30T02:14:00Z';
    const parts = [part('eu', 'ready', 52), part('us', 'stale', 47, { since })];
    expect(said(parts)).toEqual([
      '99 Items',
      'attention | prod-us stopped answering at 02:14, its 47 Items are from then | Try again',
      undefined,
    ]);
    const full = part('us', 'stale', 47, { since, code: 'RESOURCE_LIMIT' });
    expect(said([part('eu', 'ready', 52), full])[1]).toBe(
      'attention | prod-us is too large to keep current, its 47 Items are from 02:14',
    );
  });

  it('says of how many the rows are whenever one gives none, beside old rows and early ones too', () => {
    const old = part('us', 'stale', 26);
    const none = part('st', 'needsSignIn');
    expect(said([part('eu', 'ready', 58), old, none])[0]).toBe('84 Items from 2 of 3 clusters');
    expect(said([part('eu', 'ready', 58), old])[0]).toBe('84 Items');
    const coming = part('us', 'ready', 40, { arrived: false, arriving: 12 });
    const early = new Map([['us', 12]]);
    expect(said([part('eu', 'ready', 58), coming, none], { early })[0]).toBe(
      '70 Items from 2 of 3 clusters',
    );
    expect(said([part('eu', 'ready', 58), coming], { early })[0]).toBe('70 Items');
  });

  it('does not call the rows of one that fell silent all where they were cut', () => {
    const old = part('us', 'stale', 5, { complete: false });
    expect(said([part('eu', 'ready', 5), old])[0]).toBe('10 Items');
    expect(whole([part('eu', 'ready', 5), old]).complete).toBe(false);
  });

  it('waits for the rows of one that come again, and says of it neither that it gives none nor that all are here', () => {
    const again = part('us', 'ready', 5000, { arrived: false, arriving: 1200 });
    const parts = [part('eu', 'ready', 5), again];
    expect(said(parts)[1]).toBe('progress | Reading prod-us: 1,200 of 5,000');
    expect(said(parts)[0]).not.toContain('5,005');
    expect(whole(parts).complete).toBe(false);
    expect(whole(parts).why.some(({ words }) => words.includes('gives no'))).toBe(false);
  });

  it('takes the word of the rows that are here before that of the list, which comes a moment later', () => {
    const us = { ...part('us', 'ready', 3, { complete: false }), whole: true };
    expect(said([part('eu', 'ready', 5), us])).toEqual([
      '8 Items from 2 clusters',
      undefined,
      undefined,
    ]);
    expect(whole([part('eu', 'ready', 5), us]).complete).toBe(true);
  });

  it('counts rows that nobody dated as not confirmed, beside those that are', () => {
    const dated = { ...part('eu', 'ready', 5), confirmedAt: 7000 };
    expect(standingOf([dated]).confirmedAt).toBe(7000);
    expect(standingOf([dated, part('us', 'ready', 5)]).confirmedAt).toBe(0);
    expect(standingOf([part('us', 'ready', 5)]).confirmedAt).toBeUndefined();
  });

  it('names what one refused, and does not call the rest too many', () => {
    const refused = { dimension: 'zone', values: ['north', 'south'] };
    const parts = [
      part('eu', 'ready', 5),
      { ...part('us', 'ready', 3, { complete: false }), refused },
    ];
    expect(said(parts)).toEqual([
      '8 Items from 2 clusters',
      'attention | prod-us: you may not list Items in north and south',
      undefined,
    ]);
    expect(whole(parts).complete).toBe(false);
  });

  it('says that one has more than is here, and does not call it all', () => {
    const cut = part('us', 'ready', 5, { complete: false });
    expect(said([part('eu', 'ready', 5), cut])).toEqual([
      '10 Items from 2 clusters',
      'attention | prod-us has more Items than the 5 here | Open prod-us',
      undefined,
    ]);
    expect(whole([part('eu', 'ready', 5), cut]).complete).toBe(false);
    expect(whole([part('eu', 'ready', 5)]).complete).toBe(true);
  });

  it.each([
    ['failed', 'error | This list stopped, and is not kept current | Try again'],
    ['unavailable', 'error | This list cannot be read now | Try again'],
    ['not-found', 'error | This list is no longer there | Try again'],
    ['replaced', 'error | This list was replaced, and is not kept current | Try again'],
    ['denied', 'error | This list may not be seen by you'],
  ] as const)(
    'says that a list ended (%s), with rows and without, and never waits for it',
    (phase, words) => {
      expect(said([part('eu', 'ready', 5)], { phase })).toEqual(['5 Items', words, undefined]);
      expect(whole([part('eu', 'ready', 5)], { phase }).complete).toBe(false);
      const [, line, state] = said([], { phase, answer: undefined });
      expect(line).toBe(words);
      expect(state).toMatch(/^empty: This list /);
      expect(said([part('eu', 'reading')], { phase })[2]).toMatch(/^empty: /);
    },
  );

  it('says what the folder does not tell, and that it is gone', () => {
    const parts = [part('eu', 'ready', 5), part('us', 'ready', 5)];
    const answer = { members: [], maxRows: 50_000 };
    const of = (more: Partial<UnionAnswer>) =>
      said(parts, { folder: 'here', answer: { ...answer, ...more } })[1];
    expect(of({ folderGone: true })).toBe(
      'attention | The folder was deleted, the list keeps its clusters',
    );
    expect(said(parts, { folder: 'gone' })[1]).toBe(of({ folderGone: true }));
    expect(of({ unnamed: 2 })).toBe('attention | The folder has 2 more that cannot be named now');
    expect(of({ unsure: true })).toBe(
      'attention | The folder may have more, its rule cannot be read now',
    );
    expect(whole(parts, { answer: { ...answer, unsure: true } }).complete).toBe(false);
    expect(of({ others: [{ plugin: 'other', connection: 'x' }] })).toBeUndefined();
  });

  it('says that a folder has none, and waits only for a host that did not answer', () => {
    expect(said([], { folder: 'here' })[2]).toBe('empty: The folder has no clusters');
    expect(said([], { folder: 'gone' })).toEqual([
      undefined,
      'attention | The folder was deleted',
      'empty: The folder was deleted',
    ]);
    expect(said([], { answer: undefined, phase: 'loading' })[2]).toBe('loading: ');
  });

  it('says of those on their way beside one that gives none, and has the button of each behind Why', () => {
    const parts = [part('eu', 'ready', 5), part('us', 'notConnected'), part('st', 'connecting')];
    expect(said(parts)[1]).toBe(
      'attention | prod-us gives no rows: not connected · staging: connecting… | Why',
    );
    expect(whole(parts).why.map(({ act }) => act?.label)).toEqual(['Connect', 'Stop']);
  });

  it('says why a start failed as Home does, and that one is tried again', () => {
    const parts = [part('eu', 'ready', 5), part('us', 'notConnected')];
    const reasonOf = (key: string) => (key === 'us' ? 'Connection refused.' : undefined);
    expect(said(parts, { reasonOf })[1]).toBe(
      'error | prod-us gives no rows: Connection refused | Connect',
    );
    const silent = [part('eu', 'ready', 5), part('us', 'noAnswer')];
    expect(said(silent, { trying: new Set(['us']) })[1]).toBe('progress | Trying prod-us again…');
    const old = [part('eu', 'ready', 5), part('us', 'stale', 3)];
    expect(said(old, { trying: new Set(['us']) })).toEqual([
      '8 Items',
      'progress | Trying prod-us again…',
      undefined,
    ]);
  });

  it('says that rows are on their way though the host calls them ready, and never that there are none', () => {
    const coming = part('us', 'ready', 40_000, { arrived: false, arriving: 12_000 });
    expect(said([part('eu', 'ready', 0), coming])).toEqual([
      '0 Items from prod-eu',
      'progress | Reading prod-us: 12,000 of 40,000',
      'loading: ',
    ]);
  });

  it('counts those that give nothing where there are several, and names them', () => {
    const parts = [part('eu', 'ready', 52), part('us', 'notConnected'), part('st', 'needsSignIn')];
    expect(said(parts)).toEqual([
      '52 Items from 1 of 3 clusters',
      'attention | 2 give no rows: prod-us, staging | Why',
      undefined,
    ]);
  });

  it('does not count a kind that is not there as a failure', () => {
    const none = part('st', 'kindNotServed');
    expect(said([part('eu', 'ready', 1), part('us', 'ready', 1), none])).toEqual([
      '2 Items from 2 clusters',
      'staging has no Items',
      undefined,
    ]);
  });

  it('says what there is where nothing is listed: a true zero, or the reasons', () => {
    expect(said([part('eu', 'ready'), part('us', 'ready')])[2]).toBe('empty: ');
    expect(said([part('eu', 'ready'), part('us', 'denied')])[2]).toBe(
      'empty: No Items in the clusters that answered',
    );
    expect(said([part('eu', 'notConnected'), part('us', 'noAnswer')])).toEqual([
      undefined,
      'error | 2 give no rows: prod-eu, prod-us | Why',
      'empty: No cluster gives rows',
    ]);
    expect(said([part('eu', 'reading'), part('us', 'noAnswer')])[2]).toBe('loading: ');
  });

  it('gives a hint where two may be the same one, and hides neither', () => {
    const twin = part('us', 'ready', 3, { maySameAs: 'eu' });
    expect(said([part('eu', 'ready', 3), twin])).toEqual([
      '6 Items from 2 clusters',
      'info | prod-us may be the same cluster as prod-eu',
      undefined,
    ]);
  });

  it('holds the rows that wait for a person apart from the count', () => {
    const { wait, count } = coverageOf({
      parts: [part('eu', 'ready', 52), part('us', 'ready', 47)],
      held: [{ connection: 'us', rows: 47 }],
      broken: new Map(),
      nameOf: (key) => NAMES[key],
      title: 'Items',
      nouns: { one: 'Item', other: 'Items' },
      reaches: { one: 'cluster', other: 'clusters' },
      clock: () => '',
      app: 'Cloud',
      phase: 'ready',
    });
    expect(wait).toBe('47 Items from prod-us');
    expect(count).toMatchObject({ rows: 52, other: 'Items from prod-eu' });
  });

  it('says of one whose rows the plugin could not make that it could not be read here', () => {
    const parts = [part('eu', 'ready', 1), part('us', 'ready', 1)];
    expect(said(parts, { broken: new Map([['us', 'x']]) })[1]).toBe(
      'error | prod-us gives no rows: could not be read here',
    );
  });
});
