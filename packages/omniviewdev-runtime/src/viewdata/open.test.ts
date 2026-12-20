import { describe, expect, it } from 'vitest';
import type { HostSourceViewRequest } from '../resource/v2/host';
import { BINDING_VERSION, type Binding } from './binding';
import { bindingOpenOf, resourcesBindingText, resourcesOpenRequest } from './open';

const scope = [{ dimension: 'namespace', match: 'oneOf' as const, values: ['team-a'] }];
const request: HostSourceViewRequest = {
  targetId: 'label', updates: 'ifSupported',
  target: { route: { connection: 'west' }, provider: 'api', authority: 'authority-1', type: 'core::v1::Pod', scope, representation: 'native' },
};

describe('what a window asks the host to open for a binding', () => {
  const resources: Binding = { source: 'resources', plugin: 'plugin', connection: 'west', type: 'core::v1::Pod', scope };
  const object: Binding = { source: 'object', plugin: 'plugin', subject: { route: { connection: 'west' }, reference: { address: { provider: 'api', authority: 'a', type: 'core::v1::Pod', scope: [], id: 'x' } } } };

  it('is the binding as the text of a value, written with the version of the format, and no label, provider or authority: the reader holds no target', () => {
    for (const binding of [resources, object]) {
      const { request } = bindingOpenOf(binding);
      expect(JSON.parse(request.binding)).toEqual({ ...binding, binding: BINDING_VERSION });
      expect(Object.keys(request)).toEqual(['binding']);
    }
  });

  it('writes the version of the format last, so that a value that was read from elsewhere cannot name another', () => {
    const foreign = { ...resources, binding: 'omniview.binding/v9' } as Binding;
    expect(JSON.parse(bindingOpenOf(foreign).request.binding)).toMatchObject({ binding: BINDING_VERSION });
  });

  it('carries the reader\'s projection as text, and nothing of it in the binding that the host keys its upstream by', () => {
    const projection = { fields: ['/metadata/name'], facts: ['ready'], displayName: true };
    const { request } = bindingOpenOf(resources, projection);
    expect(JSON.parse(request.projection!)).toEqual(projection);
    expect(request.binding).toBe(bindingOpenOf(resources).request.binding);
  });

  it('asks for the early first page only when the reader names it, and never for the one that a page of a plugin reads through `useResources`', () => {
    expect(JSON.parse(bindingOpenOf({ ...resources, first: 'page' } as Binding).request.binding)).toMatchObject({ source: 'resources', first: 'page' });
    expect(JSON.parse(bindingOpenOf(resources).request.binding)).not.toHaveProperty('first');
    expect(JSON.parse(resourcesBindingText('plugin', request))).not.toHaveProperty('first');
  });

  it('says the plugin, the type and the connection that the view reads, for its spans: the type of a collection, and the type of the reference of an object', () => {
    expect(bindingOpenOf(resources)).toMatchObject({ pluginID: 'plugin', resourceType: 'core::v1::Pod', connection: 'west' });
    expect(bindingOpenOf(object)).toMatchObject({ pluginID: 'plugin', resourceType: 'core::v1::Pod', connection: 'west' });
  });
});

describe('what a window asks the host to open for a target it holds', () => {
  it('is the binding the target says, and the binding names neither the provider nor the authority', () => {
    const bound: unknown = JSON.parse(resourcesBindingText('plugin', request));
    expect(bound).toEqual({
      binding: BINDING_VERSION, source: 'resources', plugin: 'plugin', connection: 'west', type: 'core::v1::Pod', scope, representation: 'native', updates: 'ifSupported',
    });
  });

  it('carries the label of the records and the provider and authority the target was resolved for, which the host checks against its own resolution', () => {
    expect(resourcesOpenRequest('plugin', request)).toEqual({
      binding: resourcesBindingText('plugin', request), targetId: 'label', expectedProvider: 'api', expectedAuthority: 'authority-1',
    });
  });

  it('never gives a label without the provider and authority of its target, which the host refuses, whatever the target is', () => {
    for (const target of [request.target, { ...request.target, scope: [] }, { ...request.target, authority: '' }]) {
      const asked = resourcesOpenRequest('plugin', { ...request, target });
      expect(asked.targetId).toBe('label');
      expect(asked.expectedProvider).toBe(target.provider);
      expect(asked.expectedAuthority).toBe(target.authority);
    }
  });
});
