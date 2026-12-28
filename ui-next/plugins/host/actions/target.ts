import type { ResourceAddress, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';

import {
  subjectKey,
  type SubjectV1,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { ActionTargetV1 } from './types';

/**
 * The target of an action on the subject of a graph result, a signals subject or a finding (decode its JSON with `subjectFromJSON`): its route, the
 * resource when it has one, and a part of it. A resource of the graph hub holds more (the plugin, the address key); only these members make the target.
 * A connection subject is a connection target. A type has no action target: an action on a kind of resource names it with a `typeTarget`.
 *
 * A subject the SDK would refuse has no target: an incarnation that is an empty text (an observation that is not valid, which is not an unpinned
 * reference), and a part that has no resource or a kind or name that is empty, not valid text or over the bound.
 */
export function targetOfSubject(pluginID: string, subject: SubjectV1): ActionTargetV1 | undefined {
  if (subject.kind === 'type' || subjectKey(subject) === undefined) {
    return undefined;
  }

  if (subject.kind === 'connection') {
    return { pluginID, route: subject.route };
  }

  const { route, reference, part } = subject;
  return {
    pluginID,
    route,
    reference: {
      address: reference.address,
      ...(reference.incarnation ? { incarnation: reference.incarnation } : {}),
    },
    ...(part ? { part: { kind: part.kind, name: part.name } } : {}),
  };
}

/** Query-only dimensions have no entry on an instance address. Constrain every shared dimension. */
export function addressInActionType(address: ResourceAddress, target: TypeActionTarget): boolean {
  if (
    address.provider !== target.provider ||
    address.authority !== target.authority ||
    address.type !== target.type
  ) {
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
