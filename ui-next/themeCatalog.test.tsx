import { ThemeProvider, useCatalogThemes, useTheme } from '@omniviewdev/kit';
import type { CompileThemeFamily } from '@omniviewdev/kit/theme';
import { act, cleanup, render, screen } from '@testing-library/react';
import { StrictMode } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import {
  preloadThemeCatalog,
  useThemeCatalog,
  type ThemeCatalogRead,
  type ThemeCatalogSeed,
  type ThemeCatalogSource,
} from './themeCatalog';

const night = {
  id: 'night',
  name: 'Ice Night',
  scheme: 'dark',
  extends: 'builtin:void',
  colors: { 'border-control': '#808A98', 'fg-secondary': '#98A4B0' },
} as const;
const ice = {
  schema: 'omniview.theme/v1',
  contract: 3,
  id: 'ice',
  name: 'Ice',
  variants: [night],
} as const satisfies CompileThemeFamily;
const selected = 'plugin:ice-pack/ice/night';
const owner = { ownerID: 'ice-pack', revision: 'owner-revision', families: [ice] };

function themeDocument() {
  class Sheet {
    css = '';
    replaceSync(css: string) {
      this.css = css;
    }
  }

  vi.stubGlobal('CSSStyleSheet', Sheet);
  const target = document.implementation.createHTMLDocument('Window theme catalog');
  Object.defineProperty(target, 'adoptedStyleSheets', { value: [], writable: true });
  return target;
}

function eventSource() {
  const read = vi.fn<ThemeCatalogSource['read']>();
  let refresh: (() => void) | undefined;
  const source: ThemeCatalogSource = {
    read,
    changed: (listener) => {
      refresh = listener;
      return () => {
        refresh = undefined;
      };
    },
  };
  return { source, read, changed: () => refresh?.() };
}

function CatalogWindow({
  source,
  seed,
  selection,
}: {
  readonly source: ThemeCatalogSource;
  readonly seed: ThemeCatalogSeed;
  readonly selection?: Parameters<typeof useThemeCatalog>[1];
}) {
  const catalog = useThemeCatalog(source, selection, seed);
  return (
    <ThemeProvider catalog={catalog} themeId={selection?.id ?? selected}>
      <WindowThemes />
    </ThemeProvider>
  );
}

function WindowThemes() {
  const { activeTheme } = useTheme();
  const themes = useCatalogThemes();
  return (
    <>
      <output aria-label="Active theme">{activeTheme.name}</output>
      <ul aria-label="Installed themes">
        {themes
          .filter((theme) => theme.owner)
          .map((theme) => (
            <li key={theme.id}>{theme.name}</li>
          ))}
      </ul>
    </>
  );
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it('keeps boot paint across the StrictMode microtask handoff, then disposes it on unmount', async () => {
  const target = themeDocument();
  const seed = preloadThemeCatalog({ revision: 'revision', owners: [owner] }, target);
  const original = target.adoptedStyleSheets[0];
  const response = Promise.withResolvers<ThemeCatalogRead>();
  const source: ThemeCatalogSource = { read: async () => response.promise, changed: () => vi.fn() };

  const view = render(
    <StrictMode>
      <CatalogWindow source={source} seed={seed} />
    </StrictMode>,
  );
  await act(async () => {
    // Let cleanup from the discarded StrictMode setup run before any read resolves.
  });
  expect(screen.getByLabelText('Active theme')).toHaveTextContent('Ice Night');
  expect(target.documentElement.getAttribute('data-ov-theme')).toBe(selected);
  expect(target.adoptedStyleSheets[0]).toBe(original);
  expect(screen.queryByText('Cloud Night')).toBeNull();

  await act(async () => {
    response.resolve({
      revision: 'revision',
      owners: [
        {
          ...owner,
          families: [
            ice,
            { ...ice, id: 'cloud', name: 'Cloud', variants: [{ ...night, name: 'Cloud Night' }] },
          ],
        },
        {
          ownerID: 'mist-pack',
          revision: 'mist-revision',
          families: [
            { ...ice, id: 'mist', name: 'Mist', variants: [{ ...night, name: 'Mist Night' }] },
          ],
        },
      ],
    });
  });
  expect(screen.getByText('Cloud Night')).toBeVisible();
  expect(screen.getByText('Mist Night')).toBeVisible();
  expect(screen.getByLabelText('Active theme')).toHaveTextContent('Ice Night');
  expect(target.adoptedStyleSheets[0]).toBe(original);

  await act(async () => {
    view.unmount();
  });
  expect(target.adoptedStyleSheets).toEqual([]);
  expect(seed.catalog.getDefinition(selected)).toBeUndefined();
});

it('applies only the newest read, then removes dropped owners and paints the scheme fallback', async () => {
  const target = themeDocument();
  const outside = new CSSStyleSheet();
  target.adoptedStyleSheets = [outside];
  const seed = preloadThemeCatalog({ revision: 'boot', owners: [] }, target);
  const fx = eventSource();
  const old = Promise.withResolvers<ThemeCatalogRead>();
  const latest = Promise.withResolvers<ThemeCatalogRead>();
  const day = {
    id: 'day',
    name: 'Ice Day',
    scheme: 'light',
    extends: 'builtin:light',
    colors: { 'border-control': '#696F79', 'fg-secondary': '#434952', 'error-control': '#A72A42' },
  } as const;
  const daySelection = {
    id: 'plugin:ice-pack/ice/day',
    scheme: '',
    highContrast: false,
    epoch: 0,
    generation: 1,
  };
  const firstOwner = { ...owner, families: [{ ...ice, variants: [day] }] };
  fx.read.mockReturnValueOnce(old.promise).mockReturnValueOnce(latest.promise);
  render(<CatalogWindow source={fx.source} seed={seed} selection={daySelection} />);

  act(fx.changed);
  await act(async () => {
    latest.resolve({
      revision: 'latest',
      owners: [
        {
          ...firstOwner,
          revision: 'updated',
          families: [{ ...ice, variants: [{ ...day, name: 'Ice Recut' }] }],
        },
      ],
    });
  });
  expect(screen.getByLabelText('Active theme')).toHaveTextContent('Ice Recut');
  const sheets = target.adoptedStyleSheets;
  expect(sheets).toHaveLength(2);

  await act(async () => {
    old.resolve({ revision: 'old', owners: [firstOwner] });
  });
  expect(screen.getByLabelText('Active theme')).toHaveTextContent('Ice Recut');
  expect(target.adoptedStyleSheets).toBe(sheets);

  const removed = Promise.withResolvers<ThemeCatalogRead>();
  fx.read.mockReturnValueOnce(removed.promise);
  await act(async () => {
    fx.changed();
    removed.resolve({ revision: 'removed', owners: [] });
  });
  expect(target.documentElement.getAttribute('data-ov-theme')).toBe('system-light');
  expect(screen.queryByText('Ice Recut')).not.toBeInTheDocument();
  expect(target.adoptedStyleSheets).toEqual([outside]);
});

it('does not poll on focus or visibility or recompile an unchanged owner when another owner arrives', async () => {
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
  const seed = preloadThemeCatalog({ revision: 'boot', owners: [] }, themeDocument());
  const fx = eventSource();
  const recompile = vi.spyOn(seed.catalog, 'replace');
  const report = vi.fn<NonNullable<ThemeCatalogSource['report']>>();
  const refused = {
    ...night,
    id: 'unreadable',
    colors: { ...night.colors, fg: '#151617' },
  } as const;
  const mixed = { ...owner, families: [{ ...ice, variants: [night, refused] }] };
  const initial = Promise.withResolvers<ThemeCatalogRead>();
  fx.read.mockReturnValueOnce(initial.promise);
  render(<CatalogWindow source={{ ...fx.source, report }} seed={seed} />);
  await act(async () => {
    initial.resolve({ revision: 'initial', owners: [mixed] });
  });
  expect(report).toHaveBeenCalledExactlyOnceWith(owner.ownerID, owner.revision, [
    expect.objectContaining({ id: 'plugin:ice-pack/ice/unreadable' }),
  ]);
  const definition = seed.catalog.getDefinition(selected);
  recompile.mockClear();

  await act(async () => {
    document.dispatchEvent(new Event('visibilitychange'));
    window.dispatchEvent(new Event('focus'));
  });
  expect(fx.read).toHaveBeenCalledTimes(1);

  const other = {
    ...owner,
    ownerID: 'other-pack',
    families: [{ ...ice, variants: [{ ...night, name: 'Other Night' }] }],
  };
  const added = Promise.withResolvers<ThemeCatalogRead>();
  fx.read.mockReturnValueOnce(added.promise);
  await act(async () => {
    fx.changed();
    added.resolve({ revision: 'added', owners: [structuredClone(mixed), other] });
  });
  expect(screen.getByText('Other Night')).toBeVisible();
  expect(recompile).toHaveBeenCalledExactlyOnceWith(other.ownerID, other.families, other);
  expect(report).toHaveBeenCalledTimes(1);
  expect(seed.catalog.getDefinition(selected)).toBe(definition);
});

it('never writes cache after a confirmation is superseded or its window unmounts', async () => {
  const seed = preloadThemeCatalog({ revision: 'boot', owners: [] }, themeDocument());
  const fx = eventSource();
  const first = Promise.withResolvers<void>();
  const current = Promise.withResolvers<void>();
  const closing = Promise.withResolvers<void>();
  const confirm = vi
    .fn<NonNullable<ThemeCatalogSource['confirm']>>()
    .mockReturnValueOnce(first.promise)
    .mockReturnValueOnce(current.promise)
    .mockReturnValueOnce(closing.promise);
  const writeCache = vi
    .fn<NonNullable<ThemeCatalogSource['writeCache']>>()
    .mockResolvedValue(undefined);
  const selection = { id: selected, scheme: '', highContrast: false, epoch: 0, generation: 1 };
  fx.read.mockResolvedValueOnce({ revision: 'initial', owners: [owner] });
  const view = render(
    <CatalogWindow
      source={{ ...fx.source, confirm, writeCache }}
      seed={seed}
      selection={selection}
    />,
  );
  await screen.findByText('Ice Night', { selector: 'li' });
  expect(confirm).toHaveBeenCalledExactlyOnceWith(selected, 'initial', selection, true);

  fx.read.mockResolvedValueOnce({
    revision: 'changed',
    owners: [
      {
        ...owner,
        revision: 'changed-owner',
        families: [
          {
            ...ice,
            variants: [{ ...night, colors: { ...night.colors, 'border-control': '#A2ACBA' } }],
          },
        ],
      },
    ],
  });
  await act(async () => {
    fx.changed();
  });
  expect(confirm).toHaveBeenLastCalledWith(selected, 'changed', selection, true);

  await act(async () => {
    first.resolve();
    current.resolve();
  });
  expect(writeCache).toHaveBeenCalledExactlyOnceWith(
    selected,
    'changed',
    selection,
    expect.objectContaining({ 'border-control': '#A2ACBA' }),
  );

  fx.read.mockResolvedValueOnce({ revision: 'closing', owners: [owner] });
  await act(async () => {
    fx.changed();
  });
  expect(confirm).toHaveBeenLastCalledWith(selected, 'closing', selection, true);
  await act(async () => {
    view.unmount();
    closing.resolve();
  });
  expect(writeCache).toHaveBeenCalledTimes(1);
});

it('paints the selected user theme across parent uninstall and reinstall without caching degraded paint', async () => {
  const target = themeDocument();
  const userId = 'user:mine/night';
  const parent = 'plugin:user/ice/night';
  const plugin = { ownerID: 'user', revision: 'plugin', families: [ice] };
  const personal = {
    ownerID: 'user',
    ownerKind: 'user',
    revision: 'user',
    families: [
      {
        ...ice,
        id: 'mine',
        variants: [
          { ...night, name: 'My palette', extends: `theme:${parent}`, colors: { link: '#72A1FE' } },
        ],
      },
    ],
  } as const;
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

  render(<CatalogWindow source={source} seed={seed} selection={choose} />);
  expect(screen.getByLabelText('Active theme')).toHaveTextContent('My palette');
  await act(async () => {
    // Let the first authoritative catalog read settle.
  });
  expect(source.writeCache).toHaveBeenLastCalledWith(
    userId,
    'first',
    choose,
    expect.objectContaining({ 'border-control': '#808A98' }),
  );

  await act(async () => {
    read = {
      revision: 'refused',
      owners: [
        personal,
        {
          ...plugin,
          revision: 'refused',
          families: [
            { ...ice, variants: [{ ...night, colors: { ...night.colors, fg: '#191A1C' } }] },
          ],
        },
      ],
    };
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
  expect(source.writeCache).toHaveBeenLastCalledWith(
    userId,
    'returned',
    choose,
    expect.objectContaining({ 'border-control': '#808A98' }),
  );
});
