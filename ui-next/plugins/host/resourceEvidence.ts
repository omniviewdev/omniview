import type { ResourceReference } from '@omniviewdev/runtime/ui/v1';
import { createContext } from 'react';
import type { AuditLogConfiguration } from './auditLogConfiguration';
import type { PlaceTerms } from './detailScope';

export type EvidenceSubject = {
  readonly pluginID: string;
  readonly connectionID: string;
  readonly reference: ResourceReference;
};

type ReadRange = { readonly from: string; readonly to: string };
export type EvidenceRequest = EvidenceSubject & ReadRange & { readonly clientToken: string; readonly limit: number; readonly cursor?: string };

type Actor = { readonly role: string; readonly subject: string; readonly realm: string };
export type EvidenceRow = {
  readonly key: string;
  readonly time: string;
  readonly action: string;
  readonly stage: string;
  readonly outcome: string;
  readonly match: string;
  readonly actors?: readonly Actor[];
};
export type EvidenceResult = {
  readonly state: string;
  readonly rows?: readonly EvidenceRow[];
  readonly coverage?: string;
  readonly continuity?: string;
  readonly sourceID?: string;
  readonly cursor?: string;
};

type ReadCall = PromiseLike<EvidenceResult> & { readonly cancel: () => Promise<void> };
export type EvidenceWindow = {
  readonly auditLogs?: AuditLogConfiguration;
  readonly read: (request: EvidenceRequest) => ReadCall;
  readonly close: (plugin: string, connection: string, token: string) => void;
  readonly watch: (subject: EvidenceSubject, token: string, invalidate: () => void) => () => void;
};

export const ResourceEvidenceContext = createContext<EvidenceWindow | undefined>(undefined);

type PanelState =
  | { readonly kind: 'idle' | 'reading' | 'cancelled' | 'changed' | 'expired' | 'disconnected' | 'failed' }
  | { readonly kind: 'refused'; readonly state: string }
  | { readonly kind: 'ready'; readonly result: EvidenceResult; readonly range: ReadRange };

type Session = {
  readonly place: PlaceTerms;
  readonly request: EvidenceRequest;
  stopWatching?: () => void;
  call?: ReadCall | undefined;
  cursor?: string | undefined;
  expiry?: number | undefined;
};

const IDLE: PanelState = { kind: 'idle' };
const PAGE_SIZE = 25;
const VIEW_LIFETIME_MS = 60_000;

/** One visible detail panel, never a page-memory entry, query cache, or background reader. */
export function createEvidenceRead(client: EvidenceWindow) {
  let current: Session | undefined;
  let snapshot: PanelState = IDLE;
  const listeners = new Set<() => void>();

  function publish(next: PanelState): void {
    if (snapshot !== next) {
      snapshot = next;
      for (const listener of listeners) {
        listener();
      }
    }
  }

  function stop(): void {
    const session = current;
    current = undefined;
    if (session) {
      session.stopWatching?.();
      clearTimeout(session.expiry);
      if (session.call) {
        void session.call.cancel().catch(() => undefined);
      }

      client.close(session.request.pluginID, session.request.connectionID, session.request.clientToken);
    }
  }

  function clear(next: PanelState = IDLE): void {
    stop();
    publish(next);
  }

  function load(session: Session): void {
    if (!session.place.current()) {
      clear({ kind: 'changed' });
      return;
    }

    clearTimeout(session.expiry);
    const call = client.read(session.cursor ? { ...session.request, cursor: session.cursor } : session.request);
    session.call = call;
    publish({ kind: 'reading' });
    void Promise.resolve(call).then(result => {
      if (current !== session) {
        client.close(session.request.pluginID, session.request.connectionID, session.request.clientToken);
        return;
      }

      session.call = undefined;
      if (!session.place.current()) {
        clear({ kind: 'changed' });
        return;
      }

      if (result.state !== 'ok') {
        clear({ kind: 'refused', state: result.state });
        return;
      }

      session.cursor = result.cursor;
      session.expiry = window.setTimeout(() => {
        clear({ kind: 'expired' }); 
      }, VIEW_LIFETIME_MS);
      publish({ kind: 'ready', result, range: { from: session.request.from, to: session.request.to } });
    }, () => {
      if (current === session) {
        session.call = undefined;
        clear({ kind: 'failed' });
      }
    });
  }

  return {
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    read(subject: EvidenceSubject, minutes: number, place: PlaceTerms | undefined): void {
      if (current?.call) {
        return;
      }

      if (!place?.current()) {
        clear({ kind: 'disconnected' });
        return;
      }

      if (typeof crypto.randomUUID !== 'function') {
        clear({ kind: 'failed' });
        return;
      }

      stop();
      const to = Date.now();
      const request = {
        ...subject, clientToken: crypto.randomUUID(), from: new Date(to - minutes * 60_000).toISOString(), to: new Date(to).toISOString(), limit: PAGE_SIZE,
      };
      const session: Session = { place, request };
      current = session;
      const invalidate = () => {
        if (current === session) {
          clear({ kind: 'changed' });
        }
      };

      const stopPlace = place.watch(() => {
        if (!place.current()) {
          invalidate();
        }
      });
      const stopClient = client.watch(subject, request.clientToken, invalidate);
      session.stopWatching = () => {
        stopPlace();
        stopClient();
      };

      if (current === session) {
        load(session);
      } else {
        session.stopWatching();
      }
    },
    next(): void {
      if (current?.cursor && !current.call) {
        load(current);
      }
    },
    cancel: () => {
      clear({ kind: 'cancelled' }); 
    },
    clear,
  };
}
