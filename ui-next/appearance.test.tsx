import { useCatalogThemes, useTheme } from '@omniviewdev/kit';
import type { CompileThemeFamily } from '@omniviewdev/kit/theme';
import type { AppearanceSnapshot } from '@omniviewdev/runtime/api';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Profiler } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  useAppearanceCapabilities,
  useThemePreview,
  WindowAppearance,
  type AppearanceSource,
} from './appearance';
import { useRegistryThemePreview } from './registryThemePreview';
import type { ThemeCatalogRead, ThemeCatalogSource } from './themeCatalog';

const root = document.documentElement;

function snapshot(
  revision: number,
  preferences: Partial<AppearanceSnapshot['preferences']> = {},
  material: Partial<AppearanceSnapshot['material']> = {},
): AppearanceSnapshot {
  return {
    revision,
    preferences: {
      transparency: 60,
      theme: 'light',
      themeMode: 'fixed',
      themeDark: 'void',
      themeLight: 'light',
      density: 'compact',
      reduceTransparency: false,
      textSize: '110',
      motion: 'system',
      tabLabels: 'full',
      ...preferences,
    },
    material: {
      glass: true,
      available: true,
      accentDark: '',
      accentLight: '',
      forcedOpaque: false,
      reason: '',
      ...material,
    },
  };
}

function client() {
  const read = vi.fn<AppearanceSource['read']>();
  let changed: ((revision: number) => void) | undefined;
  let reconnected: (() => void) | undefined;
  const source: AppearanceSource = {
    read,
    changed: (listener) => {
      changed = listener;
      return () => {
        changed = undefined;
      };
    },
    reconnect: (listener) => {
      reconnected = listener;
      return () => {
        reconnected = undefined;
      };
    },
  };
  return {
    source,
    read,
    change: (revision: number) => changed?.(revision),
    reconnect: () => reconnected?.(),
  };
}

function mediaControls() {
  const lists = new Map<string, MediaQueryList & { matches: boolean }>();
  vi.spyOn(window, 'matchMedia').mockImplementation((media) => {
    const list = Object.assign(new EventTarget(), {
      media,
      matches: false,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
    });
    lists.set(media, list);
    return list;
  });
  return (query: string, matches: boolean) => {
    const list = lists.get(query)!;
    act(() => {
      list.matches = matches;
      list.dispatchEvent(new Event('change'));
    });
  };
}

function Consumer() {
  const { activeTheme } = useTheme();
  const { glass, solid } = useAppearanceCapabilities();
  return (
    <output>{`${activeTheme.id}:${glass ? 'glass' : 'no-glass'}:${solid ?? 'normal'}`}</output>
  );
}

afterEach(() => {
  cleanup();
  // Two readers in one document each restore what the other had painted.
  for (const name of root.getAttributeNames().filter((name) => name.startsWith('data-'))) {
    root.removeAttribute(name);
  }

  vi.restoreAllMocks();
});

describe('committed window appearance', () => {
  it('applies a saved installed theme on startup, replaces its palette in place, and falls back after removal', async () => {
    class Sheet {
      css = '';
      replaceSync(css: string) {
        this.css = css;
      }
    }
    vi.stubGlobal('CSSStyleSheet', Sheet);
    Object.defineProperty(document, 'adoptedStyleSheets', {
      configurable: true,
      writable: true,
      value: [],
    });
    try {
      const fx = client();
      const id = 'plugin:test-pack/ice/night';
      const variant = {
        id: 'night',
        name: 'Night',
        scheme: 'dark',
        extends: 'builtin:void',
        colors: {
          accent: '{palette.ice}',
          'focus-ring': '#81A1C1',
          link: '#88C0D0',
          'bg-island': '#141E2880',
          'border-control': '#808A98',
          'fg-secondary': '#98A4B0',
          'status-error-tint': '#22161D',
          'status-info-tint': '#17242C',
        },
      } as const;
      const family = {
        schema: 'omniview.theme/v1',
        contract: 3,
        id: 'ice',
        name: 'Ice',
        palette: { ice: '#486884' },
        variants: [variant],
      } as const satisfies CompileThemeFamily;
      const owner = {
        ownerID: 'test-pack',
        lifetime: 'installed',
        revision: 'initial',
        families: [family],
        variantLifetimes: { [id]: 'night-installed' },
      };
      const other = {
        ownerID: 'other',
        lifetime: 'other-life',
        revision: 'other-added',
        families: [family],
      };
      const reply = (revision: string, owners: ThemeCatalogRead['owners']): ThemeCatalogRead => ({
        revision,
        owners,
      });
      const stale = Promise.withResolvers<ThemeCatalogRead>();
      const read = vi
        .fn<ThemeCatalogSource['read']>()
        .mockResolvedValueOnce(reply('initial', [owner]));
      const report = vi.fn();
      const confirm = vi
        .fn<NonNullable<ThemeCatalogSource['confirm']>>()
        .mockResolvedValue(undefined);
      const writeCache = vi
        .fn<NonNullable<ThemeCatalogSource['writeCache']>>()
        .mockResolvedValue(undefined);
      const dropCache = vi
        .fn<NonNullable<ThemeCatalogSource['dropCache']>>()
        .mockResolvedValue(undefined);
      let refresh: (() => void) | undefined;
      fx.read.mockResolvedValue(snapshot(1, { theme: id }));
      const mounted = render(
        <WindowAppearance
          source={fx.source}
          themeSource={{
            read,
            report,
            confirm,
            writeCache,
            dropCache,
            changed: (listener) => {
              refresh = listener;
              return () => {
                refresh = undefined;
              };
            },
          }}
        >
          <Consumer />
        </WindowAppearance>,
      );
      await screen.findByText(`${id}:glass:normal`);
      expect(root).toHaveAttribute('data-ov-theme', id);
      expect(document.adoptedStyleSheets).toHaveLength(1);
      expect(document.adoptedStyleSheets[0]).toMatchObject({
        css: expect.stringContaining('--ov-bg-island: #141E2880;'),
      });
      const fixed = expect.objectContaining({ id, scheme: '', highContrast: false });
      await waitFor(() => {
        expect(confirm).toHaveBeenCalledWith(id, 'initial', fixed, true);
        expect(writeCache).toHaveBeenCalledWith(
          id,
          'initial',
          fixed,
          expect.objectContaining({ accent: '#486884' }),
        );
      });
      expect(dropCache).not.toHaveBeenCalled();
      expect(root).toHaveAttribute('data-ov-glass');
      const revision = root.getAttribute('data-ov-theme-revision');
      const ownedSheet = document.adoptedStyleSheets[0];
      read.mockResolvedValueOnce(reply('added', [owner, other]));
      await act(async () => {
        refresh?.();
      });
      expect(root).toHaveAttribute('data-ov-theme-revision', revision);
      expect(document.adoptedStyleSheets[0]).toBe(ownedSheet);
      expect(document.adoptedStyleSheets[1]).toMatchObject({
        css: expect.stringContaining('plugin:other/ice/night'),
      });

      const unreadable = {
        ...owner,
        revision: 'unreadable',
        families: [
          {
            ...family,
            variants: [
              { ...variant, material: 'opaque-only', colors: { ...variant.colors, fg: '#151617' } },
            ],
          },
        ],
      } as const;
      read.mockResolvedValueOnce(reply('unreadable', [unreadable]));
      await act(async () => {
        refresh?.();
      });
      expect(report).toHaveBeenCalledWith('test-pack', 'unreadable', [
        expect.objectContaining({
          id,
          issues: expect.arrayContaining([expect.objectContaining({ code: 'contrast_failed' })]),
        }),
      ]);
      expect(confirm).toHaveBeenCalledWith(id, 'unreadable', fixed, false);
      expect(confirm).not.toHaveBeenCalledWith(id, 'unreadable', fixed, true);
      expect(dropCache).not.toHaveBeenCalled();
      expect(root).toHaveAttribute('data-ov-theme-revision', revision);
      expect(root).toHaveAttribute('data-ov-glass');
      expect(document.adoptedStyleSheets).toEqual([ownedSheet]);

      read.mockResolvedValueOnce(reply('unrelated', [unreadable, other]));
      await act(async () => {
        refresh?.();
      });
      expect(report).toHaveBeenCalledTimes(1);
      expect(document.adoptedStyleSheets[0]).toBe(ownedSheet);

      const edit = {
        ...owner,
        revision: 'edited',
        families: [
          {
            ...family,
            palette: { ice: '#546E85' },
            variants: [{ ...variant, material: 'opaque-only' }],
          },
        ],
      } as const;
      const confirmation = Promise.withResolvers<void>();
      confirm.mockReturnValueOnce(confirmation.promise);
      read.mockReturnValueOnce(stale.promise).mockResolvedValueOnce(reply('edited', [edit]));
      await act(async () => {
        refresh?.();
        refresh?.();
      });
      expect(root).toHaveAttribute('data-ov-theme', id);
      expect(root.getAttribute('data-ov-theme-revision')).not.toBe(revision);
      expect(root).not.toHaveAttribute('data-ov-glass');
      expect(screen.getByText(`${id}:glass:solid-theme`)).toBeInTheDocument();
      expect(document.adoptedStyleSheets).toHaveLength(1);
      const editedSheet = document.adoptedStyleSheets[0];
      expect(editedSheet).not.toBe(ownedSheet);
      // The accent is painted as light as it has to be to be seen, so the edit is told by the change.
      const accentIn = (sheet: unknown) =>
        /--ov-accent: (#\w+);/.exec((sheet as { readonly css: string }).css)?.[1];
      expect(accentIn(editedSheet)).toMatch(/^#/);
      expect(accentIn(editedSheet)).not.toBe(accentIn(ownedSheet));
      expect(confirm).toHaveBeenLastCalledWith(id, 'edited', fixed, true);

      await act(async () => {
        stale.resolve(reply('stale', [owner]));
      });
      expect(document.adoptedStyleSheets[0]).toBe(editedSheet);

      read.mockRejectedValueOnce(new Error('catalog temporarily unavailable'));
      await act(async () => {
        refresh?.();
      });
      expect(root).toHaveAttribute('data-ov-theme', id);
      expect(document.adoptedStyleSheets[0]).toBe(editedSheet);

      read.mockResolvedValueOnce(reply('removed', []));
      await act(async () => {
        refresh?.();
      });
      expect(root).toHaveAttribute('data-ov-theme', 'system-dark');
      expect(root).toHaveAttribute('data-ov-glass');
      expect(dropCache).toHaveBeenCalledWith('system-dark', 'removed', fixed);
      await act(async () => {
        confirmation.resolve();
      });
      expect(writeCache.mock.calls.some(([, revision]) => revision === 'edited')).toBe(false);
      expect(document.adoptedStyleSheets).toHaveLength(0);
      expect(confirm).toHaveBeenLastCalledWith('system-dark', 'removed', fixed, false);
      mounted.unmount();
    } finally {
      await act(async () => {
        cleanup();
      });
      Reflect.deleteProperty(document, 'adoptedStyleSheets');
      vi.unstubAllGlobals();
    }
  });

  it('paints the persisted theme axes, and turns the glass off and on without a React commit', async () => {
    const fx = client();
    const commits = vi.fn();
    const shown = { glass: true, available: true };
    fx.read.mockResolvedValue(snapshot(1, {}, shown));
    render(
      <WindowAppearance source={fx.source}>
        <Profiler id="shell" onRender={commits}>
          <Consumer />
        </Profiler>
      </WindowAppearance>,
    );
    await screen.findByText('light:glass:normal');
    expect(root).toHaveAttribute('data-ov-theme', 'light');
    expect(root).toHaveAttribute('data-ov-density', 'compact');
    expect(root).toHaveAttribute('data-ov-text-size', '110');
    expect(root).toHaveAttribute('data-ov-glass');
    const before = commits.mock.calls.length;
    fx.read.mockResolvedValue(snapshot(2, { transparency: 0 }, shown));
    await act(async () => {
      fx.change(2);
    });
    expect(root).not.toHaveAttribute('data-ov-glass');
    expect(commits).toHaveBeenCalledTimes(before);
    await act(async () => {
      fx.change(1);
      fx.change(2);
    });
    expect(fx.read).toHaveBeenCalledTimes(2);
  });

  it('gives the accent of the system to its own theme alone, and follows it when it changes', async () => {
    const accents = (dark: string) => ({ accentDark: dark, accentLight: '#0064E1' });
    vi.stubGlobal(
      'CSSStyleSheet',
      class {
        css = '';

        replaceSync(value: string) {
          this.css = value;
        }
      },
    );
    Object.defineProperty(document, 'adoptedStyleSheets', {
      configurable: true,
      writable: true,
      value: [],
    });
    const painted = () => JSON.stringify(document.adoptedStyleSheets);
    try {
      const fx = client();
      fx.read.mockResolvedValueOnce(snapshot(1, { theme: 'system-dark' }, accents('#7D2A8E')));
      render(<WindowAppearance source={fx.source}>{null}</WindowAppearance>);
      await waitFor(() => {
        expect(painted()).toContain('--ov-selection: #7D2A8E;');
      });
      fx.read.mockResolvedValueOnce(snapshot(2, { theme: 'system-dark' }, accents('#0059D1')));
      await act(async () => {
        fx.change(2);
      });
      expect(document.adoptedStyleSheets).toHaveLength(1);
      expect(painted()).toContain('--ov-selection: #0059D1;');
      fx.read.mockResolvedValueOnce(snapshot(3, { theme: 'void' }, accents('#7D2A8E')));
      await act(async () => {
        fx.change(3);
      });
      expect(document.adoptedStyleSheets).toHaveLength(0);
    } finally {
      cleanup();
      Reflect.deleteProperty(document, 'adoptedStyleSheets');
      vi.unstubAllGlobals();
    }
  });

  it('marks every window that is behind another app, and only then', async () => {
    const focused = vi.spyOn(document, 'hasFocus').mockReturnValue(false);
    const fx = client();
    fx.read.mockReturnValue(new Promise(() => undefined));
    const mounted = render(<WindowAppearance source={fx.source}>{null}</WindowAppearance>);
    expect(root).toHaveAttribute('data-window-inactive');
    focused.mockReturnValue(true);
    fireEvent.focus(window);
    expect(root).not.toHaveAttribute('data-window-inactive');
    // The focus went into a frame of this window: the window still has it.
    fireEvent.blur(window);
    expect(root).not.toHaveAttribute('data-window-inactive');
    focused.mockReturnValue(false);
    fireEvent.blur(window);
    expect(root).toHaveAttribute('data-window-inactive');
    mounted.unmount();
    expect(root).not.toHaveAttribute('data-window-inactive');
  });

  it('projects committed motion overrides without re-rendering consumers, and restores system mode', async () => {
    const fx = client();
    const commits = vi.fn();
    fx.read.mockResolvedValueOnce(snapshot(1, { motion: 'reduced' }));
    const mounted = render(
      <WindowAppearance source={fx.source}>
        <Profiler id="shell" onRender={commits}>
          <Consumer />
        </Profiler>
      </WindowAppearance>,
    );
    await screen.findByText('light:glass:normal');
    expect(root).toHaveAttribute('data-ov-motion', 'reduced');
    const before = commits.mock.calls.length;
    for (const [revision, motion] of [
      [2, 'normal'],
      [3, 'system'],
    ] as const) {
      fx.read.mockResolvedValueOnce(snapshot(revision, { motion }));
      await act(async () => {
        fx.change(revision);
      });
      expect(root).toHaveAttribute('data-ov-motion', motion);
    }

    expect(commits).toHaveBeenCalledTimes(before);
    mounted.unmount();
    expect(root).not.toHaveAttribute('data-ov-motion');
  });

  it('rejects a superseded startup read, keeps committed paint on failure, and accepts a restarted host on reconnect', async () => {
    const fx = client();
    const delayed = Promise.withResolvers<AppearanceSnapshot>();
    fx.read.mockReturnValueOnce(delayed.promise);
    const mounted = render(
      <WindowAppearance source={fx.source}>
        <Consumer />
      </WindowAppearance>,
    );
    await waitFor(() => {
      expect(fx.read).toHaveBeenCalledTimes(1);
    });
    expect(root).not.toHaveAttribute('data-ov-motion');
    fx.read.mockResolvedValueOnce(snapshot(6, { motion: 'reduced' }));
    await act(async () => {
      fx.change(6);
    });
    expect(root).toHaveAttribute('data-ov-motion', 'reduced');
    await act(async () => {
      delayed.resolve(snapshot(5));
    });
    expect(root).toHaveAttribute('data-ov-motion', 'reduced');
    fx.read.mockRejectedValueOnce(new Error('unavailable'));
    await act(async () => {
      fx.change(7);
    });
    expect(root).toHaveAttribute('data-ov-motion', 'reduced');
    fx.read.mockResolvedValueOnce(snapshot(1, { motion: 'normal' }));
    await act(async () => {
      fx.reconnect();
    });
    expect(root).toHaveAttribute('data-ov-motion', 'normal');
    mounted.unmount();
    await act(async () => {
      fx.change(2);
      fx.reconnect();
    });
    expect(fx.read).toHaveBeenCalledTimes(4);
    expect(root).not.toHaveAttribute('data-ov-motion');
  });

  it('keeps a not-ready window solid and recovers a missed native transition when shown again', async () => {
    const fx = client();
    fx.read.mockResolvedValueOnce(
      snapshot(1, {}, { glass: false, available: true, reason: 'not-ready' }),
    );
    render(
      <WindowAppearance source={fx.source}>
        <Consumer />
      </WindowAppearance>,
    );
    await screen.findByText('light:glass:normal');
    expect(root).not.toHaveAttribute('data-ov-glass');
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    fx.read.mockResolvedValueOnce(snapshot(2, {}, { glass: true, available: true, reason: '' }));
    await act(async () => {
      fx.change(2);
    });
    expect(fx.read).toHaveBeenCalledTimes(1);
    hidden.mockReturnValue(false);
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      window.dispatchEvent(new Event('focus'));
    });
    expect(fx.read).toHaveBeenCalledTimes(2);
    expect(root).toHaveAttribute('data-ov-glass');
    expect(screen.getByText('light:glass:normal')).toBeInTheDocument();
  });

  it('follows live color scheme and contrast without replacing the independent saved slots', async () => {
    const media = mediaControls();
    const fx = client();
    const confirm = vi
      .fn<NonNullable<ThemeCatalogSource['confirm']>>()
      .mockResolvedValue(undefined);
    const themeSource: ThemeCatalogSource = {
      read: async () => ({ revision: 'themes', owners: [] }),
      changed: () => () => undefined,
      confirm,
    };
    const preferences = {
      themeMode: 'system',
      theme: 'obsidian',
      themeDark: 'dark',
      themeLight: 'solarized-light',
    };
    fx.read.mockResolvedValueOnce(snapshot(1, preferences));
    render(
      <WindowAppearance source={fx.source} themeSource={themeSource}>
        <Consumer />
      </WindowAppearance>,
    );
    await screen.findByText('solarized-light:glass:normal');

    media('(prefers-color-scheme: dark)', true);
    expect(screen.getByText('dark:glass:normal')).toBeInTheDocument();

    media('(prefers-contrast: more)', true);
    expect(screen.getByText('dark:glass:system-contrast')).toBeInTheDocument();
    expect(root).not.toHaveAttribute('data-ov-glass');
    expect(confirm).toHaveBeenLastCalledWith(
      'dark',
      'themes',
      expect.objectContaining({ id: 'dark', scheme: 'dark', highContrast: true }),
      false,
    );

    media('(prefers-color-scheme: dark)', false);
    expect(screen.getByText('solarized-light:glass:system-contrast')).toBeInTheDocument();
    media('(prefers-contrast: more)', false);
    expect(root).toHaveAttribute('data-ov-glass');
    expect(fx.read).toHaveBeenCalledTimes(1);

    const selections = confirm.mock.calls.length;
    fx.read.mockResolvedValueOnce(snapshot(2, { ...preferences, themeDark: 'carbon' }));
    await act(async () => {
      fx.change(2);
    });
    expect(screen.getByText('solarized-light:glass:normal')).toBeInTheDocument();
    expect(confirm).toHaveBeenCalledTimes(selections);
    media('(prefers-color-scheme: dark)', true);
    expect(screen.getByText('carbon:glass:normal')).toBeInTheDocument();

    fx.read.mockResolvedValueOnce(
      snapshot(3, { ...preferences, themeMode: 'fixed', themeDark: 'carbon' }),
    );
    await act(async () => {
      fx.change(3);
    });
    expect(screen.getByText('obsidian:glass:normal')).toBeInTheDocument();
    media('(prefers-color-scheme: dark)', false);
    expect(screen.getByText('obsidian:glass:normal')).toBeInTheDocument();
  });

  it.each([
    { id: 'high-contrast-dark', slot: 'themeDark', active: 'solarized-light', dark: false },
    { id: 'high-contrast-light', slot: 'themeLight', active: 'carbon', dark: true },
  ] as const)(
    'waits for the $slot save and follows the OS after committing $id',
    async ({ id, slot, active, dark }) => {
      const media = mediaControls();
      const user = userEvent.setup();
      const fx = client();
      const commit = Promise.withResolvers<boolean>();
      const authoritative = Promise.withResolvers<AppearanceSnapshot>();
      const save = vi.fn<NonNullable<AppearanceSource['commit']>>().mockReturnValue(commit.promise);
      const confirm = vi
        .fn<NonNullable<ThemeCatalogSource['confirm']>>()
        .mockResolvedValue(undefined);
      const dropCache = vi
        .fn<NonNullable<ThemeCatalogSource['dropCache']>>()
        .mockResolvedValue(undefined);
      const themeSource: ThemeCatalogSource = {
        read: async () => ({ revision: 'themes', owners: [] }),
        changed: () => () => undefined,
        confirm,
        dropCache,
      };
      const preferences = {
        themeMode: 'system',
        theme: 'obsidian',
        themeDark: 'carbon',
        themeLight: 'solarized-light',
      };
      fx.read.mockResolvedValueOnce(snapshot(1, preferences));

      function PreviewControls() {
        const theme = useThemePreview()!;
        return (
          <>
            <button
              onClick={() => {
                theme.preview(id);
              }}
            >
              Preview
            </button>
            <button
              onClick={() => {
                theme.preview(undefined);
              }}
            >
              Cancel
            </button>
            <button
              onClick={async () => {
                if (await theme.commit(id)) {
                  theme.preview(undefined);
                }
              }}
            >
              Apply
            </button>
          </>
        );
      }

      render(
        <WindowAppearance source={{ ...fx.source, commit: save }} themeSource={themeSource}>
          <Consumer />
          <PreviewControls />
        </WindowAppearance>,
      );
      media('(prefers-color-scheme: dark)', dark);
      await screen.findByText(`${active}:glass:normal`);
      await waitFor(() => {
        expect(dropCache).toHaveBeenCalledTimes(1);
      });

      await user.click(screen.getByRole('button', { name: 'Preview' }));
      expect(screen.getByText(`${id}:glass:normal`)).toBeInTheDocument();
      expect(root).toHaveAttribute('data-ov-glass');
      expect(confirm).toHaveBeenCalledTimes(1);
      expect(dropCache).toHaveBeenCalledTimes(1);
      await user.click(screen.getByRole('button', { name: 'Cancel' }));
      expect(screen.getByText(`${active}:glass:normal`)).toBeInTheDocument();
      expect(save).not.toHaveBeenCalled();

      await user.click(screen.getByRole('button', { name: 'Preview' }));
      await user.click(screen.getByRole('button', { name: 'Apply' }));
      expect(save).toHaveBeenCalledExactlyOnceWith(id, slot);
      fx.read.mockReturnValueOnce(authoritative.promise);
      await act(async () => {
        commit.resolve(true);
      });
      expect(screen.getByText(`${id}:glass:normal`)).toBeInTheDocument();
      await act(async () => {
        authoritative.resolve(snapshot(2, { ...preferences, [slot]: id }));
      });
      expect(screen.getByText(`${active}:glass:normal`)).toBeInTheDocument();
      expect(confirm).toHaveBeenCalledTimes(1);

      media('(prefers-color-scheme: dark)', !dark);
      expect(screen.getByText(`${id}:glass:high-contrast-theme`)).toBeInTheDocument();
      expect(root).not.toHaveAttribute('data-ov-glass');
      expect(confirm).toHaveBeenLastCalledWith(
        id,
        'themes',
        expect.objectContaining({ id, scheme: dark ? 'light' : 'dark' }),
        false,
      );
      media('(prefers-color-scheme: dark)', dark);
      expect(screen.getByText(`${active}:glass:normal`)).toBeInTheDocument();
    },
  );

  it('keeps registry preview out of the picker and cache, and drops it after close or reconnect', async () => {
    class Sheet {
      css = '';
      replaceSync(css: string) {
        this.css = css;
      }
    }
    vi.stubGlobal('CSSStyleSheet', Sheet);
    Object.defineProperty(document, 'adoptedStyleSheets', {
      configurable: true,
      writable: true,
      value: [],
    });
    try {
      const fx = client();
      fx.read.mockResolvedValue(snapshot(1));
      const user = userEvent.setup();
      const confirm = vi
        .fn<NonNullable<ThemeCatalogSource['confirm']>>()
        .mockResolvedValue(undefined);
      const writeCache = vi
        .fn<NonNullable<ThemeCatalogSource['writeCache']>>()
        .mockResolvedValue(undefined);
      const dropCache = vi
        .fn<NonNullable<ThemeCatalogSource['dropCache']>>()
        .mockResolvedValue(undefined);
      const themeSource: ThemeCatalogSource = {
        read: async () => ({ revision: 'themes', owners: [] }),
        changed: () => () => undefined,
        confirm,
        writeCache,
        dropCache,
      };
      const family = {
        schema: 'omniview.theme/v1',
        contract: 3,
        id: 'try-me',
        name: 'Not installed',
        variants: [
          {
            id: 'night',
            name: 'Try Night',
            scheme: 'dark',
            extends: 'builtin:void',
            colors: {
              'graph-edge': '#F4CE70',
              'fg-secondary': '#98A4B0',
              'border-control': '#808A98',
              link: '#98D8FF',
              'status-info': '#B4DAFF',
            },
          },
        ],
      } as const satisfies CompileThemeFamily;
      const download = Promise.withResolvers<readonly CompileThemeFamily[]>();

      function PreviewControls() {
        const session = useRegistryThemePreview()!;
        const names = useCatalogThemes().map((theme) => theme.name);
        const { activeTheme } = useTheme();
        return (
          <>
            <output>{activeTheme.name}</output>
            <output aria-label="Available themes">{names.join(', ')}</output>
            <button
              onClick={async () =>
                session.tryTheme(
                  'release',
                  { scheme: 'dark', highContrast: false },
                  new AbortController().signal,
                  async () => [family],
                )
              }
            >
              Try now
            </button>
            <button
              onClick={async () =>
                session.tryTheme(
                  'release',
                  { scheme: 'dark', highContrast: false },
                  new AbortController().signal,
                  async () => download.promise,
                )
              }
            >
              Try slowly
            </button>
            <button onClick={session.close}>Close preview</button>
          </>
        );
      }

      render(
        <WindowAppearance source={fx.source} themeSource={themeSource}>
          <PreviewControls />
        </WindowAppearance>,
      );
      await screen.findByText('Light', { exact: true });
      await waitFor(() => {
        expect(dropCache).toHaveBeenCalledTimes(1);
      });
      const tryNow = screen.getByRole('button', { name: 'Try now' });
      await user.click(tryNow);
      expect(screen.getByText('Try Night', { exact: true })).toBeInTheDocument();
      expect(screen.getByLabelText('Available themes')).not.toHaveTextContent('Try Night');
      expect(document.adoptedStyleSheets[0]).toMatchObject({
        css: expect.stringContaining('--ov-graph-edge: #F4CE70;'),
      });
      expect(confirm).toHaveBeenCalledTimes(1);
      expect(dropCache).toHaveBeenCalledTimes(1);
      expect(writeCache).not.toHaveBeenCalled();

      await user.click(screen.getByRole('button', { name: 'Close preview' }));
      expect(root).toHaveAttribute('data-ov-theme', 'light');
      expect(document.adoptedStyleSheets).toHaveLength(0);

      await user.click(screen.getByRole('button', { name: 'Try slowly' }));
      await act(async () => {
        fx.reconnect();
      });
      await act(async () => {
        download.resolve([family]);
      });
      expect(root).toHaveAttribute('data-ov-theme', 'light');
      expect(document.adoptedStyleSheets).toHaveLength(0);

      await user.click(tryNow);
      expect(screen.getByText('Try Night', { exact: true })).toBeInTheDocument();
      await act(async () => {
        fx.reconnect();
      });
      expect(root).toHaveAttribute('data-ov-theme', 'light');
      expect(document.adoptedStyleSheets).toHaveLength(0);
    } finally {
      cleanup();
      Reflect.deleteProperty(document, 'adoptedStyleSheets');
      vi.unstubAllGlobals();
    }
  });

  it('draws a solid window while the person reduces transparency, and gives the glass back when that is turned off', async () => {
    const fx = client();
    fx.read.mockResolvedValueOnce(snapshot(1, {}, { glass: true, available: true }));
    render(
      <WindowAppearance source={fx.source}>
        <Consumer />
      </WindowAppearance>,
    );
    await screen.findByText('light:glass:normal');
    expect(root).toHaveAttribute('data-ov-glass');

    fx.read.mockResolvedValueOnce(
      snapshot(2, { reduceTransparency: true }, { glass: true, available: true }),
    );
    await act(async () => {
      fx.change(2);
    });
    expect(screen.getByText('light:glass:reduced')).toBeInTheDocument();
    expect(root).not.toHaveAttribute('data-ov-glass');

    fx.read.mockResolvedValueOnce(
      snapshot(3, { reduceTransparency: false }, { glass: true, available: true }),
    );
    await act(async () => {
      fx.change(3);
    });
    expect(screen.getByText('light:glass:normal')).toBeInTheDocument();
    expect(root).toHaveAttribute('data-ov-glass');
  });

  it('reacts to local accessibility and high-contrast themes without mutating the saved choice', async () => {
    const fx = client();
    const events = new EventTarget();
    let solid = false;
    const media = window.matchMedia('test');
    Object.defineProperty(media, 'matches', { get: () => solid });
    Object.assign(media, {
      addEventListener: events.addEventListener.bind(events),
      removeEventListener: events.removeEventListener.bind(events),
    });
    vi.spyOn(window, 'matchMedia').mockReturnValue(media);
    fx.read.mockResolvedValueOnce(snapshot(1, {}, { glass: true, available: true }));
    render(
      <WindowAppearance source={fx.source}>
        <Consumer />
      </WindowAppearance>,
    );
    await screen.findByText('light:glass:normal');
    solid = true;
    act(() => {
      events.dispatchEvent(new Event('change'));
    });
    expect(screen.getByText('light:glass:system-contrast')).toBeInTheDocument();
    expect(root).not.toHaveAttribute('data-ov-glass');
    solid = false;
    act(() => {
      events.dispatchEvent(new Event('change'));
    });
    expect(root).toHaveAttribute('data-ov-glass');
    expect(fx.read).toHaveBeenCalledTimes(1);
    fx.read.mockResolvedValueOnce(
      snapshot(2, { theme: 'high-contrast-dark' }, { glass: true, available: true }),
    );
    await act(async () => {
      fx.change(2);
    });
    expect(screen.getByText('high-contrast-dark:glass:high-contrast-theme')).toBeInTheDocument();
    expect(root).not.toHaveAttribute('data-ov-glass');
  });
});

describe('the first paint of a window the host keeps hidden', () => {
  // The host shows a window when its page says it has painted. A window it creates ahead of use (Settings) is ordered out and its web view runs no animation frame, so the page says it from the commit of its first render, and
  // neither the appearance read nor a frame is waited for. A frame would never come, and the host would wait for its 12 s deadline.
  it('hands off in the commit of the first render, with the window in the document, and once', () => {
    const frames = vi.spyOn(window, 'requestAnimationFrame').mockReturnValue(0);
    const fx = client();
    // The read never answers: the handoff must not depend on it.
    fx.read.mockReturnValue(new Promise<AppearanceSnapshot>(() => undefined));
    const committed: boolean[] = [];
    const boot = {
      handoff: () => {
        committed.push(document.querySelector('output') !== null);
      },
    };
    const view = render(
      <WindowAppearance source={fx.source} boot={boot}>
        <Consumer />
      </WindowAppearance>,
    );

    expect(committed).toEqual([true]);
    expect(frames).not.toHaveBeenCalled();
    view.rerender(
      <WindowAppearance source={fx.source} boot={boot}>
        <Consumer />
      </WindowAppearance>,
    );
    expect(committed).toEqual([true]);
  });
});

describe('the zoom items of the native menu', () => {
  function TextSizeProbe() {
    return <output data-testid="size">{useTheme().textSize}</output>;
  }

  /** A window at the saved text size whose saves the test answers. `choose` is the menu item: the app sends its command id to the window it was chosen in. */
  async function mountZoomed(textSize: string) {
    const fx = client();
    let listener: ((command: unknown) => void) | undefined;
    let revision = 1;
    let saved = textSize;
    fx.read.mockImplementation(async () => snapshot(revision, { textSize: saved }));
    const save = vi.fn<NonNullable<AppearanceSource['commit']>>(async (size) => {
      revision += 1;
      saved = size;
      return true;
    });
    // The menu bar holds the keyboard while an item is chosen in it, so the page says it has no focus.
    vi.spyOn(document, 'hasFocus').mockReturnValue(false);
    render(
      <WindowAppearance
        source={{
          ...fx.source,
          commit: save,
          commands: (next) => {
            listener = next;
            return () => {
              listener = undefined;
            };
          },
        }}
      >
        <TextSizeProbe />
      </WindowAppearance>,
    );
    await waitFor(() => {
      expect(screen.getByTestId('size')).toHaveTextContent(textSize);
      expect(listener).toBeDefined();
    });
    const choose = async (...commands: string[]) => {
      await act(async () => {
        for (const command of commands) {
          listener?.(command);
        }
      });
    };

    return { choose, save, shown: () => screen.getByTestId('size').textContent };
  }

  it('steps the saved text size up and down and puts it back to 100', async () => {
    const window = await mountZoomed('110');
    await window.choose('host.view.zoomIn');
    expect(window.save).toHaveBeenLastCalledWith('125', 'textSize');
    expect(window.shown()).toBe('125');
    await window.choose('host.view.zoomOut');
    expect(window.shown()).toBe('110');
    await window.choose('host.view.zoomReset');
    expect(window.save).toHaveBeenLastCalledWith('100', 'textSize');
    expect(window.shown()).toBe('100');
  });

  it('steps once for each of two presses made before the first is saved', async () => {
    const window = await mountZoomed('100');
    await window.choose('host.view.zoomOut', 'host.view.zoomOut');
    expect(window.save.mock.calls).toEqual([
      ['90', 'textSize'],
      ['80', 'textSize'],
    ]);
    expect(window.shown()).toBe('80');
  });

  it('saves nothing past the end of the scale or for another command', async () => {
    const window = await mountZoomed('125');
    await window.choose('host.view.zoomIn', 'host.tab.close');
    expect(window.save).not.toHaveBeenCalled();
    expect(window.shown()).toBe('125');
  });

  it("answers every save that waits for the host, a theme's and a zoom's together", async () => {
    const fx = client();
    let listener: ((command: unknown) => void) | undefined;
    const read = Promise.withResolvers<AppearanceSnapshot>();
    fx.read.mockResolvedValueOnce(snapshot(1, { textSize: '100', theme: 'light' }));
    fx.read.mockReturnValue(read.promise);
    const themes: boolean[] = [];
    const save = vi.fn<NonNullable<AppearanceSource['commit']>>().mockResolvedValue(true);
    function Apply() {
      const theme = useThemePreview()!;
      return (
        <button onClick={async () => themes.push(await theme.commit('obsidian'))}>Apply</button>
      );
    }

    render(
      <WindowAppearance
        source={{
          ...fx.source,
          commit: save,
          commands: (next) => {
            listener = next;
            return () => undefined;
          },
        }}
      >
        <Apply />
        <Consumer />
      </WindowAppearance>,
    );
    await screen.findByText('light:glass:normal');
    await waitFor(() => {
      expect(listener).toBeDefined();
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
    });
    await act(async () => {
      listener?.('host.view.zoomIn');
      listener?.('host.view.zoomIn');
    });
    await act(async () => {
      read.resolve(snapshot(2, { textSize: '110', theme: 'obsidian' }));
    });
    await waitFor(() => {
      expect(themes).toEqual([true]);
    });
    expect(save.mock.calls).toEqual([
      ['obsidian', 'theme'],
      ['110', 'textSize'],
      ['125', 'textSize'],
    ]);
  });
});
