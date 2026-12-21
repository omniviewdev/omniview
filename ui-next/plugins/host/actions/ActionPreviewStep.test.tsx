import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import type { ActionPreview } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { installDialog } from '../../../shell/palette/testing';
import { ActionDialogs } from './ActionDialogs';
import { createActionRunner, triggerAction, type ActionRunner } from './run';
import type { ActionStore } from './store';
import type { ActionItemV1 } from './types';

const native = vi.hoisted(() => ({ previewAction: vi.fn(), callHostAction: vi.fn(), startResourceAction: vi.fn(), StreamAction: vi.fn() }));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({ ...await original<Record<string, unknown>>(), ...native }));

beforeAll(installDialog);
beforeEach(() => {
  vi.resetAllMocks();
  native.startResourceAction.mockResolvedValue({ id: 'tracked' });
});
afterEach(cleanup);

const scale: ActionDescriptor = {
  id: 'scale', label: 'Scale', description: '', icon: '', scope: 'plugin', streaming: false, effect: 'write', preview: 'dryRun',
  confirmation: { title: 'Scale?', label: 'Scale' },
  paramsSchema: { type: 'object', additionalProperties: false, required: ['replicas'], properties: { replicas: { type: 'integer' } } },
};
const restart: ActionDescriptor = {
  id: 'restart', label: 'Restart', description: '', icon: '', scope: 'plugin', streaming: false, effect: 'write', preview: 'dryRun',
  paramsSchema: { type: 'object', additionalProperties: false },
};

function itemOf(descriptor: ActionDescriptor): ActionItemV1 {
  return { ref: { action: descriptor.id, target: { pluginID: 'fixture', route: { connection: '' } } }, descriptor };
}

function setup(descriptor: ActionDescriptor = scale) {
  const store: ActionStore = {
    current: () => true, subscribe: () => () => undefined,
    snapshot: () => 0, items: () => [], retain: () => () => undefined,
    invalidate: () => undefined, refreshAfterReset: () => undefined, retryFailedDiscovery: () => undefined,
    catalogToken: () => undefined, dispose: () => undefined,
    instanceDescriptors: () => [], registerBuiltinDelete: () => undefined,
  };
  const runner = createActionRunner(store);
  render(<ActionDialogs runner={runner} />);
  return { runner, item: itemOf(descriptor), user: userEvent.setup() };
}

async function open(runner: ActionRunner, item: ActionItemV1, options?: { readonly preview?: boolean }) {
  await act(async () => {
    triggerAction(runner, item, options);
  });
  return screen.getByRole('dialog', { name: item.descriptor.label });
}

const answer: ActionPreview = {
  changes: [{ path: '/spec/replicas', op: 'replace', before: '1', after: '3' }],
  warnings: ['Two pods restart.'], blockers: [],
};
const blocked: ActionPreview = { changes: [], warnings: [], blockers: ['The target is locked.'] };

const button = (dialog: HTMLElement, name: string) => within(dialog).getByRole('button', { name });
const disabled = (control: HTMLElement) => control.getAttribute('aria-disabled') === 'true';

it('shows the changes of the exact inputs, then runs those inputs through the confirmation it always had', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockResolvedValue(answer);
  const dialog = await open(runner, item);
  await user.type(within(dialog).getByRole('textbox', { name: /replicas/ }), '3');
  await user.click(button(dialog, 'Preview'));

  const result = await within(dialog).findByRole('region', { name: 'Preview' });
  expect(within(result).getByText('/spec/replicas')).toBeVisible();
  expect(within(result).getByText('1')).toBeVisible();
  expect(within(result).getByText('3')).toBeVisible();
  expect(within(result).getByText('Two pods restart.')).toBeVisible();
  expect(native.previewAction).toHaveBeenCalledOnce();
  expect(native.startResourceAction).not.toHaveBeenCalled();

  await user.click(button(dialog, 'Continue'));
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce(); 
  });
  const [pluginID, previewed] = native.previewAction.mock.calls[0];
  expect(pluginID).toBe('fixture');
  expect(native.startResourceAction.mock.calls[0][0].request).toEqual(previewed);
  expect(native.previewAction).toHaveBeenCalledOnce();
  expect(native.callHostAction).not.toHaveBeenCalled();
  runner.dispose();
});

it('clears a preview when an input changes, so the confirmation is never for inputs that were not previewed', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockResolvedValue(blocked);
  const dialog = await open(runner, item);
  const field = within(dialog).getByRole('textbox', { name: /replicas/ });
  await user.type(field, '3');
  await user.click(button(dialog, 'Preview'));
  await within(dialog).findByRole('region', { name: 'Preview' });
  expect(disabled(button(dialog, 'Continue'))).toBe(true);

  await user.type(field, '0');
  expect(within(dialog).queryByRole('region', { name: 'Preview' })).toBeNull();
  expect(within(dialog).queryByText('The target is locked.')).toBeNull();
  expect(disabled(button(dialog, 'Continue'))).toBe(false);

  native.previewAction.mockResolvedValue(answer);
  await user.click(button(dialog, 'Preview'));
  await within(dialog).findByRole('region', { name: 'Preview' });
  expect(native.previewAction).toHaveBeenCalledTimes(2);
  const [first, second] = native.previewAction.mock.calls.map(call => JSON.stringify(call[1].input));
  expect(first).not.toBe(second);
  runner.dispose();
});

it('drops an answer that arrives after an edit and never shows it', async () => {
  const { runner, item, user } = setup();
  const pending = Promise.withResolvers<ActionPreview>();
  native.previewAction.mockReturnValue(pending.promise);
  const dialog = await open(runner, item);
  const field = within(dialog).getByRole('textbox', { name: /replicas/ });
  await user.type(field, '3');
  await user.click(button(dialog, 'Preview'));
  const signal: AbortSignal = native.previewAction.mock.calls[0][2];
  expect(disabled(button(dialog, 'Continue'))).toBe(true);

  await user.type(field, '0');
  expect(signal.aborted).toBe(true);
  await act(async () => {
    pending.resolve(answer);
  });
  expect(within(dialog).queryByRole('region', { name: 'Preview' })).toBeNull();
  expect(within(dialog).queryByText('/spec/replicas')).toBeNull();
  expect(disabled(button(dialog, 'Continue'))).toBe(false);
  runner.dispose();
});

it('does not continue while a preview is running, from the button or from Enter in a field', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockReturnValue(new Promise(() => undefined));
  const dialog = await open(runner, item);
  const field = within(dialog).getByRole('textbox', { name: /replicas/ });
  await user.type(field, '3');
  await user.click(button(dialog, 'Preview'));
  await user.click(button(dialog, 'Continue'));
  await user.type(field, '{Enter}');
  expect(native.startResourceAction).not.toHaveBeenCalled();
  expect(screen.getByRole('dialog', { name: 'Scale' })).toBeVisible();
  runner.dispose();
});

it('says a blocker, disables Continue with its text, and never continues from Enter', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockResolvedValue(blocked);
  const dialog = await open(runner, item);
  const field = within(dialog).getByRole('textbox', { name: /replicas/ });
  await user.type(field, '3');
  await user.click(button(dialog, 'Preview'));
  const result = await within(dialog).findByRole('region', { name: 'Preview' });
  expect(within(result).getByText('The target is locked.')).toBeVisible();
  expect(disabled(button(dialog, 'Continue'))).toBe(true);
  expect(button(dialog, 'Continue')).toHaveAccessibleDescription('The target is locked.');
  await user.type(field, '{Enter}');
  await user.click(button(dialog, 'Continue'));
  expect(native.startResourceAction).not.toHaveBeenCalled();
  runner.dispose();
});

it.each([
  ['fails', new Error('private plugin detail'), 'The preview could not be completed.'],
  ['is refused', { code: 'FORBIDDEN', title: 'Denied', message: 'private refusal' }, 'The preview was refused.'],
])('says a preview that %s, shows no detail, and never turns that into a silent confirm', async (_name, failure, sentence) => {
  const { runner, item, user } = setup();
  native.previewAction.mockRejectedValue(failure);
  const dialog = await open(runner, item);
  await user.type(within(dialog).getByRole('textbox', { name: /replicas/ }), '3');
  await user.click(button(dialog, 'Preview'));
  expect(await within(dialog).findByRole('alert')).toHaveTextContent(sentence);
  expect(within(dialog).queryByText(/private/)).toBeNull();
  expect(disabled(button(dialog, 'Continue'))).toBe(true);
  await user.click(button(dialog, 'Continue'));
  expect(native.startResourceAction).not.toHaveBeenCalled();

  // A new input is a new question: the old failure no longer stands in front of it.
  await user.type(within(dialog).getByRole('textbox', { name: /replicas/ }), '1');
  expect(within(dialog).queryByRole('alert')).toBeNull();
  expect(disabled(button(dialog, 'Continue'))).toBe(false);
  runner.dispose();
});

it('has no Preview step for an action that declares no dry run', async () => {
  const { preview: _declared, ...plain } = scale;
  const { runner, item, user } = setup(plain);
  const dialog = await open(runner, item);
  expect(within(dialog).queryByRole('button', { name: 'Preview' })).toBeNull();
  await user.type(within(dialog).getByRole('textbox', { name: /replicas/ }), '3');
  await user.click(button(dialog, 'Continue'));
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce(); 
  });
  expect(native.previewAction).not.toHaveBeenCalled();
  runner.dispose();
});

it('drops the step when the host says the plugin cannot preview, and runs the ordinary way', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockRejectedValue({ code: 'UNSUPPORTED', title: 'Unsupported', message: 'no lane' });
  const dialog = await open(runner, item);
  await user.type(within(dialog).getByRole('textbox', { name: /replicas/ }), '3');
  await user.click(button(dialog, 'Preview'));
  await waitFor(() => {
    expect(within(dialog).queryByRole('button', { name: 'Preview' })).toBeNull(); 
  });
  expect(disabled(button(dialog, 'Continue'))).toBe(false);
  await user.click(button(dialog, 'Continue'));
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce(); 
  });
  runner.dispose();
});

it('previews and confirms by keyboard alone', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockResolvedValue(answer);
  const dialog = await open(runner, item);
  const field = within(dialog).getByRole('textbox', { name: /replicas/ });
  await user.type(field, '3');
  await user.tab();
  expect(button(dialog, 'Cancel')).toHaveFocus();
  await user.tab();
  expect(button(dialog, 'Preview')).toHaveFocus();
  await user.keyboard('{Enter}');
  await within(dialog).findByRole('region', { name: 'Preview' });
  expect(button(dialog, 'Preview')).toHaveFocus();
  await user.tab();
  expect(button(dialog, 'Continue')).toHaveFocus();
  await user.keyboard(' ');
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce(); 
  });
  expect(native.startResourceAction.mock.calls[0][0].request).toEqual(native.previewAction.mock.calls[0][1]);
  runner.dispose();
});

it('asks nothing when the dialog is closed, and the closed question is aborted', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockReturnValue(new Promise(() => undefined));
  const dialog = await open(runner, item);
  await user.type(within(dialog).getByRole('textbox', { name: /replicas/ }), '3');
  await user.click(button(dialog, 'Preview'));
  const signal: AbortSignal = native.previewAction.mock.calls[0][2];
  await user.click(button(dialog, 'Cancel'));
  expect(signal.aborted).toBe(true);
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(native.startResourceAction).not.toHaveBeenCalled();
  runner.dispose();
});

it('opens an action that takes no parameters in preview mode, previews at once, and runs only on Continue', async () => {
  const { runner, item, user } = setup(restart);
  native.previewAction.mockResolvedValue(answer);
  const dialog = await open(runner, item, { preview: true });
  await within(dialog).findByRole('region', { name: 'Preview' });
  expect(native.previewAction).toHaveBeenCalledOnce();
  expect(native.startResourceAction).not.toHaveBeenCalled();
  await user.click(button(dialog, 'Continue'));
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce(); 
  });
  runner.dispose();
});

it('refuses to open preview mode for an action with no dry run, and calls nothing', async () => {
  const { preview: _declared, ...plain } = restart;
  const { runner, item } = setup(plain);
  await act(async () => {
    triggerAction(runner, item, { preview: true });
  });
  expect(screen.queryByRole('dialog', { name: 'Restart' })).toBeNull();
  expect(native.previewAction).not.toHaveBeenCalled();
  expect(native.startResourceAction).not.toHaveBeenCalled();
  runner.dispose();
});

it('draws plugin text as inert data', async () => {
  const { runner, item } = setup(restart);
  const payload = '<img src=x onerror=alert(1)>';
  native.previewAction.mockResolvedValue({
    changes: [{ path: `/a/${payload}`, op: 'add', after: payload }], warnings: [payload], blockers: [],
  });
  const dialog = await open(runner, item, { preview: true });
  const result = await within(dialog).findByRole('region', { name: 'Preview' });
  expect(result.querySelector('img')).toBeNull();
  expect(within(result).getAllByText(payload, { exact: false }).length).toBeGreaterThan(0);
  runner.dispose();
});
