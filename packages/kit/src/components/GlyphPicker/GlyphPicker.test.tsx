import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { GlyphPicker } from './GlyphPicker';

const radios = () => screen.getAllByRole('radio');
const names = () => radios().map((radio) => radio.getAttribute('aria-label'));
const press = (key: string) => {
  fireEvent.keyDown(document.activeElement ?? document.body, { key });
};

describe('GlyphPicker', () => {
  const GLYPHS = ['activity', 'arrow-down', 'archive'] as const;

  it('names the glyphs in words, puts the choices around them and checks the value', () => {
    render(
      <GlyphPicker
        label="Glyph"
        glyphs={GLYPHS}
        choices={[{ id: 'pack', label: 'Pack image', visual: { src: '/a.png' } }]}
        trailing={[{ id: 'own', label: 'Own image', visual: { icon: 'file' } }]}
        value="arrow-down"
        onValueChange={() => undefined}
      />,
    );
    expect(names()).toEqual(['Pack image', 'activity', 'arrow down', 'archive', 'Own image']);
    expect(screen.getByRole('radio', { checked: true }).getAttribute('aria-label')).toBe(
      'arrow down',
    );
    expect(radios().filter((radio) => radio.tabIndex === 0)).toHaveLength(1);
  });

  it('is one Tab stop: arrows move the focus and only a press chooses', () => {
    const chosen = vi.fn();
    render(<GlyphPicker label="Glyph" glyphs={GLYPHS} value="activity" onValueChange={chosen} />);
    radios()[0]?.focus();
    press('ArrowRight');
    expect(document.activeElement).toBe(radios()[1]);
    press('End');
    expect(document.activeElement).toBe(radios()[2]);
    expect(chosen).not.toHaveBeenCalled();
    fireEvent.click(radios()[2]!);
    expect(chosen).toHaveBeenCalledWith('archive');
  });

  it('filters by every word typed, in the glyphs and the choices, and says when nothing matches', () => {
    render(
      <GlyphPicker
        label="Glyph"
        search="Search glyphs"
        glyphs={GLYPHS}
        value={null}
        onValueChange={() => undefined}
      />,
    );
    const field = screen.getByRole('searchbox', { name: 'Search glyphs' });
    fireEvent.change(field, { target: { value: 'dow arr' } });
    expect(names()).toEqual(['arrow down']);
    fireEvent.change(field, { target: { value: 'zzz' } });
    expect(screen.queryAllByRole('radio')).toHaveLength(0);
    expect(screen.getByText('No matches')).toBeDefined();
  });
});
