import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Field } from '../Field';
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

describe('GlyphPicker in a Field', () => {
  it('is named, described and locked by the Field', () => {
    const chosen = vi.fn();
    render(
      <Field label="Visual" disabledReason="Locked by policy">
        <GlyphPicker glyphs={['activity', 'archive']} value="activity" onValueChange={chosen} />
      </Field>,
    );
    const group = screen.getByRole('radiogroup', { name: 'Visual' });
    expect(group.getAttribute('aria-describedby')).not.toBeNull();
    fireEvent.click(screen.getByRole('radio', { name: 'archive' }));
    expect(chosen).not.toHaveBeenCalled();
    expect(screen.getByRole('radio', { name: 'archive' }).getAttribute('aria-disabled')).toBe(
      'true',
    );
  });

  it('keeps a choice that is unavailable for a reason reachable and unchosen', () => {
    const chosen = vi.fn();
    render(
      <GlyphPicker
        label="Glyph"
        glyphs={[]}
        choices={[{ id: 'pack', label: 'Pack image', visual: {}, disabledReason: 'No pack.' }]}
        value={null}
        onValueChange={chosen}
      />,
    );
    const radio = screen.getByRole('radio', { name: 'Pack image' });
    fireEvent.click(radio);
    expect(chosen).not.toHaveBeenCalled();
    expect(radio.tabIndex).toBe(0);
    expect(radio.getAttribute('aria-disabled')).toBe('true');
  });

  it('keeps the element that announces no matches mounted', () => {
    render(
      <GlyphPicker label="Glyph" glyphs={['activity']} value={null} onValueChange={vi.fn()} />,
    );
    expect(screen.getByRole('status').textContent).toBe('');
  });

  it('is unavailable as a whole for a reason: nothing is chosen, and the grid and each glyph say why', () => {
    const chosen = vi.fn();
    render(
      <GlyphPicker
        label="Glyph"
        search="Search glyphs"
        glyphs={['activity', 'box']}
        value={null}
        onValueChange={chosen}
        disabledReason="Saving"
      />,
    );
    for (const radio of screen.getAllByRole('radio')) {
      fireEvent.click(radio);
      expect(radio.getAttribute('aria-disabled')).toBe('true');
    }

    expect(chosen).not.toHaveBeenCalled();
    expect(
      document.getElementById(screen.getByRole('radiogroup').getAttribute('aria-describedby') ?? '')
        ?.textContent,
    ).toBe('Saving');
  });
});
