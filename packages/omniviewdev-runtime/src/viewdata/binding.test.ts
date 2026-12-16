import { describe, expect, it } from 'vitest';
import type { HostSourceViewRequest } from '../resource/v2/host';
import { BINDING_VERSION, resourcesBindingText, resourcesOpenRequest } from './binding';

const scope = [{ dimension: 'namespace', match: 'oneOf' as const, values: ['team-a'] }];
const request: HostSourceViewRequest = {
  targetId: 'label', updates: 'ifSupported',
  target: { route: { connection: 'west' }, provider: 'api', authority: 'authority-1', type: 'core::v1::Pod', scope, representation: 'native' },
};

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
