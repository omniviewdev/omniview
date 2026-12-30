import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ConfirmDialog, type ConfirmSubject } from './ConfirmDialog';

// The dialog is a `Sheet`, a modal that is open while it is mounted. jsdom has no modal dialog (a stand-in opens the element, as the attribute does) and lays nothing out (a stand-in gives a box to what a style sheet
// would draw, so that the Sheet finds Close as its first stop and the dialog's own choice of the focus has something to win over). What a modal does in a real engine is checked in WebKit and Chromium.
const dialogPrototype = HTMLDialogElement.prototype as unknown as {
  showModal?: () => void;
  close?: () => void;
};
dialogPrototype.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

dialogPrototype.close ??= function close(this: HTMLDialogElement) {
  this.removeAttribute('open');
};

beforeEach(() => {
  vi.spyOn(Element.prototype, 'getClientRects').mockImplementation(function stub(this: Element) {
    return (this.closest('[hidden]') === null
      ? [{ width: 1, height: 1 }]
      : []) as unknown as DOMRectList;
  });
});

afterEach(() => {
  vi.restoreAllMocks();
});

const subject: ConfirmSubject = {
  name: 'Connection A',
  kind: 'Connection',
  meta: 'Region 1',
  status: { role: 'healthy', label: 'Connected' },
};
const MESSAGE = 'Removes Connection A from your list.';

type Options = {
  readonly tone?: 'neutral' | 'danger';
  readonly busy?: boolean;
  readonly error?: string;
  readonly destructive?: boolean;
};

/** A confirmation as a caller renders it, open: it is mounted. */
function open({ destructive = false, ...options }: Options = {}) {
  const onConfirm = vi.fn();
  const onCancel = vi.fn();
  const common = {
    title: 'Remove connection',
    message: MESSAGE,
    confirmLabel: 'Remove',
    onConfirm,
    onCancel,
    ...options,
  };
  const view = render(
    destructive ? (
      <ConfirmDialog {...common} tier="destructive" subject={subject} />
    ) : (
      <ConfirmDialog {...common} subject={subject} />
    ),
  );
  return { onConfirm, onCancel, view };
}

const dialog = () => screen.getByRole('dialog');
const verb = () => screen.getByRole('button', { name: 'Remove' });
const cancelButton = () => screen.getByRole('button', { name: 'Cancel' });

describe('ConfirmDialog', () => {
  it('is a dialog named by its title and described by its message, and shows who it is about before what happens', () => {
    open();
    const root = screen.getByRole('dialog', { name: 'Remove connection', description: MESSAGE });
    expect(within(root).getByText('Connection A').tagName).toBe('STRONG');
    expect(within(root).getByText('Connection · Region 1')).toBeDefined();
    expect(within(root).getByText('Connected')).toBeDefined();
    expect(within(root).getByText(MESSAGE).tagName).toBe('P');
    // Close, then Cancel and the verb: each a Tab stop, with the verb last.
    expect(
      within(root)
        .getAllByRole('button')
        .map((button) => button.getAttribute('aria-label') ?? button.textContent),
    ).toEqual(['Close', 'Cancel', 'Remove']);
  });

  it('confirms once when the verb is pressed, asks to leave on Cancel, Close and Escape, and never closes itself', () => {
    const { onConfirm, onCancel } = open();
    fireEvent.click(verb());
    expect(onConfirm).toHaveBeenCalledTimes(1);
    expect(onCancel).not.toHaveBeenCalled();
    fireEvent.click(cancelButton());
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    act(() => {
      dialog().dispatchEvent(new Event('cancel', { cancelable: true }));
    });
    expect(onCancel).toHaveBeenCalledTimes(3);
    expect(onConfirm).toHaveBeenCalledTimes(1);
    expect(dialog().hasAttribute('open')).toBe(true);
  });

  it('starts the focus on the verb, on Cancel for a danger tone, and on the name field for the destructive tier', () => {
    const plain = open();
    expect(document.activeElement).toBe(verb());
    plain.view.unmount();
    const danger = open({ tone: 'danger' });
    expect(document.activeElement).toBe(cancelButton());
    danger.view.unmount();
    open({ tone: 'danger', destructive: true });
    expect(document.activeElement).toBe(
      screen.getByRole('textbox', { name: 'Type Connection A to confirm' }),
    );
  });

  it('keeps the verb off until the name is typed and says why, and confirms on Enter in the field once the name matches', () => {
    const { onConfirm } = open({ destructive: true, tone: 'danger' });
    const hint = 'Remove stays off until the name matches.';
    const off = screen.getByRole('button', {
      name: 'Remove',
      description: 'Type Connection A to enable Remove',
    });
    expect(off.getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByText(hint)).toBeDefined();
    const field = screen.getByRole('textbox', { name: 'Type Connection A to confirm' });
    fireEvent.click(off);
    fireEvent.keyDown(field, { key: 'Enter' });
    fireEvent.change(field, { target: { value: 'Connection B' } });
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(onConfirm).not.toHaveBeenCalled();
    fireEvent.change(field, { target: { value: 'Connection A' } });
    expect(verb().hasAttribute('aria-disabled')).toBe(false);
    expect(screen.queryByText(hint)).toBeNull();
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('does nothing on the verb while the operation is busy, and still lets the person leave', () => {
    const { onConfirm, onCancel } = open({ busy: true, tone: 'danger' });
    expect(verb().getAttribute('aria-busy')).toBe('true');
    fireEvent.click(verb());
    expect(onConfirm).not.toHaveBeenCalled();
    fireEvent.click(cancelButton());
    expect(onCancel).toHaveBeenCalledTimes(1);
  });

  it('holds focus in a locked operation and transfers it to Done when a result replaces the verb', () => {
    const onCancel = vi.fn();
    const onConfirm = vi.fn();
    const options = {
      title: 'Remove connections',
      message: MESSAGE,
      confirmLabel: 'Remove',
      onConfirm,
      onCancel,
    } as const;
    const view = render(
      <ConfirmDialog {...options} phase="pending" details="Working on two connections…" />,
    );
    const close = screen.getByRole('button', { name: 'Close' });
    expect(close.getAttribute('aria-disabled')).toBe('true');
    expect(document.activeElement).toBe(verb());
    fireEvent.click(close);
    fireEvent.click(verb());
    fireEvent(dialog(), new Event('cancel', { cancelable: true }));
    expect(onConfirm).not.toHaveBeenCalled();
    expect(onCancel).not.toHaveBeenCalled();

    view.rerender(
      <ConfirmDialog {...options} phase="result" details="One connection was not removed." />,
    );
    expect(screen.getByText('One connection was not removed.')).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull();
    const done = screen.getByRole('button', { name: 'Done' });
    expect(document.activeElement).toBe(done);
    fireEvent.click(done);
    expect(onCancel).toHaveBeenCalledOnce();
  });

  it('says a failure in an alert at the start of the footer, and stays open', () => {
    const { onCancel } = open({ error: 'Could not remove the connection. Try again.' });
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toBe('Could not remove the connection. Try again.');
    expect(dialog().querySelector('[data-ov-part="footer"]')?.contains(alert)).toBe(true);
    expect(dialog().hasAttribute('open')).toBe(true);
    expect(onCancel).not.toHaveBeenCalled();
  });
});

describe('ConfirmDialog: a question of a title and a verb', () => {
  function ask(props: { readonly typedName?: string; readonly disabledReason?: string } = {}) {
    const onConfirm = vi.fn();
    const onCancel = vi.fn();
    render(
      <ConfirmDialog
        title="Restart web?"
        confirmLabel="Restart"
        onConfirm={onConfirm}
        onCancel={onCancel}
        {...props}
      />,
    );
    return { onConfirm, onCancel, button: screen.getByRole('button', { name: 'Restart' }) };
  }

  it('needs no message, and is then described by nothing', () => {
    const { button } = ask();
    expect(
      screen.getByRole('dialog', { name: 'Restart web?' }).getAttribute('aria-describedby'),
    ).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it('takes neither the second click of a double click nor a held Enter for a yes or a no', () => {
    const { onConfirm, onCancel, button } = ask();
    fireEvent.click(button, { detail: 2 });
    fireEvent.click(cancelButton(), { detail: 2 });
    // A held Enter repeats on whatever has the focus, and the browser presses it for each repeat it is not stopped at.
    expect(fireEvent.keyDown(button, { key: 'Enter', repeat: true })).toBe(false);
    expect(fireEvent.keyDown(cancelButton(), { key: 'Enter', repeat: true })).toBe(false);
    expect(onConfirm).not.toHaveBeenCalled();
    expect(onCancel).not.toHaveBeenCalled();
    expect(fireEvent.keyDown(button, { key: 'Enter' })).toBe(true);
    fireEvent.click(button, { detail: 1 });
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('asks for a text to be typed where one is given, apart from any subject, and confirms on Enter once it matches', () => {
    const { onConfirm, button } = ask({ typedName: 'payments' });
    // The grey verb says that it waits; no line under the field repeats it. A reader hears why from the verb's own description.
    const field = screen.getByRole('textbox', { name: 'Type payments to restart' });
    expect(screen.getByRole('dialog').textContent).not.toContain('stays off');
    expect(
      screen.getByRole('button', {
        name: 'Restart',
        description: 'Type payments to enable Restart',
      }),
    ).toBe(button);
    expect(document.activeElement).toBe(field);
    fireEvent.click(button);
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(onConfirm).not.toHaveBeenCalled();
    fireEvent.change(field, { target: { value: 'payments' } });
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('keeps the verb off with its reason said, and lets the person leave', () => {
    const { onConfirm, onCancel, button } = ask({ disabledReason: 'This page changed.' });
    fireEvent.click(button);
    expect(onConfirm).not.toHaveBeenCalled();
    expect(button.getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByRole('alert').textContent).toBe('This page changed.');
    fireEvent.click(cancelButton());
    expect(onCancel).toHaveBeenCalledTimes(1);
  });
});

it('shows a verb that is at work with a spinner in it, at once', () => {
  render(
    <ConfirmDialog
      title="Delete web?"
      confirmLabel="Delete"
      busy
      onConfirm={() => undefined}
      onCancel={() => undefined}
    />,
  );
  const button = screen.getByRole('button', { name: 'Delete' });
  expect(button.getAttribute('aria-busy')).toBe('true');
  expect(button.querySelector('svg')).not.toBeNull();
});

it('takes a phrase that has spaces at its ends as it takes what is typed: without them', () => {
  const onConfirm = vi.fn();
  render(
    <ConfirmDialog
      title="Delete payments?"
      confirmLabel="Delete"
      typedName="payments "
      onConfirm={onConfirm}
      onCancel={() => undefined}
    />,
  );
  const field = screen.getByRole('textbox');
  fireEvent.change(field, { target: { value: 'payments' } });
  fireEvent.keyDown(field, { key: 'Enter' });
  expect(screen.getByRole('button', { name: 'Delete' }).getAttribute('aria-disabled')).toBeNull();
});

describe('what is said of the place', () => {
  const asked = { title: 'Remove', confirmLabel: 'Remove', onConfirm: vi.fn(), onCancel: vi.fn() };

  it('draws the mark beside the name, and reads it before the message', () => {
    render(
      <ConfirmDialog
        {...asked}
        subject={{ name: 'Connection A', mark: <span>Production</span> }}
        message="It leaves the list."
      />,
    );
    expect(
      screen.getByRole('dialog', { description: 'Connection A Production It leaves the list.' }),
    ).toBeDefined();
  });

  it('reads the place, and describes the dialog by the message alone without either', () => {
    const { rerender } = render(<ConfirmDialog {...asked} place={<span>Connection A</span>} />);
    expect(screen.getByRole('dialog', { description: 'Connection A' })).toBeDefined();
    rerender(<ConfirmDialog {...asked} subject={{ name: 'Connection A' }} message="Gone." />);
    expect(screen.getByRole('dialog', { description: 'Gone.' })).toBeDefined();
  });
});
