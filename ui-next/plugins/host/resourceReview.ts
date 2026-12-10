import { extensionRootProof, subscribeExtensionRoot } from '@omniviewdev/runtime/internal/extensions-v1';
import { extensionRootOf, parseAppError, type HostRecord, type ResourceAddress } from '@omniviewdev/runtime/ui/v1';
import { Flags } from '@wailsio/runtime';
import { useCallback, useLayoutEffect, useRef } from 'react';
import { captureConnectionReadiness, connectionReadinessStore } from '../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import { encodeResourceReview, resourceReviewTransport, type ResourceReviewDraft } from '../../../packages/omniviewdev-runtime/src/resource/v2/review';
import { isNativeWindow } from '../../shell/core/native';
import type { NoticesStore } from '../../shell/core/notices';
import type { ReviewRoute } from '../contract/admit';
import type { ResourceChangeReviewResultV1, ReviewResourceChangeV1 } from '../contract/v1';
import type { PluginSource } from './contributions';
import { detailResourceParams, placeNow, type PlaceHost } from './detailScope';
import { sameLoad } from './pluginStore';

type Origin = {
  readonly current: () => boolean;
  readonly watch: (listener: () => void) => () => void;
  readonly onVisit: () => boolean;
  readonly refresh: () => void;
};

const signalAborted = Object.getOwnPropertyDescriptor(AbortSignal.prototype, 'aborted')?.get as (this: AbortSignal) => boolean;

function failureResult(error: unknown): ResourceChangeReviewResultV1 {
  switch (parseAppError(error).code) {
    case 'CONFLICT': case 'ALREADY_EXISTS': case 'NOT_FOUND': return 'conflict';
    case 'FORBIDDEN': case 'UNAUTHORIZED': return 'forbidden';
    case 'INVALID_REQUEST': case 'RESOURCE_LIMIT': return 'invalid';
    case 'UNSUPPORTED': return 'unsupported';
    case 'TIMEOUT': return 'timeout';
    case 'RESET_REQUIRED': case 'UNAVAILABLE': case 'PROVIDER_ERROR': case 'INTERNAL':
    case 'CONNECTION_ERROR': case 'CERTIFICATE_ERROR': case 'PARTIAL_RESULT': case 'CONTINUATION_EXPIRED':
    case 'CREDENTIAL_STORE_UNREADABLE': case 'CREDENTIAL_RECORD_DAMAGED': case 'CREDENTIAL_REMOVAL_LIST_UNUSABLE':
    case 'CREDENTIAL_ISSUER_UNAVAILABLE': case 'CREDENTIAL_TARGET_MISMATCH': case 'CREDENTIAL_AUDIENCE_MISMATCH':
    case 'CREDENTIAL_UNUSABLE': return 'unavailable';
    case 'REVIEW_CANCELLED': return 'cancelled';
    case 'OUTCOME_UNKNOWN': case undefined: default: return 'outcome-unknown';
  }
}

export type ResourceReviews = {
  readonly open: (origin: Origin, draft: ResourceReviewDraft, signal: AbortSignal) => Promise<ResourceChangeReviewResultV1>;
};

/** The owner window may withdraw a request, never confirm one. Keep its final reply alive. */
export function createResourceReviews(notices: NoticesStore, transport = resourceReviewTransport): ResourceReviews {
  let active = false;
  return {
    async open(origin, draft, signal) {
      try {
        if (signalAborted.call(signal)) {
          return 'cancelled';
        }
      } catch {
        return 'invalid';
      }

      if (active || !origin.current()) {
        return 'unavailable';
      }

      const id = crypto.randomUUID();
      let encoded: string;
      try {
        encoded = encodeResourceReview(id, draft);
      } catch {
        return 'invalid';
      }

      active = true;
      let reserving = false;
      let preparing = false;
      let withdrawn = false;
      let discarded = false;
      const discard = () => {
        if (!discarded) {
          discarded = true;
          // Native discards before dispatch. Once dispatched, keep its acknowledgement alive.
          void transport.discard(id).catch(() => undefined);
        }
      };

      const withdraw = () => {
        if (signalAborted.call(signal) || !origin.current()) {
          withdrawn = true;
          if (preparing) {
            discard();
          }
        }
      };

      let unwatch: (() => void) | undefined;
      let listening = false;
      let result: ResourceChangeReviewResultV1;
      try {
        unwatch = origin.watch(withdraw);
        AbortSignal.prototype.addEventListener.call(signal, 'abort', withdraw, { once: true });
        listening = true;
        reserving = true;
        await transport.reserve(id);
        withdraw();
        if (withdrawn) {
          discard();
          result = 'cancelled';
        } else {
          preparing = true;
          await transport.prepare(encoded);
          result = 'applied';
        }
      } catch (error) {
        if (reserving) {
          discard();
        }

        result = failureResult(error);
        if (!preparing && result === 'outcome-unknown') {
          result = withdrawn ? 'cancelled' : 'unavailable';
        }
      } finally {
        active = false;
        try {
          if (listening) {
            AbortSignal.prototype.removeEventListener.call(signal, 'abort', withdraw);
          }
        } finally {
          unwatch?.();
        }
      }

      if (origin.onVisit()) {
        if (result === 'applied') {
          notices.notify({ title: 'Changes applied', severity: 'info', initiator: 'user' });
        } else if (result === 'outcome-unknown') {
          notices.notify({ title: 'Apply outcome unknown', severity: 'warning', initiator: 'user',
            detail: 'The cluster may have applied the changes. Compare with the latest source before trying again.' });
        }
      }

      if (result === 'applied' || result === 'conflict' || result === 'outcome-unknown' || result === 'forbidden') {
        origin.refresh();
      }

      return result;
    },
  };
}

/** Match the admitted type, identity and every qualifier, including if one side has no scope. */
export function reviewAddressMatches(address: ResourceAddress, locator: ReviewRoute, routeParams: Readonly<Record<string, unknown>>): boolean {
  const { identity } = locator;
  const params = detailResourceParams(identity, routeParams);
  const typeParam = typeof locator.type === 'string' ? undefined : locator.type.param;
  if (params?.[identity.name] !== address.id ||
    (typeParam === undefined ? locator.type : params[typeParam]) !== address.type) {
    return false;
  }

  const dimensions = Object.keys(params).filter(key => key !== identity.name && key !== typeParam);
  return address.scope.length === dimensions.length && dimensions.every(dimension =>
    address.scope.some(entry => entry.dimension === dimension && entry.value === params[dimension]));
}

function nativeReviewAvailable(): boolean {
  if (!isNativeWindow()) {
    return false;
  }

  try {
    return Flags.GetFlag('nativeResourceChangeReview') === true;
  } catch {
    // Wails installs flags after the native message handler exists.
    return false;
  }
}

export function usePageResourceReview(reviews: ResourceReviews, plugins: PluginSource, host: PlaceHost, connection: string | undefined, routeIdentity: ReviewRoute | undefined) {
  const { entry, route, tabs, tabId, connections } = host;
  const shown = useRef<{ record: HostRecord; refresh: () => Promise<void> } | undefined>(undefined);
  const onEvidence = useRef<(() => void) | undefined>(undefined);
  const bind = useCallback((record: HostRecord | undefined, refresh?: () => Promise<void>) => {
    shown.current = record === undefined || refresh === undefined ? undefined : { record, refresh };
    onEvidence.current?.();
  }, []);
  useLayoutEffect(() => () => {
    bind(undefined);
  }, [bind]);

  const review = useCallback<ReviewResourceChangeV1>(async (record, input, signal) => {
    const place = placeNow({ entry, route, tabs, tabId, connections }, false);
    const evidence = shown.current;
    if (routeIdentity === undefined || connection === undefined || connections === undefined || place?.connection !== connection ||
      evidence?.record !== record) {
      return 'unavailable';
    }

    const root = extensionRootOf(record);
    const proof = root === undefined ? undefined : extensionRootProof(root);
    if (root === undefined || proof?.owner !== entry.id || proof.connection !== connection) {
      return 'unavailable';
    }

    const { address } = proof.reference;
    const { sourceRevision, representation, coverage } = record.record;
    if (address.type === 'k8s:/secrets' || !reviewAddressMatches(address, routeIdentity, route.params) ||
      sourceRevision === undefined || sourceRevision.length === 0 || coverage.kind !== 'complete' || coverage.paths.length !== 0) {
      return 'unavailable';
    }

    const readiness = captureConnectionReadiness(entry.id, connection);
    if (readiness === undefined) {
      return 'unavailable';
    }

    const onVisit = () => place.current() && sameLoad(plugins.getSnapshot().find(candidate => candidate.id === entry.id), entry);
    const stillBound = () => onVisit() && readiness.current();
    return reviews.open({
      current: () => stillBound() && shown.current?.record === record && extensionRootProof(root) === proof &&
        connections.getSnapshot().connections.find(row => row.plugin === entry.id && row.key === connection)?.busy === undefined,
      onVisit,
      watch: (listener) => {
        onEvidence.current = listener;
        const unwatch = [place.watch(listener), plugins.subscribe(listener), subscribeExtensionRoot(root, listener),
          connectionReadinessStore(entry.id, connection).subscribe(listener)];
        return () => {
          onEvidence.current = undefined;
          for (const off of unwatch) {
            off();
          }
        };
      },
      refresh: () => {
        if (stillBound()) {
          void evidence.refresh().catch(() => undefined);
        }
      },
    }, { root: proof, expectedRevision: sourceRevision, representation, input }, signal);
  }, [connection, connections, entry, plugins, reviews, route, routeIdentity, tabId, tabs]);

  const available = routeIdentity !== undefined && connection !== undefined && connections !== undefined &&
    nativeReviewAvailable();
  return { bind, reviewResourceChange: available ? review : undefined };
}
