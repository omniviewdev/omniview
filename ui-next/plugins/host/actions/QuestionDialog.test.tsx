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

function show(over: Partial<Extract<Dialog, { readonly kind: 'question' }>> = {}, items: readonly ActionItemV1[] = [item('web')], client = new QueryClient(), many?: string) {
  const names = new ConnectionNames();
  names.learn('acme', 'north-1f2e', 'North lab');
  const answer = vi.fn();
  const dismiss = vi.fn();
  const dialog: Dialog = {
    id: 1, kind: 'question', about: { items, subject: undefined, many }, blocked: undefined, answer, dismiss,
    question: { id: 'q-1', title: 'Delete web?', label: 'Delete', destructive: true }, ...over,
  };
  render(<QueryClientProvider client={client}><ActionDialog dialog={dialog} names={names} /></QueryClientProvider>);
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
  expect(answer).toHaveBeenCalledExactlyOnceWith(true, undefined);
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
  expect(answer).toHaveBeenCalledExactlyOnceWith(true, 'payments');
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
  expect(answer).toHaveBeenCalledExactlyOnceWith(true, undefined);
});

it('lists the values the person did not enter, by their name', () => {
  show({ question: { id: 'q-1', title: 'Set image?', label: 'Set', given: [{ name: 'image', value: 'registry/web:2', label: 'Image' }] } });
  expect(words()).toContain('Image');
  expect(words()).toContain('registry/web:2');
});

const catalog = (deletesContents: boolean) => {
  const client = new QueryClient();
  client.setQueryData(['acme', 'resource-v2', 'catalog', { connection: 'north-1f2e' }, 1], { types: [{ type: 'gadgets', displayName: 'Gadget', deletesContents }] });
  return client;
};

const reading = { reading: true, pressed: false, question: { id: '', title: '', label: 'Delete', destructive: true }, mount: 'early' } as const;

it('says what is deleted before the host has answered, from what the window holds, and keeps a line for what goes with it', () => {
  const { answer, verb } = show(reading, [item('web')], catalog(false));
  expect(screen.getByRole('dialog', { name: 'Delete Gadget web?', description: 'This cannot be undone.' })).toBeDefined();
  expect(screen.queryByRole('textbox')).toBeNull();
  expect(document.querySelector('[data-ov-dependents]')?.textContent).toBe('\u00a0');
  fireEvent.click(verb);
  expect(answer).toHaveBeenCalledExactlyOnceWith(true, undefined);
});

it('counts what is deleted with the plugin\'s own plural, before the host has asked and after', () => {
  const asked = { question: { id: 'q-1', title: 'Delete 2 Gadgets?', label: 'Delete', destructive: true }, mount: 'early' } as const;
  for (const over of [reading, asked]) {
    show(over, [item('web'), item('api')], catalog(false), 'Gadgetry');
    expect(screen.getByRole('dialog', { name: 'Delete 2 Gadgetry?' })).toBeDefined();
    cleanup();
  }
});

it('counts what no page names a plural of as the host does, and keeps a title of the host\'s that says more', () => {
  show(reading, [item('web'), item('api')], catalog(false));
  expect(screen.getByRole('dialog', { name: 'Delete 2 Gadgets?' })).toBeDefined();
  cleanup();
  show({ question: { id: 'q-1', title: 'Changed since you were asked', label: 'Delete', destructive: true }, mount: 'early' }, [item('web'), item('api')], catalog(false), 'Gadgets');
  expect(screen.getByRole('dialog', { name: 'Changed since you were asked' })).toBeDefined();
});

it('asks for the name at once of a type whose delete takes its contents', () => {
  const { answer, verb } = show(reading, [item('web')], catalog(true));
  fireEvent.change(screen.getByRole('textbox', { name: 'Type web to delete' }), { target: { value: 'web' } });
  fireEvent.click(verb);
  expect(answer).toHaveBeenCalledExactlyOnceWith(true, 'web');
});

it('shows a yes given early at work on the verb, and lets the person still leave', () => {
  const { dismiss, verb } = show({ ...reading, pressed: true }, [item('web')], catalog(false));
  expect(verb.getAttribute('aria-busy')).toBe('true');
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(dismiss).toHaveBeenCalledOnce();
});

it('says that something was not known at the press, and puts the focus back on Cancel', () => {
  show({ notice: 'This was not known when you pressed Delete.', question: { id: 'q-1', title: 'Delete web?', label: 'Delete', destructive: true, dependents: '3 gadgets depend on it' }, mount: 'early' });
  expect(screen.getByRole('status').textContent).toBe('This was not known when you pressed Delete.');
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }));
});

it('draws a warning of the host\'s as one', () => {
  show({ question: { id: 'q-1', title: 'Delete web?', label: 'Delete', destructive: true, warning: 'A finalizer keeps it.' } });
  expect(screen.getByRole('alert').textContent).toBe('A finalizer keeps it.');
});

it('says quietly how many use what is deleted, on the line of what goes with it, and names them to the pointer and the reader', () => {
  show({ question: { id: 'q-1', title: 'Delete web?', label: 'Delete', destructive: true, message: 'This is final.', dependents: 'Dependents not known.', usedBy: 'Used by 3', usedByNames: ['api-1', 'api-2\u202egnp', 'api-3'] } });
  const used = screen.getByRole('button', { name: 'Used by 3: api-1, api-2⟦U+202E⟧gnp, api-3' });
  expect(used.textContent).toBe('Used by 3');
  expect(used.getAttribute('data-ov-tip')).toBe('api-1\napi-2⟦U+202E⟧gnp\napi-3');
  // The names open away from the buttons, which they would else cover.
  expect(used.getAttribute('data-ov-tip-side')).toBe('top');
  expect(document.querySelector('[data-ov-dependents]')?.textContent).toBe('Dependents not known.Used by 3');
  cleanup();
  show({ question: { id: 'q-1', title: 'Delete web?', label: 'Delete', destructive: true, usedBy: 'Used by 1', usedByNames: ['api-1'] }, mount: 'early' });
  expect(document.querySelector('[data-ov-dependents]')?.textContent).toBe('Used by 1');
});

// A tip of names that wrap is twice as tall, and finds no room but over the buttons.
it('keeps each name in the tip to one line, cut in the middle, and says it whole to the reader', () => {
  const name = 'Gadget a-very-long-workload-name-of-a-team-3-7c9f4d6b8-2kq8d';
  show({ question: { id: 'q-1', title: 'Delete web?', label: 'Delete', destructive: true, usedBy: 'Used by 1', usedByNames: [name] } });
  const used = screen.getByRole('button', { name: `Used by 1: ${name}` });
  expect(used.getAttribute('data-ov-tip')).toBe('Gadget a-very-long-w…7c9f4d6b8-2kq8d');
});
