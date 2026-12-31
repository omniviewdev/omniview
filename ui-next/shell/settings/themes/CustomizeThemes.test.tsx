import { Sheet, ThemeCatalog } from '@omniviewdev/kit';
import type { CompileThemeFamily } from '@omniviewdev/kit/theme';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ThemePreview } from '../../../appearance';
import { installDialog } from '../../palette/testing';
import { Activity } from 'react';
import { heldDrafts } from '../../core/drafts';
import { CustomizeThemes } from './CustomizeThemes';
import type { UserTheme } from './themeDraft';

const host = vi.hoisted(() => ({
  preview: undefined as ThemePreview | undefined,
  ListUserThemes: vi.fn<() => Promise<readonly UserTheme[]>>(),
  SaveUserTheme: vi.fn<(json: string, revision: string) => Promise<UserTheme>>(),
  RenameUserTheme: vi.fn<(id: string, name: string, revision: string) => Promise<UserTheme>>(),
  DeleteUserTheme: vi.fn<(id: string, revision: string) => Promise<void>>(),
  ExportUserTheme: vi.fn<(id: string, revision: string, json: unknown) => Promise<string>>(),
}));
vi.mock('../../../appearance', () => ({ useThemePreview: () => host.preview }));
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/themeservice',
  () => host,
);

const installed = {
  schema: 'omniview.theme/v1',
  contract: 3,
  id: 'palette',
  name: 'Palette',
  variants: [
    {
      id: 'night',
      name: 'Night',
      scheme: 'dark',
      extends: 'builtin:void',
      colors: { 'border-control': '#808A98', 'fg-secondary': '#98A4B0' },
    },
  ],
} as const satisfies CompileThemeFamily;
const installedID = 'plugin:demo/palette/night';

class TestSheet {
  replaceSync(_rule: string) {
    /* jsdom cannot install a constructed stylesheet. */
  }
}

beforeEach(() => {
  installDialog();
  vi.stubGlobal('CSSStyleSheet', TestSheet);
  host.ListUserThemes.mockResolvedValue([]);
});

afterEach(() => {
  cleanup();
  vi.resetAllMocks();
  vi.unstubAllGlobals();
});

function detachedCatalog() {
  const target = document.implementation.createHTMLDocument('Theme catalog');
  Object.defineProperty(target, 'adoptedStyleSheets', { value: [], writable: true });
  return new ThemeCatalog(target);
}

async function customize(catalog: ThemeCatalog, id: string, onCloseSettings?: () => void) {
  host.preview = { catalog, committed: () => id, preview: vi.fn(), commit: vi.fn() };
  render(
    onCloseSettings ? (
      <Sheet title="Settings" onClose={onCloseSettings}>
        <CustomizeThemes />
      </Sheet>
    ) : (
      <CustomizeThemes />
    ),
  );
  fireEvent.click(screen.getByRole('button', { name: 'Customize' }));
  const editor = screen.getByRole('dialog', { name: 'Customize theme' });
  await within(editor).findByRole('textbox', { name: 'Theme name' });
  return within(editor);
}

function input(name: string, value: string) {
  fireEvent.change(screen.getByRole('textbox', { name }), { target: { value } });
}

function openRole(role: string) {
  input('Search roles', role);
  fireEvent.click(screen.getByRole('button', { name: role }));
}

function galleryColor(role: string, color: string) {
  const gallery = screen.getByRole('region', { name: 'Theme gallery' });
  expect(gallery.querySelector('style')).toHaveTextContent(
    new RegExp(`--ov-${role}:\\s*${color};`, 'i'),
  );
}

describe('Customize theme', () => {
  it('writes the colors of the system pair out in a copy, which no family can extend', async () => {
    const catalog = detachedCatalog();
    const editor = await customize(catalog, 'system-light');
    host.SaveUserTheme.mockImplementation(async (json) => {
      const family = JSON.parse(json) as CompileThemeFamily;
      return { id: family.id, revision: 'saved-1', family };
    });
    input('Theme name', 'My own look');
    fireEvent.click(editor.getByRole('button', { name: 'Save theme' }));
    await editor.findByText('Theme saved. Find it under Yours in Appearance.');
    const { variants } = JSON.parse(host.SaveUserTheme.mock.calls[0][0]) as CompileThemeFamily;
    expect(variants[0]).toMatchObject({
      extends: 'builtin:light',
      colors: { 'bg-window': catalog.getDefinition('system-light')?.colors['bg-window'] },
    });
  });

  it('edits a personal child of an installed theme, fans palette edits out live, and saves without changing the parent', async () => {
    const catalog = detachedCatalog();
    catalog.replace('demo', [installed]);
    const base = catalog.getDefinition(installedID)!;
    const editor = await customize(catalog, installedID);
    input('Theme name', 'One of my themes');
    const save = editor.getByRole('button', { name: 'Save theme' });
    openRole('accent');
    input('Color for accent', '#3F8AE0');
    galleryColor('accent', '#3F8AE0');
    expect(save).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(save);
    expect(host.SaveUserTheme).not.toHaveBeenCalled();
    input('Color for accent', base.colors.accent);

    fireEvent.click(editor.getByRole('button', { name: /^Palette/ }));
    input('Palette name', 'gleam');
    input('Palette color', '#123456');
    fireEvent.click(editor.getByRole('button', { name: 'Add palette color' }));
    for (const role of ['hover-row', 'hover-toolbar']) {
      openRole(role);
      fireEvent.change(editor.getByRole('combobox', { name: `Palette for ${role}` }), {
        target: { value: 'gleam' },
      });
    }

    input('Color for palette gleam', '#355677');
    galleryColor('hover-row', '#355677');
    galleryColor('hover-toolbar', '#355677');
    expect(editor.getByRole('button', { name: 'hover-toolbar' })).toHaveAccessibleDescription(
      /This theme · gleam/,
    );
    expect(catalog.getDefinition(installedID)?.colors['hover-toolbar']).toBe(
      base.colors['hover-toolbar'],
    );

    host.SaveUserTheme.mockImplementation(async (json) => {
      const family = JSON.parse(json) as CompileThemeFamily;
      return { id: family.id, revision: 'saved-1', family };
    });
    fireEvent.click(save);
    await editor.findByText('Theme saved. Find it under Yours in Appearance.');
    const [json, revision] = host.SaveUserTheme.mock.calls[0];
    expect(revision).toBe('');
    expect(JSON.parse(json)).toMatchObject({
      name: 'One of my themes',
      palette: { gleam: '#355677' },
      variants: [
        {
          extends: `theme:${installedID}`,
          colors: { 'hover-row': '{palette.gleam}', 'hover-toolbar': '{palette.gleam}' },
        },
      ],
    });
  });

  // A theme that is edited and not saved is asked about before its window goes.
  it('holds an edited theme as a draft, and not one that is as it was opened', async () => {
    const catalog = detachedCatalog();
    catalog.replace('demo', [installed]);
    await customize(catalog, installedID);
    const held = () => heldDrafts().map((draft) => draft.title);
    expect(held()).toEqual([]);
    const opened = screen.getByRole<HTMLInputElement>('textbox', { name: 'Theme name' }).value;
    input('Theme name', 'Evening');
    expect(held()).toEqual(['Theme Evening']);
    input('Theme name', opened);
    expect(held()).toEqual([]);
    input('Theme name', 'Evening');
    cleanup();
    expect(held()).toEqual([]);
  });

  it('holds the name of a palette color that is typed and not added', async () => {
    const catalog = detachedCatalog();
    catalog.replace('demo', [installed]);
    await customize(catalog, installedID);
    const held = () => heldDrafts().map((draft) => draft.title);
    fireEvent.click(screen.getByRole('button', { name: /^Palette/ }));
    input('Palette name', 'ocean');
    input('Palette color', '#123456');
    expect(held()).toEqual(['Palette color ocean']);
    fireEvent.click(screen.getByRole('button', { name: /^Palette/ }));
    fireEvent.click(screen.getByRole('button', { name: /^Palette/ }));
    expect(screen.getByRole('textbox', { name: 'Palette name' })).toHaveValue('ocean');
    expect(screen.getByRole('textbox', { name: 'Palette color' })).toHaveValue('#123456');
    input('Palette name', '');
    expect(held()).toEqual([]);
    input('Palette name', 'ocean');
    fireEvent.click(screen.getByRole('button', { name: 'Add palette color' }));
    expect(held()).not.toContain('Palette color ocean');
  });

  // The page of the editor is hidden when another one is asked for (`Body.tsx`), and shown again with what was being edited.
  it('keeps the edited theme while its page is hidden', async () => {
    const catalog = detachedCatalog();
    catalog.replace('demo', [installed]);
    host.preview = { catalog, committed: () => installedID, preview: vi.fn(), commit: vi.fn() };
    const page = (mode: 'visible' | 'hidden') => (
      <Activity mode={mode}>
        <CustomizeThemes />
      </Activity>
    );
    const view = render(page('visible'));
    fireEvent.click(screen.getByRole('button', { name: 'Customize' }));
    await screen.findByRole('textbox', { name: 'Theme name' });
    input('Theme name', 'Evening');
    view.rerender(page('hidden'));
    view.rerender(page('visible'));
    await act(async () => undefined);
    expect(screen.getByRole('textbox', { name: 'Theme name' })).toHaveValue('Evening');
  });

  it('saves and resets a color under its current role name', async () => {
    const catalog = detachedCatalog();
    const original = catalog.getDefinition('void')!.colors['data-purple'];
    const editor = await customize(catalog, 'void');
    openRole('data-purple');

    input('Color for data-purple', '#C596F6');
    galleryColor('data-purple', '#C596F6');
    fireEvent.click(editor.getByRole('button', { name: 'Reset role' }));
    galleryColor('data-purple', original);
    input('Color for data-purple', '#C596F6');

    host.SaveUserTheme.mockImplementation(async (json) => {
      const family = JSON.parse(json) as CompileThemeFamily;
      return { id: family.id, revision: 'saved', family };
    });
    fireEvent.click(editor.getByRole('button', { name: 'Save theme' }));
    await editor.findByText('Theme saved. Find it under Yours in Appearance.');
    const family = JSON.parse(host.SaveUserTheme.mock.calls[0][0]) as CompileThemeFamily;
    expect(family.variants[0].colors).toEqual({ 'data-purple': '#C596F6' });
  });

  it('opens the committed personal variant, uses its revision, and keeps a conflicted edit until discarded', async () => {
    const family = {
      ...installed,
      id: 'custom',
      name: 'My shades',
      variants: [
        { id: 'first', name: 'First', scheme: 'dark', extends: 'builtin:void' },
        {
          id: 'second',
          name: 'Second',
          scheme: 'dark',
          extends: 'builtin:void',
          colors: { 'hover-row': '#2A3744' },
        },
      ],
    } as const satisfies CompileThemeFamily;
    const record = { id: family.id, revision: 'prior', family };
    host.ListUserThemes.mockResolvedValue([record]);
    const catalog = detachedCatalog();
    catalog.replace({ kind: 'user' }, [family]);
    const onCloseSettings = vi.fn();
    const editor = await customize(catalog, 'user:custom/second', onCloseSettings);
    expect(editor.getByRole('combobox', { name: 'Variant' })).toHaveValue('second');
    openRole('hover-row');
    input('Color for hover-row', '#567891');
    host.SaveUserTheme.mockRejectedValue(
      new Error('user_theme_conflict: The theme changed. Reopen it before saving.'),
    );
    fireEvent.click(editor.getByRole('button', { name: 'Save theme' }));
    expect(await editor.findByRole('alert')).toHaveTextContent(
      'The theme changed. Reopen it before saving.',
    );
    expect(host.SaveUserTheme.mock.calls[0]?.[1]).toBe('prior');
    expect(editor.getByRole('textbox', { name: 'Color for hover-row' })).toHaveValue('#567891');

    fireEvent.click(editor.getByRole('button', { name: 'Done' }));
    const discard = screen.getByRole('dialog', { name: 'Discard changes' });
    const nativeWindowKey = vi.fn();
    document.addEventListener('keydown', nativeWindowKey);
    try {
      expect(fireEvent.keyDown(discard, { key: 'Escape' })).toBe(true);
      expect(nativeWindowKey).not.toHaveBeenCalled();
    } finally {
      document.removeEventListener('keydown', nativeWindowKey);
    }

    fireEvent(discard, new Event('cancel', { cancelable: true }));
    expect(discard).not.toBeInTheDocument();
    expect(editor.getByRole('textbox', { name: 'Color for hover-row' })).toHaveValue('#567891');
    expect(onCloseSettings).not.toHaveBeenCalled();
  });

  it('renames and deletes only the saved family, with confirmation and new revisions', async () => {
    const family = { ...installed, id: 'custom', name: 'Original' };
    host.ListUserThemes.mockResolvedValue([{ id: family.id, revision: 'r1', family }]);
    host.RenameUserTheme.mockImplementation(async (id, name) => ({
      id,
      revision: 'r2',
      family: { ...family, name },
    }));
    host.DeleteUserTheme.mockResolvedValue(undefined);
    const editor = await customize(detachedCatalog(), 'void');
    fireEvent.change(editor.getByRole('combobox', { name: 'Personal theme' }), {
      target: { value: family.id },
    });
    fireEvent.click(editor.getByRole('button', { name: 'Rename' }));
    const rename = within(screen.getByRole('dialog', { name: 'Rename theme' }));
    fireEvent.change(rename.getByRole('textbox', { name: 'Theme name' }), {
      target: { value: 'Renamed' },
    });
    fireEvent.click(rename.getByRole('button', { name: 'Rename theme' }));
    await editor.findByText('Theme renamed.');
    expect(host.RenameUserTheme).toHaveBeenCalledWith('custom', 'Renamed', 'r1');
    expect(editor.getByRole('combobox', { name: 'Personal theme' })).toHaveValue('custom');
    expect(editor.getByRole('textbox', { name: 'Theme name' })).toHaveValue('Renamed');

    fireEvent.click(editor.getByRole('button', { name: 'Delete' }));
    fireEvent.click(
      within(screen.getByRole('dialog', { name: 'Delete theme' })).getByRole('button', {
        name: 'Cancel',
      }),
    );
    expect(host.DeleteUserTheme).not.toHaveBeenCalled();
    fireEvent.click(editor.getByRole('button', { name: 'Delete' }));
    fireEvent.click(
      within(screen.getByRole('dialog', { name: 'Delete theme' })).getByRole('button', {
        name: 'Delete theme',
      }),
    );
    await editor.findByText('Theme deleted.');
    expect(host.DeleteUserTheme).toHaveBeenCalledWith('custom', 'r2');
    expect(editor.queryByRole('option', { name: 'Renamed' })).not.toBeInTheDocument();
    expect(host.SaveUserTheme).not.toHaveBeenCalled();
  });

  it('adjusts only the selected role until its reported WCAG pair passes', async () => {
    const catalog = detachedCatalog();
    const base = catalog.getDefinition('void')!;
    const editor = await customize(catalog, 'void');
    openRole('fg-over-accent');
    input('Color for fg-over-accent', base.colors.accent);
    const fix = editor.getByRole('button', {
      name: 'Fix lightness',
      description: 'fg-over-accent / accent · Needs 4.5:1',
    });
    const pair = fix.closest('li')!;
    expect(within(pair).getByText(/WCAG 1\.00:1.*Error/)).toBeInTheDocument();
    expect(within(pair).getByText(/APCA Lc 0\.0/)).toBeInTheDocument();
    expect(editor.queryByRole('button', { name: 'Pick from screen' })).not.toBeInTheDocument();
    fireEvent.click(fix);
    expect(within(pair).getByText(/Pass/)).toBeInTheDocument();
    galleryColor('accent', base.colors.accent);
    expect(editor.getByRole('textbox', { name: 'Color for fg-over-accent' })).not.toHaveValue(
      base.colors.accent,
    );
  });

  it('exports the saved revision and not the colors currently being edited', async () => {
    vi.stubGlobal('webkit', { messageHandlers: { external: { postMessage: vi.fn() } } });
    const family = { ...installed, id: 'custom', name: 'Saved' };
    host.ListUserThemes.mockResolvedValue([{ id: family.id, revision: 'export-r1', family }]);
    host.ExportUserTheme.mockResolvedValue('/chosen/theme-custom');
    const catalog = detachedCatalog();
    catalog.replace({ kind: 'user' }, [family]);
    const editor = await customize(catalog, 'user:custom/night');
    openRole('hover-row');
    input('Color for hover-row', '#112233');
    fireEvent.click(editor.getByRole('button', { name: 'Export theme' }));
    await editor.findByText('Theme exported to /chosen/theme-custom.');
    const [id, revision, portable] = host.ExportUserTheme.mock.calls[0];
    expect(id).toBe('custom');
    expect(revision).toBe('export-r1');
    expect(portable).toMatchObject({
      variants: [{ colors: { 'hover-row': catalog.getDefinition('void')!.colors['hover-row'] } }],
    });
    galleryColor('hover-row', '#112233');
  });

  it('shows the contrast pairs that prevent a saved theme from being exported', async () => {
    vi.stubGlobal('webkit', { messageHandlers: { external: { postMessage: vi.fn() } } });
    const family = {
      ...installed,
      id: 'custom',
      name: 'Void copy',
      variants: [
        { id: 'night', name: 'Night', scheme: 'dark', extends: 'builtin:void' },
        {
          id: 'unreadable',
          name: 'Unreadable',
          scheme: 'dark',
          extends: 'variant:night',
          colors: { 'border-control': '#191A1C' },
        },
      ],
    } as const satisfies CompileThemeFamily;
    host.ListUserThemes.mockResolvedValue([{ id: family.id, revision: 'export-r1', family }]);
    const catalog = detachedCatalog();
    catalog.replace({ kind: 'user' }, [family]);
    const editor = await customize(catalog, 'user:custom/night');

    fireEvent.click(editor.getByRole('button', { name: 'Export theme' }));

    expect(await editor.findByRole('alert')).toHaveTextContent(
      /Cannot export this theme:.*unreadable \(border-control \/ bg-island\)/,
    );
    expect(host.ExportUserTheme).not.toHaveBeenCalled();
  });

  it('offers the system eyedropper when supported and preserves the opacity of a sampled role', async () => {
    const pick = vi.fn().mockResolvedValue({ sRGBHex: '#317DB5' });
    vi.stubGlobal(
      'EyeDropper',
      class {
        open = pick;
      },
    );
    const editor = await customize(detachedCatalog(), 'void');
    openRole('hover-row');
    input('Color for hover-row', '#12345680');
    fireEvent.click(editor.getByRole('button', { name: 'Pick from screen' }));
    await waitFor(() =>
      expect(editor.getByRole('textbox', { name: 'Color for hover-row' })).toHaveValue('#317DB580'),
    );
    galleryColor('hover-row', '#317DB580');
  });
});
