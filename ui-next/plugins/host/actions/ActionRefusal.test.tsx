import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { afterEach, beforeAll, beforeEach, expect, it, onTestFinished, vi } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import { ActionDialogs } from './ActionDialogs';
// The form is a chunk of its own: loaded here, its first load is not part of the first test that draws it.
import './ActionParameters';
import type { Approval } from '../../../../packages/omniviewdev-runtime/src/action/host';
import type { Runs } from './firstAnswer';
import { createActionRunner, triggerAction } from './run';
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
});
afterEach(cleanup);

const resize: ActionDescriptor = {
  id: 'resize',
  label: 'Resize',
  description: '',
  icon: '',
  scope: 'plugin',
  streaming: false,
  effect: 'write',
  preview: 'dryRun',
  paramsSchema: {
    type: 'object',
    additionalProperties: false,
    required: ['copies'],
    properties: {
      copies: { type: 'integer' },
      options: {
        type: 'object',
        additionalProperties: false,
        properties: { note: { type: 'string' } },
      },
      nothing: { type: 'object', additionalProperties: false },
    },
  },
};
const lookup: ActionDescriptor = {
  id: 'lookup',
  label: 'Look up',
  description: '',
  icon: '',
  scope: 'plugin',
  streaming: false,
  effect: 'read',
  paramsSchema: {
    type: 'object',
    additionalProperties: false,
    required: ['name'],
    properties: { name: { type: 'string' } },
  },
};

/** What the host's binding sends for a refused input: the public problem as the error's JSON. */
const refused = (fields: Record<string, string>, code = 'INVALID_REQUEST') =>
  new Error(
    JSON.stringify({
      type: 'omniview:validation',
      title: 'Invalid request',
      status: 400,
      code,
      detail: 'The request is invalid.',
      fields,
    }),
  );

async function open(descriptor: ActionDescriptor, runs?: Runs) {
  const item: ActionItemV1 = {
    ref: { action: descriptor.id, target: { pluginID: 'fixture', route: { connection: '' } } },
    descriptor,
  };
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
  const runner = createActionRunner(store, undefined, true, runs, () => undefined);
  onTestFinished(runner.dispose);
  render(<ActionDialogs runner={runner} pluginName={() => 'Fixture Tools'} />);
  await act(async () => {
    triggerAction(runner, item);
  });
  return {
    store,
    user: userEvent.setup(),
    form: () => screen.getByRole('dialog', { name: descriptor.label }),
  };
}

it('marks the drawn fields a refused preview names, counts the places it does not draw, and moves neither a value nor the focus', async () => {
  native.previewAction.mockRejectedValue(
    refused({
      '/copies': '<b>Too many.</b>',
      '/options/note': 'Say why.',
      '/secret-elsewhere': 'x',
      '/copies/0': 'x',
      '/nothing': 'x',
      '/options/note/deeper': 'x',
    }),
  );
  const { user, form } = await open(resize);
  await user.type(within(form()).getByRole('spinbutton', { name: 'Copies' }), '40');
  await user.click(within(form()).getByRole('button', { name: 'Preview' }));

  const copies = within(form()).getByRole('spinbutton', { name: 'Copies' });
  expect(copies).toHaveAttribute('aria-invalid', 'true');
  expect(copies).toHaveAccessibleDescription('Error:Fixture Tools says: “<b>Too many.</b>”');
  expect(copies).toHaveValue('40');
  expect(within(form()).getByRole('textbox', { name: 'Note' })).toHaveAccessibleDescription(
    'Error:Fixture Tools says: “Say why.”',
  );
  expect(
    within(form()).getByText(/4 further problems from the plugin match no field here\./),
  ).toBeInTheDocument();
  expect(form().textContent).not.toMatch(/secret-elsewhere|copies\/0|\/nothing|deeper/);
  expect(form().querySelector('b')).toBeNull();
  // The focus goes where any answer to a preview takes it, not to a field the plugin named.
  expect(within(form()).getByRole('region', { name: 'Preview' })).toHaveFocus();

  await user.type(copies, '1');

  expect(copies).not.toHaveAttribute('aria-invalid', 'true');
  expect(within(form()).queryByText(/further problem/)).toBeNull();
});

it('opens the form again with what was typed when a run that answers the window refuses fields, and runs the corrected input', async () => {
  native.callHostAction
    .mockRejectedValueOnce(refused({ '/name': 'Use lower case.' }))
    .mockResolvedValueOnce(undefined);
  const { user, form } = await open(lookup);
  await user.type(within(form()).getByRole('textbox', { name: 'Name' }), 'Loud');

  await user.click(within(form()).getByRole('button', { name: /^(Resize|Look up)$/ }));

  const name = within(form()).getByRole('textbox', { name: 'Name' });
  expect(name).toHaveValue('Loud');
  expect(name).toHaveAccessibleDescription('Error:Fixture Tools says: “Use lower case.”');
  expect(within(form()).getByRole('alert')).toHaveTextContent('The request was not accepted.');

  await user.clear(name);
  await user.type(name, 'quiet');
  await user.click(within(form()).getByRole('button', { name: /^(Resize|Look up)$/ }));

  expect(native.callHostAction).toHaveBeenCalledTimes(2);
  expect(native.callHostAction.mock.lastCall?.[0].request.input).toEqual({
    kind: 'map',
    value: { name: { kind: 'string', value: 'quiet' } },
  });
  expect(await screen.findByRole('dialog', { name: 'Look up' })).toBeInTheDocument();
});

const denied = () =>
  new Error(
    JSON.stringify({
      type: 'omniview:resource/forbidden',
      title: 'Access denied',
      status: 403,
      detail: 'The operation is not permitted.',
      code: 'FORBIDDEN',
      notDispatched: true,
      providerAccess: { reason: 'Your role cannot do this.', denied: 1, targets: 1 },
    }),
  );

it.each([
  ['a write', resize, 'startResourceAction', 'spinbutton', 'Copies', '40'],
  ['a run that answers the window', lookup, 'callHostAction', 'textbox', 'Name', 'Loud'],
] as const)(
  'keeps the form of %s that the plugin does not allow, with what was typed and why, until the person closes it',
  async (_what, descriptor, call, role, field, typed) => {
    native[call].mockRejectedValue(denied());
    const { user, form } = await open(descriptor);
    await user.type(within(form()).getByRole(role, { name: field }), typed);
    const send = () => within(form()).getByRole('button', { name: descriptor.label });

    // The second press is refused as the first one was.
    for (const times of [1, 2]) {
      await user.click(send());
      expect(native[call]).toHaveBeenCalledTimes(times);
      expect(within(form()).getByRole(role, { name: field })).toHaveValue(typed);
      expect(form()).toHaveTextContent(
        'The action was not run. fixture says: “Your role cannot do this.”',
      );
      expect(send()).toBeEnabled();
    }

    await user.click(within(form()).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  },
);

it('goes back to what was typed last when the server refuses what followed a denial', async () => {
  const question = { id: 'q', title: 'Resize it?', label: 'Yes, resize', destructive: false };
  const answers = [
    async () => Promise.reject(denied()),
    async () => ({
      id: 'run',
      revision: 1,
      presentation: { message: 'The server said no.' },
      refused: true,
      task: { state: 'failed' },
    }),
  ];
  native.startResourceAction.mockImplementation(
    async (_request: unknown, _observe: unknown, approval: Approval) => {
      await approval.ask(question);
      return answers.shift()!();
    },
  );
  const { user, form } = await open(resize, {
    subscribe: () => () => undefined,
    getSnapshot: () => [],
    getError: () => undefined,
  });
  for (const [typed, why] of [
    ['11', 'Your role cannot do this.'],
    ['22', 'The server said no.'],
  ]) {
    const copies = within(form()).getByRole('spinbutton', { name: 'Copies' });
    await user.clear(copies);
    await user.type(copies, typed);
    await user.click(within(form()).getByRole('button', { name: 'Resize' }));
    await user.click(await screen.findByRole('button', { name: 'Yes, resize' }));
    expect(await screen.findByText(new RegExp(why))).toBeInTheDocument();
    expect(within(form()).getByRole('spinbutton', { name: 'Copies' })).toHaveValue(typed);
  }
});

it('refreshes the catalog and says so, and reopens no stale form, when a run that refuses fields says the actions changed', async () => {
  // As the real call does, the host is told of the send before it refuses.
  native.callHostAction.mockImplementationOnce(async ({ current }: { current: () => boolean }) => {
    current();
    throw refused({ '/name': 'Gone.' }, 'RESET_REQUIRED');
  });
  const { user, form, store } = await open(lookup);
  await user.type(within(form()).getByRole('textbox', { name: 'Name' }), 'x');

  await user.click(within(form()).getByRole('button', { name: /^(Resize|Look up)$/ }));

  expect(screen.queryByRole('dialog', { name: 'Look up' })).toBeNull();
  expect(await screen.findByRole('dialog', { name: / failed$/ })).toHaveTextContent(
    'The available actions changed.',
  );
  expect(store.refreshAfterReset).toHaveBeenCalledOnce();
});

it('marks no field of a preview that says the actions changed', async () => {
  native.previewAction.mockRejectedValue(refused({ '/copies': 'Gone.' }, 'RESET_REQUIRED'));
  const { user, form, store } = await open(resize);
  await user.type(within(form()).getByRole('spinbutton', { name: 'Copies' }), '4');

  await user.click(within(form()).getByRole('button', { name: 'Preview' }));

  expect(within(form()).getByRole('spinbutton', { name: 'Copies' })).not.toHaveAttribute(
    'aria-invalid',
    'true',
  );
  expect(within(form()).queryByText(/was not accepted/)).toBeNull();
  expect(store.refreshAfterReset).toHaveBeenCalledOnce();
});

it('takes the marks of an earlier preview away when the same input is previewed again and answered', async () => {
  native.previewAction
    .mockRejectedValueOnce(refused({ '/copies': 'Busy.', '/gone': 'x' }))
    .mockResolvedValueOnce({ changes: [], warnings: [], blockers: [] });
  const { user, form } = await open(resize);
  await user.type(within(form()).getByRole('spinbutton', { name: 'Copies' }), '4');
  await user.click(within(form()).getByRole('button', { name: 'Preview' }));
  expect(within(form()).getByRole('spinbutton', { name: 'Copies' })).toHaveAttribute(
    'aria-invalid',
    'true',
  );

  await user.click(within(form()).getByRole('button', { name: 'Preview' }));

  expect(native.previewAction).toHaveBeenCalledTimes(2);
  expect(within(form()).getByRole('spinbutton', { name: 'Copies' })).not.toHaveAttribute(
    'aria-invalid',
    'true',
  );
  expect(within(form()).queryByText(/was not accepted/)).toBeNull();
  expect(within(form()).getByRole('button', { name: /^(Resize|Look up)$/ })).not.toHaveAttribute(
    'aria-disabled',
    'true',
  );
});

it('keeps no mark of an earlier preview once the answer for the same input, edited while it ran, is accepted', async () => {
  const answered = Promise.withResolvers<unknown>();
  native.previewAction
    .mockRejectedValueOnce(refused({ '/copies': 'Busy.' }))
    .mockReturnValueOnce(answered.promise);
  const { user, form } = await open(resize);
  await user.type(within(form()).getByRole('spinbutton', { name: 'Copies' }), '4');
  await user.click(within(form()).getByRole('button', { name: 'Preview' }));
  await user.click(within(form()).getByRole('button', { name: 'Preview' }));

  // The space changes nothing that is sent, so the question still stands.
  await user.type(within(form()).getByRole('spinbutton', { name: 'Copies' }), ' ');
  await act(async () => {
    answered.resolve({ changes: [], warnings: [], blockers: [] });
  });

  expect(native.previewAction).toHaveBeenCalledTimes(2);
  expect(within(form()).getByRole('spinbutton', { name: 'Copies' })).not.toHaveAttribute(
    'aria-invalid',
    'true',
  );
  expect(within(form()).queryByText(/was not accepted/)).toBeNull();
});

it('says the run failed, as before, when the refusal names no field', async () => {
  native.callHostAction.mockRejectedValueOnce(refused({}));
  const { user, form } = await open(lookup);
  await user.type(within(form()).getByRole('textbox', { name: 'Name' }), 'x');

  await user.click(within(form()).getByRole('button', { name: /^(Resize|Look up)$/ }));

  expect(await screen.findByRole('dialog', { name: / failed$/ })).toBeInTheDocument();
});
