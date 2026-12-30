import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { afterEach, beforeAll, beforeEach, expect, it, onTestFinished, vi } from 'vitest';
import type { ActionPreview } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { installDialog } from '../../../shell/palette/testing';
import { ActionDialogs } from './ActionDialogs';
// The form is a chunk of its own: loaded here, its first load is not part of the first test that draws it.
import './ActionParameters';
import { createActionRunner, triggerAction, type ActionRunner } from './run';
import type { ActionStore } from './store';
import type { ActionItemV1 } from './types';

const native = vi.hoisted(() => ({
  previewAction: vi.fn(),
  callHostAction: vi.fn(),
  startResourceAction: vi.fn(),
  StreamAction: vi.fn(),
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  ...native,
}));

// The part that draws a dialog is loaded before the tests: what they time is the dialog, not the loading of the part.
beforeAll(async () => {
  await import('./ActionDialog');
});
beforeAll(installDialog);
beforeEach(() => {
  vi.resetAllMocks();
  native.startResourceAction.mockResolvedValue({ id: 'tracked' });
});
afterEach(cleanup);

const scale: ActionDescriptor = {
  id: 'scale',
  label: 'Scale',
  description: '',
  icon: '',
  scope: 'plugin',
  streaming: false,
  effect: 'write',
  preview: 'dryRun',
  confirmation: { title: 'Scale?', label: 'Scale' },
  paramsSchema: {
    type: 'object',
    additionalProperties: false,
    required: ['replicas'],
    properties: { replicas: { type: 'integer' } },
  },
};
const restart: ActionDescriptor = {
  id: 'restart',
  label: 'Restart',
  description: '',
  icon: '',
  scope: 'plugin',
  streaming: false,
  effect: 'write',
  preview: 'dryRun',
  paramsSchema: { type: 'object', additionalProperties: false },
};

function itemOf(descriptor: ActionDescriptor): ActionItemV1 {
  return {
    ref: { action: descriptor.id, target: { pluginID: 'fixture', route: { connection: '' } } },
    descriptor,
  };
}

function setup(descriptor: ActionDescriptor = scale) {
  const store: ActionStore = {
    current: () => true,
    subscribe: () => () => undefined,
    snapshot: () => 0,
    items: () => [],
    retain: () => () => undefined,
    invalidate: () => undefined,
    reread: () => undefined,
    refreshAfterReset: vi.fn(),
    retryFailedDiscovery: () => undefined,
    catalogToken: () => undefined,
    dispose: () => undefined,
    instanceDescriptors: () => [],
    typeCatalog: () => ({ state: 'unread', declared: new Map() }),
    typeLoad: () => undefined,
    registerBuiltinDelete: () => undefined,
    readHost: () => undefined,
    retryHost: () => undefined,
    hostState: () => 'ready',
    hostItems: () => [],
    hostEntry: () => undefined,
    requestAccess: () => () => undefined,
  };
  const runner = createActionRunner(store);
  onTestFinished(runner.dispose);
  render(<ActionDialogs runner={runner} pluginName={() => 'Fixture Tools'} />);
  return { runner, item: itemOf(descriptor), user: userEvent.setup(), store };
}

async function open(
  runner: ActionRunner,
  item: ActionItemV1,
  options?: Parameters<ActionRunner['runAction']>[1],
) {
  await act(async () => {
    triggerAction(runner, item, options);
  });
  return screen.getByRole('dialog', { name: item.descriptor.label });
}

const answer: ActionPreview = {
  changes: [{ path: '/spec/replicas', op: 'replace', before: '1', after: '3' }],
  warnings: ['Two instances restart.'],
  blockers: [],
};
const blocked: ActionPreview = { changes: [], warnings: [], blockers: ['The target is locked.'] };

/** The command that runs the action is called by the action. */
const RUN = /^(Scale|Restart)$/;
const button = (dialog: HTMLElement, name: string | RegExp) =>
  within(dialog).getByRole('button', { name });
const disabled = (control: HTMLElement) => control.getAttribute('aria-disabled') === 'true';

it('shows the changes of the exact inputs, then runs those inputs through the confirmation it always had', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockResolvedValue(answer);
  const dialog = await open(runner, item);
  await user.type(within(dialog).getByRole('spinbutton', { name: /Replicas/ }), '3');
  await user.click(button(dialog, 'Preview'));

  const result = await within(dialog).findByRole('region', { name: 'Preview' });
  expect(within(result).getByText('/spec/replicas')).toBeVisible();
  expect(within(result).getByText('1')).toBeVisible();
  expect(within(result).getByText('3')).toBeVisible();
  expect(result).toHaveTextContent('Omniview cannot verify that Fixture Tools changed nothing.');
  expect(result).toHaveTextContent('Previewed just now');
  expect(within(result).getByText('Two instances restart.').closest('q')).not.toBeNull();
  expect(native.previewAction).toHaveBeenCalledOnce();
  expect(native.startResourceAction).not.toHaveBeenCalled();

  await user.click(button(dialog, RUN));
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce();
  });
  const [pluginID, previewed] = native.previewAction.mock.calls[0];
  expect(pluginID).toBe('fixture');
  expect(native.startResourceAction.mock.calls[0][0].request).toEqual(previewed);
  expect(native.previewAction).toHaveBeenCalledOnce();
  expect(native.callHostAction).not.toHaveBeenCalled();
});

it('allows different inputs without a preview but remembers a blocker even after another preview', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockResolvedValue(blocked);
  const dialog = await open(runner, item);
  const field = within(dialog).getByRole('spinbutton', { name: /Replicas/ });
  await user.type(field, '3');
  await user.click(button(dialog, 'Preview'));
  await within(dialog).findByRole('region', { name: 'Preview' });
  expect(disabled(button(dialog, RUN))).toBe(true);

  await user.type(field, '0');
  expect(within(dialog).queryByRole('region', { name: 'Preview' })).toBeNull();
  expect(within(dialog).queryByText('The target is locked.')).toBeNull();
  // Nothing is said of a preview that was not asked for: the command beside is the offer.
  expect(
    within(dialog).queryByText(/preview/i, { selector: 'p, span:not(button span)' }),
  ).toBeNull();
  expect(disabled(button(dialog, RUN))).toBe(false);

  native.previewAction.mockResolvedValue(answer);
  await user.click(button(dialog, 'Preview'));
  await within(dialog).findByRole('region', { name: 'Preview' });
  expect(native.previewAction).toHaveBeenCalledTimes(2);
  const [first, second] = native.previewAction.mock.calls.map((call) =>
    JSON.stringify(call[1].input),
  );
  expect(first).not.toBe(second);
  await user.type(field, '{Backspace}{Enter}');
  expect(disabled(button(dialog, RUN))).toBe(true);
  expect(within(dialog).getByRole('alert')).toHaveTextContent('The target is locked.');
  expect(field).toHaveFocus();
  expect(native.startResourceAction).not.toHaveBeenCalled();
});

it('drops an answer that arrives after an edit and never shows it', async () => {
  const { runner, item, user } = setup();
  const pending = Promise.withResolvers<ActionPreview>();
  native.previewAction.mockReturnValue(pending.promise);
  const dialog = await open(runner, item);
  const field = within(dialog).getByRole('spinbutton', { name: /Replicas/ });
  await user.type(field, '3');
  await user.click(button(dialog, 'Preview'));
  const signal: AbortSignal = native.previewAction.mock.calls[0][2];
  expect(disabled(button(dialog, RUN))).toBe(true);

  await user.type(field, '0');
  expect(signal.aborted).toBe(true);
  await act(async () => {
    pending.resolve(answer);
  });
  expect(within(dialog).queryByRole('region', { name: 'Preview' })).toBeNull();
  expect(within(dialog).queryByText('/spec/replicas')).toBeNull();
  expect(disabled(button(dialog, RUN))).toBe(false);
});

it('does not continue while a preview is running, from the button or from Enter in a field', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockReturnValue(new Promise(() => undefined));
  const dialog = await open(runner, item);
  const field = within(dialog).getByRole('spinbutton', { name: /Replicas/ });
  await user.type(field, '3');
  await user.click(button(dialog, 'Preview'));
  await user.click(button(dialog, RUN));
  await user.type(field, '{Enter}');
  expect(native.startResourceAction).not.toHaveBeenCalled();
  expect(screen.getByRole('dialog', { name: 'Scale' })).toBeVisible();
});

it('says a blocker, disables Continue with its text, and never continues from Enter', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockResolvedValue(blocked);
  const dialog = await open(runner, item);
  const field = within(dialog).getByRole('spinbutton', { name: /Replicas/ });
  await user.type(field, '3');
  await user.click(button(dialog, 'Preview'));
  const result = await within(dialog).findByRole('region', { name: 'Preview' });
  expect(within(result).getByText('The target is locked.').closest('q')).not.toBeNull();
  expect(disabled(button(dialog, RUN))).toBe(true);
  expect(button(dialog, RUN)).toHaveAccessibleDescription(
    'Plugin blocker: “The target is locked.”',
  );
  await user.type(field, '{Enter}');
  await user.click(button(dialog, RUN));
  expect(native.startResourceAction).not.toHaveBeenCalled();
});

it.each([
  [
    'fails',
    { code: 'PROVIDER_ERROR', title: 'Failure', message: 'private plugin detail' },
    'The preview could not be completed.',
  ],
  [
    'is limited',
    { code: 'RESOURCE_LIMIT', title: 'Limited', message: 'private detail' },
    'Too many active actions.',
  ],
  [
    'is refused',
    { code: 'FORBIDDEN', title: 'Denied', message: 'private refusal' },
    'The preview was refused.',
  ],
])(
  'says a preview that %s, shows no detail, and never turns that into a silent confirm',
  async (_name, failure, sentence) => {
    const { runner, item, user } = setup();
    native.previewAction.mockRejectedValue(failure);
    const dialog = await open(runner, item);
    await user.type(within(dialog).getByRole('spinbutton', { name: /Replicas/ }), '3');
    await user.click(button(dialog, 'Preview'));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(sentence);
    expect(within(dialog).queryByText(/private/)).toBeNull();
    expect(disabled(button(dialog, RUN))).toBe(true);
    await user.click(button(dialog, RUN));
    expect(native.startResourceAction).not.toHaveBeenCalled();

    // A new input is a new question. Returning to the same canonical integer restores the refusal.
    const field = within(dialog).getByRole('spinbutton', { name: /Replicas/ });
    await user.type(field, '1');
    expect(within(dialog).queryByRole('alert')).toBeNull();
    expect(disabled(button(dialog, RUN))).toBe(false);
    await user.type(field, '{Backspace} {Enter}');
    expect(disabled(button(dialog, RUN))).toBe(true);
    expect(within(dialog).getByRole('alert')).toHaveTextContent(sentence);
    expect(native.startResourceAction).not.toHaveBeenCalled();
  },
);

it.each([
  {
    type: 'omniview:resource/partial',
    status: 422,
    code: 'ACTIVITY_OBSERVATION_LOST',
    title: 'Unknown',
    detail: 'private',
  },
  { code: 'TIMEOUT', title: 'Timeout', message: 'private' },
  new Error('lost transport'),
])(
  'asks the person to check the target instead of retrying an unknown outcome',
  async (failure) => {
    const { runner, item, user } = setup();
    native.previewAction.mockRejectedValue(failure);
    const dialog = await open(runner, item);
    const field = within(dialog).getByRole('spinbutton', { name: /Replicas/ });
    await user.type(field, '3');
    await user.click(button(dialog, 'Preview'));
    expect(within(dialog).getByRole('alert')).toHaveTextContent(
      "The preview's outcome is unknown. Check the target before trying again.",
    );
    expect(within(dialog).queryByRole('button', { name: 'Preview' })).toBeNull();
    expect(disabled(button(dialog, RUN))).toBe(true);
    await user.type(field, '{Enter}');
    expect(native.startResourceAction).not.toHaveBeenCalled();
    await user.type(field, '0');
    expect(button(dialog, 'Preview')).toBeVisible();
    expect(disabled(button(dialog, RUN))).toBe(false);

    await user.type(field, '{Backspace}');
    expect(disabled(button(dialog, RUN))).toBe(true);
    expect(within(dialog).getByRole('alert')).toHaveTextContent(
      "The preview's outcome is unknown. Check the target before trying again.",
    );
    expect(within(dialog).queryByRole('button', { name: 'Preview' })).toBeNull();
    expect(field).toHaveFocus();
    await user.keyboard('{Enter}');
    await user.click(button(dialog, RUN));
    expect(native.startResourceAction).not.toHaveBeenCalled();
  },
);

it('does not offer to write when an explicit preview is unsupported', async () => {
  const { runner, item, user } = setup(restart);
  native.previewAction.mockRejectedValue({
    code: 'UNSUPPORTED',
    title: 'Unsupported',
    message: 'no lane',
  });
  const dialog = await open(runner, item, { preview: true });
  expect(within(dialog).getByRole('alert')).toHaveTextContent('This action cannot preview here.');
  expect(within(dialog).getByRole('region', { name: 'Preview' })).toHaveFocus();
  expect(disabled(button(dialog, RUN))).toBe(true);
  await user.click(button(dialog, RUN));
  expect(native.startResourceAction).not.toHaveBeenCalled();
});

it('refreshes the issuing catalog when preview reports a reset', async () => {
  const { runner, item, store } = setup(restart);
  native.previewAction.mockRejectedValue({
    code: 'RESET_REQUIRED',
    title: 'Reset',
    message: 'private',
  });
  const dialog = await open(runner, item, { preview: true });
  expect(store.refreshAfterReset).toHaveBeenCalledExactlyOnceWith(item);
  expect(within(dialog).getByRole('alert')).toHaveTextContent('The available actions changed.');
  expect(disabled(button(dialog, RUN))).toBe(true);
});

it.each(['refused', 'expired'])(
  'rechecks the witness (%s) before sending the preview',
  async (state) => {
    const { runner, item } = setup(restart);
    native.previewAction.mockResolvedValue(answer);
    let current = true;
    const authorize = vi.fn(async () => {
      current = state !== 'expired';
      return state !== 'refused';
    });
    const dialog = await open(runner, item, { preview: true, current: () => current, authorize });
    expect(authorize).toHaveBeenCalledOnce();
    expect(native.previewAction).not.toHaveBeenCalled();
    expect(disabled(button(dialog, RUN))).toBe(true);
  },
);

it('has no Preview step for an action that declares no dry run', async () => {
  const { preview: _declared, ...plain } = scale;
  const { runner, item, user } = setup(plain);
  const dialog = await open(runner, item);
  expect(within(dialog).queryByRole('button', { name: 'Preview' })).toBeNull();
  await user.type(within(dialog).getByRole('spinbutton', { name: /Replicas/ }), '3');
  await user.click(button(dialog, RUN));
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce();
  });
  expect(native.previewAction).not.toHaveBeenCalled();
});

it('drops the step when the host says the plugin cannot preview, and runs the ordinary way', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockRejectedValue({
    code: 'UNSUPPORTED',
    title: 'Unsupported',
    message: 'no lane',
  });
  const dialog = await open(runner, item);
  await user.type(within(dialog).getByRole('spinbutton', { name: /Replicas/ }), '3');
  await user.click(button(dialog, 'Preview'));
  await waitFor(() => {
    expect(within(dialog).queryByRole('button', { name: 'Preview' })).toBeNull();
  });
  expect(disabled(button(dialog, RUN))).toBe(false);
  await user.click(button(dialog, RUN));
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce();
  });
});

it('previews and confirms by keyboard alone', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockResolvedValue(answer);
  const dialog = await open(runner, item);
  const field = within(dialog).getByRole('spinbutton', { name: /Replicas/ });
  await user.type(field, '3');
  await user.tab();
  expect(button(dialog, 'Cancel')).toHaveFocus();
  await user.tab();
  expect(button(dialog, 'Preview')).toHaveFocus();
  const status = within(dialog).getByRole('status');
  expect(status).toHaveAttribute('aria-live', 'polite');
  await user.keyboard('{Enter}');
  expect(await within(dialog).findByRole('region', { name: 'Preview' })).toHaveFocus();
  expect(within(dialog).getByRole('status')).toBe(status);
  expect(status).toHaveTextContent('1 change, 1 warning');
  await user.tab();
  expect(button(dialog, 'Cancel')).toHaveFocus();
  await user.tab();
  await user.tab();
  expect(button(dialog, RUN)).toHaveFocus();
  await user.keyboard(' ');
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce();
  });
  expect(native.startResourceAction.mock.calls[0][0].request).toEqual(
    native.previewAction.mock.calls[0][1],
  );
});

it('asks nothing when the dialog is closed, and the closed question is aborted', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockReturnValue(new Promise(() => undefined));
  const dialog = await open(runner, item);
  await user.type(within(dialog).getByRole('spinbutton', { name: /Replicas/ }), '3');
  await user.click(button(dialog, 'Preview'));
  const signal: AbortSignal = native.previewAction.mock.calls[0][2];
  await user.click(button(dialog, 'Cancel'));
  expect(signal.aborted).toBe(true);
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(native.startResourceAction).not.toHaveBeenCalled();
});

it('opens an action that takes no parameters in preview mode, previews at once, and runs only on Continue', async () => {
  const { runner, item, user } = setup(restart);
  native.previewAction.mockResolvedValue(answer);
  const dialog = await open(runner, item, { preview: true });
  await within(dialog).findByRole('region', { name: 'Preview' });
  expect(native.previewAction).toHaveBeenCalledOnce();
  expect(native.startResourceAction).not.toHaveBeenCalled();
  await user.click(button(dialog, RUN));
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce();
  });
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
});

it('holds Preview back for an incomplete form, and a later Enter in a field still means Continue, not Preview', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockResolvedValue(answer);
  const dialog = await open(runner, item);
  await user.click(button(dialog, 'Preview'));
  expect(native.previewAction).not.toHaveBeenCalled();
  const field = within(dialog).getByRole('spinbutton', { name: /Replicas/ });
  expect(field).toHaveAccessibleDescription(/Required/);
  await user.type(field, '3{Enter}');
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce();
  });
  expect(native.previewAction).not.toHaveBeenCalled();
});

it('previews and runs the same input: what the form held when each command was pressed', async () => {
  const { runner, item, user } = setup();
  native.previewAction.mockResolvedValue(answer);
  const dialog = await open(runner, item);
  await user.type(
    within(dialog).getByRole('spinbutton', { name: /Replicas/ }),
    '18446744073709551615',
  );
  await user.click(button(dialog, 'Preview'));
  await within(dialog).findByRole('region', { name: 'Preview' });
  await user.click(button(dialog, RUN));
  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce();
  });
  const sent = native.startResourceAction.mock.calls[0][0].request.input;
  expect(sent).toEqual({
    kind: 'map',
    value: { replicas: { kind: 'uint64', value: '18446744073709551615' } },
  });
  expect(native.previewAction.mock.calls[0][1].input).toEqual(sent);
});

it('lists what the server would store instead apart from the changes', async () => {
  const { runner, item } = setup(restart);
  native.previewAction.mockResolvedValue({
    changes: [{ path: '/a', op: 'replace', before: '1', after: '2' }],
    warnings: [],
    blockers: [],
    server: [{ path: '/b', op: 'add', after: '3' }],
  });
  const dialog = await open(runner, item, { preview: true });
  const result = await within(dialog).findByRole('region', { name: 'Preview' });
  const server = within(result).getByRole('list', {
    name: 'The server would also change, or would not keep',
  });
  expect(within(server).getAllByRole('listitem')).toHaveLength(1);
  expect(server).toHaveTextContent('/b');
  expect(server).not.toHaveTextContent('/a');
});

it('draws plugin text as inert data', async () => {
  const { runner, item } = setup(restart);
  const payload = '<img src=x onerror=alert(1)>';
  native.previewAction.mockResolvedValue({
    changes: [{ path: `/a/${payload}`, op: 'add', after: payload }],
    warnings: [payload],
    blockers: [],
  });
  const dialog = await open(runner, item, { preview: true });
  const result = await within(dialog).findByRole('region', { name: 'Preview' });
  expect(result.querySelector('img')).toBeNull();
  expect(within(result).getAllByText(payload, { exact: false }).length).toBeGreaterThan(0);
});
