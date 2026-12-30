import { useCatalogThemes, useTheme } from '@omniviewdev/kit';
import type { CompileThemeFamily } from '@omniviewdev/kit/theme';
import type { AppearanceSnapshot } from '@omniviewdev/runtime/api';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Profiler } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  liveSurface,
  useAppearanceCapabilities,
  useThemePreview,
  WindowAppearance,
  type AppearanceSource,
} from './appearance';
import {
  useLivePreview,
  type LivePreview,
  type PreviewChannel,
  type PreviewMessage,
} from './livePreview';
import { useRegistryThemePreview } from './registryThemePreview';
import { mount, settle, teardown } from './shell/settings/testing';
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
      windowMaterial: 'glass',
      glassStyle: 'clear',
      chromeOpacity: 62,
      contentOpacity: 94,
      menuOpacity: 90,
      sheetOpacity: 96,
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
      effective: 'in-page',
      glass: false,
      translucent: true,
      forcedOpaque: false,
      reason: 'unsupported',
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
  const { glass, forcedOpaque } = useAppearanceCapabilities();
  return (
    <output>{`${activeTheme.id}:${glass ? 'glass' : 'no-glass'}:${forcedOpaque ? 'forced' : 'normal'}`}</output>
  );
}

afterEach(() => {
  cleanup();
  // Two readers in one document each restore what the other had painted.
  for (const name of root.getAttributeNames().filter((name) => name.startsWith('data-ov-'))) {
    root.removeAttribute(name);
  }

  vi.restoreAllMocks();
});

/** The animation frames, held: a test runs them when it means a frame to pass. */
function frames() {
  const queue = new Map<number, FrameRequestCallback>();
  let next = 0;
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    next += 1;
    queue.set(next, callback);
    return next;
  });
  vi.stubGlobal('cancelAnimationFrame', (id: number) => queue.delete(id));
  return {
    pending: () => queue.size,
    run: () => {
      const due = [...queue.values()];
      queue.clear();
      act(() => {
        for (const callback of due) {
          callback(0);
        }
      });
    },
  };
}

function SinkProbe({ into }: { readonly into: { current: LivePreview | undefined } }) {
  into.current = useLivePreview();
  return null;
}

describe('live preview of a surface percentage', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  async function mountWithSink() {
    const fx = client();
    fx.read.mockResolvedValue(snapshot(1));
    const clock = frames();
    const sink: { current: LivePreview | undefined } = { current: undefined };
    const mounted = render(
      <WindowAppearance source={fx.source}>
        <SinkProbe into={sink} />
      </WindowAppearance>,
    );
    await waitFor(() => {
      expect(root).toHaveAttribute('data-ov-chrome-opacity', '62');
    });
    clock.run();
    return { fx, clock, live: sink.current!, mounted };
  }

  it('paints the latest value once a frame through the attribute a saved value uses, and writes nothing in between', async () => {
    const { clock, live } = await mountWithSink();
    for (const value of [10, 20, 30.4]) {
      live.preview('appearance.chromeOpacity', value);
    }

    expect(clock.pending()).toBe(1);
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '62');
    clock.run();
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '30');
    expect(root).toHaveAttribute('data-ov-content-opacity', '94');
  });

  it('declares which settings preview: the four percentages, nothing else', async () => {
    const { clock, live } = await mountWithSink();
    for (const setting of [
      'appearance.chromeOpacity',
      'appearance.contentOpacity',
      'appearance.menuOpacity',
      'appearance.sheetOpacity',
    ]) {
      expect(live.supports(setting)).toBe(true);
    }

    expect(live.supports('appearance.theme')).toBe(false);
    live.preview('appearance.theme', 5);
    expect(clock.pending()).toBe(0);
  });

  it('keeps the preview over a snapshot that arrives during the drag, even at the saved value, until the gesture ends', async () => {
    const { fx, clock, live } = await mountWithSink();
    live.preview('appearance.chromeOpacity', 62);
    fx.read.mockResolvedValue(snapshot(2, { chromeOpacity: 40, menuOpacity: 50 }));
    await act(async () => {
      fx.change(2);
    });
    clock.run();
    expect(root).toHaveAttribute('data-ov-menu-opacity', '50');
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '62');
    live.end('appearance.chromeOpacity');
    clock.run();
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '40');
  });

  it('shows the saved value again at once when the save failed, and holds the value until the host is read when it took', async () => {
    const { fx, clock, live } = await mountWithSink();
    live.preview('appearance.chromeOpacity', 30);
    clock.run();
    live.release(live.commit('appearance.chromeOpacity')!, 'failed');
    clock.run();
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '62');
    live.preview('appearance.chromeOpacity', 30);
    clock.run();
    fx.read.mockResolvedValue(snapshot(2, { chromeOpacity: 31 }));
    await act(async () => {
      live.release(live.commit('appearance.chromeOpacity')!, 'saved');
    });
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '31');
  });

  it('keeps a value of unknown fate until the next read with news', async () => {
    const { fx, clock, live } = await mountWithSink();
    live.preview('appearance.chromeOpacity', 30);
    live.release(live.commit('appearance.chromeOpacity')!, 'unknown');
    clock.run();
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '30');
    fx.read.mockResolvedValue(snapshot(2));
    await act(async () => {
      fx.change(2);
    });
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '62');
  });

  it.each(['saved', 'failed'] as const)(
    'ignores an earlier gesture that settles "%s" while a later one is under the thumb',
    async (outcome) => {
      const { clock, live } = await mountWithSink();
      live.preview('appearance.chromeOpacity', 30);
      const first = live.commit('appearance.chromeOpacity')!;
      live.preview('appearance.chromeOpacity', 45);
      await act(async () => {
        live.release(first, outcome);
      });
      clock.run();
      expect(root).toHaveAttribute('data-ov-chrome-opacity', '45');
    },
  );

  it('renders nothing for a preview', async () => {
    const fx = client();
    fx.read.mockResolvedValue(snapshot(1));
    const clock = frames();
    const commits = vi.fn();
    const sink: { current: LivePreview | undefined } = { current: undefined };
    render(
      <WindowAppearance source={fx.source}>
        <Profiler id="shell" onRender={commits}>
          <SinkProbe into={sink} />
          <Consumer />
        </Profiler>
      </WindowAppearance>,
    );
    await screen.findByText('light:no-glass:normal');
    const before = commits.mock.calls.length;
    sink.current!.preview('appearance.chromeOpacity', 10);
    clock.run();
    sink.current!.end('appearance.chromeOpacity');
    clock.run();
    expect(commits).toHaveBeenCalledTimes(before);
  });

  it('does not preview a row of the table that has no `live`', () => {
    const rows = [
      {
        setting: 'appearance.menuOpacity',
        preference: 'menuOpacity',
        attribute: 'data-ov-menu-opacity',
      },
    ] as const;
    expect(liveSurface('appearance.menuOpacity', rows)).toBeUndefined();
    expect(liveSurface('appearance.menuOpacity')).toBeDefined();
  });

  it('leaves no frame outstanding when the window goes with a preview pending', async () => {
    const { clock, live, mounted } = await mountWithSink();
    live.preview('appearance.chromeOpacity', 30);
    expect(clock.pending()).toBe(1);
    mounted.unmount();
    expect(clock.pending()).toBe(0);
  });
});

/** The app's windows as one channel: every listener, the sender's own included, hears every message. */
function channel() {
  const listeners = new Set<(message: unknown) => void>();
  const sent: PreviewMessage[] = [];
  const previews: PreviewChannel = {
    send: (message) => {
      sent.push(message);
      for (const listener of [...listeners]) {
        listener(message);
      }
    },
    listen: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  return { previews, sent };
}

describe('a preview in another window of the app', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  /** `receiver` has read its appearance and paints; `sender` never gets an answer, so it paints nothing: what the root shows is the receiver's. */
  async function twoWindows() {
    const clock = frames();
    const bus = channel();
    const receiver = client();
    receiver.read.mockResolvedValue(snapshot(1));
    render(
      <WindowAppearance source={{ ...receiver.source, previews: bus.previews }}>
        {null}
      </WindowAppearance>,
    );
    await waitFor(() => {
      expect(root).toHaveAttribute('data-ov-chrome-opacity', '62');
    });
    const sender = client();
    sender.read.mockReturnValue(new Promise(() => undefined));
    const sink: { current: LivePreview | undefined } = { current: undefined };
    const mounted = render(
      <WindowAppearance source={{ ...sender.source, previews: bus.previews }}>
        <SinkProbe into={sink} />
      </WindowAppearance>,
    );
    const step = () => {
      // The sender's frame sends; the receiver's frame paints.
      clock.run();
      clock.run();
    };

    return { bus, receiver, clock, step, live: sink.current!, mounted };
  }

  it('sends the latest value once a frame and paints it once a frame there', async () => {
    const { bus, clock, live } = await twoWindows();
    for (const value of [10, 20, 30]) {
      live.preview('appearance.contentOpacity', value);
    }

    expect(bus.sent).toEqual([]);
    clock.run();
    expect(bus.sent).toHaveLength(1);
    expect(root).toHaveAttribute('data-ov-content-opacity', '94');
    clock.run();
    expect(root).toHaveAttribute('data-ov-content-opacity', '30');
  });

  it('gives the saved value back when the gesture ends there', async () => {
    const { step, live } = await twoWindows();
    live.preview('appearance.menuOpacity', 30);
    step();
    live.end('appearance.menuOpacity');
    step();
    expect(root).toHaveAttribute('data-ov-menu-opacity', '90');
  });

  it('follows the save there: held until this window has read it, dropped at once when it failed', async () => {
    const { receiver, step, live } = await twoWindows();
    live.preview('appearance.menuOpacity', 30);
    step();
    live.release(live.commit('appearance.menuOpacity')!, 'failed');
    step();
    expect(root).toHaveAttribute('data-ov-menu-opacity', '90');
    live.preview('appearance.menuOpacity', 30);
    step();
    const token = live.commit('appearance.menuOpacity')!;
    step();
    expect(root).toHaveAttribute('data-ov-menu-opacity', '30');
    receiver.read.mockResolvedValue(snapshot(2, { menuOpacity: 31 }));
    await act(async () => {
      live.release(token, 'saved');
    });
    expect(root).toHaveAttribute('data-ov-menu-opacity', '31');
  });

  it.each(['is closed', 'reloads or closes its page'])(
    'drops the hold when the sending window %s mid-drag',
    async (how) => {
      const { step, live, mounted } = await twoWindows();
      live.preview('appearance.sheetOpacity', 30);
      step();
      if (how === 'is closed') {
        mounted.unmount();
      } else {
        act(() => {
          window.dispatchEvent(new Event('pagehide'));
        });
      }

      step();
      expect(root).toHaveAttribute('data-ov-sheet-opacity', '96');
    },
  );

  it('drops the hold of a sender that died silently when this window gets the focus', async () => {
    const { bus, clock } = await twoWindows();
    act(() => {
      bus.previews.send({
        from: 'gone',
        seq: 1,
        setting: 'appearance.sheetOpacity',
        hold: { value: 30, state: 'open' },
      });
    });
    clock.run();
    expect(root).toHaveAttribute('data-ov-sheet-opacity', '30');
    await act(async () => {
      window.dispatchEvent(new Event('focus'));
    });
    clock.run();
    expect(root).toHaveAttribute('data-ov-sheet-opacity', '96');
  });

  it('ignores a message that arrives after a later one of the same window, and one that is not a preview', async () => {
    const { bus, clock } = await twoWindows();
    act(() => {
      bus.previews.send({ from: 'other', seq: 2, setting: 'appearance.sheetOpacity', hold: null });
      bus.previews.send({
        from: 'other',
        seq: 1,
        setting: 'appearance.sheetOpacity',
        hold: { value: 30, state: 'open' },
      });
      bus.previews.send({ setting: 'appearance.sheetOpacity' } as unknown as PreviewMessage);
    });
    clock.run();
    expect(root).toHaveAttribute('data-ov-sheet-opacity', '96');
  });
});

describe('a drag in Settings over the real reader', () => {
  afterEach(() => {
    teardown();
    vi.unstubAllGlobals();
  });

  const pointer = { button: 0, isPrimary: true, pointerId: 4 };
  const input = () =>
    screen.getByRole<HTMLInputElement>('slider', { name: 'Window frame opacity' });
  const move = (value: number) => fireEvent.input(input(), { target: { value: String(value) } });
  const painted = () => root.getAttribute('data-ov-chrome-opacity');

  async function open() {
    const fx = client();
    fx.read.mockResolvedValue(snapshot(1));
    const clock = frames();
    const m = await mount({
      values: { 'appearance.windowMaterial': 'translucent' },
      wrapper: ({ children }) => <WindowAppearance source={fx.source}>{children}</WindowAppearance>,
    });
    await waitFor(() => {
      expect(painted()).toBe('62');
    });
    /** Another window saves: both the settings host and the appearance reader hear of it. */
    const elsewhere = async (value: number) => {
      fx.read.mockResolvedValue(snapshot(2, { chromeOpacity: value }));
      act(() => {
        m.host.change('appearance.chromeOpacity', value);
      });
      await act(async () => {
        fx.change(2);
      });
      await settle(m.clock);
    };

    return { fx, clock, m, elsewhere };
  }

  it.each(['returns to the start and releases', 'presses Escape'])(
    'shows the value saved elsewhere mid-drag when the person %s',
    async (how) => {
      const { clock, m, elsewhere } = await open();
      fireEvent.pointerDown(input(), pointer);
      move(30);
      await elsewhere(40);
      clock.run();
      expect(painted()).toBe('30');
      if (how === 'presses Escape') {
        fireEvent.keyDown(input(), { key: 'Escape' });
      } else {
        move(62);
      }

      fireEvent.pointerUp(input(), pointer);
      clock.run();
      expect(painted()).toBe('40');
      expect(input().valueAsNumber).toBe(40);
      expect(m.host.calls.commit).toEqual([]);
    },
  );

  it.each([true, false])(
    'keeps the second drag under the thumb when the first save settles (took: %s)',
    async (took) => {
      const { fx, clock, m } = await open();
      const first = Promise.withResolvers<void>();
      const answer = m.host.client.commit.bind(m.host.client);
      vi.spyOn(m.host.client, 'commit').mockImplementationOnce(async (...args) => {
        await first.promise;
        return answer(...args);
      });
      fireEvent.pointerDown(input(), pointer);
      move(30);
      fireEvent.pointerUp(input(), pointer);
      fireEvent.pointerDown(input(), pointer);
      move(45);
      clock.run();
      fx.read.mockResolvedValue(snapshot(2, { chromeOpacity: took ? 30 : 62 }));
      await act(async () => {
        if (took) {
          first.resolve();
        } else {
          first.reject(new Error('disk unavailable'));
        }
      });
      await settle(m.clock);
      clock.run();
      expect(painted()).toBe('45');
      fireEvent.keyDown(input(), { key: 'Escape' });
    },
  );

  it('gives the saved value back when the row goes mid-drag', async () => {
    const { clock, m } = await open();
    fireEvent.pointerDown(input(), pointer);
    move(30);
    clock.run();
    expect(painted()).toBe('30');
    fireEvent.click(screen.getByRole('treeitem', { name: 'General' }));
    await settle(m.clock);
    expect(screen.queryByRole('slider', { name: 'Window frame opacity' })).not.toBeInTheDocument();
    clock.run();
    expect(painted()).toBe('62');
  });

  it('holds the released value when the session is disposed before the save answers', async () => {
    const { fx, clock, m } = await open();
    vi.spyOn(m.host.client, 'commit').mockReturnValue(new Promise(() => undefined));
    fireEvent.pointerDown(input(), pointer);
    move(30);
    fireEvent.pointerUp(input(), pointer);
    await act(async () => {
      m.session.dispose();
    });
    await settle(m.clock);
    clock.run();
    expect(painted()).toBe('30');
    fx.read.mockResolvedValue(snapshot(2, { chromeOpacity: 30 }));
    await act(async () => {
      fx.change(2);
    });
    expect(painted()).toBe('30');
  });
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
      await screen.findByText(`${id}:no-glass:normal`);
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
      expect(root).toHaveAttribute('data-ov-material', 'in-page');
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
      expect(root).toHaveAttribute('data-ov-material', 'in-page');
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
      expect(root).toHaveAttribute('data-ov-material', 'opaque');
      expect(screen.getByText(`${id}:no-glass:forced`)).toBeInTheDocument();
      expect(document.adoptedStyleSheets).toHaveLength(1);
      const editedSheet = document.adoptedStyleSheets[0];
      expect(editedSheet).not.toBe(ownedSheet);
      expect(editedSheet).toMatchObject({ css: expect.stringContaining('--ov-accent: #546E85;') });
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
      expect(root).toHaveAttribute('data-ov-theme', 'void');
      expect(root).toHaveAttribute('data-ov-material', 'in-page');
      expect(dropCache).toHaveBeenCalledWith('void', 'removed', fixed);
      await act(async () => {
        confirmation.resolve();
      });
      expect(writeCache.mock.calls.some(([, revision]) => revision === 'edited')).toBe(false);
      expect(document.adoptedStyleSheets).toHaveLength(0);
      expect(confirm).toHaveBeenLastCalledWith('void', 'removed', fixed, false);
      mounted.unmount();
    } finally {
      await act(async () => {
        cleanup();
      });
      Reflect.deleteProperty(document, 'adoptedStyleSheets');
      vi.unstubAllGlobals();
    }
  });

  it('paints the per-window fallback, uses the persisted theme axes, and changes pure tint without a React commit', async () => {
    const fx = client();
    const commits = vi.fn();
    fx.read.mockResolvedValue(snapshot(1));
    render(
      <WindowAppearance source={fx.source}>
        <Profiler id="shell" onRender={commits}>
          <Consumer />
        </Profiler>
      </WindowAppearance>,
    );
    await screen.findByText('light:no-glass:normal');
    expect(root).toHaveAttribute('data-ov-theme', 'light');
    expect(root).toHaveAttribute('data-ov-density', 'compact');
    expect(root).toHaveAttribute('data-ov-text-size', '110');
    expect(root).toHaveAttribute('data-ov-material', 'in-page');
    const before = commits.mock.calls.length;
    const style = root.getAttribute('style');
    fx.read.mockResolvedValue(
      snapshot(2, { chromeOpacity: 0, contentOpacity: 100, menuOpacity: 1, sheetOpacity: 99 }),
    );
    await act(async () => {
      fx.change(2);
    });
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '0');
    expect(root).toHaveAttribute('data-ov-content-opacity', '100');
    expect(root).toHaveAttribute('data-ov-menu-opacity', '1');
    expect(root).toHaveAttribute('data-ov-sheet-opacity', '99');
    expect(root.getAttribute('style')).toBe(style);
    expect(commits).toHaveBeenCalledTimes(before);
    await act(async () => {
      fx.change(1);
      fx.change(2);
    });
    expect(fx.read).toHaveBeenCalledTimes(2);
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
    await screen.findByText('light:no-glass:normal');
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
    expect(root).not.toHaveAttribute('data-ov-material');
    fx.read.mockResolvedValueOnce(snapshot(6, { chromeOpacity: 42 }));
    await act(async () => {
      fx.change(6);
    });
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '42');
    await act(async () => {
      delayed.resolve(snapshot(5));
    });
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '42');
    fx.read.mockRejectedValueOnce(new Error('unavailable'));
    await act(async () => {
      fx.change(7);
    });
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '42');
    fx.read.mockResolvedValueOnce(snapshot(1, { chromeOpacity: 13 }));
    await act(async () => {
      fx.reconnect();
    });
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '13');
    mounted.unmount();
    await act(async () => {
      fx.change(2);
      fx.reconnect();
    });
    expect(fx.read).toHaveBeenCalledTimes(4);
    expect(root).not.toHaveAttribute('data-ov-material');
  });

  it('keeps a not-ready window solid and recovers a missed native transition when shown again', async () => {
    const fx = client();
    fx.read.mockResolvedValueOnce(snapshot(1, {}, { effective: 'opaque', reason: 'not-ready' }));
    render(
      <WindowAppearance source={fx.source}>
        <Consumer />
      </WindowAppearance>,
    );
    await waitFor(() => expect(root).toHaveAttribute('data-ov-material', 'opaque'));
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    fx.read.mockResolvedValueOnce(snapshot(2, {}, { effective: 'glass', glass: true, reason: '' }));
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
    expect(root).toHaveAttribute('data-ov-material', 'glass');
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
    await screen.findByText('solarized-light:no-glass:normal');

    media('(prefers-color-scheme: dark)', true);
    expect(screen.getByText('dark:no-glass:normal')).toBeInTheDocument();

    media('(prefers-contrast: more)', true);
    expect(screen.getByText('dark:no-glass:forced')).toBeInTheDocument();
    expect(root).toHaveAttribute('data-ov-material', 'opaque');
    expect(confirm).toHaveBeenLastCalledWith(
      'dark',
      'themes',
      expect.objectContaining({ id: 'dark', scheme: 'dark', highContrast: true }),
      false,
    );

    media('(prefers-color-scheme: dark)', false);
    expect(screen.getByText('solarized-light:no-glass:forced')).toBeInTheDocument();
    media('(prefers-contrast: more)', false);
    expect(root).toHaveAttribute('data-ov-material', 'in-page');
    expect(fx.read).toHaveBeenCalledTimes(1);

    const selections = confirm.mock.calls.length;
    fx.read.mockResolvedValueOnce(snapshot(2, { ...preferences, themeDark: 'carbon' }));
    await act(async () => {
      fx.change(2);
    });
    expect(screen.getByText('solarized-light:no-glass:normal')).toBeInTheDocument();
    expect(confirm).toHaveBeenCalledTimes(selections);
    media('(prefers-color-scheme: dark)', true);
    expect(screen.getByText('carbon:no-glass:normal')).toBeInTheDocument();

    fx.read.mockResolvedValueOnce(
      snapshot(3, { ...preferences, themeMode: 'fixed', themeDark: 'carbon' }),
    );
    await act(async () => {
      fx.change(3);
    });
    expect(screen.getByText('obsidian:no-glass:normal')).toBeInTheDocument();
    media('(prefers-color-scheme: dark)', false);
    expect(screen.getByText('obsidian:no-glass:normal')).toBeInTheDocument();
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
      await screen.findByText(`${active}:no-glass:normal`);
      await waitFor(() => {
        expect(dropCache).toHaveBeenCalledTimes(1);
      });

      await user.click(screen.getByRole('button', { name: 'Preview' }));
      expect(screen.getByText(`${id}:no-glass:normal`)).toBeInTheDocument();
      expect(root).toHaveAttribute('data-ov-material', 'in-page');
      expect(confirm).toHaveBeenCalledTimes(1);
      expect(dropCache).toHaveBeenCalledTimes(1);
      await user.click(screen.getByRole('button', { name: 'Cancel' }));
      expect(screen.getByText(`${active}:no-glass:normal`)).toBeInTheDocument();
      expect(save).not.toHaveBeenCalled();

      await user.click(screen.getByRole('button', { name: 'Preview' }));
      await user.click(screen.getByRole('button', { name: 'Apply' }));
      expect(save).toHaveBeenCalledExactlyOnceWith(id, slot);
      fx.read.mockReturnValueOnce(authoritative.promise);
      await act(async () => {
        commit.resolve(true);
      });
      expect(screen.getByText(`${id}:no-glass:normal`)).toBeInTheDocument();
      await act(async () => {
        authoritative.resolve(snapshot(2, { ...preferences, [slot]: id }));
      });
      expect(screen.getByText(`${active}:no-glass:normal`)).toBeInTheDocument();
      expect(confirm).toHaveBeenCalledTimes(1);

      media('(prefers-color-scheme: dark)', !dark);
      expect(screen.getByText(`${id}:no-glass:forced`)).toBeInTheDocument();
      expect(root).toHaveAttribute('data-ov-material', 'opaque');
      expect(confirm).toHaveBeenLastCalledWith(
        id,
        'themes',
        expect.objectContaining({ id, scheme: dark ? 'light' : 'dark' }),
        false,
      );
      media('(prefers-color-scheme: dark)', dark);
      expect(screen.getByText(`${active}:no-glass:normal`)).toBeInTheDocument();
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

  it('draws solid surfaces while the person reduces transparency, keeps their material and opacities, and gives them back when it is turned off', async () => {
    const fx = client();
    fx.read.mockResolvedValueOnce(snapshot(1, {}, { effective: 'glass', glass: true }));
    render(
      <WindowAppearance source={fx.source}>
        <Consumer />
      </WindowAppearance>,
    );
    await screen.findByText('light:glass:normal');
    expect(root).toHaveAttribute('data-ov-material', 'glass');

    fx.read.mockResolvedValueOnce(
      snapshot(2, { reduceTransparency: true }, { effective: 'glass', glass: true }),
    );
    await act(async () => {
      fx.change(2);
    });
    expect(screen.getByText('light:glass:forced')).toBeInTheDocument();
    expect(root).toHaveAttribute('data-ov-material', 'opaque');
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '62');

    fx.read.mockResolvedValueOnce(
      snapshot(3, { reduceTransparency: false }, { effective: 'glass', glass: true }),
    );
    await act(async () => {
      fx.change(3);
    });
    expect(screen.getByText('light:glass:normal')).toBeInTheDocument();
    expect(root).toHaveAttribute('data-ov-material', 'glass');
  });

  it('reacts to local accessibility and high-contrast themes without mutating the saved surface values', async () => {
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
    fx.read.mockResolvedValueOnce(snapshot(1));
    render(
      <WindowAppearance source={fx.source}>
        <Consumer />
      </WindowAppearance>,
    );
    await screen.findByText('light:no-glass:normal');
    solid = true;
    act(() => {
      events.dispatchEvent(new Event('change'));
    });
    expect(screen.getByText('light:no-glass:forced')).toBeInTheDocument();
    expect(root).toHaveAttribute('data-ov-material', 'opaque');
    expect(root).toHaveAttribute('data-ov-chrome-opacity', '62');
    solid = false;
    act(() => {
      events.dispatchEvent(new Event('change'));
    });
    expect(root).toHaveAttribute('data-ov-material', 'in-page');
    expect(fx.read).toHaveBeenCalledTimes(1);
    fx.read.mockResolvedValueOnce(snapshot(2, { theme: 'high-contrast-dark' }));
    await act(async () => {
      fx.change(2);
    });
    expect(screen.getByText('high-contrast-dark:no-glass:forced')).toBeInTheDocument();
    expect(root).toHaveAttribute('data-ov-material', 'opaque');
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
    await screen.findByText('light:no-glass:normal');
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
