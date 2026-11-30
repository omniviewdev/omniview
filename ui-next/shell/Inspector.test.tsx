import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { StrictMode, type ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ShellInspector, ShellRegistration } from './registration';
import { Shell } from './Shell';
import { staticTabs } from './testing';

// The right region (LH4b): the shell draws what a registration says is beside the page, and is plugin-agnostic, so the tests are too: an invented plugin and an invented page with one control that opens the region.
const frame: ShellRegistration = {
  plugin: { name: 'Acme' },
  sidebar: { label: 'Acme items', title: 'Items', nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box' }], current: 'widgets' },
};
const widgets = { title: 'Widgets', icon: 'box', path: ['Acme', 'Widgets'] } as const;

type Scene = {
  readonly inspector?: ShellInspector | undefined;
  /** Whether the page still has the control that opened the region. */
  readonly opener?: boolean;
};

const detailsOf = (content: ReactNode = <button type="button">Details control</button>, onClose = vi.fn()): ShellInspector => ({ label: 'Acme details', content, onClose });

/** The shell over the real tab model; `show` hands it another scene, keeping the tabs and everything drawn under them. */
function renderShell(first: Scene = {}, options: { readonly strict?: boolean } = {}) {
  const tabs = staticTabs([widgets]);
  const shellOf = ({ inspector, opener = true }: Scene) => {
    const shell = <Shell registration={{ ...frame, inspector }} tabs={tabs} renderPage={() => (opener ? <button type="button">Inspect</button> : null)} empty={null} />;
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
  };
}

const region = () => screen.getByRole('complementary', { name: 'Acme details' });
const inspect = () => screen.getByRole('button', { name: 'Inspect' });

const NATIVE_WIDTH = window.innerWidth;
function resizeTo(width: number) {
  act(() => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: width });
    window.dispatchEvent(new Event('resize'));
  });
}

afterEach(() => {
  cleanup();
  resizeTo(NATIVE_WIDTH);
});

describe('the right region', () => {
  it('is a complementary landmark named by the registration, after the page, and the frame holds a track for it only while it is drawn', async () => {
    const view = renderShell({ inspector: detailsOf() });

    expect(screen.getByRole('button', { name: 'Details control' }).closest('aside')).toBe(region());
    expect(screen.getByRole('main').compareDocumentPosition(region()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(region().closest('[data-shell-part="frame"]')).toHaveAttribute('data-inspector');

    await view.show({});
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(document.querySelector('[data-shell-part="frame"]')).not.toHaveAttribute('data-inspector');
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
    expect(fireEvent.keyDown(screen.getByRole('button', { name: 'Details control' }), { key: 'Escape' })).toBe(false);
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

  it.each([false, true])('gives the focus back to the element that had it when it opened, when it goes away with the focus inside it (strict mode: %s)', async (strict) => {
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
  });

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
});

describe('the right region in a narrow window', () => {
  it('is not drawn in a window narrower than 1,024 px, and the owner is asked to close it once, when it is registered and when the window narrows', async () => {
    const onClose = vi.fn();
    const inspector = detailsOf(undefined, onClose);
    resizeTo(1023);
    const view = renderShell({ inspector });
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(onClose).toHaveBeenCalledTimes(1);
    // The same registration again, the window still narrow: the owner is not asked again.
    await view.show({ inspector });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(document.querySelector('[data-shell-part="frame"]')).not.toHaveAttribute('data-inspector');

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

  it('is drawn in a window of exactly 1,024 px, where the page keeps 360 px beside the rail, the sidebar and the region', () => {
    const onClose = vi.fn();
    resizeTo(1024);
    renderShell({ inspector: detailsOf(undefined, onClose) });

    expect(region()).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('listens to the window only while the registration has a region', async () => {
    const added = vi.spyOn(window, 'addEventListener');
    const removed = vi.spyOn(window, 'removeEventListener');
    const resizes = (spy: typeof added) => spy.mock.calls.filter(([type]) => type === 'resize').length;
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
