import {
  exactAt,
  type ActionAvailability,
  type ActionScalar,
  type ResourceReference,
  type Value,
} from '@omniviewdev/runtime/ui/v2';
import { isWithin, pointerOf } from '../../../shell/core/actions/pointer';
import type { ActionTargetV1 } from './types';

const EVIDENCE_UNAVAILABLE = 'The resource data needed for this action is unavailable.';
export const ACCESS_NOT_CHECKED = 'Access to this action is unavailable until it has been checked.';
/** What an item says while the provider is asked. A menu that shows it tells a screen reader when the answers come. */
export const ACCESS_CHECKING = 'Checking your access to this action…';
export const ACCESS_UNKNOWN = 'Your access to this action could not be confirmed.';
// The SDK bounds a provider's reason to 200 bytes and the host cleans it; this is a second fence on what a menu draws.
const MAX_REASON_CHARACTERS = 200;

/**
 * What the provider said about the person's own credential, as the store holds it. Nothing here enables an item the host would
 * refuse: the hub asks again, and decides, at run time. `undefined` is "not asked".
 */
export type ProviderAccessState =
  | { readonly kind: 'pending' }
  | {
      readonly kind: 'answered';
      readonly state: 'allowed' | 'denied' | 'unknown';
      readonly reason?: string;
    };

/**
 * A sentence a plugin wrote, as a person reads it: attributed to the plugin and quoted, never as the host's own prose. A quotation mark
 * in it cannot end the quotation early, and it is cut at the bound the SDK holds it to. Every reason of a plugin goes through here, whichever
 * arm of availability gave it, and so does the plugin's reason for a refused run.
 */
export function pluginSays(plugin: string, text: string): string {
  // Control (Cc) and format (Cf, bidi controls included) characters go, white space is one space, quotation marks cannot end the quote,
  // and the cut is by code point, never inside a surrogate pair. The host cleans a provider's answer the same way in Go.
  const clean = text
    .replaceAll(/[\p{Cc}\p{Cf}]/gu, (character) => (/\s/u.test(character) ? ' ' : ''))
    .replaceAll(/\s+/gu, ' ')
    .trim()
    .replaceAll(/[“”]/gu, '"');
  return `${plugin} says: “${[...clean].slice(0, MAX_REASON_CHARACTERS).join('')}”`;
}

/**
 * The provider arm fails closed: only an `allowed` answer leaves the item enabled. Pending, unknown, a failed call and no call at all
 * each disable it with a sentence of the host's. A denial shows the plugin's text, attributed to it and quoted, never as the host's
 * own prose; when the plugin gave none, the reason the descriptor declared stands in.
 */
function providerDisabledReason(
  availability: ActionAvailability,
  plugin: string,
  access: ProviderAccessState | undefined,
): string | undefined {
  if (access === undefined) {
    return ACCESS_NOT_CHECKED;
  }

  if (access.kind === 'pending') {
    return ACCESS_CHECKING;
  }

  switch (access.state) {
    case 'allowed':
      return undefined;
    case 'unknown':
      return ACCESS_UNKNOWN;
    case 'denied': {
      return pluginSays(
        plugin,
        (access.reason ?? '').trim() === '' ? availability.reason : (access.reason ?? ''),
      );
    }
  }
}

/**
 * What a batch command passes for the provider arm: the arm is left to the host. A batch is checked by the hub, child by child, before its
 * confirmation, and the hub's answer is the one that counts; the command is not held back for want of a menu's answer. It enables nothing the hub
 * would refuse, and the conditions arm is still evaluated on each selected record.
 */
export const DEFERRED_TO_BATCH_CHECK: ProviderAccessState = Object.freeze({
  kind: 'answered',
  state: 'allowed',
});

export function sameReference(a: ResourceReference, b: ResourceReference): boolean {
  if (a === b) {
    return true;
  }

  const left = a.address,
    right = b.address;
  return (
    a.incarnation === b.incarnation &&
    left.provider === right.provider &&
    left.authority === right.authority &&
    left.type === right.type &&
    left.id === right.id &&
    left.scope.length === right.scope.length &&
    left.scope.every(({ dimension, value }, index) => {
      const corresponding = right.scope[index];
      return corresponding.dimension === dimension
        ? corresponding.value === value
        : right.scope.some((entry) => entry.dimension === dimension && entry.value === value);
    })
  );
}

/**
 * Whether two reads of one plugin's connection name one object, a reconnect between them included: the host names a connection's types under a new authority at
 * every connect. An object with an identity of its own (`incarnation`) is told by it, with its provider, type, scope and name; one without, by its whole
 * address. The caller says that plugin and connection are the same. What is written, deleted or approved is held to the exact reference (`sameReference`).
 */
export function sameObject(a: ResourceReference, b: ResourceReference): boolean {
  return sameReference(
    a,
    b.incarnation === undefined
      ? b
      : { ...b, address: { ...b.address, authority: a.address.authority } },
  );
}

const isMap = (body: unknown): boolean =>
  typeof body === 'object' && body !== null && !Array.isArray(body);

function equals(value: Value | undefined, expected: ActionScalar): boolean {
  if (value?.kind !== expected.kind) {
    return false;
  }

  if (value.kind === 'null' || expected.kind === 'null') {
    return true;
  }

  return Object.is(value.value, expected.value);
}

/**
 * Why an action is not offered, if it is not. The conditions are evaluated on matching evidence, never on what the body's JSON
 * says alone, and the provider arm on what the provider answered for the person's own credential: an item is disabled if either
 * says so, and enabled only if neither does.
 */
export function actionDisabledReason(
  availability: ActionAvailability | undefined,
  target: ActionTargetV1,
  access?: ProviderAccessState,
): string | undefined {
  if (!availability) {
    return undefined;
  }

  const armOnly =
    availability.provider !== undefined &&
    availability.representation === undefined &&
    (availability.when ?? []).length === 0;
  const conditions = armOnly
    ? undefined
    : conditionReason(availability, target, pluginSays(target.pluginID, availability.reason));
  if (conditions !== undefined || availability.provider === undefined) {
    return conditions;
  }

  return providerDisabledReason(availability, target.pluginID, access);
}

const judged = new WeakSet<ActionTargetV1>();

/**
 * A target whose conditions the HOST has just judged on a record it holds: what was left open is listed open only so. The window holds no record of it and judges none of its own. The rights arm is not touched.
 * The mark is on this object alone: nothing that a page hands the window carries it.
 */
export function judgedTarget(target: ActionTargetV1): ActionTargetV1 {
  judged.add(target);
  return target;
}

/** `declared` is the plugin's own reason, already attributed: the sentence a failed condition shows. */
function conditionReason(
  availability: ActionAvailability,
  target: ActionTargetV1,
  declared: string,
): string | undefined {
  if (judged.has(target)) {
    return undefined;
  }

  const { reference, record } = target;
  if (
    !reference ||
    !record ||
    record.representation.id !== availability.representation ||
    !isMap(record.body) ||
    !sameReference(reference, record.reference)
  ) {
    return EVIDENCE_UNAVAILABLE;
  }

  const { kind, paths, projectedFrom, fields = [] } = record.coverage;
  const acquisition = projectedFrom ?? kind;
  if (acquisition !== 'complete' && paths.length === 0) {
    return EVIDENCE_UNAVAILABLE;
  }

  let incomplete = false;
  for (const condition of availability.when ?? []) {
    const value = exactAt(record, condition.field);
    const pointer = pointerOf(condition.field);
    // The host put `null` in place of a value it covered. It covers only what is there, so the field itself is known to be present; what it is, and what is inside it, is not known.
    const left = target.covered?.find((covered) => isWithin(pointer, covered));
    if (left !== undefined) {
      if (left !== pointer || (condition.op !== 'present' && condition.op !== 'absent')) {
        incomplete = true;
      } else if (condition.op === 'absent') {
        return declared;
      }

      continue;
    }

    // A field that is not in a cut record is one that the object lacks only if the reader named it. Otherwise it may have been cut.
    if (projectedFrom && value === undefined && !fields.some((field) => isWithin(pointer, field))) {
      incomplete = true;
      continue;
    }

    if (acquisition !== 'complete') {
      // Coverage paths name limited subtrees, not the fields that were acquired.
      if (
        paths.some(
          (path) =>
            isWithin(pointer, path) || (value === undefined && path.startsWith(pointer + '/')),
        )
      ) {
        incomplete = true;
        continue;
      }
    }

    const present = value !== undefined && value.kind !== 'null';
    switch (condition.op) {
      case 'equals':
        if (!equals(value, condition.value)) {
          return declared;
        }

        break;
      case 'notEquals':
        if (equals(value, condition.value)) {
          return declared;
        }

        break;
      case 'present':
        if (!present) {
          return declared;
        }

        break;
      case 'absent':
        if (present) {
          return declared;
        }

        break;
    }
  }

  return incomplete ? EVIDENCE_UNAVAILABLE : undefined;
}
