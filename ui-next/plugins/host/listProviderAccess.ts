import { ResourceClient } from '@omniviewdev/runtime/api';
import { parseAppError } from '@omniviewdev/runtime/ui/v1';
import type { ListProviderQuery } from '../../page';
import type { ListProviderAccess, SnapshotFailure, SnapshotRow } from '../../page/providerSnapshot';
import { ownData } from './detailScope';

const TARGET_ID = 'list-facet';
const PAGE_SIZE = 64;
const MAX_PATH_DEPTH = 32;
const MAX_SCOPE_DIMENSIONS = 32;
const NO_ROWS: readonly SnapshotRow[] = [];

type Description = Pick<Exclude<ListProviderQuery, { readonly unavailable: string }>, 'field' | 'target' | 'representationRevision' | 'qualifierDimension'> & {
  readonly path: Array<{ readonly kind: 'member'; readonly name: string }>;
};
type RetainedView = { readonly viewId: string };

function failure(code: string | undefined, status?: number): SnapshotFailure {
  switch (code ?? (status === 403 ? 'FORBIDDEN' : status === 401 ? 'UNAUTHORIZED' : '')) {
    case 'FORBIDDEN':
    case 'UNAUTHORIZED':
      return { kind: 'failed', message: 'Access to this scoped snapshot was denied.', retryable: false };
    case 'NOT_FOUND':
    case 'UNSUPPORTED':
    case 'INVALID_REQUEST':
      return { kind: 'failed', message: 'An exact snapshot is not available for this scope.', retryable: false };
    case 'RESOURCE_LIMIT':
      return { kind: 'failed', message: 'This scope exceeds the snapshot read limit. Choose a smaller scope.', retryable: false };
    case 'TIMEOUT':
      return { kind: 'failed', message: 'The snapshot did not finish in time. Retry to check again.', retryable: true };
    default:
      return { kind: 'failed', message: 'The scoped snapshot could not be read.', retryable: true };
  }
}

function reader(plugin: string, { field, target, representationRevision, path, qualifierDimension }: Description) {
  const scopedTarget = { targetId: TARGET_ID, target, updates: 'none' as const, retainOnly: true };
  const base = {
    version: 'omniview.query.v1',
    targets: [{ targetId: TARGET_ID, provider: target.provider, authority: target.authority, type: target.type,
      accessRoute: target.route, representation: { id: target.representation, revision: representationRevision }, scope: target.scope }],
    predicate: { language: 'cel' as const, profile: 'omniview.resource-predicate.v1' as const, source: 'true' },
    declarations: {}, bindings: {}, order: [],
  };
  let held: PromiseLike<RetainedView> | undefined;
  const close = () => {
    const previous = held;
    held = undefined;
    // Do not cancel an open whose ID may already have been allocated. Close it when it answers.
    void previous?.then(({ viewId }) => {
      void ResourceClient.CloseSourceView(plugin, viewId).catch(() => undefined);
    }, () => undefined);
  };

  const unsupportedResult = () => {
    close();
    return failure('INVALID_REQUEST');
  };

  return {
    close,
    async read(selected: readonly string[], signal: AbortSignal, refresh: boolean) {
      let opened: RetainedView;
      const opening = held ??= ResourceClient.OpenSourceView(plugin, scopedTarget);
      try {
        opened = await opening;
      } catch (error) {
        if (opening === held) {
          held = undefined;
        }

        const { code, status } = parseAppError(error);
        return failure(code, status);
      }

      try {
        signal.throwIfAborted();
        if (refresh) {
          await ResourceClient.RefreshSourceView(plugin, opened.viewId).cancelOn(signal);
          signal.throwIfAborted();
        }

        const countsOnly = selected.length === 0;
        const result = await ResourceClient.QueryOnce(plugin, {
          ...base,
          sourceViewId: opened.viewId,
          facet: { id: field, path, selected: selected.map(value => ({ kind: 'string', value })) },
          projection: countsOnly ? [] : [{ id: field, path }],
          delivery: { mode: 'once', pageSize: countsOnly ? 1 : PAGE_SIZE },
        }).cancelOn(signal);
        signal.throwIfAborted();
        const facet = result.facet;
        if (facet?.id !== field) {
          return unsupportedResult();
        }

        // The finite scan caps successfully counted rows well below MAX_SAFE_INTEGER.
        const buckets = new Map<string, number>();
        for (const { value, count } of facet.buckets) {
          if (value.kind !== 'string') {
            return unsupportedResult();
          }

          buckets.set(value.value, Number(count));
        }

        let rows = NO_ROWS;
        if (!countsOnly) {
          const page: SnapshotRow[] = [];
          for (const { key, reference, values } of result.rows) {
            const projected = values[field];
            if (projected?.state !== 'value' || projected.value.kind !== 'string') {
              return unsupportedResult();
            }

            const { address } = reference;
            page.push({ key, name: address.id, qualifier: address.scope.find(({ dimension }) => dimension === qualifierDimension)?.value ?? '', value: projected.value.value });
          }

          rows = page;
        }

        return { kind: 'ready' as const, rows, count: result.count.value,
          buckets, missingCount: Number(facet.missingCount), nullCount: Number(facet.nullCount), otherCount: Number(facet.otherCount),
          truncated: !countsOnly && result.truncated, observedAt: result.source.observedAt };
      } catch (error) {
        const { code, status } = parseAppError(error);
        const problem = failure(code, status);
        if (!signal.aborted && held === opening && code !== 'TIMEOUT') {
          close();
        }

        return problem;
      }
    },
  };
}

function boundedLength(value: unknown, max: number): number | undefined {
  try {
    const length: unknown = Array.isArray(value) ? Object.getOwnPropertyDescriptor(value, 'length')?.value : undefined;
    return typeof length === 'number' && Number.isInteger(length) && length >= 0 && length <= max ? length : undefined;
  } catch {
    return undefined;
  }
}

function snapshotPath(value: unknown): Description['path'] | undefined {
  const length = boundedLength(value, MAX_PATH_DEPTH);
  if (length === undefined || length === 0) {
    return undefined;
  }

  const path: Description['path'] = [];
  for (let index = 0; index < length; index += 1) {
    const name = ownData(value, String(index));
    if (typeof name !== 'string') {
      return undefined;
    }

    path.push({ kind: 'member', name });
  }

  return path;
}

function snapshotScope(value: unknown, qualifier: string): Description['target']['scope'] | undefined {
  const length = boundedLength(value, MAX_SCOPE_DIMENSIONS);
  if (length === undefined) {
    return undefined;
  }

  const scope: Array<Description['target']['scope'][number]> = [];
  let qualified = false;
  for (let index = 0; index < length; index += 1) {
    const constraint = ownData(value, String(index));
    const dimension = ownData(constraint, 'dimension');
    const match = ownData(constraint, 'match');
    if (typeof dimension !== 'string') {
      return undefined;
    }

    if (dimension === qualifier) {
      const names = ownData(constraint, 'values');
      const name = boundedLength(names, 1) === 1 ? ownData(names, '0') : undefined;
      if (qualified || match !== 'oneOf' || typeof name !== 'string') {
        return undefined;
      }

      scope.push({ dimension, match, values: [name] });
      qualified = true;
    } else if (match === 'any') {
      scope.push({ dimension, match });
    } else {
      return undefined;
    }
  }

  return qualified ? scope : undefined;
}

/** Bind the contributing page's snapshot to its connection and owning plugin. No bundle receives the RPC. */
export function listProviderAccess(plugin: string, connection: string | undefined, value: unknown): ListProviderAccess | undefined {
  const field = ownData(value, 'field');
  if (typeof field !== 'string' || field === '') {
    return undefined;
  }

  const unavailable = ownData(value, 'unavailable');
  if (typeof unavailable === 'string' && unavailable !== '') {
    return { field, unavailable };
  }

  const contextKey = ownData(value, 'contextKey');
  const scopeLabel = ownData(value, 'scopeLabel');
  const qualifierLabel = ownData(value, 'qualifierLabel');
  const qualifierDimension = ownData(value, 'qualifierDimension');
  const representationRevision = ownData(value, 'representationRevision');
  const path = snapshotPath(ownData(value, 'path'));
  const target = ownData(value, 'target');
  const route = ownData(target, 'route');
  const provider = ownData(target, 'provider');
  const authority = ownData(target, 'authority');
  const type = ownData(target, 'type');
  const representation = ownData(target, 'representation');
  if (connection === undefined || ownData(route, 'connection') !== connection) {
    return { field, unavailable: 'The snapshot connection could not be verified.' };
  }

  const scope = typeof qualifierDimension === 'string' ? snapshotScope(ownData(target, 'scope'), qualifierDimension) : undefined;
  if (typeof contextKey !== 'string' || contextKey === '' || typeof scopeLabel !== 'string' || typeof qualifierLabel !== 'string'
    || typeof qualifierDimension !== 'string' || typeof representationRevision !== 'string' || path === undefined || scope === undefined
    || typeof provider !== 'string' || typeof authority !== 'string' || typeof type !== 'string' || typeof representation !== 'string') {
    return { field, unavailable: 'This plugin did not supply a valid snapshot scope.' };
  }

  // Seal the target before an editor acquires it, and key ownership by the sealed terms.
  const key = JSON.stringify([contextKey, field, connection, provider, authority, type, representation, representationRevision, path, scope, qualifierDimension]);
  const descriptor: Description = { field, qualifierDimension, path, representationRevision,
    target: { route: { connection }, provider, authority, type, representation, scope } };
  return { field, contextKey: key, scopeLabel, qualifierLabel, reader: () => reader(plugin, descriptor) };
}
