/** `useSignalCatalog`: what signals one subject has, and which sources could not say. Equal readers share one call (`store.ts`). */

import { useMemo } from 'react';
import type { SignalStatus, UnitId } from '@omniviewdev/kit';
import { Catalog } from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import { parseAppError } from '../errors/parseAppError';
import type { AppError } from '../errors/types';
import { useOwnerPluginId } from '../hooks/boundPlugin';
import {
  admitSubject,
  refusalOf,
  type AdmittedSubject,
  type SignalSubjectRequest,
} from './request';
import { useShared, type Running } from './store';

/** One source's claim to a signal. Its texts are the source's own and untrusted. */
export interface SignalSourceClaim {
  readonly kind: 'series' | 'numeric' | 'logs' | 'events';
  readonly unit: UnitId | '';
  readonly display: string;
  readonly stream: boolean;
  readonly minIntervalMs: number;
  readonly source: {
    readonly pluginId?: string;
    readonly connectionId?: string;
    readonly providerId?: string;
    readonly native?: boolean;
  };
  readonly provider: { readonly pluginId: string; readonly connectionId: string };
  /** The plugin whose definition the signal is, where it is not the subject's plugin but one that is lent the subject's type. */
  readonly by?: string;
  /** `ok`, or why the signal cannot be read now. */
  readonly status: SignalStatus;
  readonly message: string;
  readonly dimensions: readonly { readonly key: string; readonly label: string }[];
  readonly options: readonly { readonly kind: string; readonly label: string }[];
}

/** A signal of a subject: the claim that is read, and the others that claim the id. */
export interface SignalClaim extends SignalSourceClaim {
  readonly id: string;
  readonly alternatives: readonly SignalSourceClaim[];
  readonly alternativesCut: boolean;
}

export interface SignalFailure {
  readonly provider: { readonly pluginId: string; readonly connectionId: string };
  readonly class: string;
  readonly message: string;
}

export interface SignalCatalog {
  /** `idle` without a subject, `loading` while the host is asked, `ready` with its answer (with no signals where the subject's sources publish none), `error` where it could not be read: a subject that no provider serves answers `UNAVAILABLE`. */
  readonly phase: 'idle' | 'loading' | 'ready' | 'error';
  readonly error: AppError | undefined;
  readonly signals: readonly SignalClaim[];
  readonly failures: readonly SignalFailure[];
  readonly refresh: () => void;
}

interface CatalogSnapshot {
  readonly phase: SignalCatalog['phase'];
  readonly error: AppError | undefined;
  readonly signals: readonly SignalClaim[];
  readonly failures: readonly SignalFailure[];
}

const idle: CatalogSnapshot = { phase: 'idle', error: undefined, signals: [], failures: [] };
const loading: CatalogSnapshot = { ...idle, phase: 'loading' };

const keyPrefix = 'catalog ';

/** The declared members of a claim, copied: what the host sends beside them is no part of the runtime's contract. */
function claimOf({
  kind,
  unit,
  display,
  stream,
  minIntervalMs,
  source,
  provider,
  by,
  status,
  message,
  dimensions,
  options,
}: SignalSourceClaim): SignalSourceClaim {
  const { pluginId, connectionId, providerId, native } = source;
  return {
    kind,
    unit,
    display,
    stream,
    minIntervalMs,
    source: { pluginId, connectionId, providerId, native },
    provider: { pluginId: provider.pluginId, connectionId: provider.connectionId },
    ...(by ? { by } : {}),
    status,
    message,
    dimensions: dimensions.map(({ key, label }) => ({ key, label })),
    options: options.map(({ kind: of, label }) => ({ kind: of, label })),
  };
}

const signalOf = (claim: SignalClaim): SignalClaim => ({
  ...claimOf(claim),
  id: claim.id,
  alternatives: claim.alternatives.map(claimOf),
  alternativesCut: claim.alternativesCut,
});

/** The key holds the admitted subject whole. */
function readCatalog(key: string, publish: (snapshot: CatalogSnapshot) => void): Running {
  const subject = JSON.parse(key.slice(keyPrefix.length)) as AdmittedSubject;
  let held = loading;
  let call: ReturnType<typeof Catalog> | undefined;
  const ask = (): void => {
    void call?.cancel();
    const made = Catalog(JSON.stringify({ subject }));
    call = made;
    if (held.phase === 'error') {
      held = loading;
      publish(held);
    }
    void made
      .then((answer) => {
        if (call === made) {
          held = {
            phase: 'ready',
            error: undefined,
            signals: ((answer?.signals ?? []) as unknown as readonly SignalClaim[]).map(signalOf),
            failures: (answer?.failures ?? []).map(({ provider, class: of, message }) => ({
              provider: { pluginId: provider.pluginId, connectionId: provider.connectionId },
              class: of,
              message,
            })),
          };
          publish(held);
        }
      })
      .catch((error: unknown) => {
        if (call === made) {
          held = { ...idle, phase: 'error', error: parseAppError(error) };
          publish(held);
        }
      });
  };

  ask();
  return {
    stop: () => {
      const made = call;
      call = undefined;
      void made?.cancel();
    },
    refresh: ask,
  };
}

/** The signals of `subject`, or of the connection that it names alone. A page or a view of a plugin reads its own plugin's subject, whatever the subject says. */
export function useSignalCatalog(subject: SignalSubjectRequest | undefined): SignalCatalog {
  const owner = useOwnerPluginId();
  let asked: AdmittedSubject | undefined;
  let refused: AppError | undefined;
  if (subject !== undefined) {
    try {
      asked = admitSubject(subject, owner);
    } catch (error) {
      refused = refusalOf(error);
    }
  }

  const key = asked === undefined ? undefined : `${keyPrefix}${JSON.stringify(asked)}`;
  const [snapshot, refresh] = useShared(key, key === undefined ? idle : loading, readCatalog);
  return useMemo(
    () => ({
      ...snapshot,
      ...(refused === undefined ? {} : { phase: 'error' as const, error: refused }),
      refresh,
    }),
    [snapshot, refused, refresh],
  );
}
