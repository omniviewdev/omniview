import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { StrictMode, type ReactNode } from 'react';
import { flushSync } from 'react-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ShellInspector, ShellRegistration } from './registration';
import { Shell } from './Shell';
import { useActiveId, useTabIds } from './tabs/hooks';
import { staticTabs } from './testing';

// The right region (LH4b): the shell draws what a registration says is beside the page, and is plugin-agnostic, so the tests are too: an invented plugin and an invented page with one control that opens the region.
const frame: ShellRegistration = {
  plugin: { name: 'Acme' },
  sidebar: {
    label: 'Acme items',
    title: 'Items',
    nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box' }],
    current: 'widgets',
  },
};
const widgets = { title: 'Widgets', icon: 'box', path: ['Acme', 'Widgets'] } as const;

type Scene = {
  readonly inspector?: ShellInspector | undefined;
  /** Whether the page still has the control that opened the region. */
  readonly opener?: boolean;
  /** Whether the page has a second control that removes itself when it is pressed: the way a person loses the focus to the body while the region stays open. */
  readonly extra?: boolean;
};

const detailsOf = (
  content: ReactNode = <button type="button">Details control</button>,
  onClose = vi.fn(),
): ShellInspector => ({ label: 'Acme details', content, onClose });

/** The shell over the real tab model; `show` hands it another scene, keeping the tabs and everything drawn under them. */
function renderShell(first: Scene = {}, options: { readonly strict?: boolean } = {}) {
  const tabs = staticTabs([widgets]);
  const shellOf = ({ inspector, opener = true, extra = false }: Scene) => {
    const page = (
      <>
        {opener ? <button type="button">Inspect</button> : null}
        {extra ? <button type="button">Remove me</button> : null}
      </>
    );
    const shell = (
      <Shell
        registration={{ ...frame, inspector }}
        tabs={tabs}
        renderPage={() => page}
        empty={null}
      />
    );
    return options.strict === true ? <StrictMode>{shell}</StrictMode> : shell;
  };

  const view = render(shellOf(first));
  return {
    ...view,
    show: async (next: Scene) => {
      // The region gives the focus back in a microtask, after the commit that removes it.
      await act(async () => {
        view.rerender(shellOf(next));
      });
    },
    /** A commit that is not put off, in the turn that calls it: the microtasks of what the caller did just before have not run yet. */
    showNow: (next: Scene) => {
      flushSync(() => {
        view.rerender(shellOf(next));
      });
    },
  };
}

const region = () => screen.getByRole('complementary', { name: 'Acme details' });
const inspect = () => screen.getByRole('button', { name: 'Inspect' });

/** The native window's least width: jsdom's own 1,024 draws no region. */
const NATIVE_WIDTH = 1280;
function resizeTo(width: number) {
  act(() => {
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      writable: true,
      value: width,
    });
    window.dispatchEvent(new Event('resize'));
  });
}

beforeEach(() => {
  resizeTo(NATIVE_WIDTH);
});

afterEach(() => {
  cleanup();
  resizeTo(NATIVE_WIDTH);
});

describe('the right region', () => {
  it('is a complementary landmark named by the registration, after the page, and the frame holds a track for it only while it is drawn', async () => {
    const view = renderShell({ inspector: detailsOf() });

    expect(screen.getByRole('button', { name: 'Details control' }).closest('aside')).toBe(region());
    expect(
      screen.getByRole('main').compareDocumentPosition(region()) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(region().closest('[data-shell-part="frame"]')).toHaveAttribute('data-inspector');

    await view.show({});
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(document.querySelector('[data-shell-part="frame"]')).not.toHaveAttribute(
      'data-inspector',
    );
  });

  it('takes the focus on its own element when it opens, and not when its content is replaced', async () => {
    const view = renderShell();
    expect(inspect()).not.toHaveFocus();

    await view.show({ inspector: detailsOf() });
    expect(region()).toHaveFocus();
    expect(region()).toHaveAttribute('tabindex', '-1');

    // Replaced in place: the region keeps the focus it has, and takes none from the page the person has gone back to.
    await view.show({ inspector: detailsOf(<p>Another record</p>) });
    expect(region()).toHaveFocus();
    act(() => {
      inspect().focus();
    });
    await view.show({ inspector: detailsOf(<p>A third record</p>) });
    expect(inspect()).toHaveFocus();
  });

  it('asks the owner to close when Escape is pressed inside it, once, and neither closes itself nor sends the focus to the page', async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    renderShell({ inspector: detailsOf(undefined, onClose) });
    act(() => {
      inspect().focus();
    });
    await user.keyboard('{Escape}');
    expect(onClose).not.toHaveBeenCalled();

    act(() => {
      screen.getByRole('button', { name: 'Details control' }).focus();
    });
    // The key is taken: it goes no further (the window's other listeners see it prevented).
    expect(
      fireEvent.keyDown(screen.getByRole('button', { name: 'Details control' }), { key: 'Escape' }),
    ).toBe(false);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(region()).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Details control' })).toHaveFocus();
  });

  it('leaves an Escape that a menu, a field, a dialog or a popover inside it took', () => {
    const onClose = vi.fn();
    renderShell({
      inspector: detailsOf(
        <>
          <button
            type="button"
            onKeyDown={(event) => {
              if (event.key === 'Escape') {
                event.preventDefault();
              }
            }}
          >
            Takes Escape
          </button>
          <dialog open>
            <button type="button">In a dialog</button>
          </dialog>
          <div popover="manual">
            <button type="button">In a popover</button>
          </div>
        </>,
        onClose,
      ),
    });
    // The key is dispatched at each control: an engine would deliver it there, but jsdom gives a control inside a popover that is not shown no focus.
    for (const name of ['Takes Escape', 'In a dialog', 'In a popover']) {
      fireEvent.keyDown(screen.getByRole('button', { name, hidden: true }), { key: 'Escape' });
    }

    expect(onClose).not.toHaveBeenCalled();
  });

  it('is a region of its own for F6, after the page, and the window goes on from it', async () => {
    const user = userEvent.setup();
    renderShell({ inspector: detailsOf() });
    act(() => {
      screen.getByRole('main').focus();
    });

    await user.keyboard('{F6}');
    expect(region()).toHaveFocus();
    await user.keyboard('{F6}');
    expect(screen.getByRole('tab', { name: 'Widgets' })).toHaveFocus();
  });

  it.each([false, true])(
    'gives the focus back to the element that had it when it opened, when it goes away with the focus inside it (strict mode: %s)',
    async (strict) => {
      const user = userEvent.setup();
      const onClose = vi.fn();
      const view = renderShell({}, { strict });
      act(() => {
        inspect().focus();
      });
      await view.show({ inspector: detailsOf(undefined, onClose) });
      expect(region()).toHaveFocus();

      await user.keyboard('{Escape}');
      expect(onClose).toHaveBeenCalled();
      await view.show({});
      expect(inspect()).toHaveFocus();
    },
  );

  it('gives the focus to the page when the element that had it is gone, and leaves a focus that the person moved elsewhere', async () => {
    const view = renderShell({});
    act(() => {
      inspect().focus();
    });
    await view.show({ inspector: detailsOf() });
    await view.show({ opener: false });
    expect(screen.getByRole('main')).toHaveFocus();

    await view.show({ inspector: detailsOf() });
    act(() => {
      screen.getByRole('tab', { name: 'Widgets' }).focus();
    });
    await view.show({});
    expect(screen.getByRole('tab', { name: 'Widgets' })).toHaveFocus();
  });

  it('gives the focus back when it goes away with the focus on a control inside it, as with the focus on the region itself', async () => {
    const view = renderShell({});
    act(() => {
      inspect().focus();
    });
    await view.show({ inspector: detailsOf() });
    act(() => {
      screen.getByRole('button', { name: 'Details control' }).focus();
    });
    await view.show({});

    expect(inspect()).toHaveFocus();
  });

  it('leaves a focus that was lost before it went away: its removal displaced nothing, so the opener is not given a focus the region never held', async () => {
    const inspector = detailsOf();
    const view = renderShell({ extra: true });
    act(() => {
      inspect().focus();
    });
    await view.show({ inspector, extra: true });
    expect(region()).toHaveFocus();

    // A control of the page is pressed and removes itself: the focus is lost, on the body, with the region still open.
    act(() => {
      screen.getByRole('button', { name: 'Remove me' }).focus();
    });
    await view.show({ inspector });
    expect(document.body).toHaveFocus();

    // The window narrows and the region goes: the opener, which is still on the page, is not given the focus.
    resizeTo(1000);
    await act(async () => undefined);
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(document.body).toHaveFocus();
  });

  // A record replaced in place may have no control where the old one had the focus (its primary command): the browser would drop the focus to the document while the region stays.
  it('keeps the keyboard in the region when a replacement removes the control that had the focus inside it: the focus goes to the region, not to the body', async () => {
    const view = renderShell({ inspector: detailsOf() });
    act(() => {
      screen.getByRole('button', { name: 'Details control' }).focus();
    });
    await view.show({ inspector: detailsOf(<p>A record with no control</p>) });

    expect(screen.queryByRole('button', { name: 'Details control' })).toBeNull();
    expect(region()).toHaveFocus();
  });

  it('leaves a focus that is outside the region when the replacement removes the control that had it, also when the focus moved in the same turn as the replacement', async () => {
    const view = renderShell({ inspector: detailsOf() });
    act(() => {
      screen.getByRole('button', { name: 'Details control' }).focus();
    });
    await act(async () => {
      inspect().focus();
      view.showNow({ inspector: detailsOf(<p>A record with no control</p>) });
    });

    expect(inspect()).toHaveFocus();
  });

  it('leaves a focus that the person had already left, on the document: the control that had it is removed later and the region takes nothing', async () => {
    const view = renderShell({ inspector: detailsOf() });
    act(() => {
      screen.getByRole('button', { name: 'Details control' }).focus();
    });
    act(() => {
      screen.getByRole('button', { name: 'Details control' }).blur();
    });
    expect(document.body).toHaveFocus();
    await view.show({ inspector: detailsOf(<p>A record with no control</p>) });

    expect(document.body).toHaveFocus();
  });

  it('follows the focus inside the region: moved from one control to another, it is the one that has it whose removal the region answers', async () => {
    const view = renderShell({
      inspector: detailsOf(
        <>
          <button type="button">First</button>
          <button type="button">Second</button>
        </>,
      ),
    });
    act(() => {
      screen.getByRole('button', { name: 'First' }).focus();
    });
    act(() => {
      screen.getByRole('button', { name: 'Second' }).focus();
    });
    await view.show({ inspector: detailsOf(<button type="button">First</button>) });

    expect(screen.queryByRole('button', { name: 'Second' })).toBeNull();
    expect(region()).toHaveFocus();
  });

  it('keeps following the control that has the focus across a replacement that does not remove it, and answers the one that does', async () => {
    const record = (more: boolean) => (
      <>
        <button type="button">First</button>
        {more ? <p>More</p> : null}
      </>
    );
    const view = renderShell({ inspector: detailsOf(record(false)) });
    act(() => {
      screen.getByRole('button', { name: 'First' }).focus();
    });
    await view.show({ inspector: detailsOf(record(true)) });
    expect(screen.getByRole('button', { name: 'First' })).toHaveFocus();

    await view.show({ inspector: detailsOf(<p>three</p>) });
    expect(region()).toHaveFocus();
  });
});

describe('the right region in a narrow window', () => {
  it('is not drawn in a window narrower than 1,029 px, and the owner is asked to close it once, when it is registered and when the window narrows', async () => {
    const onClose = vi.fn();
    const inspector = detailsOf(undefined, onClose);
    resizeTo(1028);
    const view = renderShell({ inspector });
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(onClose).toHaveBeenCalledTimes(1);
    // The same registration again, the window still narrow: the owner is not asked again.
    await view.show({ inspector });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(document.querySelector('[data-shell-part="frame"]')).not.toHaveAttribute(
      'data-inspector',
    );

    resizeTo(1280);
    expect(region()).toBeInTheDocument();
    act(() => {
      inspect().focus();
    });
    resizeTo(1000);
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(onClose).toHaveBeenCalledTimes(2);
    await view.show({});
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('is drawn in a window of exactly 1,029 px, where the page keeps 360 px beside the rail, the sidebar and the region', () => {
    const onClose = vi.fn();
    resizeTo(1029);
    renderShell({ inspector: detailsOf(undefined, onClose) });

    expect(region()).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('listens to the window only while the registration has a region', async () => {
    const added = vi.spyOn(window, 'addEventListener');
    const removed = vi.spyOn(window, 'removeEventListener');
    const resizes = (spy: typeof added) =>
      spy.mock.calls.filter(([type]) => type === 'resize').length;
    const view = renderShell();
    const [before, after] = [resizes(added), resizes(removed)];

    await view.show({ inspector: detailsOf() });
    expect(resizes(added)).toBe(before + 1);
    await view.show({});
    expect(resizes(removed)).toBe(after + 1);
    added.mockRestore();
    removed.mockRestore();
  });
});

/** The product's host in miniature: it reads the tab on screen and registers that tab's region, so that a tab is shown and its registration arrives in one render, as the plugin host's do. */
function renderTabs(inspectors: ReadonlyArray<ShellInspector | undefined>) {
  const tabs = staticTabs([widgets, { title: 'Gadgets', icon: 'box', path: ['Acme', 'Gadgets'] }]);
  function Host() {
    const order = useTabIds(tabs);
    const active = useActiveId(tabs);
    const inspector = inspectors[active === null ? -1 : order.indexOf(active)];
    return (
      <Shell
        registration={{ ...frame, inspector }}
        tabs={tabs}
        renderPage={() => <button type="button">Inspect</button>}
        empty={null}
      />
    );
  }

  return { ...render(<Host />), tabs };
}

describe('the right region among tabs, windows and input methods', () => {
  it('is another region in another tab, drawn from scratch: its content does not carry its state over', () => {
    const view = renderTabs([
      detailsOf(<input aria-label="Note" />),
      detailsOf(<input aria-label="Note" />),
    ]);
    const first = region();
    fireEvent.change(screen.getByLabelText('Note'), {
      target: { value: 'typed in the first tab' },
    });
    act(() => {
      view.tabs.goto(2);
    });

    expect(region()).not.toBe(first);
    expect(screen.getByLabelText('Note')).toHaveValue('');
  });

  it('takes no focus when a tab is shown that already has a region, or that gets its region with the switch', () => {
    const both = renderTabs([detailsOf(), detailsOf()]);
    const strip = screen.getByRole('tab', { name: 'Widgets' });
    act(() => {
      strip.focus();
    });
    act(() => {
      both.tabs.goto(2);
    });
    expect(region()).toBeInTheDocument();
    expect(strip).toHaveFocus();
    both.unmount();

    const second = renderTabs([undefined, detailsOf()]);
    const opener = inspect();
    act(() => {
      opener.focus();
    });
    act(() => {
      second.tabs.goto(2);
    });
    expect(region()).toBeInTheDocument();
    expect(opener).toHaveFocus();
  });

  it('takes no focus when the window widens and draws a region that was there', () => {
    resizeTo(1000);
    renderShell({ inspector: detailsOf() });
    act(() => {
      inspect().focus();
    });
    resizeTo(1280);

    expect(region()).toBeInTheDocument();
    expect(inspect()).toHaveFocus();
  });

  it('takes no focus when its registration appears while the focus is outside the page', async () => {
    const view = renderShell();
    const strip = screen.getByRole('tab', { name: 'Widgets' });
    act(() => {
      strip.focus();
    });
    await view.show({ inspector: detailsOf() });

    expect(region()).toBeInTheDocument();
    expect(strip).toHaveFocus();
  });

  it('asks the owner of the tab that is shown when the window is narrow, as it asked the owner of the tab before', () => {
    resizeTo(1000);
    const [first, second] = [vi.fn(), vi.fn()];
    const view = renderTabs([detailsOf(undefined, first), detailsOf(undefined, second)]);
    expect(first).toHaveBeenCalledTimes(1);

    act(() => {
      view.tabs.goto(2);
    });
    expect(second).toHaveBeenCalledTimes(1);
    expect(first).toHaveBeenCalledTimes(1);
  });

  it('leaves an Escape that belongs to an input method: the one that confirms a composition says key code 229, or composing', () => {
    const onClose = vi.fn();
    renderShell({ inspector: detailsOf(undefined, onClose) });
    const control = screen.getByRole('button', { name: 'Details control' });
    fireEvent.keyDown(control, { key: 'Escape', keyCode: 229 });
    fireEvent.keyDown(control, { key: 'Escape', isComposing: true });

    expect(onClose).not.toHaveBeenCalled();
  });
});
