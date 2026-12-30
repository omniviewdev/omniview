import type { AccessRoute, ResourceReference, TypeActionTarget } from '../resource/v2/domain';
import type {
  ActivityChange,
  ActivityPresentation,
  ActivityRecord,
  ActivitySnapshot,
  ResourceActionProposal,
} from './types';

type WireProposalTarget = {
  route?: AccessRoute;
  reference?: ResourceReference;
  typeTarget?: TypeActionTarget;
};

/** The members that hold one dispatch to what was read for it. A proposal carries none of them. */
const dispatchPins = ['expectedDescriptor', 'operationId', 'expectedRevision'];

function hasDispatchPin(request: ResourceActionProposal): boolean {
  return dispatchPins.some((pin) => Object.prototype.hasOwnProperty.call(request, pin));
}

function hasCanonicalTarget({ route, reference, typeTarget }: WireProposalTarget): boolean {
  const connection = route?.connection;
  if (connection === undefined || connection === '') {
    return false;
  }

  const address = reference?.address;
  if (typeTarget !== undefined) {
    if (typeTarget.provider === '' || typeTarget.authority === '' || typeTarget.type === '') {
      return false;
    }

    // Go's value-typed Reference may serialize an empty address alongside TypeTarget.
    return (
      reference === undefined ||
      (reference.incarnation === undefined &&
        address?.provider === '' &&
        address.authority === '' &&
        address.type === '' &&
        address.id === '' &&
        (address.scope?.length ?? 0) === 0)
    );
  }
  return (
    address !== undefined &&
    address.provider !== '' &&
    address.authority !== '' &&
    address.type !== '' &&
    address.id !== ''
  );
}

function projectList<T>(source: T[], project: (item: T) => T | undefined): T[] {
  let result: T[] | undefined;
  for (let index = 0; index < source.length; index++) {
    const previous = source[index];
    const next = project(previous);
    if (!result) {
      if (next === previous) continue;
      result = source.slice(0, index);
    }
    if (next !== undefined) result.push(next);
  }
  return result ?? source;
}

/** Presentation intents propose actions; only fresh discovery may pin a dispatch. */
export function projectActivityPresentation(
  presentation: ActivityPresentation,
): ActivityPresentation {
  if (!presentation.actions) return presentation;
  const actions = projectList(presentation.actions, (action) => {
    if (action.kind !== 'resource-action') return action;
    if (!hasCanonicalTarget(action.intent.request)) return undefined;
    if (!hasDispatchPin(action.intent.request)) return action;
    const request = { ...action.intent.request };
    dispatchPins.forEach((pin) => Reflect.deleteProperty(request, pin));
    return { ...action, intent: { ...action.intent, request } };
  });
  return actions === presentation.actions ? presentation : { ...presentation, actions };
}

export function projectActivityRecord(record: ActivityRecord): ActivityRecord {
  const presentation = projectActivityPresentation(record.presentation);
  return presentation === record.presentation ? record : { ...record, presentation };
}

export function projectActivityRecords<T extends ActivitySnapshot | ActivityChange>(
  snapshot: T,
): T {
  if (!snapshot.records) return snapshot;
  const records = projectList(snapshot.records, projectActivityRecord);
  return records === snapshot.records ? snapshot : { ...snapshot, records };
}

export function assertActivityProposals(presentation: ActivityPresentation | undefined): void {
  if (!presentation?.actions) return;
  for (const action of presentation.actions) {
    if (action.kind === 'resource-action' && hasDispatchPin(action.intent.request)) {
      throw new TypeError(
        'Activity action proposals cannot carry a descriptor pin or operation ID.',
      );
    }
  }
}
