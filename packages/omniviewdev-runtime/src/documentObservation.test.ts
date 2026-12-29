import { expect, it, vi } from 'vitest';

it('samples only the authenticated mounted tree, keeping its own boot generation across requests', async () => {
  const host = window as Window & { __OMNIVIEW_INSTANCE__?: unknown };
  const previous = host.__OMNIVIEW_INSTANCE__;
  const boot = {
    schemaVersion: 1,
    kind: 'development',
    displayName: 'Dev',
    instanceID: 'dev',
    generation: 'initial',
  };
  host.__OMNIVIEW_INSTANCE__ = boot;
  // Exercise module initialization after host HTML injected its boot identity.
  const { observeDocument } = await import('./documentObservation');
  const root = document.createElement('div');
  root.id = 'root';
  const node = document.createElement('span');
  node.textContent = 'probe';
  root.append(node);
  document.body.append(root);
  const responses: string[] = [];
  const client = {
    Register: async () => ({ windowName: 'browser-3', token: 'private-lease' }),
    Unregister: vi.fn(async () => undefined),
    Respond: async (_id: string, _window: string, payload: string) => {
      responses.push(payload);
    },
  };
  const events = new EventTarget();
  const emit = (windowName: string) =>
    events.dispatchEvent(
      new CustomEvent('request', {
        detail: {
          operation: 'document',
          requestId: 'capture',
          windowName,
          options: { query: 'probe' },
        },
      }),
    );
  const stop = observeDocument(
    client,
    (_, callback) => {
      const receive = (event: Event) => {
        callback({ data: (event as CustomEvent).detail });
      };

      events.addEventListener('request', receive);
      return () => {
        events.removeEventListener('request', receive);
      };
    },
    () => ({
      shell: 'next',
      role: 'workspace',
      plugins: [{ id: 'p', phase: 'error', failureKind: 'missing', error: 'private-detail' }],
    }),
  );
  try {
    await Promise.resolve();
    host.__OMNIVIEW_INSTANCE__ = { ...boot, generation: 'replacement' };
    emit('browser-2');
    expect(responses).toEqual([]);
    emit('browser-3');
    node.dataset.omniviewSourceMarker = 'probe';
    emit('browser-3');
    expect(responses.map((payload) => JSON.parse(payload))).toEqual([
      expect.objectContaining({ markerMounted: false, generation: 'initial' }),
      expect.objectContaining({
        markerMounted: true,
        generation: 'initial',
        plugins: [{ id: 'p', phase: 'error', failureKind: 'missing' }],
      }),
    ]);
    expect(responses.join('')).not.toContain('private-');
    root.remove();
    emit('browser-3');
    expect(responses).toHaveLength(2);
  } finally {
    stop();
    root.remove();
    host.__OMNIVIEW_INSTANCE__ = previous;
  }

  expect(client.Unregister).toHaveBeenCalledWith('private-lease');
});
