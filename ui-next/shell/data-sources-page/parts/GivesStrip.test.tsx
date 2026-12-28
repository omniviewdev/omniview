// @vitest-environment jsdom
import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { GivesStrip } from './GivesStrip';

afterEach(cleanup);

const GIVES = [
  { icon: 'chart-column', label: 'Metrics' },
  { icon: 'scroll-text', label: 'Logs' },
];

describe('GivesStrip', () => {
  it('is a list of each kind as a glyph and its word', () => {
    render(<GivesStrip label="Gives" gives={GIVES} />);
    const items = within(screen.getByRole('list', { name: 'Gives' })).getAllByRole('listitem');
    expect(items.map((item) => item.textContent)).toEqual(['Metrics', 'Logs']);
    expect(items.map((item) => item.querySelector('svg')?.getAttribute('data-ov-glyph'))).toEqual([
      'chart-column',
      'scroll-text',
    ]);
  });

  it('keeps the same words for a screen reader and as tips when only the glyphs are drawn', () => {
    render(<GivesStrip label="Gives" gives={GIVES} glyphsOnly />);
    const items = screen.getAllByRole('listitem');
    expect(items.map((item) => item.textContent)).toEqual(['Metrics', 'Logs']);
    expect(items.map((item) => item.getAttribute('data-ov-tip'))).toEqual(['Metrics', 'Logs']);
    expect(items.map((item) => item.querySelector('[data-ov-clip]'))).toEqual([null, null]);
  });

  it('draws a plain box for a glyph it does not know', () => {
    render(
      <GivesStrip
        gives={['constructor', '__proto__', 'no-such-glyph'].map((icon) => ({ icon, label: icon }))}
      />,
    );
    for (const item of screen.getAllByRole('listitem')) {
      expect(item.querySelector('svg')?.getAttribute('data-ov-glyph'), item.textContent ?? '').toBe(
        'box',
      );
    }
  });

  it('keeps a long word of a plugin whole in the document and lets the tip host show it where it is cut', () => {
    const long = `${'métriques '.repeat(30)}\nالقياسات`;
    render(<GivesStrip gives={[{ icon: 'scroll-text', label: long }]} />);
    expect(screen.getByRole('listitem').querySelector('[data-ov-clip]')?.textContent).toBe(long);
  });

  it('draws nothing with no kind', () => {
    expect(render(<GivesStrip label="Gives" gives={[]} />).container.childElementCount).toBe(0);
  });
});
