import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { TextSizeFailures } from '../../textSizeFailures';
import { deferred } from '../core/fields/testing';
import { fakeHost, fakeWindows, type FakeWindows } from './model/testing';
import type { SettingsRequest } from './model/types';
import SettingsWindow from './window';

// The Settings window's content over the real session, the real form model and the real kit parts, with a host that answers from memory (`model/testing.ts`) and a window service that is only its three calls. What the
// host's requests do to it is read here; what a native window is (its size, its chrome, being one instance) is the host's and cannot be seen in jsdom (docs/ui-next/status/ST1.md, the manual check).

afterEach(() => {
  cleanup();
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

const settle = async (): Promise<void> => {
  await act(async () => {
    for (let round = 0; round < 12; round += 1) {
      await Promise.resolve();
    }
  });
};

async function mountWindow(first?: SettingsRequest): Promise<{ readonly windows: FakeWindows; readonly host: ReturnType<typeof fakeHost> }> {
  const host = fakeHost();
  const windows = fakeWindows(first);
  render(<SettingsWindow client={host.client} windows={windows.client} />);
  await settle();
  return { windows, host };
}

const selectedPage = (): string | null => screen.getByRole('treeitem', { selected: true }).textContent;

describe('the window', () => {
  it('tells the person that the text size could not be saved, and nothing while it could', async () => {
    const view = render(<TextSizeFailures value={0}><SettingsWindow client={fakeHost().client} windows={fakeWindows().client} /></TextSizeFailures>);
    await settle();
    expect(screen.queryByRole('alert')).toBeNull();
    view.unmount();
    render(<TextSizeFailures value={1}><SettingsWindow client={fakeHost().client} windows={fakeWindows().client} /></TextSizeFailures>);
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('Couldn’t save the text size');
  });

  it('draws Settings and no shell: a caption named Settings with Close, the pages and a page, not a dialog', async () => {
    await mountWindow();
    expect(screen.getByRole('heading', { level: 1, name: 'Settings' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(within(screen.getByRole('navigation', { name: 'Settings pages' })).getAllByRole('treeitem').length).toBeGreaterThan(3);
  });

  it('puts the page\'s heading one level under the window\'s own title, which is the document\'s h1', async () => {
    await mountWindow({ requestId: 1, target: '/settings?category=terminal', visible: true });
    expect(screen.getByRole('heading', { level: 2, name: 'Terminal' })).toBeInTheDocument();
    expect(screen.getAllByRole('heading', { level: 3 }).map((heading) => heading.textContent)).toEqual(['Shell', 'Appearance', 'Cursor', 'Behavior', 'Performance']);
    expect(screen.queryByRole('heading', { level: 4 })).toBeNull();
  });

  it('opens on the page the host\'s request names, and on the first page when the request names none', async () => {
    await mountWindow({ requestId: 1, target: '/settings?category=terminal', visible: true });
    expect(selectedPage()).toBe('Terminal');
    expect(screen.getByRole('searchbox', { name: 'Search settings' })).toHaveFocus();
    cleanup();
    await mountWindow({ requestId: 1, target: '/settings', visible: true });
    expect(selectedPage()).toBe('Appearance');
  });

  it('goes to the page of a new request, and stays where it is for a show or a hide of the same one', async () => {
    const { windows } = await mountWindow({ requestId: 1, target: '/settings?category=general', visible: true });
    expect(selectedPage()).toBe('General');
    await userEvent.setup().click(screen.getByRole('treeitem', { name: 'Editor' }));
    expect(selectedPage()).toBe('Editor');
    await act(async () => {
      windows.emit({ requestId: 1, target: '/settings?category=general', visible: false });
    });
    await act(async () => {
      windows.emit({ requestId: 1, target: '/settings?category=general', visible: true });
    });
    expect(selectedPage()).toBe('Editor');
    screen.getByRole('button', { name: 'Close' }).focus();
    await act(async () => {
      windows.emit({ requestId: 2, target: '/settings?category=developer', visible: true });
    });
    expect(selectedPage()).toBe('Advanced');
    expect(screen.getByRole('searchbox', { name: 'Search settings' })).toHaveFocus();
  });

  it('keeps a request that arrives while the first answer is on its way: the slower, older answer does not overwrite it', async () => {
    const host = fakeHost();
    const windows = fakeWindows();
    const slow = deferred<SettingsRequest>();
    render(<SettingsWindow client={host.client} windows={{ ...windows.client, state: async () => slow.promise }} />);
    await settle();
    await act(async () => {
      windows.emit({ requestId: 2, target: '/settings?category=terminal', visible: true });
    });
    await act(async () => {
      slow.resolve({ requestId: 1, target: '/settings?category=general', visible: true });
    });
    await settle();
    expect(selectedPage()).toBe('Terminal');
  });

  it('asks the host again what it holds when it is shown after being hidden, and not for a hide', async () => {
    const { windows, host } = await mountWindow();
    expect(host.calls.snapshot).toBe(1);
    await act(async () => {
      windows.emit({ requestId: 1, target: '/settings?category=general', visible: false });
    });
    await settle();
    expect(host.calls.snapshot).toBe(1);
    expect(document.querySelector('[data-settings-part="window"]')).toHaveAttribute('data-visible', 'false');
    await act(async () => {
      windows.emit({ requestId: 1, target: '/settings?category=general', visible: true });
    });
    await settle();
    expect(host.calls.snapshot).toBe(2);
    expect(document.querySelector('[data-settings-part="window"]')).toHaveAttribute('data-visible', 'true');
  });

  it('hides the window with Close, Escape and the close chord, and takes a key that something already used from nobody', async () => {
    const { windows } = await mountWindow();
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(windows.calls.hide).toBe(1);
    await user.keyboard('{Escape}');
    expect(windows.calls.hide).toBe(2);
    await user.keyboard('{Control>}w{/Control}');
    expect(windows.calls.hide).toBe(3);
    const used = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
    document.addEventListener(
      'keydown',
      (event) => {
        event.preventDefault();
      },
      { once: true, capture: true },
    );
    document.dispatchEvent(used);
    await settle();
    expect(windows.calls.hide).toBe(3);
  });

  it('holds no listener after it goes: the host\'s requests reach nothing', async () => {
    const host = fakeHost();
    const windows = fakeWindows();
    const view = render(<SettingsWindow client={host.client} windows={windows.client} />);
    await settle();
    view.unmount();
    expect(() => {
      windows.emit({ requestId: 9, target: '/settings?category=terminal', visible: true });
    }).not.toThrow();
  });
});

describe('saying a request is drawn', () => {
  // The host holds its window back until the page says it has drawn the request it asked for (`SettingsRendered`). Its window is hidden then, so no animation frame ever comes: the word is the commit, after layout is forced and the fonts
  // are in (backend catalog B-93; the approval page does the same).
  const fontsReady = (ready: Promise<unknown>): void => {
    Object.defineProperty(document, 'fonts', { configurable: true, value: { ready } });
  };

  afterEach(() => {
    Reflect.deleteProperty(document, 'fonts');
  });

  async function mountObserved(first: SettingsRequest) {
    const host = fakeHost();
    const windows = fakeWindows(first);
    const atWord: Array<{ readonly requestId: number; readonly page: string | null; readonly shown: string | null }> = [];
    const client = {
      ...windows.client,
      rendered: async (requestId: number) => {
        // What the page shows at the moment it says so: the host will show exactly this.
        atWord.push({
          requestId,
          page: selectedPage(),
          shown: document.querySelector('[data-settings-part="window"]')?.getAttribute('data-visible') ?? null,
        });
      },
    };
    render(<SettingsWindow client={host.client} windows={client} />);
    await settle();
    return { windows, atWord };
  }

  it('tells the host which request it has drawn, with the page of that request on the screen', async () => {
    const { windows, atWord } = await mountObserved({ requestId: 3, target: '/settings?category=terminal', visible: true });
    expect(atWord).toEqual([{ requestId: 3, page: 'Terminal', shown: 'true' }]);
    await act(async () => {
      windows.emit({ requestId: 4, target: '/settings?category=developer', visible: true });
    });
    await settle();
    expect(atWord).toEqual([
      { requestId: 3, page: 'Terminal', shown: 'true' },
      { requestId: 4, page: 'Advanced', shown: 'true' },
    ]);
  });

  it('says nothing while the host has not asked to show the window, nor for a hide, and says it again for a show', async () => {
    const { windows, atWord } = await mountObserved({ requestId: 0, target: '', visible: false });
    expect(atWord).toEqual([]);
    await act(async () => {
      windows.emit({ requestId: 1, target: '/settings?category=terminal', visible: true });
    });
    await settle();
    await act(async () => {
      windows.emit({ requestId: 1, target: '/settings?category=terminal', visible: false });
    });
    await settle();
    expect(atWord.map(({ requestId }) => requestId)).toEqual([1]);
    await act(async () => {
      windows.emit({ requestId: 1, target: '/settings?category=terminal', visible: true });
    });
    await settle();
    expect(atWord.map(({ requestId }) => requestId)).toEqual([1, 1]);
  });

  it('waits for layout and the fonts, and drops the word for a request that a newer one replaced', async () => {
    const fonts = deferred<void>();
    fontsReady(fonts.promise);
    const { windows, atWord } = await mountObserved({ requestId: 0, target: '', visible: false });
    await act(async () => {
      windows.emit({ requestId: 1, target: '/settings?category=terminal', visible: true });
    });
    await settle();
    expect(atWord).toEqual([]);
    await act(async () => {
      windows.emit({ requestId: 2, target: '/settings?category=developer', visible: true });
    });
    await settle();
    expect(atWord).toEqual([]);
    await act(async () => {
      fonts.resolve();
    });
    await settle();
    expect(atWord).toEqual([{ requestId: 2, page: 'Advanced', shown: 'true' }]);
  });

  it('draws on when the host cannot take the word, and asks nothing where no window waits for it', async () => {
    const host = fakeHost();
    const windows = fakeWindows({ requestId: 0, target: '', visible: false });
    windows.failRendered = true;
    render(<SettingsWindow client={host.client} windows={windows.client} />);
    await settle();
    await act(async () => {
      windows.emit({ requestId: 1, target: '/settings?category=terminal', visible: true });
    });
    await settle();
    expect(windows.calls.rendered).toEqual([1]);
    expect(selectedPage()).toBe('Terminal');
    cleanup();

    const browser = fakeWindows({ requestId: 1, target: '/settings?category=terminal', visible: true });
    render(<SettingsWindow client={host.client} windows={{ ...browser.client, rendered: undefined }} />);
    await settle();
    expect(selectedPage()).toBe('Terminal');
    expect(browser.calls.rendered).toEqual([]);
  });
});

describe('the close chord', () => {
  // The shell tells a Mac from the rest in one place (`platformOf`, by `navigator.platform` first): a WebKit that is not on a Mac can still name a Macintosh in its user agent (the CI runner's does), and the chord must follow the platform.
  const platformIs = (platform: string, userAgent: string): void => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue(platform);
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(userAgent);
  };

  it('is Control+W where the platform is not a Mac, whatever the user agent says', async () => {
    platformIs('Linux x86_64', 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Safari/605.1.15');
    const { windows } = await mountWindow();
    const user = userEvent.setup();
    await user.keyboard('{Meta>}w{/Meta}');
    expect(windows.calls.hide).toBe(0);
    await user.keyboard('{Control>}w{/Control}');
    expect(windows.calls.hide).toBe(1);
  });

  it('is Command+W on a Mac', async () => {
    platformIs('MacIntel', 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko)');
    const { windows } = await mountWindow();
    const user = userEvent.setup();
    await user.keyboard('{Control>}w{/Control}');
    expect(windows.calls.hide).toBe(0);
    await user.keyboard('{Meta>}w{/Meta}');
    expect(windows.calls.hide).toBe(1);
  });
});
