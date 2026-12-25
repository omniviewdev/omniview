import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeAll, expect, it, vi } from 'vitest';
import { ConnectionNames } from '../connectionName';
import { ActionDialog } from './ActionDialog';
import type { ActionDialog as Dialog } from './run';
import type { ActionItemV1 } from './types';

const prototype = HTMLDialogElement.prototype as unknown as { showModal?: () => void; close?: () => void };

beforeAll(() => {
  prototype.showModal ??= function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', ''); 
  };

  prototype.close ??= function close(this: HTMLDialogElement) {
    this.removeAttribute('open'); 
  };
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const item = (id: string, zone = 'payments'): ActionItemV1 => ({
  descriptor: { id: 'delete', label: 'Delete', description: '', icon: '', scope: 'instance', streaming: false, effect: 'destructive' },
  ref: {
    action: 'delete',
    target: { pluginID: 'acme', route: { connection: 'north-1f2e' }, reference: { address: { provider: 'acme', authority: 'a', type: 'gadgets', scope: [{ dimension: 'zone', value: zone }], id }, incarnation: '1' } },
  },
});

function show(over: Partial<Extract<Dialog, { readonly kind: 'question' }>> = {}, items: readonly ActionItemV1[] = [item('web')]) {
  const names = new ConnectionNames();
  names.learn('acme', 'north-1f2e', 'North lab');
  const answer = vi.fn();
  const dismiss = vi.fn();
  const dialog: Dialog = {
    id: 1, kind: 'question', about: { items, subject: undefined }, blocked: undefined, answer, dismiss,
    question: { id: 'q-1', title: 'Delete web?', label: 'Delete', destructive: true }, ...over,
  };
  render(<QueryClientProvider client={new QueryClient()}><ActionDialog dialog={dialog} names={names} /></QueryClientProvider>);
  return { answer, dismiss, verb: screen.getByRole('button', { name: dialog.question.label }) };
}

const words = () => screen.getByRole('dialog').textContent ?? '';

it('asks in one small dialog: the title, what goes with it, where it is, Cancel and the verb', () => {
  const { answer, dismiss, verb } = show({ question: { id: 'q-1', title: 'Delete web?', label: 'Delete', destructive: true, dependents: '3 gadgets depend on it' } });
  expect(screen.getByRole('dialog', { name: 'Delete web?', description: '3 gadgets depend on it' })).toBeDefined();
  expect(words()).toContain('North lab');
  expect(words()).toContain('payments');
  expect(screen.queryByRole('textbox')).toBeNull();
  // Data is lost: the focus starts where Enter does no harm.
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }));
  fireEvent.click(verb);
  expect(answer).toHaveBeenCalledExactlyOnceWith(true);
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(dismiss).toHaveBeenCalledOnce();
});

it('starts on the verb where nothing is lost', () => {
  const { verb } = show({ question: { id: 'q-1', title: 'Restart web?', label: 'Restart' } });
  expect(document.activeElement).toBe(verb);
});

it('asks once for a batch: the first names, the rest counted', () => {
  show({ question: { id: 'q-1', title: 'Delete 30 gadgets?', label: 'Delete', destructive: true } }, Array.from({ length: 30 }, (_, at) => item(`gadget-${String(at)}`)));
  expect(screen.getAllByRole('listitem').map((row) => row.textContent)).toEqual(['gadget-0', 'gadget-1', 'gadget-2', 'gadget-3', 'gadget-4']);
  expect(words()).toContain('and 25 more');
  expect(words()).not.toContain('gadget-5');
});

it('asks for the name only where the host says so', () => {
  const { answer, verb } = show({ question: { id: 'q-1', title: 'Delete payments?', label: 'Delete', destructive: true, typedName: 'payments' } });
  fireEvent.click(verb);
  expect(answer).not.toHaveBeenCalled();
  fireEvent.change(screen.getByRole('textbox', { name: 'Type payments to delete' }), { target: { value: 'payments' } });
  fireEvent.click(verb);
  expect(answer).toHaveBeenCalledExactlyOnceWith(true);
});

it('says why it can no longer run, with its button off', () => {
  const { answer, verb } = show({ blocked: 'This page changed.' });
  expect(screen.getByRole('alert').textContent).toBe('This page changed.');
  fireEvent.click(verb);
  expect(answer).not.toHaveBeenCalled();
});

it('has its button off while the window is hidden', () => {
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
  const { answer, verb } = show();
  const turn = (state: DocumentVisibilityState) => {
    visibility.mockReturnValue(state);
    act(() => {
      document.dispatchEvent(new Event('visibilitychange')); 
    });
  };

  turn('hidden');
  expect(screen.getByRole('alert').textContent).toBe('This window is hidden.');
  fireEvent.click(verb);
  expect(answer).not.toHaveBeenCalled();
  turn('visible');
  fireEvent.click(verb);
  expect(answer).toHaveBeenCalledExactlyOnceWith(true);
});

it('lists the values the person did not enter, by their name', () => {
  show({ question: { id: 'q-1', title: 'Set image?', label: 'Set', given: [{ name: 'image', value: 'registry/web:2', label: 'Image' }] } });
  expect(words()).toContain('Image');
  expect(words()).toContain('registry/web:2');
});
