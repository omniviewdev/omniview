import type { ResourceAddress, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';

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
