import type { ApplyIntent, EditorAction, EditorBridge, EditorEvent, EditorMutation, EditorSession, PolicyIntent, ReviewPreview, ShellCommand } from './bridge';
import { rebaseSource } from './rebase';

type Document = {
  readonly session: EditorSession;
  readonly baseline: string;
  readonly draft: string;
  readonly baseSnapshot: string;
  readonly version: number;
};

type Operation = 'apply' | 'confirm' | 'policy' | 'refresh';
type Pending = { readonly id: number; readonly lease: string; readonly mayWrite: boolean };
type Snapshot = {
  readonly document?: Document | undefined;
  readonly lease: string;
  readonly selected: boolean;
  readonly focus: number;
  readonly preview?: ReviewPreview | undefined;
  readonly operation?: Operation | undefined;
  readonly pending?: Pending | undefined;
  readonly schema?: Readonly<Record<string, unknown>> | undefined;
  readonly result?: string | undefined;
  readonly stale: boolean;
  readonly staleAt?: string | undefined;
  readonly conflictField?: string | undefined;
};

export type EditorStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly read: () => Snapshot;
  readonly connect: () => () => void;
  readonly edit: (draft: string) => void;
  readonly reset: () => void;
  readonly rebase: () => void;
  readonly apply: (intent: ApplyIntent | { readonly previewId: string }) => void;
  readonly cancelReview: () => void;
  readonly selectResource: () => void;
  readonly setPolicy: (intent: PolicyIntent) => void;
  readonly command: (command: ShellCommand) => void;
};

const EMPTY: Snapshot = { lease: '', selected: false, focus: 0, stale: false };
const REQUIRES_NEW_SOURCE: Readonly<Record<string, true>> = {
  OUTCOME_UNKNOWN: true,
  STALE: true,
  CONFLICT: true,
  ALREADY_EXISTS: true,
  RESET_REQUIRED: true,
  NOT_FOUND: true,
};

export function hasFreshSource(state: Snapshot): boolean {
  const { document } = state;
  return document !== undefined && document.session.snapshotId !== (state.staleAt ?? document.baseSnapshot);
}

/** Keep the draft and its model independent of the native visibility lease. */
export function createEditorStore(bridge: EditorBridge): EditorStore {
  let state = EMPTY;
  let version = 0;
  let sequence = 0;
  const subscribers = new Set<() => void>();
  function publish(next: Snapshot) {
    state = next;
    for (const listener of subscribers) {
      listener();
    }
  }

  function send(action: EditorAction) {
    return bridge.send({ ...action, lease: state.lease });
  }

  function request(operation: Operation, action: EditorMutation) {
    if (state.lease === '' || !state.selected || state.operation !== undefined || state.stale) {
      return;
    }

    const mayWrite = action.op === 'confirm' || (action.op === 'apply' && action.action === 'direct');
    const pending = { id: ++sequence, lease: state.lease, mayWrite };
    // WebKit delivers replies in a later turn. Reject oversized envelopes before marking the editor busy.
    if (send({ ...action, requestId: pending.id })) {
      publish({ ...state, operation, pending, result: undefined });
    } else {
      publish({ ...state, result: 'RESOURCE_LIMIT' });
    }
  }

  function dirty(document = state.document) {
    return document !== undefined && document.draft !== document.baseline;
  }

  function reportDirty(value: boolean) {
    const snapshotId = state.document?.session.snapshotId;
    if (snapshotId !== undefined) {
      send({ op: 'draftState', dirty: value, snapshotId });
    }
  }

  function receive(event: EditorEvent) {
    switch (event.event) {
      case 'clear':
        publish(EMPTY);
        return;
      case 'session': {
        const current = state.document;
        const schema = current?.session.schemaKey === event.schemaKey ? state.schema : undefined;
        // The host retires the WebView when its exact resource/visit is replaced.
        if (current === undefined || state.operation === 'refresh' || !dirty(current)) {
          const changed = current?.baseline !== event.text;
          publish({ ...state, stale: false, staleAt: undefined, operation: undefined, pending: undefined, preview: undefined,
            schema,
            result: state.operation === 'refresh' ? 'SAVED' : state.result,
            document: { session: event, draft: event.text, baseline: event.text, baseSnapshot: event.snapshotId,
              version: changed ? ++version : current.version } });
        } else {
          publish({ ...state, schema, stale: state.stale || event.text !== current.baseline, document: { ...current, session: event } });
        }

        if (current?.session.snapshotId !== event.snapshotId) {
          reportDirty(dirty());
        }

        return;
      }

      case 'visibility':
        if (event.lease !== state.lease || event.selected !== state.selected) {
          const pending = state.pending?.mayWrite ? state.pending : undefined;
          const interrupted = pending === undefined && (state.operation === 'apply' || state.preview !== undefined);
          publish({ ...state, lease: event.lease, selected: event.selected, preview: undefined, pending,
            operation: pending !== undefined || state.operation === 'refresh' ? state.operation : undefined,
            result: interrupted ? 'REVIEW_CANCELLED' : state.result });
        }

        return;
      case 'focus':
        if (event.lease === state.lease && state.lease !== '') {
          publish({ ...state, focus: state.focus + 1 });
        }

        return;
      case 'schema': {
        const current = state.document?.session;
        if (current?.snapshotId === event.snapshotId && current?.schemaKey === event.schemaKey) {
          publish({ ...state, schema: event.schema });
        }

        return;
      }

      case 'policy':
      case 'preview':
      case 'result':
        break;
    }

    const pending = state.pending;
    const matched = pending !== undefined && pending.id === event.requestId && pending.lease === event.lease;
    const active = event.lease !== '' && event.lease === state.lease;
    if (event.event === 'preview' && matched && state.operation === 'apply') {
      // An old-lease preview proves this attempt stopped before dispatch.
      publish({ ...state, operation: undefined, pending: undefined, preview: active ? event : undefined,
        result: active ? undefined : 'REVIEW_CANCELLED' });
    } else if (event.event === 'result' && (matched ||
          (active && event.code === 'EXPIRED' && state.preview?.requestId === event.requestId && state.operation === undefined))) {
      const result = state.operation === 'policy' && event.code !== 'POLICY_CHANGED' ? 'POLICY_FAILED' : event.code;
      publish({ ...state, result, pending: undefined, preview: undefined, operation: event.code === 'applied' ? 'refresh' : undefined,
        stale: state.stale || Object.hasOwn(REQUIRES_NEW_SOURCE, event.code),
        staleAt: Object.hasOwn(REQUIRES_NEW_SOURCE, event.code) ? state.document?.session.snapshotId : state.staleAt });
      if (event.code === 'applied') {
        reportDirty(false);
      }
    } else if (event.event === 'policy' && active && (event.requestId === undefined || matched) && state.document !== undefined) {
      const { document } = state;
      const { requireReview, policyAvailable, directByDefault, rule, policyStamp } = event;
      publish({ ...state, document: { ...document, session: { ...document.session, requireReview, policyAvailable, directByDefault, rule, policyStamp } },
        pending: matched ? undefined : pending,
        operation: matched ? undefined : state.operation,
        result: matched ? 'POLICY_SAVED' : state.result });
    }
  }

  return {
    subscribe(listener: () => void) {
      subscribers.add(listener);
      return () => {
        subscribers.delete(listener);
      };
    },
    read: () => state,
    connect() {
      const disconnect = bridge.listen(receive);
      bridge.send({ op: 'ready' });
      return disconnect;
    },
    edit(draft: string) {
      const { document } = state;
      if (document === undefined || document.draft === draft || state.operation !== undefined || state.preview !== undefined) {
        return;
      }

      const wasDirty = dirty(document);
      publish({ ...state, document: { ...document, draft },
        result: state.stale && state.result?.startsWith('REBASE_') !== true ? state.result : undefined, conflictField: undefined });
      if (wasDirty !== dirty()) {
        reportDirty(!wasDirty);
      }
    },
    reset() {
      const { document } = state;
      if (document === undefined || !dirty(document) || state.operation !== undefined || state.preview !== undefined) {
        return;
      }

      const { session } = document;
      const saved = session.text;
      const stale = state.stale && !hasFreshSource(state);
      publish({ ...state, document: { ...document, baseline: saved, draft: saved, baseSnapshot: session.snapshotId, version: ++version },
        result: stale ? state.result : undefined, stale, staleAt: stale ? state.staleAt : undefined, conflictField: undefined });
      reportDirty(false);
    },
    rebase() {
      const { document } = state;
      if (document === undefined || !state.stale || !hasFreshSource(state) || !dirty(document) ||
          state.operation !== undefined || state.preview !== undefined || !state.selected || state.lease === '') {
        return;
      }

      const { session } = document;
      const rebased = rebaseSource(document.baseline, document.draft, session.text);
      if (rebased.kind !== 'merged') {
        publish({ ...state, result: rebased.kind === 'conflict' ? 'REBASE_CONFLICT' : 'REBASE_INVALID',
          conflictField: rebased.kind === 'conflict' ? rebased.paths[0] : undefined });
        return;
      }

      publish({ ...state, document: { ...document, baseline: session.text, draft: rebased.text, baseSnapshot: session.snapshotId, version: ++version },
        stale: false, staleAt: undefined, result: 'REBASED', conflictField: undefined });
      if (!dirty()) {
        reportDirty(false);
      }
    },
    apply(intent: ApplyIntent | { readonly previewId: string }) {
      const { document, preview } = state;
      if (document === undefined || !document.session.editable || !dirty(document)) {
        return;
      }

      const { draft } = document;
      if ('previewId' in intent) {
        if (preview?.previewId === intent.previewId) {
          request('confirm', { op: 'confirm', previewId: intent.previewId, draft });
        }
      } else if (preview === undefined) {
        request('apply', { op: 'apply', draft, ...intent });
      }
    },
    cancelReview() {
      const { preview } = state;
      if (preview === undefined || state.operation !== undefined) {
        return;
      }

      send({ op: 'cancelReview', previewId: preview.previewId });
      publish({ ...state, preview: undefined, result: 'REVIEW_CANCELLED' });
    },
    selectResource() {
      if (state.lease !== '' && !state.selected && state.operation === undefined) {
        send({ op: 'selectResource' });
      }
    },
    setPolicy(intent: PolicyIntent) {
      if (state.document?.session.policyAvailable !== true || state.preview !== undefined) {
        return;
      }

      request('policy', intent);
    },
    command(command: ShellCommand) {
      if (state.lease !== '') {
        send({ op: 'command', command });
      }
    },
  };
}
