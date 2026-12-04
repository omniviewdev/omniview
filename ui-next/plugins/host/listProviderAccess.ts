import { ResourceClient } from '@omniviewdev/runtime/api';
import { parseAppError } from '@omniviewdev/runtime/ui/v1';
import type { ListProviderQuery } from '../../page';
import type { ListProviderAccess, SnapshotFailure, SnapshotRow } from '../../page/providerSnapshot';
import { ownData } from './detailScope';

const TARGET_ID = 'list-facet';
const PAGE_SIZE = 64;
const NO_ROWS: readonly SnapshotRow[] = [];

type Description = Exclude<ListProviderQuery, { readonly unavailable: string }>;
type RetainedView = { readonly viewId: string };

function failure(code: string | undefined): SnapshotFailure {
  switch (code ?? '') {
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

function reader(plugin: string, { field, target, representationRevision, path: names, qualifierDimension }: Description) {
  const path = names.map(name => ({ kind: 'member' as const, name }));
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

        return failure(parseAppError(error).code);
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

        const buckets = new Map<string, string>();
        for (const { value, count } of facet.buckets) {
          if (value.kind !== 'string') {
            return unsupportedResult();
          }

          buckets.set(value.value, count);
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
          buckets, missingCount: facet.missingCount, nullCount: facet.nullCount, otherCount: facet.otherCount,
          truncated: !countsOnly && result.truncated, observedAt: result.source.observedAt };
      } catch (error) {
        const { code, status } = parseAppError(error);
        const problem = failure(code ?? (status === 403 ? 'FORBIDDEN' : status === 401 ? 'UNAUTHORIZED' : undefined));
        if (!signal.aborted && held === opening && code !== 'TIMEOUT') {
          close();
        }

        return problem;
      }
    },
  };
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
  const path = ownData(value, 'path');
  const target = ownData(value, 'target');
  const route = ownData(target, 'route');
  const provider = ownData(target, 'provider');
  const authority = ownData(target, 'authority');
  const type = ownData(target, 'type');
  const representation = ownData(target, 'representation');
  const scope = ownData(target, 'scope');
  if (connection === undefined || ownData(route, 'connection') !== connection) {
    return { field, unavailable: 'The snapshot connection could not be verified.' };
  }

  if (typeof contextKey !== 'string' || contextKey === '' || typeof scopeLabel !== 'string' || typeof qualifierLabel !== 'string'
    || typeof qualifierDimension !== 'string' || typeof representationRevision !== 'string' ||
    !Array.isArray(path) || path.length === 0 || !path.every(name => typeof name === 'string') ||
    typeof provider !== 'string' || typeof authority !== 'string' || typeof type !== 'string' ||
    typeof representation !== 'string' || !Array.isArray(scope)) {
    return { field, unavailable: 'This plugin did not supply a valid snapshot scope.' };
  }

  // The backend validates the scope constraints and the declared facet against the current catalog.
  const descriptor: Description = { field, contextKey, scopeLabel, qualifierLabel, qualifierDimension, path, representationRevision,
    target: { route: { connection }, provider, authority, type, representation, scope } };
  return { field, contextKey, scopeLabel, qualifierLabel, reader: () => reader(plugin, descriptor) };
}
