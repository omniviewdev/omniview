// The window's zoom as it ships: the appearance reader over the host's real source, with only the runtime under it replaced.
import { useTheme } from '@omniviewdev/kit';
import { SettingsService, type AppearanceSnapshot } from '@omniviewdev/runtime/api';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useContext } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { WindowAppearance } from './appearance';
import { TextSizeFailures } from './textSizeFailures';

const runtime = vi.hoisted(() => ({
  listeners: new Map<string, Set<(event: { data: unknown }) => void>>(),
}));
vi.mock('@omniviewdev/runtime/runtime', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Events: {
    On: (name: string, listener: (event: { data: unknown }) => void) => {
      const set = runtime.listeners.get(name) ?? new Set();
      set.add(listener);
      runtime.listeners.set(name, set);
      return () => {
        set.delete(listener);
      };
    },
    Emit: async () => false,
  },
  onEventsReconnect: () => () => undefined,
}));

let saved = '100';
let revision = 1;

const answer = (): AppearanceSnapshot => ({
  revision,
  preferences: {
    windowMaterial: 'opaque',
    glassStyle: 'regular',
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
    textSize: saved,
    motion: 'system',
    tabLabels: 'full',
  },
  material: {
    effective: 'in-page',
    glass: false,
    translucent: true,
    forcedOpaque: false,
    reason: 'unsupported',
  },
});

type Committed = Awaited<ReturnType<typeof SettingsService.Commit>>;

/** What the host answers of a save, as far as the reader looks. */
function committed(applied: boolean): Committed {
  const result: Partial<Committed> = { applied, uncertain: false };
  return result as Committed;
}

beforeEach(() => {
  saved = '100';
  revision = 1;
  runtime.listeners.clear();
  // The menu bar holds the keyboard while an item is chosen in it, so the page says it has no focus.
  vi.spyOn(document, 'hasFocus').mockReturnValue(false);
  vi.spyOn(SettingsService, 'GetAppearance').mockImplementation((async () =>
    answer()) as unknown as typeof SettingsService.GetAppearance);
  vi.spyOn(SettingsService, 'Commit').mockImplementation((async (
    _scope: unknown,
    values: Record<string, unknown>,
  ) => {
    saved = String(values['appearance.textSize']);
    revision += 1;
    return committed(true);
  }) as unknown as typeof SettingsService.Commit);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  for (const name of document.documentElement
    .getAttributeNames()
    .filter((name) => name.startsWith('data-ov-'))) {
    document.documentElement.removeAttribute(name);
  }
});

function Probe() {
  return (
    <>
      <output data-testid="size">{useTheme().textSize}</output>
      <output data-testid="unsaved">{useContext(TextSizeFailures)}</output>
      <input aria-label="Field" />
      <div className="monaco-editor">
        <textarea aria-label="Editor" />
      </div>
      <div className="xterm">
        <textarea aria-label="Terminal" />
      </div>
    </>
  );
}

const shown = () => screen.getByTestId('size').textContent;

async function mount(size = '100') {
  saved = size;
  const view = render(
    <WindowAppearance>
      <Probe />
    </WindowAppearance>,
  );
  // The zoom is a chunk of its own, fetched as the window starts.
  await waitFor(() => {
    expect(shown()).toBe(size);
    expect(runtime.listeners.get('menu/command')?.size).toBe(1);
  });
  return view;
}

const choose = async (command: string) => {
  await act(async () => {
    for (const listener of runtime.listeners.get('menu/command') ?? []) {
      listener({ data: command });
    }
  });
};

/** Presses Ctrl+= (the Mod of this environment) on an element; answers whether the page took the press. */
const press = async (target: Element, init: Partial<KeyboardEventInit> = {}) => {
  let taken = false;
  await act(async () => {
    taken = !fireEvent.keyDown(target, { key: '=', code: 'Equal', ctrlKey: true, ...init });
  });
  return taken;
};

describe('the zoom of a window over the host', () => {
  it('saves the text size the menu asks for', async () => {
    await mount();
    await choose('host.view.zoomIn');
    expect(SettingsService.Commit).toHaveBeenCalledExactlyOnceWith(expect.anything(), {
      'appearance.textSize': '110',
    });
    await waitFor(() => {
      expect(shown()).toBe('110');
    });
  });

  it('saves nothing before the first read answers', async () => {
    const read = Promise.withResolvers<AppearanceSnapshot>();
    vi.mocked(SettingsService.GetAppearance).mockImplementation(
      (async () => read.promise) as unknown as typeof SettingsService.GetAppearance,
    );
    render(
      <WindowAppearance>
        <Probe />
      </WindowAppearance>,
    );
    await waitFor(() => {
      expect(runtime.listeners.get('menu/command')?.size).toBe(1);
    });
    await choose('host.view.zoomIn');
    expect(SettingsService.Commit).not.toHaveBeenCalled();
    await act(async () => {
      read.resolve(answer());
    });
  });

  it.each([
    ['the host does not take', async () => committed(false)],
    [
      'fails',
      async () => {
        throw new Error('disk full');
      },
    ],
  ])(
    'counts a save that %s, keeps the size, and forgets it when a later one holds',
    async (_name, commit) => {
      await mount();
      vi.mocked(SettingsService.Commit).mockImplementationOnce(
        commit as unknown as typeof SettingsService.Commit,
      );
      await choose('host.view.zoomIn');
      await waitFor(() => {
        expect(screen.getByTestId('unsaved')).toHaveTextContent('1');
      });
      expect(shown()).toBe('100');
      await choose('host.view.zoomIn');
      await waitFor(() => {
        expect(shown()).toBe('110');
      });
      expect(screen.getByTestId('unsaved')).toHaveTextContent('0');
    },
  );

  it('stops listening to the menu and the keys when the window goes', async () => {
    const view = await mount();
    view.unmount();
    await choose('host.view.zoomIn');
    expect(await press(document.body)).toBe(false);
    expect(SettingsService.Commit).not.toHaveBeenCalled();
  });

  it('zooms in on Ctrl+= once for a press, from a text field and behind a dialog too', async () => {
    await mount('80');
    expect(await press(document.body)).toBe(true);
    await waitFor(() => {
      expect(shown()).toBe('90');
    });
    expect(await press(screen.getByRole('textbox', { name: 'Field' }))).toBe(true);
    await waitFor(() => {
      expect(shown()).toBe('100');
    });
    const dialog = document.body.appendChild(document.createElement('dialog'));
    dialog.setAttribute('open', '');
    expect(await press(dialog)).toBe(true);
    await waitFor(() => {
      expect(shown()).toBe('110');
    });
    dialog.remove();
    // A key that is held down is the one press.
    expect(await press(document.body, { repeat: true })).toBe(true);
    expect(SettingsService.Commit).toHaveBeenCalledTimes(3);
  });

  it.each(['Editor', 'Terminal'])('leaves Ctrl+= to the %s', async (name) => {
    await mount();
    expect(await press(screen.getByRole('textbox', { name }))).toBe(false);
    expect(SettingsService.Commit).not.toHaveBeenCalled();
  });

  it('leaves the shifted press to the menu', async () => {
    await mount();
    expect(await press(document.body, { key: '+', shiftKey: true })).toBe(false);
    expect(SettingsService.Commit).not.toHaveBeenCalled();
  });
});
