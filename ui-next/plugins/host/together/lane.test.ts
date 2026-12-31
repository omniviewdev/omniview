import { describe, expect, it } from 'vitest';
import type { ScopeValuesState } from '../scopes';
import { chosenIn, dimensionsOf, valuesOf } from './lane';

const ready = (...values: readonly string[]): ScopeValuesState => ({ status: 'ready', values });

describe('what a list over several connections is narrowed by', () => {
  it('is what the plugin narrows by, where it is a column of the list', () => {
    const dimensions = [{ dimension: 'team' }, { dimension: 'zone' }] as never;
    expect(
      dimensionsOf(dimensions, { columns: ['name', 'team'] }).map(({ dimension }) => dimension),
    ).toEqual(['team']);
  });

  it('offers the values of all, in one order, and says whose one is that a single one has', () => {
    const { state, only } = valuesOf([
      { name: 'eu', state: ready('team-10', 'team-2') },
      { name: 'us', state: ready('team-2', 'ops') },
    ]);
    expect(state).toEqual({ status: 'ready', values: ['ops', 'team-2', 'team-10'] });
    expect([...only]).toEqual([
      ['team-10', 'eu'],
      ['ops', 'us'],
    ]);
  });

  it('does not say that it has them all while one is not known', () => {
    const { state } = valuesOf([
      { name: 'eu', state: ready('ops') },
      { name: 'us', state: { status: 'idle', values: [] } },
    ]);
    expect(state).toEqual({ status: 'idle', values: ['ops'] });
  });

  it('does not say that a value is of one alone while another did not say which it has', () => {
    const { state, only, refused } = valuesOf([
      { name: 'eu', state: { status: 'failed', values: [], code: 'FORBIDDEN', kept: false } },
      { name: 'us', state: ready('team-2', 'ops') },
    ]);
    expect(state.values).toEqual(['ops', 'team-2']);
    expect([...only]).toEqual([]);
    expect(refused).toEqual(['eu']);
  });

  it('is everything where nothing is chosen', () => {
    expect(chosenIn(undefined, { dimension: 'team' })).toEqual({ dimension: 'team', match: 'any' });
    expect(chosenIn({ scope: { team: ['ops'] } }, { dimension: 'team' })).toEqual({
      dimension: 'team',
      match: 'oneOf',
      values: ['ops'],
    });
  });
});
