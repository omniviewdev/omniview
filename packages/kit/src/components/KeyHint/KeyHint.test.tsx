import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { KeyHint } from './index';

describe('KeyHint', () => {
  it('draws one cap per key, writes the grammar for the platform, and stays a plain keyboard mark without a binding or a tab stop', () => {
    render(<KeyHint keys="Mod+Shift+T" platform="other" data-testid="hint" />);
    const hint = screen.getByTestId('hint');
    expect(hint.tagName).toBe('KBD');
    expect([...hint.querySelectorAll('[data-ov-key-cap]')].map((cap) => cap.textContent)).toEqual(['Ctrl', 'Shift', 'T']);
    expect([...hint.querySelectorAll('[data-ov-key-joiner]')]).toHaveLength(2);
    expect(hint.querySelector('[aria-hidden="true"]')?.textContent).toBe('Ctrl+Shift+T');
    expect(hint.hasAttribute('aria-keyshortcuts')).toBe(false);
    expect(hint.tabIndex).toBe(-1);
  });

  it('joins the glyphs of a Mac chord without pluses', () => {
    render(<KeyHint keys="Mod+Shift+Enter" platform="mac" data-testid="hint" />);
    const hint = screen.getByTestId('hint');
    expect(hint.querySelector('[aria-hidden="true"]')?.textContent).toBe('⌘⇧↵');
    expect([...hint.querySelectorAll('[data-ov-key-joiner]')]).toHaveLength(0);
  });

  it('says the keys in words, never in glyphs', () => {
    render(<KeyHint keys="Mod+K" platform="mac" data-testid="hint" />);
    const hint = screen.getByTestId('hint');
    expect(hint.querySelector('[aria-hidden="true"]')?.textContent).toBe('⌘K');
    expect(hint.querySelector('[aria-hidden="true"] ~ span')?.textContent).toBe('Command K');
  });

  it('keeps text that is already written for a platform, split into caps', () => {
    render(<KeyHint keys="Ctrl+Alt+," platform="other" data-testid="hint" />);
    const hint = screen.getByTestId('hint');
    expect(hint.querySelector('[aria-hidden="true"]')?.textContent).toBe('Ctrl+Alt+,');
    expect([...hint.querySelectorAll('[data-ov-key-cap]')].map((cap) => cap.textContent)).toEqual(['Ctrl', 'Alt', ',']);
  });

  it('takes one cap for a key that is no chord and one cap for a key of two words', () => {
    render(<div>
      <KeyHint keys="Escape" platform="mac" data-testid="esc" />
      <KeyHint keys="PageUp" platform="mac" data-testid="page" />
    </div>);
    expect(screen.getByTestId('esc').querySelectorAll('[data-ov-key-cap]')).toHaveLength(1);
    expect(screen.getByTestId('page').querySelectorAll('[data-ov-key-cap]')).toHaveLength(1);
    expect(screen.getByTestId('page').querySelector('[aria-hidden="true"] ~ span')?.textContent).toBe('Page Up');
  });

  it('isolates only the chord in RTL and puts the action beside it', () => {
    render(
      <>
        <button aria-describedby="hint">Open</button>
        <p id="hint" dir="rtl">
          <KeyHint keys="Mod+Enter" label="فتح" platform="mac" data-testid="pair" />
        </p>
      </>,
    );
    const pair = screen.getByTestId('pair');
    const chord = pair.querySelector('kbd');
    expect(chord?.closest('[dir]')).toBe(chord);
    expect(chord?.getAttribute('dir')).toBe('ltr');
    expect(chord?.querySelector('[aria-hidden="true"]')?.textContent).toBe('⌘↵');
    expect(chord?.nextElementSibling).toBe(screen.getByText('فتح'));
    expect(chord?.nextElementSibling?.closest('[dir]')?.getAttribute('dir')).toBe('rtl');
    expect(screen.getByRole('button', { name: 'Open', description: 'Command Enter فتح' })).toBeDefined();
  });
});
