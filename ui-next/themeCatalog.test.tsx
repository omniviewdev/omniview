import { ThemeProvider, useCatalogThemes, useTheme } from '@omniviewdev/kit';
import type { CompileThemeFamily } from '@omniviewdev/kit/theme';
import { act, cleanup, render, screen } from '@testing-library/react';
import { StrictMode } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { preloadThemeCatalog, useThemeCatalog, type ThemeCatalogRead, type ThemeCatalogSource } from './themeCatalog';

const night = { id: 'night', name: 'Ice Night', scheme: 'dark', extends: 'builtin:void', colors: {
  'border-control': '#808A98', 'fg-secondary': '#98A4B0',
} } as const;
const ice = { schema: 'omniview.theme/v1', contract: 3, id: 'ice', name: 'Ice', variants: [night] } as const satisfies CompileThemeFamily;
const selected = 'plugin:ice-pack/ice/night';

function WindowThemes() {
  const { activeTheme } = useTheme();
  const themes = useCatalogThemes();
  return <>
    <output aria-label="Active theme">{activeTheme.name}</output>
    <ul aria-label="Installed themes">
      {themes.filter(theme => theme.owner).map(theme => <li key={theme.id}>{theme.name}</li>)}
    </ul>
  </>;
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it('keeps boot paint mounted and fills the partial catalog on the first same-revision read', async () => {
  class Sheet {
    css = '';
    replaceSync(css: string) {
      this.css = css;
    }
  }
  vi.stubGlobal('CSSStyleSheet', Sheet);
  const target = document.implementation.createHTMLDocument('Theme handoff');
  Object.defineProperty(target, 'adoptedStyleSheets', { value: [], writable: true });
  const owner = { ownerID: 'ice-pack', revision: 'owner-revision', families: [ice] };
  const seed = preloadThemeCatalog({ revision: 'revision', owners: [owner] }, target);
  const original = target.adoptedStyleSheets[0];
  const response = Promise.withResolvers<ThemeCatalogRead>();
  const source: ThemeCatalogSource = {
    read: async () => response.promise,
    changed: () => vi.fn(),
  };

  function CatalogWindow() {
    const catalog = useThemeCatalog(source, undefined, seed);
    return <ThemeProvider catalog={catalog} themeId={selected}><WindowThemes /></ThemeProvider>;
  }

  render(<StrictMode><CatalogWindow /></StrictMode>);
  expect(screen.getByLabelText('Active theme')).toHaveTextContent('Ice Night');
  expect(target.documentElement.getAttribute('data-ov-theme')).toBe(selected);
  expect(target.adoptedStyleSheets[0]).toBe(original);
  expect(screen.queryByText('Cloud Night')).toBeNull();

  await act(async () => {
    response.resolve({ revision: 'revision', owners: [
      { ...owner, families: [ice, { ...ice, id: 'cloud', name: 'Cloud', variants: [{ ...night, name: 'Cloud Night' }] }] },
      { ownerID: 'mist-pack', revision: 'mist-revision', families: [{ ...ice, id: 'mist', name: 'Mist', variants: [{ ...night, name: 'Mist Night' }] }] },
    ] });
  });
  expect(screen.getByText('Cloud Night')).toBeVisible();
  expect(screen.getByText('Mist Night')).toBeVisible();
  expect(screen.getByLabelText('Active theme')).toHaveTextContent('Ice Night');
  expect(target.adoptedStyleSheets[0]).toBe(original);
});

it('paints the selected user theme across parent uninstall and reinstall without caching degraded paint', async () => {
  class Sheet {
    css = '';
    replaceSync(css: string) {
      this.css = css;
    }
  }
  vi.stubGlobal('CSSStyleSheet', Sheet);
  const target = document.implementation.createHTMLDocument('User theme handoff');
  Object.defineProperty(target, 'adoptedStyleSheets', { value: [], writable: true });
  const userId = 'user:mine/night';
  const parent = 'plugin:user/ice/night';
  const plugin = { ownerID: 'user', revision: 'plugin', families: [ice] };
  const personal = { ownerID: 'user', ownerKind: 'user', revision: 'user', families: [
    { ...ice, id: 'mine', variants: [{ ...night, name: 'My palette', extends: `theme:${parent}`, colors: { link: '#72A1FE' } }] },
  ] } as const;
  let read: ThemeCatalogRead = { revision: 'first', owners: [personal, plugin] };
  const seed = preloadThemeCatalog(read, target);
  const choose = { id: userId, scheme: '', highContrast: false, epoch: 0, generation: 1 };
  let refresh: () => void = vi.fn();
  const source: ThemeCatalogSource = {
    read: async () => Promise.resolve(read),
    changed: (listener) => {
      refresh = listener;
      return vi.fn();
    },
    confirm: vi.fn().mockResolvedValue(undefined),
    writeCache: vi.fn().mockResolvedValue(undefined),
  };

  function CatalogWindow() {
    const catalog = useThemeCatalog(source, choose, seed);
    return <ThemeProvider catalog={catalog} themeId={userId}><WindowThemes /></ThemeProvider>;
  }

  render(<CatalogWindow />);
  expect(screen.getByLabelText('Active theme')).toHaveTextContent('My palette');
  await act(async () => {
    // Let the first authoritative catalog read settle.
  });
  expect(source.writeCache).toHaveBeenLastCalledWith(userId, 'first', choose, expect.objectContaining({ 'border-control': '#808A98' }));

  await act(async () => {
    read = { revision: 'refused', owners: [personal, { ...plugin, revision: 'refused', families: [
      { ...ice, variants: [{ ...night, colors: { ...night.colors, fg: '#191A1C' } }] },
    ] }] };
    refresh();
  });
  expect(seed.catalog.getDefinition(userId)?.colors['border-control']).toBe('#808A98');
  expect(source.confirm).toHaveBeenLastCalledWith(userId, 'refused', choose, false);
  expect(source.writeCache).toHaveBeenCalledTimes(1);

  await act(async () => {
    read = { revision: 'removed', owners: [personal] };
    refresh();
  });
  expect(target.documentElement.getAttribute('data-ov-theme')).toBe(userId);
  expect(seed.catalog.getDefinition(userId)?.missingParent).toBe(parent);
  expect(source.confirm).toHaveBeenLastCalledWith(userId, 'removed', choose, false);
  expect(source.writeCache).toHaveBeenCalledTimes(1);

  await act(async () => {
    read = { revision: 'returned', owners: [personal, { ...plugin, revision: 'installed-again' }] };
    refresh();
  });
  expect(target.documentElement.getAttribute('data-ov-theme')).toBe(userId);
  expect(seed.catalog.getDefinition(userId)?.missingParent).toBeUndefined();
  expect(source.writeCache).toHaveBeenLastCalledWith(userId, 'returned', choose, expect.objectContaining({ 'border-control': '#808A98' }));
});

