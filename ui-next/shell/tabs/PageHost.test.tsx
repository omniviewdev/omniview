import { PlacementBoundary } from '../../page';
import { readFileSync } from 'node:fs';
import { SearchField, WorkspaceToolbar } from '@omniviewdev/kit';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { usePanelVisible } from '@omniviewdev/runtime/api';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import postcss from 'postcss';
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react';
import { afterEach, describe, expect, it, onTestFinished, vi } from 'vitest';
import { heldDrafts } from '../core/drafts';
import type { KeepAlive, TabRoute, TabsStore } from '../core/tabs';
import { areaWorld, boot, cloudPage, stackPage } from '../core/tabs/testing';
import { Shell } from '../Shell';
import { useHeldDraft } from '../useHeldDraft';
import { useDrawnPage, usePageLocation, type DrawnPage } from './drawn';
import { PAGE_HOLD_MS, useReportSettled } from './settle';
// A part the window reads for later, which no test here waits for. Read first, so that the file does not end in the middle of it.
import '../stripLists';

// The page host draws the pages of the tabs the model says are mounted. Every page here is the same invented one, keyed by the page it was opened for: a counter with state, and an
// interval that is the stand-in for a subscription. The effects it logs are what React's Activity releases when a page is hidden.

const log: string[] = [];
const ticks: Record<string, number> = {};

// The page host's stylesheet, as text: jsdom lays nothing out and paints nothing, so what it says of a page is asserted here and what the browser paints from it is the probes' (as the kit does, `pendingMotion.test.ts`).
const css = readFileSync(
  path.join(path.dirname(fileURLToPath(import.meta.url)), 'PageHost.module.css'),
  'utf8',
);

/** The declarations the stylesheet gives `selector`, from every rule that names it, the later winning. */
function declared(selector: string): Readonly<Record<string, string>> {
  const found: Record<string, string> = {};
  postcss.parse(css).walkRules((rule) => {
    if (rule.selectors.includes(selector)) {
      rule.walkDecls((declaration) => {
        found[declaration.prop] = declaration.value;
      });
    }
  });
  return found;
}

function pageName(route: TabRoute): string {
  if (route.kind === 'extension-view') {
    throw new Error('Expected an ordinary cloud page');
  }

  return route.contribution;
}

function Page({ name }: { readonly name: string }) {
  const [count, setCount] = useState(0);
  // These pages draw at once: what they are asked for is a page drawn from scratch, with no hold (the hold has its own tests below).
  useReportSettled(true);
  useEffect(() => {
    log.push(`on ${name}`);
    const timer = setInterval(() => {
      ticks[name] = (ticks[name] ?? 0) + 1;
    }, 100);
    return () => {
      log.push(`off ${name}`);
      clearInterval(timer);
    };
  }, [name]);

  return (
    <button
      type="button"
      onClick={() => {
        setCount(count + 1);
      }}
    >{`${name} ${String(count)}`}</button>
  );
}

function mount(
  pages: readonly string[],
  options: { readonly keepAlive?: KeepAlive; readonly layout?: 'document' | 'pane' } = {},
) {
  const h = boot({ home: false, ...(options.keepAlive ? { keepAlive: options.keepAlive } : {}) });
  const ids = h.openAll(pages);
  render(
    <Shell
      registration={{
        plugin: { name: 'Cloud' },
        ...(options.layout ? { layout: options.layout } : {}),
      }}
      tabs={h.store}
      renderPage={({ location }) => <Page name={pageName(location.route)} />}
      empty={<p>Nothing open</p>}
    />,
  );
  return { h, ids, user: userEvent.setup() };
}

const slots = () => [...document.querySelectorAll<HTMLElement>('[data-page-slot]')];
const slotOf = (id: string) => slots().find((slot) => slot.dataset.tabId === id);
const shown = (slot: HTMLElement | undefined) =>
  slot !== undefined && slot.style.display !== 'none';

describe('a window with tabs and none on screen', () => {
  it('keeps the drawn pages of the other connections out of sight, with what is typed in them', async () => {
    const h = boot({ home: false, world: areaWorld() });
    const us = h.open(stackPage('services', { connection: 'us' }));
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={() => <input aria-label="Field" />}
        empty={<p>No pages open</p>}
      />,
    );
    const user = userEvent.setup();
    const field = screen.getByLabelText('Field');
    await user.type(field, 'typed');
    act(() => {
      h.store.setHolding(us, true);
      h.open(stackPage('services', { connection: 'eu' }));
    });
    act(() => {
      h.store.close();
    });
    expect(screen.getByText('No pages open')).toBeVisible();
    expect(field.isConnected).toBe(true);
    expect(field).not.toBeVisible();
    expect(screen.queryByRole('tabpanel')).toBeNull();

    act(() => {
      h.store.activate(us);
    });
    expect(screen.getByLabelText('Field')).toBe(field);
    expect(field).toBeVisible();
    expect(field).toHaveValue('typed');
  });
});

describe('a tab that leaves with a page that throws as it goes', () => {
  // Armed just before the tab is closed: a page that is hidden releases its effects too.
  let armed = false;
  function Draft({ name }: { readonly name: string }) {
    useReportSettled(true);
    useEffect(
      () => () => {
        if (armed && name === 'beta') {
          throw new Error('On the way out');
        }
      },
      [name],
    );
    return <input aria-label={name} />;
  }

  it('leaves what is typed in another tab, which is not drawn anew', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const h = boot({ home: false });
    const ids = h.openAll(['alpha', 'beta']);
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        around={(pages) => (
          <PlacementBoundary
            placement="test"
            fallback={(retry) => (
              <button type="button" onClick={retry}>
                lost
              </button>
            )}
          >
            {pages}
          </PlacementBoundary>
        )}
        renderPage={({ location }) => <Draft name={pageName(location.route)} />}
        empty={<p>Nothing open</p>}
      />,
    );
    const user = userEvent.setup();
    act(() => {
      h.store.activate(ids[0]);
    });
    await user.type(screen.getByRole('textbox', { name: 'alpha' }), 'a draft');
    const typed = screen.getByRole('textbox', { name: 'alpha' });
    // On screen as it is closed: a hidden page's effects have been released already.
    act(() => {
      h.store.activate(ids[1]);
    });
    armed = true;
    act(() => {
      h.store.close(ids[1]);
    });
    // The boundary of the tab that left goes with it a turn later; the one around all tabs would stay, and show `lost`.
    await vi.waitFor(() => {
      expect(screen.queryByRole('button', { name: 'lost' })).toBeNull();
    });
    expect(screen.getByRole('textbox', { name: 'alpha' })).toBe(typed);
    expect(typed).toHaveValue('a draft');
  });
});

describe('what is typed in a form of a page', () => {
  function Form() {
    useReportSettled(true);
    useHeldDraft('New bucket', 'cloud');
    return null;
  }

  it('is known to sit in the tab of its page, so that a page that says it is unsaved is not told twice', () => {
    const h = boot({ home: false });
    const [tab] = h.openAll(['alpha']);
    const shown = render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={() => <Form />}
        empty={<p>Nothing open</p>}
      />,
    );

    expect(heldDrafts().map(({ title }) => title)).toEqual(['New bucket']);
    expect(heldDrafts([{ id: tab, title: 'alpha', plugin: 'cloud' }])).toEqual([]);
    shown.unmount();
    expect(heldDrafts()).toEqual([]);
  });
});

describe('keyboard entry', () => {
  function open() {
    const h = boot({ home: false });
    const ids = h.openAll(['alpha', 'beta']);
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ location }) => (
          <>
            <input aria-label="Incidental" />
            <input data-page-entry="" type="search" aria-label={pageName(location.route)} />
          </>
        )}
        empty={null}
      />,
    );
    return { h, ids };
  }

  it('accepts typing on open and on return, without resetting the kept draft', async () => {
    const { h, ids } = open();
    const user = userEvent.setup();
    const beta = screen.getByRole('searchbox', { name: 'beta' });
    await user.keyboard('web');
    expect(beta).toHaveValue('web');
    await user.click(screen.getByRole('tab', { name: 'Alpha' }));
    expect(screen.getByRole('searchbox', { name: 'alpha' })).toHaveFocus();
    act(() => {
      h.store.activate(ids[1]);
    });
    expect(beta).toHaveFocus();
    expect(beta).toHaveValue('web');
  });

  it('waits for a lazy search but cancels the handoff if the user moves on', async () => {
    const h = boot({ home: false });
    const ids = h.openAll(['alpha', 'beta']);
    const show = (ready: boolean) => (
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={() =>
          ready ? (
            <WorkspaceToolbar label="Tools">
              <SearchField label="Find" value="" onValueChange={() => undefined} />
            </WorkspaceToolbar>
          ) : null
        }
        empty={null}
      />
    );
    const view = render(show(false));
    view.rerender(show(true));
    await vi.waitFor(() => {
      expect(screen.getByRole('searchbox')).toHaveFocus();
    });
    view.rerender(show(false));
    act(() => {
      h.store.activate(ids[0]);
    });
    const back = screen.getByRole('button', { name: 'Back' });
    act(() => {
      back.focus();
    });
    view.rerender(show(true));
    await act(async () => {
      await Promise.resolve();
    });
    expect(back).toHaveFocus();
  });

  it('does not take the keyboard from a running workbench session', () => {
    const { h, ids } = open();
    const panel = render(
      <div data-shell-region="panel">
        <textarea aria-label="Session" />
      </div>,
    );
    const session = panel.getByLabelText('Session');
    session.focus();
    act(() => {
      h.store.activate(ids[0]);
    });
    expect(session).toHaveFocus();
  });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  log.length = 0;
  for (const key of Object.keys(ticks)) {
    Reflect.deleteProperty(ticks, key);
  }
});

/** What a page is told of its tab: whether the page is on screen, which is what the bindings it reads tell the host (`PanelVisibility`). */
function Probe({ name }: { readonly name: string }) {
  return <span data-probe={name}>{usePanelVisible() ? 'shown' : 'hidden'}</span>;
}

describe('what the bindings of a page are told', () => {
  it('says that the page of the tab on screen is shown and that the pages of the tabs in the background are hidden, and follows the tab', () => {
    const h = boot({ home: false });
    const ids = h.openAll(['alpha', 'beta']);
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ location }) => <Probe name={pageName(location.route)} />}
        empty={null}
      />,
    );
    const told = (name: string) => document.querySelector(`[data-probe="${name}"]`)?.textContent;

    expect(told('beta')).toBe('shown');
    expect(told('alpha')).toBe('hidden');
    act(() => {
      h.store.activate(ids[0]);
    });
    expect(told('alpha')).toBe('shown');
    expect(told('beta')).toBe('hidden');
  });
});

describe('which pages are drawn', () => {
  it('draws the tab on screen, in a slot of the one page region, and nothing for a tab that was never shown', async () => {
    const { h } = mount(['alpha']);
    const background = await act(() => h.open(cloudPage('beta'), { how: 'background' }));

    expect(slots()).toHaveLength(1);
    expect(slotOf(background)).toBeUndefined();
    expect(screen.getByRole('tabpanel')).toContainElement(slots()[0]);
    // The page region is keyboard-scrollable and draws no ring around the island's content (the kit's scroll-region contract).
    expect(screen.getByRole('tabpanel').hasAttribute('data-ov-scroll-region')).toBe(true);
    expect(screen.getByRole('button', { name: 'alpha 0' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^beta/ })).toBeNull();
  });

  it('draws a page the first time its tab is shown, and keeps it afterwards, hidden', () => {
    const { h, ids } = mount(['alpha', 'beta', 'gamma']);

    expect(slots()).toHaveLength(3);
    expect(slots().map((slot) => slot.dataset.tabId)).toEqual(ids);
    expect(shown(slotOf(ids[2]))).toBe(true);
    expect(shown(slotOf(ids[0]))).toBe(false);
    expect(shown(slotOf(ids[1]))).toBe(false);

    act(() => {
      h.store.activate(ids[0]);
    });
    expect(slots().map((slot) => shown(slot))).toEqual([true, false, false]);
  });

  it('hides a page with display none, not by taking it out', () => {
    const { ids } = mount(['alpha', 'beta']);

    expect(slotOf(ids[0])).toHaveStyle({ display: 'none' });
    expect(slotOf(ids[0])).toContainElement(document.querySelector('[data-page-slot] button'));
  });

  it('shows what the host says, and no slot and no tabpanel, while no tab is on screen', () => {
    const { h, ids } = mount(['alpha']);
    h.world.setHome(false);
    act(() => {
      h.store.close(ids[0]);
    });

    expect(slots()).toHaveLength(0);
    expect(screen.getByText('Nothing open')).toBeInTheDocument();
    expect(screen.queryByRole('tabpanel')).toBeNull();
    expect(document.querySelector('[data-shell-part="page"]')).toBeInTheDocument();
  });

  it('is the document layout, with a tab stop of its own, or a pane that scrolls nothing and has none', () => {
    mount(['alpha']);
    const region = document.querySelector('[data-shell-part="page"]');
    expect(region).toHaveAttribute('data-layout', 'document');
    expect(region).toHaveProperty('tabIndex', 0);
    cleanup();

    mount(['alpha'], { layout: 'pane' });
    expect(document.querySelector('[data-shell-part="page"]')).toHaveAttribute(
      'data-layout',
      'pane',
    );
    expect(document.querySelector('[data-shell-part="page"]')).not.toHaveAttribute('tabindex');
    expect(document.querySelector('[data-page-slot]')).toHaveAttribute('data-layout', 'pane');
  });
});

describe('keeping a page alive', () => {
  it("keeps a hidden page's state: it comes back as it was left", async () => {
    const { h, ids, user } = mount(['alpha', 'beta']);

    await user.click(screen.getByRole('button', { name: 'beta 0' }));
    await user.click(screen.getByRole('button', { name: 'beta 1' }));
    act(() => {
      h.store.activate(ids[0]);
    });
    expect(screen.queryByRole('button', { name: 'beta 2', hidden: false })).toBeNull();

    act(() => {
      h.store.activate(ids[1]);
    });
    expect(screen.getByRole('button', { name: 'beta 2' })).toBeInTheDocument();
  });

  it("releases a hidden page's effects and runs them again when it is shown: no timer and no subscription in the background", () => {
    vi.useFakeTimers();
    const { h, ids } = mount(['alpha', 'beta']);
    // The page that was never on screen has not run an effect: a page drawn hidden stays idle until it is shown.
    expect(log).toEqual(['on beta']);

    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(ticks).toEqual({ beta: 3 });

    act(() => {
      h.store.activate(ids[0]);
    });
    expect(log).toContain('off beta');
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(ticks).toEqual({ alpha: 3, beta: 3 });

    act(() => {
      h.store.activate(ids[1]);
    });
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(ticks).toEqual({ alpha: 3, beta: 5 });
  });

  it('unmounts a page the cap evicts: its state is lost, and it is drawn from scratch when it is shown again', async () => {
    const { h, ids, user } = mount(['p1']);
    await user.click(screen.getByRole('button', { name: 'p1 0' }));
    expect(screen.getByRole('button', { name: 'p1 1' })).toBeInTheDocument();

    // The default policy keeps five: the sixth tab shown takes the place of the one shown longest ago.
    let more: readonly string[] = [];
    act(() => {
      more = h.openAll(['p2', 'p3', 'p4', 'p5', 'p6']);
    });
    expect(slots()).toHaveLength(5);
    expect(slotOf(ids[0])).toBeUndefined();
    expect(log).toContain('off p1');
    expect(h.store.getSnapshot().mounted).toHaveLength(5);

    act(() => {
      h.store.activate(ids[0]);
    });
    expect(screen.getByRole('button', { name: 'p1 0' })).toBeInTheDocument();
    expect(slotOf(more[0])).toBeUndefined();
  });

  it('never evicts a tab with unsaved changes, and does not count it toward the cap', () => {
    const { h, ids } = mount(['p1']);
    act(() => {
      h.store.setUnsaved(ids[0], true);
      h.openAll(['p2', 'p3', 'p4', 'p5', 'p6']);
    });

    expect(slotOf(ids[0])).toBeDefined();
    expect(slots()).toHaveLength(6);
  });

  it('follows the policy the model changes: a cap of one keeps only the page on screen', () => {
    const { h, ids } = mount(['alpha', 'beta', 'gamma'], {
      keepAlive: { cap: 1, keepUnsaved: true },
    });

    expect(slots().map((slot) => slot.dataset.tabId)).toEqual([ids[2]]);
    act(() => {
      h.store.activate(ids[0]);
    });
    expect(slots().map((slot) => slot.dataset.tabId)).toEqual([ids[0]]);
  });

  it('draws a page from scratch when its tab moves to another page, and when it is reloaded, but not for a title', async () => {
    const { h, ids, user } = mount(['alpha', 'beta']);
    await user.click(screen.getByRole('button', { name: 'beta 0' }));
    expect(screen.getByRole('button', { name: 'beta 1' })).toBeInTheDocument();

    act(() => {
      h.world.retitle('cloud', (_route, original) => `${original} (renamed)`);
      h.world.changed();
    });
    expect(screen.getByRole('button', { name: 'beta 1' })).toBeInTheDocument();

    act(() => {
      h.store.reload(ids[1]);
    });
    expect(screen.getByRole('button', { name: 'beta 0' })).toBeInTheDocument();

    act(() => {
      h.store.navigate(ids[1], cloudPage('delta'));
    });
    expect(screen.getByRole('button', { name: 'delta 0' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^beta/ })).toBeNull();
  });

  it('keeps a page mounted, with its state, when its tab moves to another place that `pageKey` says is the same page, and draws it again when the key changes and when the tab is reloaded', async () => {
    const h = boot({ home: false });
    const [id] = h.openAll(['alpha']);
    act(() => {
      h.store.navigate(id ?? '', cloudPage('alpha', { item: 'one' }));
    });
    // The place of the tab holds the item, so a move to another item is another place; the key the host gives leaves the item out.
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ location }) => <Page name={location.key} />}
        pageKey={({ location }) => pageName(location.route)}
        empty={null}
      />,
    );
    await userEvent.setup().click(screen.getByRole('button', { name: 'cloud:alpha|one 0' }));
    expect(screen.getByRole('button', { name: 'cloud:alpha|one 1' })).toBeInTheDocument();

    act(() => {
      h.store.navigate(id ?? '', cloudPage('alpha', { item: 'two' }));
    });
    expect(screen.getByRole('button', { name: 'cloud:alpha|two 1' })).toBeInTheDocument();

    act(() => {
      h.store.navigate(id ?? '', cloudPage('beta'));
    });
    expect(screen.getByRole('button', { name: 'cloud:beta| 0' })).toBeInTheDocument();
    await userEvent.setup().click(screen.getByRole('button', { name: 'cloud:beta| 0' }));
    act(() => {
      h.store.reload(id);
    });
    expect(screen.getByRole('button', { name: 'cloud:beta| 0' })).toBeInTheDocument();
  });
});

describe('the scroll offset of the region', () => {
  it('restores a saved document offset on the first commit', () => {
    const h = boot({ home: false });
    const [id] = h.openAll(['alpha']);
    h.store.setPageState(id, { scroll: { top: 174, left: 8 } });
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ location }) => <Page name={pageName(location.route)} />}
        empty={null}
      />,
    );
    const region = screen.getByRole('tabpanel');
    expect(region.scrollTop).toBe(174);
    expect(region.scrollLeft).toBe(8);
  });

  it('is kept for each tab: switch away and back, and the region is where it was left; a tab not shown before starts at the top', () => {
    const { h, ids } = mount(['alpha', 'beta']);
    const region = document.querySelector<HTMLElement>('[data-shell-part="page"]')!;
    let offset = { top: 0, left: 0 };
    // jsdom lays nothing out and lets a script read back what it wrote: a region whose offset is its own, as a browser's is, makes the restore visible.
    Object.defineProperties(region, {
      scrollTop: {
        configurable: true,
        get: () => offset.top,
        set: (value: number) => (offset = { ...offset, top: value }),
      },
      scrollLeft: {
        configurable: true,
        get: () => offset.left,
        set: (value: number) => (offset = { ...offset, left: value }),
      },
    });

    // beta is on screen: the user scrolls it.
    offset = { top: 240, left: 12 };
    fireEvent.scroll(region);

    act(() => {
      h.store.activate(ids[0]);
    });
    expect(offset).toEqual({ top: 0, left: 0 });
    offset = { top: 80, left: 0 };
    fireEvent.scroll(region);

    act(() => {
      h.store.activate(ids[1]);
    });
    expect(offset).toEqual({ top: 240, left: 12 });
    act(() => {
      h.store.activate(ids[0]);
    });
    expect(offset).toEqual({ top: 80, left: 0 });
  });
});

describe("a page whose one scroller shows several views (a view frame's tabs)", () => {
  // The scroller is one element for every view, so what the host remembers of it must be told apart by view: the reset a page makes when its view changes is not to be undone by the restore of the
  // view it left.
  function Views() {
    const [view, setView] = useState('a');
    const body = useRef<HTMLDivElement>(null);
    useLayoutEffect(() => {
      if (body.current) {
        body.current.scrollTop = 0;
      }
    }, [view]);
    return (
      <>
        <button
          type="button"
          onClick={() => {
            setView('b');
          }}
        >
          Other view
        </button>
        <div ref={body} role="region" aria-label="Sections" data-ov-view={view}>
          <p key={view}>{`view ${view}`}</p>
        </div>
      </>
    );
  }

  it('opens another view at the start inside the restore window', async () => {
    const h = boot({ home: false });
    const [one, two] = h.openAll(['alpha', 'beta']);
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ location }) =>
          pageName(location.route) === 'alpha' ? <Views /> : <p>Other</p>
        }
        empty={null}
      />,
    );
    await act(async () => {
      h.store.activate(one ?? '');
    });
    const region = screen.getByRole('region', { name: 'Sections' });
    region.scrollTop = 120;
    fireEvent.scroll(region);
    await act(async () => {
      h.store.activate(two ?? '');
    });
    await act(async () => {
      h.store.activate(one ?? '');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Other view' }));
    await act(async () => {
      await Promise.resolve();
    });
    expect(region.scrollTop).toBe(0);
  });
});

describe('a page whose scroller cannot hold the offset when the page comes back', () => {
  // The page is shown again before its content has its height (a revealed page renders at idle priority): the offset is clamped to the start, and is put back when the content is there.
  type Observed = { readonly callback: () => void; readonly targets: Element[] };
  const observers: Observed[] = [];

  function Sections() {
    return (
      <div role="region" aria-label="Sections" data-testid="body">
        <div data-testid="content">content</div>
      </div>
    );
  }

  afterEach(() => {
    observers.length = 0;
    vi.unstubAllGlobals();
  });

  it("puts the offset back once the content has grown, without a change of the page's elements", async () => {
    vi.stubGlobal(
      'ResizeObserver',
      class {
        readonly record: Observed;
        constructor(callback: () => void) {
          this.record = { callback, targets: [] };
          observers.push(this.record);
        }

        observe(target: Element) {
          this.record.targets.push(target);
        }

        unobserve() {
          /* unused */
        }
        disconnect() {
          this.record.targets.length = 0;
        }
      },
    );
    const h = boot({ home: false });
    const [one, two] = h.openAll(['alpha', 'beta']);
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ location }) =>
          pageName(location.route) === 'alpha' ? <Sections /> : <p>Other</p>
        }
        empty={null}
      />,
    );
    await act(async () => {
      h.store.activate(one ?? '');
    });
    const body = screen.getByTestId('body');
    let content = 1000;
    let top = 0;
    Object.defineProperties(body, {
      clientHeight: { configurable: true, get: () => 100 },
      scrollHeight: { configurable: true, get: () => content },
      scrollTop: {
        configurable: true,
        get: () => top,
        set: (value: number) => {
          top = Math.max(0, Math.min(value, content - 100));
        },
      },
    });
    body.scrollTop = 120;
    fireEvent.scroll(body);
    await act(async () => {
      h.store.activate(two ?? '');
    });
    top = 0;
    content = 100;
    await act(async () => {
      h.store.activate(one ?? '');
    });
    expect(top).toBe(0);

    content = 1000;
    await act(async () => {
      for (const observer of observers) {
        observer.callback();
      }
    });
    expect(top).toBe(120);
  });
});

describe('a page that draws its scroller anew when it comes back', () => {
  // A collection that reads its data again when its effects resume shows its loading state, and its table is a new element: the offset went with the old one (found on a real cluster).
  function Redrawn() {
    const [epoch, setEpoch] = useState(0);
    useEffect(() => {
      // Runs when the page mounts and each time React shows it again.
      setEpoch((value) => value + 1);
    }, []);
    return <div key={epoch} role="region" aria-label="List" />;
  }

  it('has the offset it was left at put back in the new scroller', async () => {
    const h = boot({ home: false });
    const [one, two] = h.openAll(['alpha', 'beta']);
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ location }) =>
          pageName(location.route) === 'alpha' ? <Redrawn /> : <p>Other</p>
        }
        empty={null}
      />,
    );
    await act(async () => {
      h.store.activate(one ?? '');
    });
    const list = screen.getByRole('region', { name: 'List' });
    list.scrollTop = 120;
    fireEvent.scroll(list);
    await act(async () => {
      h.store.activate(two ?? '');
    });
    await act(async () => {
      h.store.activate(one ?? '');
    });

    await vi.waitFor(() => {
      const again = screen.getByRole('region', { name: 'List' });
      expect(again).not.toBe(list);
      expect(again.scrollTop).toBe(120);
    });
  });
});

describe('two pages of a tab whose scrollers look alike', () => {
  it('opens the next page at its start inside the restore window, and leaves the page the tab left out of what it keeps', async () => {
    const h = boot({ home: false });
    const [one = '', two = ''] = h.openAll(['alpha', 'other']);
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ location }) => (
          <div role="region" aria-label="List" data-page={pageName(location.route)} />
        )}
        empty={null}
      />,
    );
    const list = (name: string, layer: string) =>
      document.querySelector<HTMLElement>(`[data-page-layer="${layer}"] [data-page="${name}"]`);
    const scroll = (element: HTMLElement, top: number) => {
      element.scrollTop = top;
      fireEvent.scroll(element);
    };

    const activate = async (id: string) => {
      await act(async () => {
        h.store.activate(id);
      });
    };

    await activate(one);
    scroll(list('alpha', 'shown')!, 120);
    // The tab comes back, so what it was at is looked for while the next page is drawn.
    await activate(two);
    await activate(one);
    await act(async () => {
      h.store.navigate(one, cloudPage('beta'));
    });
    scroll(list('alpha', 'held')!, 130);
    await vi.waitFor(() => {
      expect(list('beta', 'shown')).not.toBeNull();
    });
    await act(async () => {
      list('beta', 'shown')!.append(document.createElement('p'));
    });
    expect(list('beta', 'shown')!.scrollTop).toBe(0);

    await activate(two);
    await activate(one);
    expect(list('beta', 'shown')!.scrollTop).toBe(0);
  });

  it('puts back the offset of the page that Back returns to, and opens the same page anew at its start', async () => {
    const h = boot({ home: false });
    const [one = ''] = h.openAll(['alpha']);
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ location }) => (
          <div role="region" aria-label="List" data-page={pageName(location.route)} />
        )}
        empty={null}
      />,
    );
    const shown = async (name: string) =>
      vi.waitFor(() => {
        const list = document.querySelector<HTMLElement>(
          `[data-page-layer="shown"] [data-page="${name}"]`,
        );
        expect(list).not.toBeNull();
        return list!;
      });

    const list = await shown('alpha');
    list.scrollTop = 120;
    fireEvent.scroll(list);
    act(() => {
      h.store.navigate(one, cloudPage('beta'));
    });
    await shown('beta');
    act(() => {
      h.store.back();
    });
    expect((await shown('alpha')).scrollTop).toBe(120);

    act(() => {
      h.store.navigate(one, cloudPage('beta'));
    });
    await shown('beta');
    act(() => {
      h.store.navigate(one, cloudPage('alpha'));
    });
    expect((await shown('alpha')).scrollTop).toBe(0);
  });
});

describe('holding the page a tab leaves while the page it moves to loads', () => {
  const marks: string[] = [];

  // A page that says when it settled: at once (`0`), after that many milliseconds, or never.
  function Loading({
    name,
    settleAfter,
  }: {
    readonly name: string;
    readonly settleAfter: number | undefined;
  }) {
    const [done, setDone] = useState(settleAfter === 0);
    useEffect(() => {
      marks.push(`on ${name}`);
      return () => {
        marks.push(`off ${name}`);
      };
    }, [name]);
    useEffect(() => {
      if (settleAfter === undefined || settleAfter === 0) {
        return undefined;
      }

      const timer = setTimeout(() => {
        setDone(true);
      }, settleAfter);
      return () => {
        clearTimeout(timer);
      };
    }, [settleAfter]);
    useReportSettled(done);
    return (
      <p data-probe={name}>
        {`page ${name}`}
        <input data-page-entry="" aria-label={name} />
      </p>
    );
  }

  // What a page is told of where it was drawn (`usePageLocation`), and the page host's answer to whether the tab is at it (`useDrawnPage`), as each page's last commit had them, by the page's name.
  const drawnBy = new Map<string, DrawnPage | null>();
  function Place({ store, id }: { readonly store: TabsStore; readonly id: string }) {
    const drawn = useDrawnPage();
    const location = usePageLocation(store, id);
    const name = location === undefined ? '' : pageName(location.route);
    useLayoutEffect(() => {
      drawnBy.set(name, drawn);
    });
    return <i data-place={name} />;
  }

  type Layout = 'document' | 'pane' | 'frame' | 'split';
  type HoldOptions = {
    readonly pageKey?: Parameters<typeof Shell>[0]['pageKey'];
    readonly layout?: Layout;
    readonly layouts?: Readonly<Record<string, Layout>>;
  };

  // The window as the product's host draws it: what it registers follows the tab on screen, in the render that moves the tab (`layouts`: the layout of each page, by its name).
  function Window({
    store,
    settleAfter,
    options,
  }: {
    readonly store: TabsStore;
    readonly settleAfter: Readonly<Record<string, number | undefined>>;
    readonly options: HoldOptions;
  }) {
    const location = useSyncExternalStore(store.subscribe, () => {
      const state = store.getSnapshot();
      return state.active === null ? undefined : state.tabs[state.active]?.location;
    });
    const layout =
      options.layouts === undefined || location === undefined
        ? options.layout
        : options.layouts[pageName(location.route)];
    return (
      <Shell
        registration={{ plugin: { name: 'Cloud' }, ...(layout ? { layout } : {}) }}
        tabs={store}
        renderPage={({ id, location: at }) => (
          <>
            <Loading name={pageName(at.route)} settleAfter={settleAfter[pageName(at.route)]} />
            <Place store={store} id={id} />
          </>
        )}
        {...(options.pageKey ? { pageKey: options.pageKey } : {})}
        empty={null}
      />
    );
  }

  function hold(
    settleAfter: Readonly<Record<string, number | undefined>> = {},
    options: HoldOptions = {},
  ) {
    vi.useFakeTimers();
    marks.length = 0;
    drawnBy.clear();
    const h = boot({ home: false });
    const ids = h.openAll(['alpha', 'other']);
    const [id, other] = ids;
    moving = id ?? '';
    h.store.goto(1);
    const view = render(<Window store={h.store} settleAfter={settleAfter} options={options} />);
    // The window drawn again with what the host gives it then: a host gives a new `pageKey` on each render.
    const redraw = (next: HoldOptions) => {
      view.rerender(<Window store={h.store} settleAfter={settleAfter} options={next} />);
    };

    return { h, id: id ?? '', other: other ?? '', redraw };
  }

  // What the tab that moves draws: its own slot, since the other tab's page is in the document too.
  let moving = '';
  const slotOfMoving = () =>
    document.querySelector<HTMLElement>(`[data-page-slot][data-tab-id="${moving}"]`);
  const layer = (role: string) =>
    slotOfMoving()?.querySelector<HTMLElement>(`[data-page-layer="${role}"]`) ?? null;
  const probe = (name: string) =>
    slotOfMoving()?.querySelector<HTMLElement>(`[data-probe="${name}"]`) ?? null;
  const go = (h: ReturnType<typeof boot>, id: string, page: string) => {
    act(() => {
      h.store.navigate(id, cloudPage(page));
    });
  };

  const wait = (ms: number) => {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  };

  it('keeps the old page on screen and draws the new one beside it, hidden and inert, in the same commit that moves the tab', () => {
    const { h, id } = hold({ beta: undefined });
    go(h, id, 'beta');

    expect(layer('held')).toContainElement(probe('alpha'));
    // The page that is left stays to be seen, and takes no press and no key: they would act on a page the person has left.
    expect(layer('held')).toHaveAttribute('inert');
    expect(layer('held')).not.toHaveAttribute('aria-hidden');
    const staged = layer('staged');
    expect(staged).toContainElement(probe('beta'));
    expect(staged).toHaveAttribute('inert');
    expect(staged).toHaveAttribute('aria-hidden', 'true');
    // The page it holds runs: it has its effects, so it starts loading while it waits.
    expect(marks).toEqual(['on alpha', 'on beta']);
  });

  it('preserves a navigation choice made while the next page is staged', () => {
    const { h, id } = hold({ beta: undefined });
    go(h, id, 'beta');
    const back = screen.getByRole('button', { name: 'Back' });
    back.focus();
    wait(PAGE_HOLD_MS);
    expect(layer('staged')).toBeNull();
    expect(back).toHaveFocus();
  });

  it('shows the new page when the hold ends, and not before, without drawing it again: the element and the state it had while hidden are the ones that are shown', () => {
    const { h, id } = hold({ beta: undefined });
    go(h, id, 'beta');
    const element = probe('beta');

    wait(PAGE_HOLD_MS - 1);
    expect(layer('held')).not.toBeNull();
    expect(screen.getByLabelText('beta')).not.toHaveFocus();
    wait(1);

    expect(screen.getByLabelText('beta')).toHaveFocus();
    expect(layer('held')).toBeNull();
    expect(layer('staged')).toBeNull();
    expect(probe('alpha')).toBeNull();
    expect(probe('beta')).toBe(element);
    expect(layer('shown')).toContainElement(element);
    expect(layer('shown')).not.toHaveAttribute('inert');
    expect(layer('shown')).not.toHaveAttribute('aria-hidden');
    expect(marks).toEqual(['on alpha', 'on beta', 'off alpha']);
  });

  it('shows the new page at once when it reports that it settled, before any timer', () => {
    const { h, id } = hold({ beta: 0 });
    go(h, id, 'beta');

    expect(layer('staged')).toBeNull();
    expect(probe('alpha')).toBeNull();
    expect(layer('shown')).toContainElement(probe('beta'));
    expect(marks).toEqual(['on alpha', 'on beta', 'off alpha']);
  });

  it('shows the new page when it settles inside the hold, and the timer that was running does nothing more', () => {
    const { h, id } = hold({ beta: 100 });
    go(h, id, 'beta');
    const element = probe('beta');

    wait(99);
    expect(layer('held')).not.toBeNull();
    wait(1);
    expect(layer('held')).toBeNull();
    expect(probe('beta')).toBe(element);
    wait(PAGE_HOLD_MS);
    expect(probe('beta')).toBe(element);
    expect(marks).toEqual(['on alpha', 'on beta', 'off alpha']);
  });

  it('does not take the settling of the page that is being held for the settling of the page that waits', () => {
    const { h, id } = hold({ alpha: 100, beta: undefined });
    go(h, id, 'beta');

    wait(150);
    expect(layer('held')).toContainElement(probe('alpha'));
    expect(layer('staged')).toContainElement(probe('beta'));
  });

  it("marks the hold on the profiling build's timeline: its start, and its end with how long it held and whether its deadline ended it", () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);
    const timeline = vi.fn<(stage: string, detail?: Record<string, number>) => void>();
    const probed = window as Window & { __omniviewWKPerf?: { mark: typeof timeline } };
    probed.__omniviewWKPerf = { mark: timeline };
    onTestFinished(() => {
      vi.unstubAllGlobals();
      vi.restoreAllMocks();
      delete probed.__omniviewWKPerf;
    });
    const { h, id } = hold({ beta: 100, gamma: undefined });
    // The profiler's clock is the page's: it moves with the fake one.
    vi.spyOn(performance, 'now').mockImplementation(() => Date.now());

    go(h, id, 'beta');
    wait(100);
    go(h, id, 'gamma');
    wait(PAGE_HOLD_MS);

    expect(timeline.mock.calls.filter(([stage]) => stage.startsWith('page.hold.'))).toEqual([
      ['page.hold.start', undefined],
      ['page.hold.end', { deadline: 0, ms: 100 }],
      ['page.hold.start', undefined],
      ['page.hold.end', { deadline: 1, ms: PAGE_HOLD_MS }],
    ]);
  });

  it('replaces the page that waits when the tab moves again: the one in between is never shown, and the hold has a deadline of its own for each, which is when the skeleton of the page that waits is due', () => {
    const { h, id } = hold({ beta: undefined, gamma: undefined });
    go(h, id, 'beta');
    wait(200);
    go(h, id, 'gamma');

    expect(probe('beta')).toBeNull();
    expect(layer('held')).toContainElement(probe('alpha'));
    expect(layer('staged')).toContainElement(probe('gamma'));
    expect(marks).toEqual(['on alpha', 'on beta', 'off beta', 'on gamma']);

    wait(PAGE_HOLD_MS - 1);
    expect(layer('held')).toContainElement(probe('alpha'));
    wait(1);
    expect(probe('alpha')).toBeNull();
    expect(layer('shown')).toContainElement(probe('gamma'));
    expect(marks).toEqual(['on alpha', 'on beta', 'off beta', 'on gamma', 'off alpha']);
  });

  it('stops holding when the tab comes back to the page that is held: that page stays, as it was, and the one that waited goes', () => {
    const { h, id } = hold({ beta: undefined });
    go(h, id, 'beta');
    const element = probe('alpha');
    act(() => {
      h.store.back(id);
    });

    expect(layer('staged')).toBeNull();
    expect(layer('held')).toBeNull();
    expect(probe('beta')).toBeNull();
    expect(probe('alpha')).toBe(element);
  });

  it('swaps at once when the tab is no longer on screen: a hidden page holds nothing', () => {
    const { h, id, other } = hold({ beta: undefined });
    go(h, id, 'beta');
    act(() => {
      h.store.activate(other);
    });

    const slot = document.querySelector(`[data-page-slot][data-tab-id="${id}"]`);
    expect(slot?.querySelector('[data-probe="alpha"]')).toBeNull();
    expect(slot?.querySelector('[data-probe="beta"]')).not.toBeNull();
    expect(slot?.querySelector('[data-page-layer="staged"]')).toBeNull();
    expect(slot?.querySelector('[data-page-layer="held"]')).toBeNull();
  });

  it('swaps at once for a tab that is not on screen when it moves', () => {
    const { h, other } = hold({ beta: undefined });
    go(h, other, 'beta');

    const slot = document.querySelector(`[data-page-slot][data-tab-id="${other}"]`);
    expect(slot?.querySelector('[data-probe="other"]')).toBeNull();
    expect(slot?.querySelector('[data-probe="beta"]')).not.toBeNull();
  });

  it('does not hold a page that follows its route: the same page key is the same page, given the new location', () => {
    const { h, id } = hold({}, { pageKey: ({ location }) => pageName(location.route).slice(0, 1) });
    go(h, id, 'albatross');

    expect(layer('staged')).toBeNull();
    expect(layer('held')).toBeNull();
    expect(probe('alpha')).toBeNull();
    expect(probe('albatross')).not.toBeNull();
  });

  it('does not hold when the tab is reloaded: the page is drawn again from scratch, in its place and alone', () => {
    const { h, id } = hold({ alpha: undefined });
    act(() => {
      h.store.reload(id);
    });

    expect(layer('held')).toBeNull();
    expect(layer('staged')).toBeNull();
    expect(slotOfMoving()?.querySelectorAll('[data-probe="alpha"]')).toHaveLength(1);
    expect(marks).toEqual(['on alpha', 'off alpha', 'on alpha']);
  });

  it("does not hold when the page key changes and the route does not (the page's plugin came ready): the page is drawn again in its place, never beside itself", () => {
    let ready = false;
    const pageKey = ({ location }: { readonly location: { readonly key: string } }) =>
      `${location.key}${ready ? '|ready' : ''}`;
    const { redraw } = hold({ alpha: undefined }, { pageKey });
    ready = true;
    redraw({ pageKey: (tab) => pageKey(tab) });

    expect(layer('held')).toBeNull();
    expect(layer('staged')).toBeNull();
    expect(slotOfMoving()?.querySelectorAll('[data-probe="alpha"]')).toHaveLength(1);
    expect(marks).toEqual(['on alpha', 'off alpha', 'on alpha']);
  });

  it('keeps holding when the page that waits is drawn again for its own route (a reload while it loads), until its own deadline', () => {
    const { h, id } = hold({ beta: undefined });
    go(h, id, 'beta');
    wait(100);
    act(() => {
      h.store.reload(id);
    });

    expect(layer('held')).toContainElement(probe('alpha'));
    expect(layer('staged')).toContainElement(probe('beta'));
    wait(PAGE_HOLD_MS - 1);
    expect(layer('held')).toContainElement(probe('alpha'));
    wait(1);
    expect(layer('held')).toBeNull();
    expect(layer('shown')).toContainElement(probe('beta'));
  });

  it('leaves the offset of the region where it was while it holds, and puts the new page at the top when it shows it', () => {
    const { h, id } = hold({ beta: undefined });
    const region = document.querySelector<HTMLElement>('[data-shell-part="page"]')!;
    let top = 0;
    Object.defineProperty(region, 'scrollTop', {
      configurable: true,
      get: () => top,
      set: (value: number) => (top = value),
    });
    top = 240;
    fireEvent.scroll(region);

    go(h, id, 'beta');
    expect(top).toBe(240);
    wait(PAGE_HOLD_MS);
    expect(top).toBe(0);
  });

  it('leaves the offset of the region where it was while it holds, though the page it moves to has another layout', () => {
    const { h, id } = hold(
      { beta: undefined },
      { layouts: { alpha: 'document', beta: 'pane', other: 'document' } },
    );
    const region = document.querySelector<HTMLElement>('[data-shell-part="page"]')!;
    let top = 0;
    Object.defineProperty(region, 'scrollTop', {
      configurable: true,
      get: () => top,
      set: (value: number) => (top = value),
    });
    top = 240;
    fireEvent.scroll(region);

    go(h, id, 'beta');
    expect(top).toBe(240);
    wait(PAGE_HOLD_MS);
    expect(top).toBe(0);
  });

  it("keeps the layout of the page it holds on its slot and on the region, and lays out the page that waits in that page's own", () => {
    const { h, id } = hold(
      { beta: undefined },
      { layouts: { alpha: 'document', beta: 'pane', other: 'document' } },
    );
    const region = document.querySelector<HTMLElement>('[data-shell-part="page"]');
    go(h, id, 'beta');

    expect(slotOfMoving()).toHaveAttribute('data-layout', 'document');
    expect(region).toHaveAttribute('data-layout', 'document');
    expect(region).toHaveProperty('tabIndex', 0);
    expect(layer('staged')).toHaveAttribute('data-layout', 'pane');
    wait(PAGE_HOLD_MS);
    expect(slotOfMoving()).toHaveAttribute('data-layout', 'pane');
    expect(region).toHaveAttribute('data-layout', 'pane');
    expect(region).not.toHaveAttribute('tabindex');
  });

  it('keeps the island clear while it holds a page that draws its own islands, and only while it does', () => {
    const { h, id } = hold(
      { beta: undefined, gamma: undefined },
      { layouts: { alpha: 'pane', beta: 'pane', gamma: 'split', other: 'pane' } },
    );
    const island = screen.getByRole('main');
    go(h, id, 'gamma');
    expect(island).not.toHaveAttribute('data-split');
    wait(PAGE_HOLD_MS);
    expect(island).toHaveAttribute('data-split');

    go(h, id, 'beta');
    expect(layer('held')).toContainElement(probe('gamma'));
    expect(island).toHaveAttribute('data-split');
    wait(PAGE_HOLD_MS);
    expect(island).not.toHaveAttribute('data-split');
  });

  it('keeps no layer of its own for the page that is not held: one page, one element, as the page host always drew it', () => {
    hold({});

    expect(layer('shown')).toContainElement(probe('alpha'));
    expect(slotOfMoving()?.querySelectorAll('[data-page-layer]')).toHaveLength(1);
  });

  it('gives each page the location it was drawn for: the page the tab left reads its own while it is held, and the page that waits reads the new one', () => {
    const { h, id } = hold({ beta: undefined });
    go(h, id, 'beta');

    expect(layer('held')?.querySelector('[data-place]')).toHaveAttribute('data-place', 'alpha');
    expect(layer('staged')?.querySelector('[data-place]')).toHaveAttribute('data-place', 'beta');
  });

  it('tells a page whether the tab is at it at the moment it asks: not once the tab moved to another page, and still after the tab moved within a page that follows its route, before anything is drawn again', () => {
    const { h, id } = hold(
      { beta: undefined },
      { pageKey: ({ location }) => pageName(location.route).slice(0, 1) },
    );
    const alpha = drawnBy.get('alpha');
    act(() => {
      h.store.navigate(id, cloudPage('albatross'));
      expect(alpha?.current()).toBe(true);
      h.store.navigate(id, cloudPage('beta'));
      expect(alpha?.current()).toBe(false);
    });

    expect(layer('held')).toContainElement(probe('alpha'));
    expect(drawnBy.get('beta')?.current()).toBe(true);
    expect(drawnBy.get('alpha')?.current()).toBe(false);
  });

  it("hides the page that waits so that nothing inside it can show itself: it is transparent, which no part inside can undo (the kit's pending reveal turns `visibility` back on)", () => {
    expect(declared(".layer[data-page-layer='staged']")).toMatchObject({
      visibility: 'hidden',
      opacity: '0',
      'pointer-events': 'none',
    });
  });

  it('lays out the page that waits in its own layout, and nothing of the layout of the page that is held reaches it', () => {
    expect(declared(".layer[data-page-layer='staged'][data-layout='pane']")).toMatchObject({
      display: 'flex',
      'flex-direction': 'column',
      'padding-block-end': '0',
    });
    expect(declared(".layer[data-page-layer='staged'][data-layout='frame']")).toMatchObject({
      display: 'flex',
      'flex-direction': 'column',
      'padding-inline': '0',
    });
    const staged: string[] = [];
    postcss.parse(css).walkRules((rule) => {
      staged.push(
        ...rule.selectors.filter((selector) => selector.includes("[data-page-layer='staged']")),
      );
    });
    expect(staged.filter((selector) => selector.includes('.content['))).toEqual([]);
  });
});
