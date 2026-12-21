import type { ActionAvailability, ActionScalar, ResourceReference, Value } from '@omniviewdev/runtime/ui/v2';
import type { ActionTargetV1 } from './types';

const EVIDENCE_UNAVAILABLE = 'The resource data needed for this action is unavailable.';

export function sameReference(a: ResourceReference, b: ResourceReference): boolean {
  if (a === b) {
    return true;
  }

  const left = a.address, right = b.address;
  return a.incarnation === b.incarnation && left.provider === right.provider && left.authority === right.authority &&
    left.type === right.type && left.id === right.id && left.scope.length === right.scope.length &&
    left.scope.every(({ dimension, value }, index) => {
      const corresponding = right.scope[index];
      return corresponding.dimension === dimension ? corresponding.value === value :
        right.scope.some((entry) => entry.dimension === dimension && entry.value === value);
    });
}

function fieldValue(body: Value, field: readonly string[]): Value | undefined {
  let value = body;
  for (const segment of field) {
    if (value.kind !== 'map' || !Object.hasOwn(value.value, segment)) {
      return undefined;
    }

    value = value.value[segment];
  }

  return value;
}

function equals(value: Value | undefined, expected: ActionScalar): boolean {
  if (value?.kind !== expected.kind) {
    return false;
  }

  if (value.kind === 'null' || expected.kind === 'null') {
    return true;
  }

  return Object.is(value.value, expected.value);
}

/** Evaluate SDK conditions on matching evidence, never on a JSON presentation of the body. */
export function actionDisabledReason(availability: ActionAvailability | undefined, target: ActionTargetV1): string | undefined {
  if (!availability) {
    return undefined;
  }

  const { reference, record } = target;
  if (!reference || !record || record.representation.id !== availability.representation ||
      record.body.kind !== 'map' || !sameReference(reference, record.reference)) {
    return EVIDENCE_UNAVAILABLE;
  }

  const { kind, paths, projectedFrom } = record.coverage;
  const acquisition = projectedFrom ?? kind;
  if (acquisition !== 'complete' && paths.length === 0) {
    return EVIDENCE_UNAVAILABLE;
  }

  let incomplete = false;
  for (const condition of availability.when) {
    const value = fieldValue(record.body, condition.field);
    // The host retains only selected fields. A missing field may have been cut, but an explicit null was delivered.
    if (projectedFrom && value === undefined) {
      incomplete = true;
      continue;
    }

    if (acquisition !== 'complete') {
      // Coverage paths name limited subtrees, not the fields that were acquired.
      const pointer = '/' + condition.field.map((key) => key.replaceAll('~', '~0').replaceAll('/', '~1')).join('/');
      if (paths.some((path) => path === pointer || pointer.startsWith(path + '/') ||
          (value === undefined && path.startsWith(pointer + '/')))) {
        incomplete = true;
        continue;
      }
    }

    const present = value !== undefined && value.kind !== 'null';
    switch (condition.op) {
      case 'equals': if (!equals(value, condition.value)) {
        return availability.reason;
      }

        break;
      case 'notEquals': if (equals(value, condition.value)) {
        return availability.reason;
      }

        break;
      case 'present': if (!present) {
        return availability.reason;
      }

        break;
      case 'absent': if (present) {
        return availability.reason;
      }

        break;
    }
  }

  return incomplete ? EVIDENCE_UNAVAILABLE : undefined;
}
