import { ConfirmDialog, Sheet } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { Activity, use, useLayoutEffect, useRef, useSyncExternalStore, type ReactNode } from 'react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { boot, cloudPage } from '../core/tabs/testing';
import { Shell } from '../Shell';
import { PageSurfaceContext, useSuspendedModals } from './modals';
import { useReportSettled } from './settle';

// jsdom has no modal dialogs. This keeps the browser's top layer: what is in it makes the rest of the window inert, whether it is drawn or not.
let top: HTMLDialogElement[] = [];
const closed = vi.fn();

beforeEach(() => {
  top = [];
  held = false;
  closed.mockReset();
  const { querySelectorAll } = Element.prototype;
  vi.spyOn(Element.prototype, 'querySelectorAll').mockImplementation(function modal(this: Element, selector: string) {
    return selector === 'dialog:modal' ? [...querySelectorAll.call(this, 'dialog')].filter((dialog) => top.includes(dialog as HTMLDialogElement)) as never : querySelectorAll.call(this, selector);
  });
  Object.assign(HTMLDialogElement.prototype, {
    showModal(this: HTMLDialogElement) {
      this.setAttribute('open', '');
      top.push(this);
    },
    close(this: HTMLDialogElement) {
      this.removeAttribute('open');
      top = top.filter((dialog) => dialog !== this);
      this.dispatchEvent(new Event('close'));
    },
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

/** A dialog that a page draws without the kit. */
function Own() {
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    if (ref.current?.open === false) {
      ref.current.showModal();
    }
  }, []);
  return <dialog ref={ref} aria-label="Own" onClose={closed}><input aria-label="Own field" /></dialog>;
}

/** A page whose content is hidden while its tab stays on screen, as that of a connection that is held. */
let held = false;
const listeners = new Set<() => void>();
const hold = (value: boolean) => {
  act(() => {
    held = value;
    for (const listener of listeners) {
      listener();
    }
  });
};

const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => listeners.delete(listener);
};

function Held({ children }: { readonly children: ReactNode }) {
  const now = useSyncExternalStore(subscribe, () => held);
  useSuspendedModals(use(PageSurfaceContext), !now);
  return <Activity mode={now ? 'hidden' : 'visible'}>{children}</Activity>;
}

function Page({ name }: { readonly name: string }) {
  useReportSettled(true);
  return name !== 'alpha' ? <p>{name}</p> : (
    <Held>
      <Sheet title="Outer" onClose={closed}>
        <input aria-label="Draft" />
        <ConfirmDialog title="Inner" message="" confirmLabel="Yes" onConfirm={closed} onCancel={closed} />
      </Sheet>
      <Own />
    </Held>
  );
}

function open() {
  const h = boot({ home: false });
  const [alpha, beta] = h.openAll(['alpha', 'beta']);
  act(() => {
    h.store.activate(alpha);
  });
  render(
    <Shell
      registration={{ plugin: { name: 'Cloud' } }}
      tabs={h.store}
      renderPage={({ location: { route } }) => <Page name={route.kind === 'extension-view' ? '' : route.contribution} />}
      empty={null}
    />,
  );
  return { h, alpha, beta };
}

const names = () => top.map((dialog) => dialog.getAttribute('aria-label') ?? dialog.querySelector('h1, h2, h3')?.textContent);

it('takes the dialogs of a tab that is left out of the way of the window, and has them back in their order with what was entered', () => {
  const { h, alpha, beta } = open();
  expect(top).toHaveLength(3);
  const field = screen.getByLabelText('Draft');
  fireEvent.change(field, { target: { value: 'half a word' } });
  const yes = screen.getByRole('button', { name: 'Yes', hidden: true });
  yes.focus();

  act(() => {
    h.store.activate(beta);
  });
  expect(top).toEqual([]);

  act(() => {
    h.store.activate(alpha);
  });
  expect(names()).toEqual(['Own', 'Outer', 'Inner']);
  expect(screen.getByLabelText('Draft')).toBe(field);
  expect(field).toHaveValue('half a word');
  expect(yes).toHaveFocus();
  // To the page nothing was closed.
  expect(closed).not.toHaveBeenCalled();
});

it('holds nothing for a page that the tab has left', () => {
  const { h, alpha } = open();
  act(() => {
    h.store.navigate(alpha, cloudPage('gamma'));
  });
  expect(top).toEqual([]);
});

it('takes them out of the way while the content of the page is hidden in a tab that is on screen, also where the tab is left and shown meanwhile', () => {
  const { h, alpha, beta } = open();
  const field = screen.getByLabelText('Draft');
  fireEvent.change(field, { target: { value: 'half a word' } });
  hold(true);
  expect(top).toEqual([]);

  act(() => {
    h.store.activate(beta);
  });
  act(() => {
    h.store.activate(alpha);
  });
  expect(top).toEqual([]);

  hold(false);
  expect(names()).toEqual(['Own', 'Outer', 'Inner']);
  expect(field).toHaveValue('half a word');
  expect(closed).not.toHaveBeenCalled();
});

it('lets a dialog that is opened in a hidden page wait for its tab', async () => {
  const { h, alpha, beta } = open();
  const own = screen.getByLabelText<HTMLDialogElement>('Own');
  own.close();
  act(() => {
    h.store.activate(beta);
  });
  own.showModal();
  await act(async () => Promise.resolve());
  expect(top).toEqual([]);

  act(() => {
    h.store.activate(alpha);
  });
  expect(top).toContain(own);
});
