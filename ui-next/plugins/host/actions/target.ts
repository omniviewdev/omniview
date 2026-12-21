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

/** The most bytes of a part's kind or name: the Go `resourcev2.MaxPartTextBytes`. */
const MAX_PART_TEXT_BYTES = 256;

const LONE_SURROGATE = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/;
const ENCODER = new TextEncoder();

/** The rule of the SDK's `ValidateSubject` for one text of a part: not empty, valid UTF-8, at most 256 bytes. */
function partText(text: unknown): text is string {
  return typeof text === 'string' && text.length > 0 && !LONE_SURROGATE.test(text) && ENCODER.encode(text).length <= MAX_PART_TEXT_BYTES;
}

/**
 * The target of an action on the subject: a null member is an absent one, as the hub's JSON leaves it out.
 *
 * A subject the SDK would refuse has no target: an incarnation that is an empty text (an observation that is not valid, which is not an unpinned
 * reference), and a part that has no resource or a kind or name that is empty, not valid text or over the bound.
 */
export function targetOfSubject(pluginID: string, subject: ActionSubjectV1): ActionTargetV1 | undefined {
  const { route, reference, part } = subject;
  if (part && (!reference || !partText(part.kind) || !partText(part.name))) {
    return undefined;
  }

  if (reference?.incarnation === '') {
    return undefined;
  }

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
