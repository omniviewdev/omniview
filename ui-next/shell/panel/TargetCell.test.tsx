import { VisualSourceProvider } from '@omniviewdev/kit';
import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { fakeVisuals } from '../testingVisuals';
import { TargetCell } from './TargetCell';

// The Target of a row of Problems or Operations: the name of what it is about, and the glyph of the connection when it is about one, as the window's visual store has it (invented here, by key).

afterEach(cleanup);

const CONNECTION = { kind: 'connection', plugin: 'alpha', connection: 'c-1' } as const;
const KEY = 'conn:alpha/c-1';

const tilesOf = (root: HTMLElement): Array<string | null> =>
  [...root.querySelectorAll('[data-ov-part="avatar"]')].map(
    (tile) => tile.querySelector('[data-ov-letters]')?.getAttribute('data-ov-letters') ?? null,
  );

describe('the target of a row', () => {
  it('is the name in a box that carries the clip marker, with no tile, for a row about a plugin and for one with no subject', () => {
    const { container, rerender } = render(
      <TargetCell name="Alpha Cloud" subject={{ kind: 'plugin', plugin: 'alpha' }} />,
    );
    expect(container.querySelector('[data-ov-clip]')?.textContent).toBe('Alpha Cloud');
    expect(tilesOf(container)).toEqual([]);

    rerender(<TargetCell name="Alpha Cloud" subject={undefined} />);
    expect(container.querySelector('[data-ov-clip]')?.textContent).toBe('Alpha Cloud');
    expect(tilesOf(container)).toEqual([]);
  });

  it("is the connection's tile before its name for a row about a connection", () => {
    const { container } = render(
      <VisualSourceProvider source={fakeVisuals({ [KEY]: { letters: 'NY' } }).source}>
        <TargetCell name="north" subject={CONNECTION} />
      </VisualSourceProvider>,
    );
    expect(tilesOf(container)).toEqual(['NY']);
    expect(container.querySelector('[data-ov-clip]')?.textContent).toBe('north');
  });

  it("is what the store has for the connection, and a change of it draws this tile and no other connection's", () => {
    const store = fakeVisuals({ [KEY]: { icon: 'database', tone: 'teal' } });
    const { container } = render(
      <VisualSourceProvider source={store.source}>
        <TargetCell name="north" subject={CONNECTION} />
        <TargetCell
          name="south"
          subject={{ kind: 'connection', plugin: 'alpha', connection: 'c-2' }}
        />
      </VisualSourceProvider>,
    );
    expect(container.querySelectorAll('[data-ov-glyph="database"]')).toHaveLength(1);
    expect(store.listeners(KEY)).toBe(1);

    store.set(KEY, { src: '/_visuals/north.png', tone: 'teal' });
    expect(
      [...container.querySelectorAll('img')].map((picture) => picture.getAttribute('src')),
    ).toEqual(['/_visuals/north.png']);
  });
});
