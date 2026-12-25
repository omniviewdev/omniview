import { VisualSourceProvider } from '@omniviewdev/kit';
import { connectionVisualKey } from '@omniviewdev/runtime/ui/v2';
import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { fakeVisuals } from '../testingVisuals';
import { TargetCell } from './TargetCell';

// The Target of a row of Problems or Operations: the name of what it is about, and the glyph of the connection when it is about one, as the window's visual store has it (invented here, by key).

afterEach(cleanup);

const CONNECTION = { kind: 'connection', plugin: 'alpha', connection: 'c-1' } as const;
const KEY = connectionVisualKey('alpha', 'c-1');

const glyphsOf = (root: HTMLElement): Array<string | null> => [...root.querySelectorAll('[data-ov-glyph]')].map((glyph) => glyph.getAttribute('data-ov-glyph'));

describe('the target of a row', () => {
  it('is the name in a box that carries the clip marker, with no glyph, for a row about a plugin and for one with no subject', () => {
    const { container, rerender } = render(<TargetCell name="Alpha Cloud" subject={{ kind: 'plugin', plugin: 'alpha' }} />);
    expect(container.querySelector('[data-ov-clip]')?.textContent).toBe('Alpha Cloud');
    expect(container.querySelector('[data-ov-glyph]')).toBeNull();

    rerender(<TargetCell name="Alpha Cloud" subject={undefined} />);
    expect(container.querySelector('[data-ov-clip]')?.textContent).toBe('Alpha Cloud');
    expect(container.querySelector('[data-ov-glyph]')).toBeNull();
  });

  it('says the connection after the name, in a box of its own that is cut apart from it', () => {
    const { container } = render(<TargetCell name="web-1" connection="production" subject={undefined} />);
    expect([...container.querySelectorAll('[data-ov-clip]')].map((box) => box.textContent)).toEqual(['web-1', 'production']);
  });

  it('is the connection\'s glyph before its name for a row about a connection: the server until the window\'s store has a visual for the connection\'s key', () => {
    const { container } = render(<TargetCell name="north" subject={CONNECTION} />);
    expect(glyphsOf(container)).toEqual(['server']);
    expect(container.querySelector('[data-ov-clip]')?.textContent).toBe('north');
  });

  it('is what the store has for the connection: its glyph, or its picture, and a change of it draws this glyph and no other connection\'s', () => {
    const store = fakeVisuals({ [KEY]: { icon: 'database' } });
    const { container } = render(
      <VisualSourceProvider source={store.source}>
        <TargetCell name="north" subject={CONNECTION} />
        <TargetCell name="south" subject={{ kind: 'connection', plugin: 'alpha', connection: 'c-2' }} />
      </VisualSourceProvider>,
    );
    expect(glyphsOf(container)).toEqual(['database', 'server']);
    expect(store.listeners(KEY)).toBe(1);

    store.set(KEY, { src: '/_visuals/north.png' });
    expect([...container.querySelectorAll('img')].map((picture) => picture.getAttribute('src'))).toEqual(['/_visuals/north.png']);
    expect(glyphsOf(container)).toEqual(['server']);
  });
});
