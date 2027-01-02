import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import type {
  DetailPageDefinition,
  DetailSource,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import { TextInput } from '@omniviewdev/kit';
import { DetailPage } from './DetailPage';

const definition: DetailPageDefinition = {
  kind: 'Widget',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  tabs: [
    { id: 'parts', label: 'Parts' },
    { id: 'log', label: 'Log' },
  ],
};

const page = (panel?: unknown) => {
  const view: DetailView = {
    tabs: {
      parts: { kind: 'custom', content: <button type="button">Edit part</button> },
      log: { kind: 'custom', content: <p>the log</p> },
    },
    ...(panel === undefined ? {} : { panel: panel as DetailView['panel'] }),
  };
  return (
    <DetailPage
      definition={definition}
      params={{ name: 'lathe-4' }}
      source={{ state: { kind: 'ready' }, view, refreshing: false, refresh: async () => undefined }}
    />
  );
};

const form = (
  <button type="button" data-testid="save">
    Save
  </button>
);

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the panel beside a page', () => {
  it('stands beside the page as a landmark of its own, and stays while another tab is chosen, with what was written in it', () => {
    render(page({ label: 'Part form', content: <input aria-label="Name" /> }));
    const panel = screen.getByRole('complementary', { name: 'Part form' });
    fireEvent.change(screen.getByRole('textbox', { name: 'Name' }), { target: { value: 'bolt' } });
    fireEvent.click(screen.getByRole('tab', { name: 'Log' }));
    expect(screen.getByText('the log')).toBeDefined();
    expect(screen.getByRole('complementary', { name: 'Part form' })).toBe(panel);
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Name' }).value).toBe('bolt');
    expect(panel.contains(screen.getByRole('tablist'))).toBe(false);
  });

  it('keeps the page and its tab as they are when the panel comes and goes, and gives the focus back to where it was', async () => {
    const { rerender } = render(page());
    const edit = screen.getByRole('button', { name: 'Edit part' });
    edit.focus();
    rerender(page({ label: 'Part form', content: form }));
    expect(screen.getByRole('button', { name: 'Edit part' })).toBe(edit);
    screen.getByTestId('save').focus();
    rerender(page());
    expect(screen.queryByRole('complementary')).toBeNull();
    await Promise.resolve();
    expect(document.activeElement).toBe(edit);
  });

  it('takes the focus when it opens, leaves it to a field that asks for it, and keeps it where it is when its content changes', () => {
    const { rerender } = render(page({ label: 'Part form', content: form }));
    expect(document.activeElement).toBe(screen.getByRole('complementary'));
    screen.getByTestId('save').focus();
    rerender(page({ label: 'Part form', content: <>{form}</> }));
    rerender(page());
    rerender(
      page({
        label: 'Part form',
        content: <TextInput label="Name" value="" autoFocus onValueChange={() => undefined} />,
      }),
    );
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Name' }));
  });

  it('closes on an Escape pressed in it that nothing in it took, and on none pressed in the page', () => {
    const onClose = vi.fn();
    render(page({ label: 'Part form', content: form, onClose }));
    fireEvent.keyDown(screen.getByRole('button', { name: 'Edit part' }), { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.keyDown(screen.getByTestId('save'), { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('leaves an Escape to a dialog that is open in it, and to an input method', () => {
    const onClose = vi.fn();
    const inner = (
      <dialog open>
        <button type="button">Yes</button>
      </dialog>
    );
    render(
      page({
        label: 'Part form',
        content: (
          <>
            {form}
            {inner}
          </>
        ),
        onClose,
      }),
    );
    fireEvent.keyDown(screen.getByRole('button', { name: 'Yes' }), { key: 'Escape' });
    fireEvent.keyDown(screen.getByTestId('save'), { key: 'Escape', keyCode: 229 });
    expect(onClose).not.toHaveBeenCalled();
  });

  it('keeps the keyboard when its content is replaced from inside', async () => {
    const { rerender } = render(page({ label: 'Part form', content: form }));
    screen.getByTestId('save').focus();
    rerender(page({ label: 'Part form', content: <p>saved</p> }));
    await waitFor(() => {
      expect(document.activeElement).toBe(screen.getByRole('complementary'));
    });
  });

  it('lies over a narrow page as a dialog does: the page is out of reach, and a press on it asks to close', () => {
    vi.spyOn(window, 'getComputedStyle').mockReturnValue({
      position: 'absolute',
    } as CSSStyleDeclaration);
    const onClose = vi.fn();
    const { container, rerender } = render(page({ label: 'Part form', content: form, onClose }));
    const strip = container.querySelector('[role="tablist"]')!;
    expect(strip.closest('[inert]')).not.toBeNull();
    expect(container.querySelector('[role="status"]')?.closest('[inert]')).toBeNull();
    fireEvent.click(container.querySelector('aside')!.previousElementSibling!);
    expect(onClose).toHaveBeenCalledTimes(1);
    rerender(page());
    expect(strip.closest('[inert]')).toBeNull();
  });

  it('gives the focus back to what opened its last content', async () => {
    const both = (panel?: Parameters<typeof page>[0]) => (
      <>
        <button type="button">first row</button>
        <button type="button">second row</button>
        {page(panel)}
      </>
    );
    const { rerender } = render(both());
    screen.getByRole('button', { name: 'first row' }).focus();
    rerender(both({ label: 'Part form', content: form, onClose: vi.fn() }));
    const second = screen.getByRole('button', { name: 'second row' });
    second.focus();
    rerender(both({ label: 'Part form', content: <input aria-label="Other" />, onClose: vi.fn() }));
    // A menu that the panel opened, and that is gone.
    const menu = document.body.appendChild(document.createElement('button'));
    menu.focus();
    screen.getByRole('textbox', { name: 'Other' }).focus();
    menu.remove();
    rerender(both());
    await waitFor(() => {
      expect(document.activeElement).toBe(second);
    });
  });

  it('takes no focus back that a person moved to the page', () => {
    const { rerender } = render(page({ label: 'Part form', content: form }));
    screen.getByTestId('save').focus();
    const edit = screen.getByRole('button', { name: 'Edit part' });
    edit.focus();
    rerender(page({ label: 'Part form', content: <p>saved</p> }));
    expect(document.activeElement).toBe(edit);
  });

  it('leaves the focus where the person put it while the panel was open', async () => {
    const { rerender } = render(page({ label: 'Part form', content: form }));
    const tab = screen.getByRole('tab', { name: 'Parts' });
    tab.focus();
    rerender(page());
    await Promise.resolve();
    expect(document.activeElement).toBe(tab);
  });

  it.each([
    ['no words for a name', { label: ' ', content: form }],
    ['nothing in it', { label: 'Part form', content: null }],
    [
      'a content that is a getter',
      Object.defineProperty({ label: 'x' }, 'content', {
        get: () => {
          throw new Error('read');
        },
      }),
    ],
    ['no panel at all', 'panel'],
  ])('draws none for %s, and the page stays', (_, panel) => {
    render(page(panel));
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(screen.getByRole('button', { name: 'Edit part' })).toBeDefined();
  });

  it('keeps the page when what the plugin gave cannot be drawn', () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const Broken = (): ReactNode => {
      throw new Error('no drawing');
    };
    render(page({ label: 'Part form', content: <Broken /> }));
    expect(screen.getByRole('button', { name: 'Edit part' })).toBeDefined();
    expect(screen.getByText('The panel could not be drawn')).toBeDefined();
    expect(error).toHaveBeenCalledWith(
      '[placements] detail panel failed to render',
      expect.objectContaining({ message: 'no drawing' }),
      expect.any(String),
    );
  });
});
