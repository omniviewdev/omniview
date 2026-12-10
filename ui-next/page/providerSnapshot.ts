import { useCallback, useEffectEvent, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';

export type SnapshotRow = { readonly key: string; readonly name: string; readonly qualifier: string; readonly value: string };

type SnapshotResult = {
  readonly kind: 'ready';
  readonly rows: readonly SnapshotRow[];
  readonly count: string;
  readonly buckets: ReadonlyMap<string, number>;
  readonly missingCount: number;
  readonly nullCount: number;
  readonly otherCount: number;
  readonly truncated: boolean;
  readonly observedAt: string;
};

export type SnapshotFailure = { readonly kind: 'failed'; readonly message: string; readonly retryable: boolean };
type SnapshotAnswer = SnapshotResult | SnapshotFailure;

export type SnapshotReader = {
  readonly read: (selected: readonly string[], signal: AbortSignal, refresh: boolean) => Promise<SnapshotAnswer>;
  readonly close: () => void;
};

type AvailableSnapshot = {
  readonly contextKey: string;
  readonly scopeLabel: string;
  readonly qualifierLabel: string;
  readonly reader: () => SnapshotReader;
};

/** The host supplies this adapter. The contribution may only describe a scoped target, not make the read. */
export type ListProviderAccess = { readonly field: string } & (AvailableSnapshot | { readonly unavailable: string });

export type SnapshotRead = SnapshotAnswer | { readonly kind: 'loading' };
const LOADING: SnapshotRead = { kind: 'loading' };
const READ_FAILED: SnapshotFailure = { kind: 'failed', message: 'The scoped snapshot could not be read.', retryable: true };

const clock = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'long' });
export const snapshotTime = (observedAt: string) => clock.format(new Date(observedAt));

const noVisibilitySubscription = () => () => undefined;
const documentVisible = () => !document.hidden;

function subscribeVisibility(change: () => void) {
  document.addEventListener('visibilitychange', change);
  return () => {
    document.removeEventListener('visibilitychange', change);
  };
}

type Request = { readonly scope: string; readonly selected: readonly string[] };
type Active = { readonly reader: SnapshotReader; request?: Request; controller?: AbortController };
type Publication = { readonly request: Request; readonly result: SnapshotAnswer };

async function read(active: Active, request: Request, replace: boolean, publish: (value: Publication) => void) {
  active.controller?.abort();
  const controller = new AbortController();
  active.controller = controller;
  active.request = request;
  const { signal } = controller;
  let result: SnapshotAnswer;
  try {
    result = await active.reader.read(request.selected, signal, replace);
  } catch {
    result = READ_FAILED;
  }

  if (!signal.aborted) {
    publish({ request, result });
  }
}

/** A picker and its active lens share one source. Values change only the finite window, not its acquisition. */
export function useListProviderSnapshot(access: ListProviderAccess | undefined, selected: readonly string[], wanted: boolean) {
  const visible = useSyncExternalStore(wanted ? subscribeVisibility : noVisibilitySubscription, documentVisible);
  const available = wanted && visible && access !== undefined && 'reader' in access ? access : undefined;
  const scope = available?.contextKey;
  const request = useMemo(() => scope === undefined ? undefined : { scope, selected }, [scope, selected]);
  const [reply, setReply] = useState<Publication>();
  const current = useRef<Active | undefined>(undefined);

  const connect = useEffectEvent(() => {
    if (available === undefined) {
      return;
    }

    const active: Active = { reader: available.reader() };
    current.current = active;
    // Activity disconnects this effect even if the scope is unchanged on return.
    return () => {
      active.controller?.abort();
      active.reader.close();
      current.current = undefined;
      setReply(undefined);
    };
  });
  useLayoutEffect(() => connect(), [scope]);
  useLayoutEffect(() => {
    const active = current.current;
    if (active !== undefined && request !== undefined) {
      void read(active, request, false, setReply);
      return () => active.controller?.abort();
    }
  }, [request]);

  const ask = useCallback(async (replace: boolean) => {
    const active = current.current;
    if (active?.request !== undefined) {
      setReply(undefined);
      await read(active, active.request, replace, setReply);
    }
  }, []);
  return {
    view: request === undefined ? undefined : reply?.request === request ? reply.result : LOADING,
    // Counts exclude the facet's own selection. Keep them while a new window
    // is read from this holder, but not across a refresh or change of scope.
    counts: request !== undefined && reply?.request.scope === request.scope && reply.result.kind === 'ready' ? reply.result : undefined,
    ask,
  };
}
