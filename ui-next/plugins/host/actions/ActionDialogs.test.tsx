import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { Value } from '@omniviewdev/runtime/ui/v2';
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import { NoticesProvider } from '../../../shell/notices/context';
import type { NoticesBindings } from '../../../shell/notices/host';
import { installDialog } from '../../../shell/palette/testing';
import { ConnectionNames } from '../../../shell/connections/connectionName';
import { ActionDialogs } from './ActionDialogs';
import { createActionRunner, triggerAction } from './run';
import type { ActionStore } from './store';
import type { ActionItemV1 } from './types';

const native = vi.hoisted(() => ({ callHostAction: vi.fn(), startResourceAction: vi.fn() }));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  ...native,
}));

// The part that draws a dialog is loaded before the tests: what they time is the dialog, not the loading of the part.
beforeAll(async () => {
  await import('./ActionDialog');
});
beforeAll(installDialog);
beforeEach(() => vi.resetAllMocks());
afterEach(cleanup);

function setup(names?: ConnectionNames, notices: NoticesBindings | null = null) {
  const store: ActionStore = {
    current: () => true,
    subscribe: () => () => undefined,
    snapshot: () => 0,
    items: () => [],
    retain: () => () => undefined,
    invalidate: () => undefined,
    reread: () => undefined,
    refreshAfterReset: () => undefined,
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
  render(
    <QueryClientProvider client={new QueryClient()}>
      <NoticesProvider notices={notices}>
        <ActionDialogs runner={runner} names={names} />
      </NoticesProvider>
    </QueryClientProvider>,
  );
  const action: ActionItemV1 = {
    ref: { action: 'preview', target: { pluginID: 'fixture', route: { connection: '' } } },
    descriptor: {
      id: 'preview',
      label: 'Preview',
      description: '',
      icon: '',
      scope: 'plugin',
      streaming: false,
      effect: 'read',
      outputSchema: { type: 'object' },
    },
  };
  return { runner, action };
}

it('brings the open question to the front at a second press, which says nothing', async () => {
  const { runner, action } = setup();
  native.callHostAction.mockImplementation(
    async ({
      approval,
    }: {
      readonly approval: { readonly ask: (question: Record<string, unknown>) => Promise<boolean> };
    }) => {
      await approval.ask({ id: 'q-1', title: 'Reveal it?', label: 'Reveal' });
      return { kind: 'null' };
    },
  );
  const confirmed: ActionItemV1 = {
    ...action,
    descriptor: { ...action.descriptor, confirmation: { title: 'Reveal it?', label: 'Reveal' } },
  };
  act(() => {
    triggerAction(runner, confirmed);
  });
  const dialog = await screen.findByRole('dialog', { name: 'Reveal it?' });
  // A sheet that was open before the question stands under it, with a Cancel of its own.
  const under = document.createElement('dialog');
  under.open = true;
  under.innerHTML = '<button data-ov-part="cancel">Cancel the sheet</button>';
  document.body.prepend(under);
  (document.activeElement as HTMLElement | null)?.blur();
  await act(async () => {
    triggerAction(runner, confirmed);
  });
  expect(document.activeElement).toBe(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(screen.getAllByRole('dialog')).toHaveLength(2);
  under.remove();
  act(() => {
    runner.dispose();
  });
});

it('does not take a press for a question of the host’s window that no record lets it raise', async () => {
  const { runner, action } = setup();
  const asked = vi.fn();
  native.callHostAction.mockImplementation(
    async ({
      approval,
    }: {
      readonly approval: { readonly ask: (question: Record<string, unknown>) => Promise<boolean> };
    }) => {
      asked(await approval.ask({ id: 'q-1', title: 'Reveal it?', label: 'Reveal', apart: true }));
      return new Promise<never>(() => undefined);
    },
  );
  const confirmed: ActionItemV1 = {
    ...action,
    descriptor: { ...action.descriptor, confirmation: { title: 'Reveal it?', label: 'Reveal' } },
  };
  act(() => {
    triggerAction(runner, confirmed);
  });
  await vi.waitFor(() => {
    expect(asked).toHaveBeenCalled();
  });
  // With nothing to bring forward, a press is not swallowed: who made it is told that the window is busy, as before.
  expect(runner.busy()).toBe(true);
  expect(runner.front()).toBe(false);
  act(() => {
    runner.dispose();
  });
});

it('renders caller output as inert text and removes it when dismissed', async () => {
  const { runner, action } = setup();
  const payload = '<img src=x onerror=alert(1)>';
  native.callHostAction.mockResolvedValue({
    kind: 'map',
    value: { sample: { kind: 'string', value: payload } },
  });
  await act(async () => runner.runAction(action));
  const dialog = screen.getByRole('dialog', { name: 'Preview' });
  expect(within(dialog).getByText(payload)).toBeVisible();
  expect(dialog.querySelector('img')).toBeNull();
  fireEvent.click(within(dialog).getByRole('button', { name: 'Done' }));
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(screen.queryByText(payload, { exact: false })).toBeNull();
  runner.dispose();
});

it('shows no dialog while the host handles confirmation, only pending state on the action', async () => {
  const { runner, action } = setup();
  const pending = Promise.withResolvers<Value>();
  native.callHostAction.mockReturnValue(pending.promise);
  const confirmed: ActionItemV1 = {
    ...action,
    descriptor: {
      ...action.descriptor,
      confirmation: { title: 'Reveal restricted answer?', label: 'Reveal' },
    },
  };
  act(() => {
    triggerAction(runner, confirmed);
  });
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(screen.queryByText('Waiting for the host.')).toBeNull();
  expect(screen.queryByText('Reveal restricted answer?')).toBeNull();
  expect(runner.pending(confirmed)).toBe(true);
  await act(async () => {
    pending.resolve({ kind: 'null' });
  });
  expect(runner.pending(confirmed)).toBe(false);
  expect(screen.getByRole('dialog', { name: 'Preview' })).toBeVisible();
  act(() => {
    runner.dispose();
  });
});

it('shows fixed failure text without an inline retry or provider detail', async () => {
  const { runner, action } = setup();
  native.callHostAction.mockRejectedValue(new Error('failed with private value'));
  await act(async () => {
    triggerAction(runner, action);
  });
  const dialog = screen.getByRole('dialog', { name: 'Preview failed' });
  expect(within(dialog).getByRole('alert')).toHaveTextContent('The action could not be completed.');
  expect(within(dialog).queryByText(/private value/)).toBeNull();
  expect(within(dialog).queryByRole('button', { name: 'Retry' })).toBeNull();
  act(() => {
    runner.dispose();
  });
});

it('draws a result of plain values as named facts, and an absent one as absent', async () => {
  const { runner, action } = setup();
  native.callHostAction.mockResolvedValue({
    kind: 'map',
    value: { currentReplicas: { kind: 'int64', value: '3' }, note: { kind: 'null' } },
  });
  await act(async () => runner.runAction(action));
  const dialog = screen.getByRole('dialog', { name: 'Preview' });
  expect(within(dialog).getByText('Current replicas')).toBeVisible();
  expect(within(dialog).getByText('3')).toBeVisible();
  expect(within(dialog).getByLabelText('No note')).toBeInTheDocument();
  expect(dialog.querySelector('pre')).toBeNull();
});

it('says which action failed and on what', async () => {
  const { runner, action } = setup();
  const reference = {
    address: { provider: 'fixture', authority: 'a', type: 'gadgets', scope: [], id: 'pump' },
    incarnation: '1',
  };
  native.callHostAction.mockRejectedValue(new Error('refused'));
  await act(async () => {
    await runner
      .runAction({
        ...action,
        descriptor: { ...action.descriptor, label: 'Inspect' },
        ref: {
          action: action.ref.action,
          target: { pluginID: 'fixture', route: { connection: 'north' }, reference },
        },
      })
      .catch(() => undefined);
  });
  const dialog = screen.getByRole('dialog', { name: 'Inspect pump failed' });
  expect(within(dialog).getByRole('alert')).toHaveTextContent('The action could not be completed.');
});

it.each(['result', 'failure'] as const)(
  'reads where the action ran as part of the description of its %s',
  async (kind) => {
    const names = new ConnectionNames();
    names.learn('fixture', 'c-1', 'North lab');
    const { runner, action } = setup(names);
    if (kind === 'result') {
      native.callHostAction.mockResolvedValue({ kind: 'null' });
    } else {
      native.callHostAction.mockRejectedValue(new Error('refused'));
    }

    await act(async () => {
      await runner
        .runAction({
          ...action,
          ref: { ...action.ref, target: { pluginID: 'fixture', route: { connection: 'c-1' } } },
        })
        .catch(() => undefined);
    });
    expect(screen.getByRole('dialog')).toHaveAccessibleDescription(/North lab/);
  },
);

it('keeps the lines of a text in a result, says an empty one is empty, and keys that read alike as they are', async () => {
  const { runner, action } = setup();
  native.callHostAction.mockResolvedValue({
    kind: 'map',
    value: {
      note: { kind: 'string', value: 'one\ntwo' },
      blank: { kind: 'string', value: '' },
      a_b: { kind: 'bool', value: true },
      aB: { kind: 'bool', value: false },
    },
  });
  await act(async () => runner.runAction(action));
  const dialog = screen.getByRole('dialog', { name: 'Preview' });
  expect(
    within(dialog).getByText(
      (_, element) => element?.textContent === 'one\ntwo' && element.children.length === 0,
    ),
  ).toBeVisible();
  expect(within(dialog).getByText('Empty')).toBeVisible();
  expect(within(dialog).queryByLabelText('No blank')).toBeNull();
  expect(within(dialog).getByText('a_b')).toBeVisible();
  expect(within(dialog).getByText('aB')).toBeVisible();
});

it('draws a tab in a result as the space it stands for', async () => {
  const { runner, action } = setup();
  native.callHostAction.mockResolvedValue({
    kind: 'map',
    value: { row: { kind: 'string', value: 'a\tb' } },
  });
  await act(async () => runner.runAction(action));
  expect(within(screen.getByRole('dialog', { name: 'Preview' })).getByText('a b')).toBeVisible();
});

it('says a result with nothing to show in a quiet notice, and opens no dialog', async () => {
  const notify = vi.fn();
  const bindings = { store: { notify } } as unknown as NoticesBindings;
  const { runner, action } = setup(undefined, bindings);
  native.callHostAction.mockResolvedValue({ kind: 'null' });
  await act(async () => runner.runAction(action));
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(notify).toHaveBeenCalledExactlyOnceWith(
    expect.objectContaining({
      title: 'The action finished.',
      detail: 'Preview',
      severity: 'success',
    }),
  );
  runner.dispose();
});
