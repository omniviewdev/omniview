// @vitest-environment jsdom
import React from 'react';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type * as Runtime from '@omniviewdev/runtime';
import type { ActionDescriptor, ActivityAction, ActivityRecord, Value } from '@omniviewdev/runtime';
import type { ResourceClient } from '@omniviewdev/runtime/api';
import { ActivityActionSurfaces } from './ActivityActionSurfaces';

const native = vi.hoisted(() => ({
  ready: vi.fn(),
  getAction: vi.fn(),
  start: vi.fn(),
  action: vi.fn(),
  stream: vi.fn(),
  listen: vi.fn(),
  attach: vi.fn(),
  cancel: vi.fn(),
}));
const request: Runtime.ResourceActionProposal = {
  action: 'resize',
  route: { connection: 'local-vms' },
  reference: {
    address: { provider: 'local', authority: 'vm', type: 'vm', id: 'worker-03', scope: [] },
    incarnation: 'vm-generation-1',
  },
  input: { kind: 'map', value: { capacity: { kind: 'int64', value: '120' } } },
};
const action: ActivityAction = {
  id: 'resize',
  kind: 'resource-action',
  label: 'Expand disk',
  intent: { pluginID: 'virtualization', request },
};
const record: ActivityRecord = {
  id: 'disk-alert',
  revision: 1,
  kind: 'alert',
  severity: 'warning',
  source: {},
  createdAt: '2026-11-03T00:00:00Z',
  updatedAt: '2026-11-03T00:00:00Z',
  presentation: { title: 'Low disk', actions: [action] },
  visibility: { collapsed: true, toastDismissed: true, read: false },
  alert: { key: 'disk', state: 'firing', occurrences: 1 },
};
vi.mock('@omniviewdev/runtime', async (importOriginal) => ({
  ...(await importOriginal<typeof Runtime>()),
  useActivityActions: () => ({ startResourceAction: native.start }),
  withConnectionReady: native.ready,
  ActivitySurfaces: ({
    onAction,
  }: {
    onAction: (action: ActivityAction, record: ActivityRecord) => Promise<void>;
  }) => (
    <button
      onClick={() => {
        void onAction(action, record);
      }}
    >
      Review resize
    </button>
  ),
}));
vi.mock('@omniviewdev/runtime/api', () => ({
  ResourceClient: {
    GetAction: native.getAction,
    Action: native.action,
    StreamAction: native.stream,
    ListenStreamAction: native.listen,
    AttachStreamAction: native.attach,
    CancelStreamAction: native.cancel,
  },
}));

function descriptor(destructive = false): ActionDescriptor {
  return {
    id: 'resize',
    label: 'Expand disk',
    description: '',
    icon: '',
    scope: 'instance',
    streaming: true,
    effect: destructive ? 'destructive' : 'write',
    confirmation: destructive ? {
      title: 'Replace the disk of {name}?',
      message: 'Replacing the disk of {name} discards existing data.',
      label: 'Replace disk',
    } : undefined,
    paramsSchema: {
      type: 'object',
      properties: {
        capacity: { type: 'integer', minimum: '81' },
        ...(destructive ? { reason: { type: 'string' as const } } : {}),
      },
      required: destructive ? ['capacity', 'reason'] : ['capacity'],
    },
  };
}

const result: Value = { kind: 'string', value: 'private read result' };
const complete: ResourceClient.ActionSnapshot = {
  sequence: 2, terminal: true, event: { type: 'complete', data: result },
};

async function reviewRead(streaming = false) {
  native.getAction.mockResolvedValue({ ...descriptor(), effect: 'read', streaming });
  fireEvent.click(screen.getByText('Review resize'));
  return screen.findByRole<HTMLButtonElement>('button', { name: 'Expand disk' });
}

beforeEach(() => {
  vi.resetAllMocks();
  native.ready.mockImplementation(async (_plugin: string, _connection: string, run: () => Promise<unknown>) => run());
  native.getAction.mockResolvedValue(descriptor());
  native.start.mockResolvedValue({ ...record, id: 'resize-task', kind: 'task' });
  native.action.mockResolvedValue(result);
  native.stream.mockResolvedValue('read-stream');
  native.listen.mockReturnValue(vi.fn());
  native.cancel.mockResolvedValue(undefined);
});
afterEach(cleanup);

it('requires fresh parameter review after descriptor drift and never auto-replays the mutation', async () => {
  native.start.mockRejectedValueOnce({
    type: 'omniview:resource/reset-required',
    status: 409,
    title: 'Action changed',
    detail: 'Review the updated action.',
    code: 'RESET_REQUIRED',
    recovery: 'refreshContract',
  });
  render(<ActivityActionSurfaces />);
  fireEvent.click(screen.getByText('Review resize'));
  const submit = await screen.findByRole<HTMLButtonElement>('button', { name: 'Expand disk' });
  fireEvent.click(submit);
  await screen.findByText('Review the updated action.');
  expect(submit.disabled).toBe(true);
  native.getAction.mockResolvedValue(descriptor(true));
  fireEvent.click(screen.getByText('Review updated action'));
  const reason = await screen.findByLabelText('reason *');
  expect(screen.getByRole('alert').textContent).toBe('Replacing the disk of worker-03 discards existing data.');
  expect(native.start).toHaveBeenCalledTimes(1);
  fireEvent.change(reason, { target: { value: 'Capacity alert reviewed' } });
  fireEvent.click(screen.getByRole('button', { name: 'Continue to confirmation' }));
  await waitFor(() => {
    expect(screen.queryByRole('dialog')).toBeNull(); 
  });
  expect(native.start).toHaveBeenCalledTimes(2);
});

it('hands a reviewed read to the host for any required confirmation', async () => {
  const read: ActionDescriptor = {
    ...descriptor(),
    effect: 'read',
    streaming: false,
    confirmation: {
      title: 'Read {name}?',
      message: 'This displays the current capacity of {name}.',
      label: 'Read capacity',
    },
  };
  native.getAction.mockResolvedValue(read);
  render(<ActivityActionSurfaces />);
  fireEvent.click(screen.getByText('Review resize'));
  await screen.findByRole('dialog', { name: 'Expand disk' });
  expect(native.getAction).toHaveBeenCalledExactlyOnceWith('virtualization', request.route, 'vm', 'resize');
  expect(screen.getByText('This displays the current capacity of worker-03.')).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Read capacity' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(native.action).not.toHaveBeenCalled();
  expect(native.start).not.toHaveBeenCalled();

  fireEvent.click(screen.getByText('Review resize'));
  fireEvent.click(await screen.findByRole('button', { name: 'Continue to confirmation' }));
  await waitFor(() => {
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  expect(native.action).toHaveBeenCalledExactlyOnceWith('virtualization', { ...request, expectedDescriptor: read });
  expect(native.stream).not.toHaveBeenCalled();
  expect(native.start).not.toHaveBeenCalled();
  expect(screen.queryByText(result.value)).toBeNull();
});

it('shows a native consent refusal without retrying or starting another action lane', async () => {
  native.getAction.mockResolvedValue(descriptor(true));
  native.start.mockRejectedValueOnce(new Error(JSON.stringify({
    type: 'omniview:resource/forbidden', status: 403, code: 'FORBIDDEN',
    title: 'Access denied', detail: 'The operation is not permitted.', recovery: 'none',
  })));
  render(<ActivityActionSurfaces />);
  fireEvent.click(screen.getByText('Review resize'));
  fireEvent.change(await screen.findByLabelText('reason *'), { target: { value: 'Capacity reviewed' } });
  fireEvent.click(screen.getByRole('button', { name: 'Continue to confirmation' }));

  await screen.findByText('The operation is not permitted.');
  expect(native.start).toHaveBeenCalledOnce();
  expect(native.action).not.toHaveBeenCalled();
  expect(native.stream).not.toHaveBeenCalled();
});

it('does not dispatch a read when readiness refuses the connection', async () => {
  render(<ActivityActionSurfaces />);
  const submit = await reviewRead();
  native.ready.mockRejectedValueOnce({
    code: 'CONNECTION_ERROR', title: 'Connection not ready', message: 'Connect before continuing.',
  });

  fireEvent.click(submit);
  await screen.findByText('Connect before continuing.');

  expect(native.action).not.toHaveBeenCalled();
  expect(native.stream).not.toHaveBeenCalled();
  expect(native.start).not.toHaveBeenCalled();
});

it('does not send a read if the surface unmounts during readiness', async () => {
  const { unmount } = render(<ActivityActionSurfaces />);
  const submit = await reviewRead();
  const ready = Promise.withResolvers<void>();
  const checked = Promise.withResolvers<void>();
  native.ready.mockImplementationOnce(async (_plugin, _connection, run: () => Promise<unknown>) => {
    await ready.promise;
    try {
      return await run();
    } finally {
      checked.resolve();
    }
  });

  fireEvent.click(submit);
  unmount();
  ready.resolve();
  await checked.promise;

  expect(native.action).not.toHaveBeenCalled();
  expect(native.start).not.toHaveBeenCalled();
});

it('shows a finite read failure and never retries it or creates a task', async () => {
  native.action.mockRejectedValueOnce({
    code: 'INVALID_REQUEST', title: 'Read refused', message: 'The selected disk is not readable.',
  });
  render(<ActivityActionSurfaces />);

  fireEvent.click(await reviewRead());
  await screen.findByText('The selected disk is not readable.');

  expect(native.action).toHaveBeenCalledOnce();
  expect(native.start).not.toHaveBeenCalled();
});

it('disables Cancel while a stale read descriptor is refreshing', async () => {
  const refreshed = Promise.withResolvers<ActionDescriptor>();
  native.action.mockRejectedValueOnce({
    code: 'RESET_REQUIRED', title: 'Read changed', message: 'Review the updated action.',
  });
  render(<ActivityActionSurfaces />);

  fireEvent.click(await reviewRead());
  await screen.findByText('Review the updated action.');
  native.getAction.mockReturnValueOnce(refreshed.promise);

  const cancel = screen.getByRole<HTMLButtonElement>('button', { name: 'Cancel' });
  expect(cancel.disabled).toBe(false);
  fireEvent.click(screen.getByRole('button', { name: 'Review updated action' }));
  expect(cancel.disabled).toBe(true);

  await act(async () => {
    refreshed.resolve({ ...descriptor(), effect: 'read', streaming: false });
  });
  expect(cancel.disabled).toBe(false);
  fireEvent.click(cancel);
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(native.action).toHaveBeenCalledOnce();
  expect(native.start).not.toHaveBeenCalled();
});

it('cancels an in-flight finite read on unmount', async () => {
  const reply = Promise.withResolvers<Value>();
  const cancel = vi.fn<() => Promise<void>>().mockResolvedValue(undefined);
  native.action.mockReturnValueOnce(Object.assign(reply.promise, { cancel }));
  const { unmount } = render(<ActivityActionSurfaces />);

  fireEvent.click(await reviewRead());
  await waitFor(() => {
    expect(native.action).toHaveBeenCalledOnce();
  });
  unmount();

  expect(cancel).toHaveBeenCalledOnce();
  expect(native.start).not.toHaveBeenCalled();
  reply.resolve(result);
});

it('cancels a pending finite read from review without closing a later review', async () => {
  const reply = Promise.withResolvers<Value>();
  const cancel = vi.fn<() => Promise<void>>().mockResolvedValue(undefined);
  native.action.mockReturnValueOnce(Object.assign(reply.promise, { cancel }));
  render(<ActivityActionSurfaces />);

  fireEvent.click(await reviewRead());
  const cancelRead = screen.getByRole<HTMLButtonElement>('button', { name: 'Cancel' });
  expect(cancelRead.disabled).toBe(false);
  fireEvent.click(cancelRead);

  expect(cancel).toHaveBeenCalledOnce();
  expect(screen.queryByRole('dialog')).toBeNull();

  await reviewRead();
  await act(async () => {
    reply.resolve(result);
  });
  expect(screen.getByRole('dialog')).toBeTruthy();
  expect(native.start).not.toHaveBeenCalled();
});

it('observes a streamed read through completion, then releases its result', async () => {
  const listener = Promise.withResolvers<(snapshot: ResourceClient.ActionSnapshot) => void>();
  const unsubscribe = vi.fn();
  native.listen.mockImplementationOnce((_handle, receive) => {
    listener.resolve(receive);
    return unsubscribe;
  });
  native.attach.mockResolvedValueOnce({
    sequence: 1, terminal: false, event: { type: 'progress' },
  });
  render(<ActivityActionSurfaces />);

  const submit = await reviewRead(true);
  fireEvent.click(submit);
  const receive = await listener.promise;
  expect(native.attach).toHaveBeenCalledExactlyOnceWith('read-stream');
  expect(native.listen.mock.invocationCallOrder[0]).toBeLessThan(native.attach.mock.invocationCallOrder[0]);
  expect(submit.disabled).toBe(true);

  act(() => {
    receive(complete);
  });
  await waitFor(() => {
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  expect(native.stream).toHaveBeenCalledExactlyOnceWith('virtualization', {
    ...request, expectedDescriptor: { ...descriptor(), effect: 'read', streaming: true },
  });
  expect(unsubscribe).toHaveBeenCalledOnce();
  expect(native.cancel).toHaveBeenCalledExactlyOnceWith('read-stream');
  expect(native.action).not.toHaveBeenCalled();
  expect(native.start).not.toHaveBeenCalled();
  expect(screen.queryByText(result.value)).toBeNull();
});

it('handles a read stream already failed at attach, without replaying it', async () => {
  const unsubscribe = vi.fn();
  native.listen.mockReturnValueOnce(unsubscribe);
  native.attach.mockResolvedValueOnce({
    sequence: 1,
    terminal: true,
    event: {
      type: 'error',
      error: { code: 'INVALID_REQUEST', title: 'Read refused', message: 'The disk stopped responding.' },
    },
  });
  render(<ActivityActionSurfaces />);

  fireEvent.click(await reviewRead(true));
  await screen.findByText('The disk stopped responding.');

  expect(unsubscribe).toHaveBeenCalledOnce();
  expect(native.cancel).toHaveBeenCalledExactlyOnceWith('read-stream');
  expect(native.stream).toHaveBeenCalledOnce();
  expect(native.start).not.toHaveBeenCalled();
});

it('releases the review when the stream listener reports a retired handle', async () => {
  const listener = Promise.withResolvers<(snapshot: ResourceClient.ActionSnapshot) => void>();
  const unsubscribe = vi.fn();
  native.listen.mockImplementationOnce((_handle, receive) => {
    listener.resolve(receive);
    return unsubscribe;
  });
  native.attach.mockResolvedValueOnce({ sequence: 1, terminal: false, event: { type: 'ready' } });
  render(<ActivityActionSurfaces />);

  const submit = await reviewRead(true);
  fireEvent.click(submit);
  const receive = await listener.promise;
  act(() => {
    receive({
      sequence: 2,
      terminal: true,
      event: {
        type: 'unknown',
        error: {
          type: 'omniview:resource/partial-result', status: 422, title: 'Action outcome unknown',
          detail: 'The host can no longer observe the action outcome.',
        },
      },
    });
  });
  await screen.findByText('The host can no longer observe the action outcome.');

  expect(submit.disabled).toBe(false);
  expect(unsubscribe).toHaveBeenCalledOnce();
  expect(native.cancel).toHaveBeenCalledExactlyOnceWith('read-stream');
  expect(native.stream).toHaveBeenCalledOnce();
});

it('cancels the opening call on unmount and releases a handle that still arrives', async () => {
  const opening = Promise.withResolvers<string>();
  const cancelOpening = vi.fn().mockResolvedValue(undefined);
  native.stream.mockReturnValueOnce(Object.assign(opening.promise, { cancel: cancelOpening }));
  const { unmount } = render(<ActivityActionSurfaces />);

  fireEvent.click(await reviewRead(true));
  await waitFor(() => {
    expect(native.stream).toHaveBeenCalledOnce();
  });
  unmount();
  expect(cancelOpening).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ name: 'AbortError' }));
  opening.resolve('late-stream');

  await waitFor(() => {
    expect(native.cancel).toHaveBeenCalledExactlyOnceWith('late-stream');
  });
  expect(native.attach).not.toHaveBeenCalled();
  expect(native.listen).not.toHaveBeenCalled();
  expect(native.start).not.toHaveBeenCalled();
});

it('closes a pending stream review on Cancel and releases a handle that still arrives', async () => {
  const opening = Promise.withResolvers<string>();
  const cancelOpening = vi.fn().mockResolvedValue(undefined);
  native.stream.mockReturnValueOnce(Object.assign(opening.promise, { cancel: cancelOpening }));
  render(<ActivityActionSurfaces />);

  fireEvent.click(await reviewRead(true));
  await waitFor(() => {
    expect(native.stream).toHaveBeenCalledOnce();
  });
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(cancelOpening).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ name: 'AbortError' }));
  opening.resolve('late-stream');

  await waitFor(() => {
    expect(native.cancel).toHaveBeenCalledExactlyOnceWith('late-stream');
  });
  expect(native.attach).not.toHaveBeenCalled();
  expect(native.start).not.toHaveBeenCalled();
});

it('cancels the native stream call while it is waiting for consent', async () => {
  const opening = CancellablePromise.withResolvers<string>();
  const cancelNative = vi.fn();
  opening.oncancelled = cancelNative;
  native.stream.mockReturnValueOnce(opening.promise);
  const read: ActionDescriptor = {
    ...descriptor(),
    effect: 'read',
    confirmation: { title: 'Read {name}?', message: 'Read the current capacity.', label: 'Read capacity' },
  };
  native.getAction.mockResolvedValueOnce(read);
  render(<ActivityActionSurfaces />);

  fireEvent.click(screen.getByText('Review resize'));
  fireEvent.click(await screen.findByRole('button', { name: 'Continue to confirmation' }));
  await waitFor(() => {
    expect(native.stream).toHaveBeenCalledExactlyOnceWith('virtualization', { ...request, expectedDescriptor: read });
  });
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));

  expect(cancelNative).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ name: 'AbortError' }));
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(native.attach).not.toHaveBeenCalled();
  expect(native.cancel).not.toHaveBeenCalled();
});

it('unsubscribes and cancels a read stream when it unmounts during attach', async () => {
  const attaching = Promise.withResolvers<ResourceClient.ActionSnapshot>();
  const cancelAttach = vi.fn<() => Promise<void>>().mockResolvedValue(undefined);
  const unsubscribe = vi.fn();
  native.listen.mockReturnValueOnce(unsubscribe);
  native.attach.mockReturnValueOnce(Object.assign(attaching.promise, { cancel: cancelAttach }));
  const { unmount } = render(<ActivityActionSurfaces />);

  fireEvent.click(await reviewRead(true));
  await waitFor(() => {
    expect(native.attach).toHaveBeenCalledOnce();
  });
  unmount();

  await waitFor(() => {
    expect(native.cancel).toHaveBeenCalledExactlyOnceWith('read-stream');
  });
  expect(unsubscribe).toHaveBeenCalledOnce();
  expect(cancelAttach).toHaveBeenCalledOnce();
  expect(native.start).not.toHaveBeenCalled();
  attaching.resolve(complete);
});

it('locks submission while admission is pending and does not duplicate a mutation', async () => {
  const admission = Promise.withResolvers<ActivityRecord>();
  native.start.mockReturnValue(admission.promise);
  render(<ActivityActionSurfaces />);
  fireEvent.click(screen.getByText('Review resize'));
  const submit = await screen.findByRole<HTMLButtonElement>('button', { name: 'Expand disk' });
  fireEvent.click(submit);
  fireEvent.click(submit);
  await waitFor(() => {
    expect(submit.disabled).toBe(true); 
  });
  expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Cancel' }).disabled).toBe(true);
  expect(native.start).toHaveBeenCalledTimes(1);
  admission.resolve({ ...record, id: 'accepted-task', kind: 'task' });
  await waitFor(() => {
    expect(screen.queryByRole('dialog')).toBeNull(); 
  });
});
