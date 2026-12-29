import { describe, expect, it } from 'vitest';
import type { Change, Release } from './types';
import {
  announce,
  countsOf,
  forPerson,
  highlightsOf,
  inOrder,
  isMinor,
  stepsOf,
  upkeepOf,
} from './view';

const change = (id: string, more: Partial<Change> = {}): Change => ({
  id,
  kind: 'fixed',
  area: 'shell',
  title: id,
  text: 'What it is.',
  ...more,
});
const two = [change('a', { highlight: 1 }), change('b', { highlight: 2 })];

describe('how an update is told', () => {
  it.each([
    ['a large release', two, true, 'large', 'tab'],
    ['a patch with pictures', two, false, 'large', 'notice'],
    ['one highlight', two.slice(1), true, 'large', 'notice'],
    ['fixes only', [change('a')], true, 'large', 'notice'],
    ['nothing people notice', [], true, 'always', 'nothing'],
    ['every release, by choice', [change('a')], false, 'always', 'tab'],
    ['no news, by choice', two, true, 'never', 'nothing'],
    ['no news, but a step to take', [change('a', { action: 'Do it.' })], true, 'never', 'notice'],
    [
      'no news, and the step was before',
      [change('a', { action: 'Do it.', when: 'before' })],
      true,
      'never',
      'nothing',
    ],
    ['a setting that could not be read', two, true, undefined, 'notice'],
  ] as const)('%s', (_, changes, minor, setting, told) => {
    expect(announce(changes, { minor, setting })).toBe(told);
  });

  it('is a minor release where the first two numbers move', () => {
    expect(isMinor('0.36.2', '0.37.0')).toBe(true);
    expect(isMinor('0.37.0', '0.37.4')).toBe(false);
  });
});

it('puts what breaks first, then security, and counts each kind that is there', () => {
  const changes = [change('a'), change('b', { kind: 'new' }), change('c', { kind: 'security' })];
  expect(inOrder(changes).map(({ id }) => id)).toEqual(['c', 'b', 'a']);
  const breaking = change('d', { breaking: true });
  expect(inOrder([...changes, breaking]).map(({ id }) => id)).toEqual(['d', 'c', 'b', 'a']);
  expect(countsOf(changes)).toEqual([
    ['security', 1],
    ['new', 1],
    ['fixed', 1],
  ]);
});

it('leaves out plugin authors and other systems', () => {
  const changes = [
    change('all'),
    change('sdk', { audience: 'plugin-author' }),
    change('mac', { platforms: ['macos'] }),
    change('linux', { platforms: ['linux', 'windows'] }),
  ];
  expect(forPerson(changes, 'linux').map(({ id }) => id)).toEqual(['all', 'linux']);
});

it('shows the newest release first, and steps that break something before others', () => {
  const [old, now] = [change('old', { highlight: 1 }), change('now', { highlight: 2 })];
  const passed: Release[] = [
    { version: '1.0.0', areas: {}, changes: [old] },
    { version: '1.1.0', areas: {}, changes: [now] },
  ];
  expect(highlightsOf([old, now], passed).map(({ id }) => id)).toEqual(['now', 'old']);
  const steps = [change('a', { action: 'x' }), change('b', { action: 'y', breaking: true })];
  expect(stepsOf(steps).map(({ id }) => id)).toEqual(['b', 'a']);
});

it('adds up the maintenance of the releases that were passed', () => {
  const part = (changes: number, from: string, to: string): Release => ({
    version: to,
    areas: {},
    changes: [],
    maintenance: { changes, dependencies: [{ name: 'Go', from, to }] },
  });
  expect(upkeepOf([part(3, '1.1', '1.2'), part(4, '1.2', '1.3')])).toEqual({
    changes: 7,
    dependencies: [{ name: 'Go', from: '1.1', to: '1.3' }],
  });
});
