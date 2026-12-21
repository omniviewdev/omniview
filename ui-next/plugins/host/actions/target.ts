import type { AccessRoute, ReadReference, ResourceAddress, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';

import type { ActionPartV1, ActionTargetV1 } from './types';

/**
 * The subject of a graph result, a signals subject or a finding: the route, the resource when it has one, and a part of it. A resource of the
 * graph hub holds more (the plugin, the address key); only these members make the target.
 */
export type ActionSubjectV1 = {
  readonly route: AccessRoute;
  readonly reference?: ReadReference | null;
  readonly part?: ActionPartV1 | null;
};

/** The target of an action on the subject: a null member is an absent one, as the hub's JSON leaves it out. */
export function targetOfSubject(pluginID: string, subject: ActionSubjectV1): ActionTargetV1 {
  const { route, reference, part } = subject;
  return {
    pluginID,
    route,
    ...(reference ? { reference: { address: reference.address, ...(reference.incarnation ? { incarnation: reference.incarnation } : {}) } } : {}),
    ...(part ? { part: { kind: part.kind, name: part.name } } : {}),
  };
}

/** Query-only dimensions have no entry on an instance address. Constrain every shared dimension. */
export function addressInActionType(address: ResourceAddress, target: TypeActionTarget): boolean {
  if (address.provider !== target.provider || address.authority !== target.authority || address.type !== target.type) {
    return false;
  }

  for (const constraint of target.scope) {
    if (constraint.match !== 'oneOf') {
      continue;
    }

    const part = address.scope.find(({ dimension }) => dimension === constraint.dimension);
    if (part !== undefined && !constraint.values.includes(part.value)) {
      return false;
    }
  }

  return true;
}
