import { panelSwitch } from '../../../shell/panel/testing';
import { ThemeCatalog, type ThemeCatalogTheme } from '@omniviewdev/kit';
import { OFFER_ORDER } from '@omniviewdev/runtime/internal/extensions-v2';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { WkPerfHost } from '../../../perf/store';
import { bootStatus, statusPayload } from '../../../perf/testing';
import { wkperfBarItem } from '../../../perf/wkperf';
import {
  RegistryThemePreviewContext,
  type RegistryThemePreviewSession,
} from '../../../registryThemePreview';
import { RegistryThemePreviewItem } from '../../../registryThemePreviewItem';
import { ExtensionAuthority } from '../extensions/extensionAuthority';
import {
  ChromeItemsProvider,
  useChromeItems,
  type HostItemStore,
} from '../../../shell/chrome/hostItems';
import { arrive, GatedBars, pass, stubFrames } from './testing';

// What the window's bars draw of the host's own items: the profiling build's indicator and a registry theme preview. They are put in the window as the entry puts them, as siblings of the window inside `ChromeItemsProvider`, and the bars are the window's own, over the
// real gate, the real code that draws them and a real extension authority. What a person sees of them, where, and in what state, is what is asserted: the order of the bar is the same one it was when the entry handed the bar a node for them.

type Hostable = Window & { __omniviewWKPerf?: unknown };

/** A host that has a recorder and hears nothing from it unless the test says so. */
function recorder() {
  let listener: ((data: unknown) => void) | undefined;
  const host: WkPerfHost = {
    onStatus: (next) => {
      listener = next;
      return () => {
        listener = undefined;
      };
    },
    status: async () => undefined,
    watch: async () => undefined,
    unwatch: async () => undefined,
    revealTrace: async () => undefined,
    copy: async () => true,
  };
  return {
    host,
    emit: (data: unknown) => {
      act(() => {
        listener?.(data);
      });
    },
  };
}

const THEME: ThemeCatalogTheme = {
  id: 'release',
  name: 'Release',
  scheme: 'dark',
  contrast: 'normal',
  material: 'any',
  revision: 0,
};

/** A registry theme preview that is on while `on`, and ends through `close`. The bar reads whether there is a preview and nothing of what it holds. */
const previewOf = (on: boolean, close: () => void): RegistryThemePreviewSession => ({
  current: on
    ? { key: 'release', catalog: new ThemeCatalog(), variants: [THEME], variant: THEME }
    : undefined,
  tryTheme: async () => undefined,
  chooseVariant: () => undefined,
  close,
});

let authority: ExtensionAuthority;
let items: HostItemStore | undefined;

/** Hands the test the window's host items, as a component of the window finds them. */
function Hold() {
  items = useChromeItems();
  return null;
}

type EntryProps = {
  readonly profiling?: ReactNode;
  readonly preview: RegistryThemePreviewSession;
  readonly panel?: boolean;
};

/** What the entry makes of the window: the host's items beside the window, in the window's providers. */
function Entry({ profiling, preview, panel = false }: EntryProps) {
  return (
    <RegistryThemePreviewContext.Provider value={preview}>
      <ChromeItemsProvider>
        <Hold />
        {profiling}
        <RegistryThemePreviewItem />
        <GatedBars authority={authority} panel={panel} />
      </ChromeItemsProvider>
    </RegistryThemePreviewContext.Provider>
  );
}

const close = vi.fn<() => void>();
const bar = () => screen.getByRole('contentinfo', { name: 'Status bar' });
const row = () => screen.getByRole('banner', { name: 'Window' });
/** What a region is made of, element by element: its tag, role, name and the part the shell calls it. Two renders of one tree never make the same ids, and nothing here depends on them. */
const shapeOf = (element: HTMLElement): readonly string[] =>
  [...element.querySelectorAll('*')].map((part) =>
    [
      part.tagName,
      part.getAttribute('role'),
      part.getAttribute('aria-label'),
      part.getAttribute('data-shell-part'),
    ].join('|'),
  );
const trigger = () => within(bar()).getByRole('button', { name: 'Profiling' });
const ending = () => within(bar()).queryByRole('button', { name: /End theme preview/ });
/** Everything the bar says of an item to a person who reads it: its name, what describes it and its tip. */
const saidOf = (element: HTMLElement): string =>
  [
    element.getAttribute('aria-label'),
    document.getElementById(element.getAttribute('aria-describedby') ?? '')?.textContent,
    element.getAttribute('data-ov-tip'),
  ]
    .filter((part) => part !== null && part !== undefined)
    .join(' | ');
const precedes = (first: Element, second: Element) =>
  (first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;

beforeEach(({ signal }) => {
  close.mockReset();
  authority = new ExtensionAuthority();
  items = undefined;
  stubFrames(signal);
  vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);
  (window as Hostable).__omniviewWKPerf = { attach: vi.fn(), mark: vi.fn(), status: bootStatus };
});

afterEach(() => {
  cleanup();
  authority.dispose();
  vi.unstubAllGlobals();
  delete (window as Hostable).__omniviewWKPerf;
});

describe("the host's items in the status bar", () => {
  it("are none while the host says none: the panel's toggle, the path and the bell, in that order", async () => {
    render(<Entry preview={previewOf(false, close)} panel />);
    await pass();

    expect(
      [...bar().children].map((part) => part.getAttribute('role') ?? part.tagName.toLowerCase()),
    ).toEqual(['div', 'div', 'nav', 'button']);
    expect(ending()).toBeNull();
    expect(within(bar()).queryByRole('toolbar', { name: 'Status items' })).toBeNull();
  });

  it('stand after the path and before the bell, the profiling indicator first and the theme preview after it', async () => {
    render(
      <Entry profiling={wkperfBarItem(recorder().host)} preview={previewOf(true, close)} panel />,
    );
    await arrive(() => ending() !== null, 'the theme preview');

    const toggle = panelSwitch();
    const path = within(bar()).getByRole('navigation', { name: 'Current resource' });
    const bell = bar().querySelector('[data-notices-part="bell"]')!;
    expect(precedes(toggle, path)).toBe(true);
    expect(precedes(path, trigger())).toBe(true);
    expect(precedes(trigger(), ending()!)).toBe(true);
    expect(precedes(ending()!, bell)).toBe(true);
    // One toolbar of one stop holds them, between the path and the bell and not inside the path.
    const group = within(bar()).getByRole('toolbar', { name: 'Status items' });
    expect(group.contains(trigger()) && group.contains(ending())).toBe(true);
    expect(precedes(path, group) && precedes(group, bell)).toBe(true);
  });

  it("ask for the end of the bar's order, as they have always stood last, and the person's arrangement may move them", async () => {
    render(<Entry profiling={wkperfBarItem(recorder().host)} preview={previewOf(true, close)} />);
    await arrive(() => ending() !== null, 'the theme preview');

    expect(items?.items('status-bar').map(({ id, order }) => [id, order])).toEqual([
      ['host/profiling', OFFER_ORDER.max],
      ['host/theme-preview', OFFER_ORDER.max],
    ]);
  });

  it('are not in the top row, whatever they are', async () => {
    render(<Entry preview={previewOf(false, close)} />);
    await pass();
    const bare = shapeOf(row());
    cleanup();
    items = undefined;

    render(<Entry profiling={wkperfBarItem(recorder().host)} preview={previewOf(true, close)} />);
    await arrive(() => ending() !== null, 'the theme preview');

    expect(shapeOf(row())).toEqual(bare);
    expect(within(row()).queryByRole('toolbar')).toBeNull();
    // A bar that has nothing to arrange has no menu of its own, and the status bar's items do not give the row one.
    expect(row().hasAttribute('data-ov-menu')).toBe(false);
    expect(bar().hasAttribute('data-ov-menu')).toBe(true);
  });
});

describe('the theme preview in the status bar', () => {
  it('is drawn only while a registry theme is being previewed: the brush, the words End theme preview, and what a press restores', async () => {
    const { rerender } = render(<Entry preview={previewOf(false, close)} />);
    await pass();
    expect(ending()).toBeNull();

    rerender(<Entry preview={previewOf(true, close)} />);
    await arrive(() => ending() !== null, 'the theme preview');

    const item = ending()!;
    // The words are the item's own text: what describes it is read by a screen reader and shown as its tip, not drawn.
    expect(within(item).getByText('End theme preview')).toBeTruthy();
    expect(item.querySelector('svg[data-ov-glyph="paintbrush"]')).not.toBeNull();
    expect(saidOf(item)).toContain('Restore your saved theme');
    expectNoProse(within(bar()).getByRole('toolbar', { name: 'Status items' }), { tips: true });

    rerender(<Entry preview={previewOf(false, close)} />);
    expect(ending()).toBeNull();
  });

  it('ends the preview when it is pressed, once', async () => {
    render(<Entry preview={previewOf(true, close)} />);
    await arrive(() => ending() !== null, 'the theme preview');

    await userEvent.setup().click(ending()!);

    expect(close).toHaveBeenCalledOnce();
  });

  it('is still in the bar, and still ends the preview, when the person turned every extension off', async () => {
    authority.setSwitches({ enabled: false, disabled: new Set() });
    render(<Entry preview={previewOf(true, close)} />);
    await arrive(() => ending() !== null, 'the theme preview');

    await userEvent.setup().click(ending()!);

    expect(close).toHaveBeenCalledOnce();
  });
});

describe('the profiling indicator in the status bar', () => {
  it('is the stopped mark of a build that profiles with no recorder behind it: a mark that takes the focus, and no button', async () => {
    delete (window as Hostable).__omniviewWKPerf;
    render(<Entry profiling={wkperfBarItem(recorder().host)} preview={previewOf(false, close)} />);
    await arrive(
      () => within(bar()).queryByRole('img', { name: /Profiling,? off/ }) !== null,
      'the stopped mark',
    );

    const mark = within(bar()).getByRole('img', { name: /Profiling,? off/ });
    expect(mark.querySelector('svg[data-ov-glyph="power-off"]')).not.toBeNull();
    expect(within(bar()).queryByRole('button', { name: 'Profiling' })).toBeNull();
    expectNoProse(within(bar()).getByRole('toolbar', { name: 'Status items' }), { tips: true });
  });

  it('is a button named Profiling that opens the detail, and draws no word of its own while the recorder is idle', async () => {
    render(<Entry profiling={wkperfBarItem(recorder().host)} preview={previewOf(false, close)} />);
    await arrive(
      () => within(bar()).queryByRole('button', { name: 'Profiling' }) !== null,
      'the indicator',
    );

    expect(trigger().getAttribute('aria-haspopup')).toBe('dialog');
    expect(trigger().querySelector('svg[data-ov-glyph="activity"]')).not.toBeNull();
    expect(trigger().textContent).toBe('');
    expect(saidOf(trigger())).toContain('idle');
    expectNoProse(within(bar()).getByRole('toolbar', { name: 'Status items' }), { tips: true });
  });

  it('follows the recorder: the glyph of what is captured, and the count of the programs attached', async () => {
    const feed = recorder();
    render(<Entry profiling={wkperfBarItem(feed.host)} preview={previewOf(false, close)} />);
    await arrive(
      () => within(bar()).queryByRole('button', { name: 'Profiling' }) !== null,
      'the indicator',
    );

    feed.emit(
      statusPayload({
        clients: [
          { kind: 'wkperf', agent: 'tool', conns: 1, sinceMs: 1000 },
          { kind: 'pprof', agent: 'tool', conns: 1, sinceMs: 2000 },
        ],
        captures: [{ kind: 'cpu', startMs: 50_000, durationMs: 0 }],
      }),
    );

    expect(trigger().querySelector('svg[data-ov-glyph="cpu"]')).not.toBeNull();
    expect(trigger().querySelector('svg[data-ov-glyph="activity"]')).toBeNull();
    expect(trigger().textContent).toBe('2');
    expect(saidOf(trigger())).toContain('capturing CPU, 2 clients');
    expectNoProse(within(bar()).getByRole('toolbar', { name: 'Status items' }), { tips: true });
  });
});
