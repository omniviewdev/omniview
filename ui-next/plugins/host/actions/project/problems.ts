import type { ResourceReference, ScopeEntry } from '@omniviewdev/runtime/ui/v2';
import { HOST_SOURCE, type ActivityRecordLike } from '../../../../shell/panel/activity';
import {
  isHostActionID,
  isOfferedToPeople,
  type ActionItemV1,
  type ActionTargetV1,
} from '../types';

export type ProblemProposal = {
  readonly target: ActionTargetV1 & { readonly reference: ResourceReference };
  readonly actions: ReadonlySet<string>;
};

function object(value: unknown): Record<string, unknown> | undefined {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined;
}

function nonempty(value: unknown): value is string {
  return typeof value === 'string' && value.length > 0;
}

function referenceOf(value: unknown): ResourceReference | undefined {
  const reference = object(value);
  const address = object(reference?.address);
  if (address === undefined) {
    return undefined;
  }

  const { provider, authority, type, id, scope } = address;
  const incarnation = reference?.incarnation;
  if (
    !nonempty(provider) ||
    !nonempty(authority) ||
    !nonempty(type) ||
    !nonempty(id) ||
    (incarnation !== undefined && !nonempty(incarnation)) ||
    (scope !== null && !Array.isArray(scope))
  ) {
    return undefined;
  }

  const entries: ScopeEntry[] = [];
  for (const entry of scope ?? []) {
    const fields = object(entry);
    const dimension = fields?.dimension;
    const literal = fields?.value;
    if (
      !nonempty(dimension) ||
      typeof literal !== 'string' ||
      entries.some((held) => held.dimension === dimension)
    ) {
      return undefined;
    }

    entries.push({ dimension, value: literal });
  }

  return {
    address: { provider, authority, type, id, scope: entries },
    ...(incarnation === undefined ? {} : { incarnation }),
  };
}

function sameReference(left: ResourceReference, value: unknown): boolean {
  const right = object(value);
  const a = left.address;
  const b = object(right?.address);
  if (
    b === undefined ||
    left.incarnation !== right?.incarnation ||
    a.provider !== b.provider ||
    a.authority !== b.authority ||
    a.type !== b.type ||
    a.id !== b.id
  ) {
    return false;
  }

  const { scope } = b;
  if (scope === null) {
    return a.scope.length === 0;
  }

  return (
    Array.isArray(scope) &&
    a.scope.length === scope.length &&
    a.scope.every(({ dimension, value }) =>
      scope.some((entry) => {
        const fields = object(entry);
        return fields?.dimension === dimension && fields.value === value;
      }),
    )
  );
}

/** Source provenance identifies an instance, not a connection, a type selection or a proposed input. */
export function problemProposal(record: ActivityRecordLike): ProblemProposal | undefined {
  if (
    record.kind !== 'alert' ||
    record.alert?.state !== 'firing' ||
    !record.presentation.actions?.length
  ) {
    return undefined;
  }

  const { pluginID, connectionID, resource } = record.source;
  const source = object(resource);
  if (
    !nonempty(pluginID) ||
    pluginID === HOST_SOURCE ||
    !nonempty(connectionID) ||
    source?.pluginID !== pluginID ||
    object(source.route)?.connection !== connectionID
  ) {
    return undefined;
  }

  const reference = referenceOf(source.reference);
  if (reference === undefined) {
    return undefined;
  }

  const actions = new Set<string>();
  for (const proposal of record.presentation.actions) {
    const entry = object(proposal);
    if (entry?.kind !== 'resource-action') {
      continue;
    }

    const intent = object(entry.intent);
    const request = object(intent?.request);
    if (
      intent?.pluginID !== pluginID ||
      !nonempty(request?.action) ||
      request.typeTarget !== undefined ||
      object(request.route)?.connection !== connectionID
    ) {
      continue;
    }

    if (sameReference(reference, request.reference)) {
      actions.add(request.action);
    }
  }

  if (actions.size === 0) {
    return undefined;
  }

  return { target: { pluginID, route: { connection: connectionID }, reference }, actions };
}

export function sameProblemProposal(a: ProblemProposal, b: ProblemProposal): boolean {
  if (
    a.target.pluginID !== b.target.pluginID ||
    a.target.route.connection !== b.target.route.connection ||
    !sameReference(a.target.reference, b.target.reference) ||
    a.actions.size !== b.actions.size
  ) {
    return false;
  }

  for (const action of a.actions) {
    if (!b.actions.has(action)) {
      return false;
    }
  }

  return true;
}

/** Only catalog descriptors for the exact proposed instance can appear as fixes. */
export function projectProblemFixes(
  proposal: ProblemProposal,
  items: readonly ActionItemV1[],
): readonly ActionItemV1[] {
  if (items.length === 0) {
    return items;
  }

  return items.filter(
    ({ descriptor, ref: { action, target } }) =>
      descriptor.scope === 'instance' &&
      isOfferedToPeople(descriptor) &&
      descriptor.id === action &&
      !isHostActionID(action) &&
      proposal.actions.has(action) &&
      target.pluginID === proposal.target.pluginID &&
      target.route.connection === proposal.target.route.connection &&
      target.reference !== undefined &&
      target.typeTarget === undefined &&
      sameReference(target.reference, proposal.target.reference),
  );
}
