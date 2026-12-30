import { BINDING_VERSION } from '../src/viewdata/binding';
import type { OpenRequest } from '../src/viewdata/client';
import { openView, type SourceViewClient } from '../src/viewdata/store';
import type { ReadTarget } from '../src/resource/v2/domain';

/** A resolved target and how it is read. */
export interface TargetViewRequest {
  targetId: string;
  target: ReadTarget;
  updates: 'none' | 'ifSupported';
}

/** What a window asks the host to open for a target it holds: the binding the target says, the label of its records, and the provider and authority the host checks its own resolution against. */
export function targetOpenRequest(
  pluginID: string,
  { targetId, target, updates }: TargetViewRequest,
): OpenRequest {
  const binding = JSON.stringify({
    binding: BINDING_VERSION,
    source: 'resources',
    plugin: pluginID,
    connection: target.route?.connection,
    type: target.type,
    scope: target.scope,
    representation: target.representation,
    updates,
  });
  return {
    binding,
    targetId,
    expectedProvider: target.provider,
    expectedAuthority: target.authority,
  };
}

/** Opens the view of a resolved target in the store under test. */
export async function openTargetView(
  pluginID: string,
  request: TargetViewRequest,
  signal?: AbortSignal,
): Promise<SourceViewClient> {
  const { target } = request;
  return openView(
    {
      request: targetOpenRequest(pluginID, request),
      pluginID,
      resourceType: target.type,
      connection: target.route?.connection,
    },
    signal,
  );
}
