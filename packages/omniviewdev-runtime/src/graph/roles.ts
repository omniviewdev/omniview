import type { GraphEdgeRole } from '@omniviewdev/kit';

const hierarchy = Object.freeze({ role: 'hierarchy', reverse: false });
const flow = Object.freeze({ role: 'flow', reverse: false });
const placement = Object.freeze({ role: 'placement', reverse: true });
const reference = Object.freeze({ role: 'reference', reverse: false });
const equivalence = 'same_resource';

/** Equivalence is a reference with a distinct line, not another ranking role. */
export const isEquivalence = (type: string): boolean => type === equivalence;

/**
 * The drawing role and order of a relationship in a neighbourhood read. The history has already swapped inverse declarations so that the
 * relationship reads from source to target. Only placement draws the target (the host or group) first. Never swap the read or the inspector ids.
 * An unrecognised relationship, including a plugin's own, stays a reference in read order.
 */
export function roleOf(type: string): { readonly role: GraphEdgeRole; readonly reverse: boolean } {
  return coreRole(type) ?? reference;
}

/** The core table always wins for its own names, including relationships whose default role is reference. */
export function isCoreRelation(type: string): boolean {
  return coreRole(type) !== undefined;
}

function coreRole(type: string) {
  switch (type) {
    case 'owns':
    case 'manages':
      return hierarchy;
    case 'exposes':
    case 'selects':
    case 'backed_by':
      return flow;
    case 'runs_on':
    case 'member_of':
      return placement;
    case 'uses':
    case 'authenticates_with':
    case 'issued_by':
    case equivalence:
      return reference;
    default:
      return undefined;
  }
}
