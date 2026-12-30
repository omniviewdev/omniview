import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { StrictMode } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { PastePrompt } from './PastePrompt';
import { createPasteGuard } from './pasteGuard';

// The question a paste asks, drawn (#697 step 5): a modal dialog with the question as its title, the terminal it is for, the first three lines of the text (30 characters each) and how many more, and three buttons: Paste, Paste as
// one line and Cancel, which has the keyboard (Enter on it is no, and a paste that is confirmed by a key pressed twice by mistake runs nothing). Like the close question: the browser's own modal, Escape and a press outside say no,
// and the focus goes back where it was. When it is asked, and what is sent, are `pastePolicy.ts`'s and `pasteGuard.ts`'s.

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };

  HTMLDialogElement.prototype.close = function close(this: HTMLDialogElement) {
    this.removeAttribute('open');
  };
});

afterEach(cleanup);

function asked(text = 'one\ntwo\nthree\nfour\nfive') {
  const guard = createPasteGuard();
  const send = vi.fn();
  render(<PastePrompt guard={guard} />);
  expect(screen.queryByRole('alertdialog')).toBeNull();
  act(() => {
    guard.ask({ text, name: 'zsh', of: undefined, send });
  });
  return { guard, send, dialog: screen.getByRole('alertdialog') };
}

describe('the paste question', () => {
  it('is nothing until a paste is asked about', () => {
    render(<PastePrompt guard={createPasteGuard()} />);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('is a modal dialog titled as the question, for the terminal it is about, with the first three lines and how many more', () => {
    const { dialog } = asked();
    expect(dialog.hasAttribute('open')).toBe(true);
    expect(within(dialog).getByRole('heading', { name: 'Paste 5 lines?' })).toBeDefined();
    expect(within(dialog).getByText('zsh')).toBeDefined();
    const lines = Array.from(dialog.querySelectorAll('[data-shell-part="pasteLine"]')).map(
      (line) => line.textContent,
    );
    expect(lines).toEqual(['one', 'two', 'three']);
    expect(within(dialog).getByText('and 2 more lines')).toBeDefined();
    expect(dialog.getAttribute('aria-labelledby')).not.toBeNull();
  });

  it('says one more line in the singular, and nothing more when it shows every line', () => {
    const four = asked('a\nb\nc\nd');
    expect(within(four.dialog).getByText('and 1 more line')).toBeDefined();
    cleanup();
    const three = asked('a\nb\nc');
    expect(within(three.dialog).queryByText(/more line/)).toBeNull();
  });

  it('returns to the original field even when the modal effects replay', async () => {
    const guard = createPasteGuard();
    render(
      <StrictMode>
        <input aria-label="Terminal" />
        <PastePrompt guard={guard} />
      </StrictMode>,
    );
    const input = screen.getByRole('textbox');
    input.focus();
    act(() => {
      guard.ask({ text: 'a\nb', name: 'zsh', of: undefined, send: vi.fn() });
    });
    await userEvent.setup().keyboard('{Enter}');
    expect(input).toHaveFocus();
  });

  it('has Paste, Paste as one line and Cancel, and the keyboard is on Cancel', () => {
    const { dialog } = asked();
    const names = within(dialog)
      .getAllByRole('button')
      .map((button) => button.textContent);
    expect(names).toEqual(['Cancel', 'Paste as one line', 'Paste']);
    expect(document.activeElement).toBe(within(dialog).getByRole('button', { name: 'Cancel' }));
  });

  it('sends the text for Paste, one line for Paste as one line, and nothing for Cancel, and the dialog is gone each time', async () => {
    const user = userEvent.setup();
    const paste = asked('a\nb');
    await user.click(within(paste.dialog).getByRole('button', { name: 'Paste' }));
    expect(paste.send).toHaveBeenCalledExactlyOnceWith('a\nb');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    cleanup();

    const one = asked('a\nb');
    await user.click(within(one.dialog).getByRole('button', { name: 'Paste as one line' }));
    expect(one.send).toHaveBeenCalledExactlyOnceWith('a b');
    cleanup();

    const cancel = asked('a\nb');
    await user.click(within(cancel.dialog).getByRole('button', { name: 'Cancel' }));
    expect(cancel.send).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('says no for Escape and for a press outside the frame, and Enter on the focused button is no', async () => {
    const user = userEvent.setup();
    const escape = asked();
    // The browser's own `cancel` event is what Escape makes of a modal dialog (jsdom's keyboard makes none).
    act(() => {
      escape.dialog.dispatchEvent(new Event('cancel', { cancelable: true }));
    });
    expect(escape.send).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    cleanup();

    const outside = asked();
    await user.click(outside.dialog);
    expect(outside.send).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    cleanup();

    const enter = asked();
    await user.keyboard('{Enter}');
    expect(enter.send).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('draws the lines as text, whatever they hold: markup in a pasted line is not markup, and a control character is its picture', () => {
    const { dialog } = asked('<img src=x onerror=alert(1)>\n\u001b[31mred\nc');
    expect(dialog.querySelector('img')).toBeNull();
    const lines = Array.from(dialog.querySelectorAll('[data-shell-part="pasteLine"]')).map(
      (line) => line.textContent,
    );
    expect(lines).toEqual(['<img src=x onerror=alert(1)>', '␛[31mred', 'c']);
  });

  it('is bounded for a megabyte of 20,000 lines: three lines of at most 31 characters in the document', () => {
    const { dialog } = asked(Array.from({ length: 20_000 }, () => 'q'.repeat(50)).join('\n'));
    const lines = Array.from(dialog.querySelectorAll('[data-shell-part="pasteLine"]'));
    expect(lines).toHaveLength(3);
    expect(lines.every((line) => (line.textContent ?? '').length <= 31)).toBe(true);
    expect(within(dialog).getByRole('heading', { name: 'Paste 20,000 lines?' })).toBeDefined();
    expect(within(dialog).getByText('and 19,997 more lines')).toBeDefined();
  });

  it('asks the next question when one is answered, in the order they came', async () => {
    const guard = createPasteGuard();
    render(<PastePrompt guard={guard} />);
    act(() => {
      guard.ask({ text: 'a\nb', name: 'one', of: undefined, send: vi.fn() });
      guard.ask({ text: 'c\nd', name: 'two', of: undefined, send: vi.fn() });
    });
    expect(within(screen.getByRole('alertdialog')).getByText('one')).toBeDefined();
    await userEvent.click(
      within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Cancel' }),
    );
    expect(within(screen.getByRole('alertdialog')).getByText('two')).toBeDefined();
  });
});
