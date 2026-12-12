import {
  getConnectionReadinessGeneration,
  isConnectionReadinessCurrent,
  withConnectionReady,
} from '../../connection/connectionReadiness';
import { parseAppError } from '../../errors/parseAppError';
import { ErrorTypes, type AppError } from '../../errors/types';
import { Mutate } from './client';
import type { AccessRoute, ResourceAddress, ResourceReference } from './domain';

export const MAX_RESOURCE_DELETE_TARGETS = 50;

export interface ResourceDeleteTarget {
  readonly reference: ResourceReference;
  readonly expectedRevision?: string;
}

export type ResourceDeleteOutcome = { readonly target: ResourceDeleteTarget } & (
  | { readonly status: 'accepted'; readonly reference: ResourceReference }
  | { readonly status: 'failed' | 'uncertain'; readonly error: AppError }
);

function rejectBatch(error: AppError): never {
  throw Object.assign(new Error(error.detail), error);
}

/** Compare exact addresses regardless of scope entry order. This is not an incarnation key. */
export function resourceDeleteAddressKey({ provider, authority, type, scope, id }: ResourceAddress): string {
  const coordinates = scope.map(({ dimension, value }) => [dimension, value]).sort(([a], [b]) => a < b ? -1 : a > b ? 1 : 0);
  return JSON.stringify([provider, authority, type, id, coordinates]);
}

async function deleteTarget(pluginID: string, route: AccessRoute, target: ResourceDeleteTarget): Promise<ResourceDeleteOutcome> {
  try {
    // The SDK admits the exact current route, authority, type and scope. Catalog support does not grant permission.
    const { reference } = await Mutate(pluginID, {
      route,
      reference: target.reference,
      expectedRevision: target.expectedRevision,
      operation: 'delete',
      input: { kind: 'null' },
    });
    // The returned reference can add an observed incarnation. This acknowledges the request, not object removal.
    return { target, status: 'accepted', reference };
  } catch (cause) {
    const error = parseAppError(cause);
    // A provider error or catalog fence can report even a typed refusal after a write.
    // Only the host's pre-dispatch marker establishes that the request was not sent.
    return { target, status: error.notDispatched ? 'failed' : 'uncertain', error };
  }
}

/** Host-only executor for a reviewed, stable set of exact targets. Native admission handles approval. */
export async function executeResourceDelete({
  pluginID,
  route: { connection },
  targets,
}: {
  pluginID: string;
  route: AccessRoute;
  targets: readonly ResourceDeleteTarget[];
}): Promise<readonly ResourceDeleteOutcome[]> {
  if (targets.length > MAX_RESOURCE_DELETE_TARGETS) {
    rejectBatch({
      type: ErrorTypes.RESOURCE_LIMIT, code: 'RESOURCE_LIMIT', status: 429, title: 'Too many resources',
      detail: `Select at most ${MAX_RESOURCE_DELETE_TARGETS} resources to delete.`, recovery: 'correctRequest',
    });
  }
  if (!targets.length) return [];
  if (targets.length > 1) {
    const addresses = new Set<string>();
    for (const { reference: { address } } of targets) {
      const key = resourceDeleteAddressKey(address);
      if (addresses.has(key)) {
        rejectBatch({
          type: ErrorTypes.VALIDATION, code: 'INVALID_REQUEST', status: 400, title: 'Duplicate delete target',
          detail: 'Select each resource address only once.', recovery: 'correctRequest',
        });
      }
      addresses.add(key);
    }
  }

  const route = { connection };
  const outcomes: ResourceDeleteOutcome[] = [];
  let ready = false;
  let readinessRefusal: AppError | undefined;
  try {
    await withConnectionReady(pluginID, connection, async () => {
      ready = true;
      const generation = getConnectionReadinessGeneration(pluginID, connection);
      // Keep just one write in flight. Never send the rest of the reviewed batch on a new generation.
      for (const target of targets) {
        if (!isConnectionReadinessCurrent(pluginID, connection, generation)) break;
        outcomes.push(await deleteTarget(pluginID, route, target));
      }
    }, { pinGeneration: true });
  } catch (cause) {
    if (!ready) readinessRefusal = parseAppError(cause);
  }
  // Report only the unsent remainder: a readiness change cannot undo acknowledgments.
  if (outcomes.length < targets.length) {
    const error: AppError = readinessRefusal ?? {
      type: ErrorTypes.RESOURCE_RESET_REQUIRED, code: 'RESET_REQUIRED', status: 409, title: 'Connection changed',
      detail: 'The connection changed before this deletion request was sent.', recovery: 'restartQuery',
    };
    for (let index = outcomes.length; index < targets.length; index++) {
      outcomes.push({ target: targets[index], status: 'failed', error });
    }
  }
  return outcomes;
}
