import { describe, expect, it } from 'vitest';
import { BINDING_VERSION } from './binding';
import { bindingOpenOf, type ConnectionBinding } from './open';

const scope = [{ dimension: 'namespace', match: 'oneOf' as const, values: ['team-a'] }];

describe('what a window asks the host to open for a binding', () => {
  const resources: ConnectionBinding = {
    source: 'resources',
    plugin: 'plugin',
    connection: 'west',
    type: 'core::v1::Pod',
    scope,
  };
  const object: ConnectionBinding = {
    source: 'object',
    plugin: 'plugin',
    subject: {
      route: { connection: 'west' },
      reference: {
        address: { provider: 'api', authority: 'a', type: 'core::v1::Pod', scope: [], id: 'x' },
      },
    },
  };

  it('is the binding as the text of a value, written with the version of the format, and no label, provider or authority: the reader holds no target', () => {
    for (const binding of [resources, object]) {
      const { request } = bindingOpenOf(binding);
      expect(JSON.parse(request.binding)).toEqual({ ...binding, binding: BINDING_VERSION });
      expect(Object.keys(request)).toEqual(['binding']);
    }
  });

  it('writes the version of the format last, so that a value that was read from elsewhere cannot name another', () => {
    const foreign = { ...resources, binding: 'omniview.binding/v9' } as ConnectionBinding;
    expect(JSON.parse(bindingOpenOf(foreign).request.binding)).toMatchObject({
      binding: BINDING_VERSION,
    });
  });

  it("carries the reader's projection as text, and nothing of it in the binding that the host keys its upstream by", () => {
    const projection = { fields: ['/metadata/name'], facts: ['ready'], displayName: true };
    const { request } = bindingOpenOf(resources, projection);
    expect(JSON.parse(request.projection!)).toEqual(projection);
    expect(request.binding).toBe(bindingOpenOf(resources).request.binding);
  });

  it('says the plugin, the type and the connection that the view reads, for its spans: the type of a collection, and the type of the reference of an object', () => {
    expect(bindingOpenOf(resources)).toMatchObject({
      pluginID: 'plugin',
      resourceType: 'core::v1::Pod',
      connection: 'west',
    });
    expect(bindingOpenOf(object)).toMatchObject({
      pluginID: 'plugin',
      resourceType: 'core::v1::Pod',
      connection: 'west',
    });
  });
});
