import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { COLOR_ROLES } from '../../generated/tokenNames';
import { THEME_PALETTES } from '../../generated/themePalettes';
import { DATA_COLORS } from '../../theme/dataColor';
import { STATUS_ROLES } from '../Status/roles';
import { ThemeGallery, type ThemeGalleryDefinition } from './index';

const base = THEME_PALETTES[0];
const gallery = (name = 'Theme gallery') => screen.getByRole('region', { name });
const accentOf = (element: Element) =>
  getComputedStyle(element).getPropertyValue('--ov-accent').trim().toLowerCase();

function setAccent(accent: string): ThemeGalleryDefinition {
  return { scheme: base.scheme, colors: { ...base.colors, accent } };
}

describe('ThemeGallery', () => {
  it('paints a contrast-failing edit immediately without changing the window or another preview', () => {
    const root = document.documentElement;
    const adopted = document.adoptedStyleSheets;
    const rootWrites = new MutationObserver(() => undefined);
    const installed = document.createElement('style');
    installed.textContent = ':root { --ov-accent: #123456; }';
    document.head.append(installed);
    const installedRules = installed.sheet?.cssRules;
    rootWrites.observe(root, { attributes: true });
    try {
      const comparison = setAccent('#3571ca');
      const scene = (definition: ThemeGalleryDefinition) => (
        <>
          <ThemeGallery label="Draft preview" definition={definition} />
          <ThemeGallery label="Comparison preview" definition={comparison} />
        </>
      );
      const view = render(scene(base));
      expect(accentOf(gallery('Draft preview'))).toBe(base.colors.accent.toLowerCase());
      expect(accentOf(root)).toBe('#123456');

      // Both inks are the same, so the primary action reaches only 1:1 contrast.
      const foreground = base.colors['fg-over-accent'];
      view.rerender(scene(setAccent(foreground)));
      expect(accentOf(gallery('Draft preview'))).toBe(foreground.toLowerCase());
      expect(accentOf(gallery('Comparison preview'))).toBe('#3571ca');
      expect(accentOf(root)).toBe('#123456');
      expect(document.adoptedStyleSheets).toBe(adopted);
      expect(installed.sheet?.cssRules).toBe(installedRules);
      expect(rootWrites.takeRecords()).toEqual([]);
    } finally {
      rootWrites.disconnect();
      installed.remove();
    }
  });

  it('cannot use a malformed color to publish rules outside the preview', () => {
    const root = document.documentElement;
    render(<ThemeGallery definition={setAccent('#fff; } } :root { --ov-accent: #102938; } /*')} />);
    expect(accentOf(gallery())).toBe(base.colors.accent.toLowerCase());
    expect(accentOf(root)).not.toBe('#102938');
  });

  it('shows all preview surfaces, status states, ANSI colors and chart hues together', () => {
    // The production table needs a viewport; jsdom has no layout.
    const height = vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(260);
    const width = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(480);
    try {
      render(<ThemeGallery definition={base} />);
      const preview = within(gallery());
      expect(preview.getAllByRole('tab').map((tab) => tab.getAttribute('aria-selected'))).toEqual(
        expect.arrayContaining(['true', 'false']),
      );
      const table = within(
        within(preview.getByRole('region', { name: 'Example resources' })).getByRole('table'),
      );
      const statuses = table
        .getAllByRole('row')
        .flatMap((row) =>
          Array.from(row.querySelectorAll('[data-ov-status-glyph]'), (glyph) =>
            glyph.parentElement?.getAttribute('data-ov-role'),
          ),
        );
      expect(new Set(statuses)).toEqual(new Set(STATUS_ROLES));
      for (const name of [
        'Detail panel',
        'Code editor',
        'Terminal',
        'Chart',
        'Graph',
        'Diff',
        'Menu',
        'Tooltip',
        'Dialog',
        'Selection and focus',
      ]) {
        expect(preview.getByRole('region', { name })).not.toBeNull();
      }

      const inspector = within(preview.getByRole('region', { name: 'Detail panel' }));
      fireEvent.click(table.getByRole('checkbox', { name: 'Select Cache' }));
      expect(inspector.getByText('Cache')).toBeTruthy();
      expect(inspector.getByText('Degraded')).toBeTruthy();
      fireEvent.click(preview.getByRole('tab', { name: 'Jobs' }));
      expect(inspector.getByText('Pack artifacts')).toBeTruthy();
      const terminal = within(preview.getByRole('list', { name: 'ANSI colors' }));
      expect(terminal.getAllByRole('listitem').map((item) => `ansi-${item.textContent}`)).toEqual(
        COLOR_ROLES.filter((role) => role.startsWith('ansi-')),
      );
      const series = within(preview.getByRole('list', { name: 'Chart series' }));
      expect(series.getAllByRole('listitem').map((item) => item.textContent)).toEqual(DATA_COLORS);
    } finally {
      height.mockRestore();
      width.mockRestore();
    }
  });

  it('keeps preview commands and validation inside their own gallery', () => {
    render(
      <>
        <ThemeGallery definition={base} label="Draft" />
        <ThemeGallery definition={base} label="Installed" />
      </>,
    );
    const draft = within(gallery('Draft'));
    const installed = within(gallery('Installed'));
    const target = draft.getByRole('textbox', { name: 'Target name' });
    expect(target.getAttribute('aria-invalid')).toBe('true');
    fireEvent.change(target, { target: { value: 'worker' } });
    expect(target.getAttribute('aria-invalid')).not.toBe('true');
    expect(
      installed.getByRole('textbox', { name: 'Target name' }).getAttribute('aria-invalid'),
    ).toBe('true');

    fireEvent.click(
      within(draft.getByRole('dialog', { name: 'Save changes' })).getByRole('button', {
        name: 'Save',
      }),
    );
    expect(draft.queryByRole('dialog')).toBeNull();
    expect(draft.getByText('Changes saved.')).toBeTruthy();
    expect(installed.getByRole('dialog', { name: 'Save changes' })).toBeTruthy();
    fireEvent.click(draft.getByRole('button', { name: 'Open details' }));
    expect(draft.getByRole('dialog', { name: 'Save changes' })).toBeTruthy();
  });
});
