import { describe, expect, it, vi } from 'vitest';
import type { Value } from './resource/v2/domain';
import type { PortForwardSessionRequest } from './networker';

const transport = vi.hoisted(() => ({ frames: [] as string[] }));
vi.mock('@wailsio/runtime', () => ({
  Events: { On: vi.fn(() => vi.fn()) },
  Call: {
    ByName: (method: string, ...args: unknown[]) => {
      transport.frames.push(JSON.stringify({ method, args }));
      return Promise.reject(new Error('Transport stopped after serialization'));
    },
  },
  Create: {
    Any: (value: unknown) => value,
    Nullable: (fn: unknown) => fn,
    Map: (_key: unknown, fn: unknown) => fn,
    Array: (fn: unknown) => fn,
  },
}));

import { StartResourcePortForwardingSession } from './networker';

const body: Value = {
  kind: 'map',
  value: {
    nested: {
      kind: 'list',
      value: [
        { kind: 'int64', value: '-9223372036854775808' },
        { kind: 'uint64', value: '18446744073709551615' },
        { kind: 'double', value: -0 },
      ],
    },
  },
};
const reference = {
  address: { provider: 'test', authority: 'cluster', type: 'pods', id: 'pod', scope: [] },
};
const route = { connection: 'connection' };

describe('the port forward call', () => {
  it('serializes a resource target through the real JSON boundary without changing its values', async () => {
    const forwarding: PortForwardSessionRequest = {
      connection_type: 'RESOURCE',
      connection: {
        resource_key: 'pods',
        resource_id: 'pod',
        resource_data: body,
        reference,
        route,
        connection_id: 'connection',
        plugin_id: 'test',
      },
      local_port: 0,
      remote_port: 80,
      protocol: 'TCP',
      labels: { owner: 'pod' },
      params: { target: 'container' },
    };
    await expect(
      StartResourcePortForwardingSession('test', 'connection', forwarding),
    ).rejects.toThrow('Transport stopped after serialization');
    const frame = JSON.parse(transport.frames[transport.frames.length - 1]);
    const sent = JSON.parse(frame.args[frame.args.length - 1]);
    expect(sent.connection.resource_data).toEqual(body);
    expect(Object.is(sent.connection.resource_data.value.nested.value[2].value, -0)).toBe(true);
    expect(sent.connection.reference).toEqual(reference);
    expect(sent.connection.route).toEqual(route);
    expect(sent).toMatchObject({
      labels: forwarding.labels,
      params: forwarding.params,
      protocol: 'TCP',
      remote_port: 80,
    });
  });

  it('preserves static forwarding configuration without a fabricated resource target', async () => {
    const request: PortForwardSessionRequest = {
      connection_type: 'STATIC',
      connection: { address: '127.0.0.1' },
      local_port: 0,
      remote_port: 53,
      protocol: 'UDP',
      labels: { service: 'dns' },
      params: { target: 'local' },
      encryption: { algorithm: 'test-algorithm', key: 'test-key', enabled: true },
    };
    await expect(StartResourcePortForwardingSession('test', 'connection', request)).rejects.toThrow(
      'Transport stopped after serialization',
    );
    const frame = JSON.parse(transport.frames[transport.frames.length - 1]);
    const payload = JSON.parse(frame.args[frame.args.length - 1]);
    expect(payload).toEqual(request);
    expect(payload.connection).not.toHaveProperty('resource_data');
    expect(payload.connection).not.toHaveProperty('reference');
    expect(payload.connection).not.toHaveProperty('route');
  });
});
