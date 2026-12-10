import type { EditorAction, EditorBridge, EditorEvent, EditorSession, ReviewPreview, ShellCommand } from './bridge';

type Document = {
  readonly session: EditorSession;
  readonly baseline: string;
  readonly draft: string;
  readonly version: number;
};

type Operation = 'apply' | 'confirm' | 'policy' | 'refresh';
type Snapshot = {
  readonly document?: Document | undefined;
  readonly lease: string;
  readonly focus: number;
  readonly preview?: ReviewPreview | undefined;
  readonly operation?: Operation | undefined;
  readonly schema?: Readonly<Record<string, unknown>> | undefined;
  readonly result?: string | undefined;
  readonly stale: boolean;
};

export type EditorStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly read: () => Snapshot;
  readonly connect: () => () => void;
  readonly edit: (draft: string) => void;
  readonly reset: () => void;
  readonly apply: () => void;
  readonly cancelReview: () => void;
  readonly setPolicy: (op: 'setRequireReview' | 'enrollDirect', required: boolean) => void;
  readonly command: (command: ShellCommand) => void;
};

const EMPTY: Snapshot = { lease: '', focus: 0, stale: false };
const REQUIRES_NEW_SOURCE: Readonly<Record<string, true>> = {
  OUTCOME_UNKNOWN: true,
  STALE: true,
  CONFLICT: true,
  ALREADY_EXISTS: true,
  RESET_REQUIRED: true,
  NOT_FOUND: true,
};

/** Keep the draft and its model independent of the native visibility lease. */
export function createEditorStore(bridge: EditorBridge): EditorStore {
  let state = EMPTY;
  let version = 0;
  const subscribers = new Set<() => void>();
  function publish(next: Snapshot) {
    state = next;
    for (const listener of subscribers) {
      listener();
    }
  }

  function send(action: EditorAction) {
    bridge.send({ ...action, lease: state.lease });
  }

  function request(operation: Operation, action: EditorAction) {
    if (state.lease === '' || state.operation !== undefined || state.stale) {
      return;
    }

    publish({ ...state, operation, result: undefined });
    send(action);
  }

  function dirty(document = state.document) {
    return document !== undefined && document.draft !== document.baseline;
  }

  function reportDirty(value: boolean) {
    bridge.send({ op: 'draftState', lease: state.lease, dirty: value });
  }

  function receive(event: EditorEvent) {
    switch (event.event) {
      case 'clear':
        publish(EMPTY);
        return;
      case 'session': {
        const current = state.document;
        // The host retires the WebView when its exact resource/visit is replaced.
        if (current === undefined || state.operation === 'refresh' || !dirty(current)) {
          const changed = current?.baseline !== event.text;
          publish({ ...state, stale: false, operation: undefined, preview: undefined,
            document: { session: event, draft: event.text, baseline: event.text, version: changed ? ++version : current.version } });
          if (dirty(current)) {
            reportDirty(false);
          }
        } else {
          publish({ ...state, stale: state.stale || event.text !== current.baseline, document: { ...current, session: event } });
        }

        return;
      }

      case 'visibility':
        if (event.lease !== state.lease) {
          const interrupted = state.operation === 'apply' || state.preview !== undefined;
          publish({ ...state, lease: event.lease, preview: undefined,
            operation: state.operation === 'refresh' ? 'refresh' : undefined,
            result: interrupted ? 'REVIEW_CANCELLED' : state.result,
            stale: state.stale || state.operation === 'confirm' });
        }

        return;
      case 'focus':
        publish({ ...state, focus: state.focus + 1 });
        return;
      case 'schema':
        publish({ ...state, schema: event.schema });
        return;
      case 'policy':
      case 'preview':
      case 'result':
        if (event.lease !== state.lease || state.lease === '') {
          return;
        }

        break;
    }

    if (event.event === 'preview' && state.operation === 'apply') {
      publish({ ...state, operation: undefined, preview: event });
    } else if (event.event === 'result' && (state.operation !== undefined || state.preview !== undefined)) {
      const result = state.operation === 'policy' && event.code !== 'POLICY_CHANGED' ? 'POLICY_FAILED' : event.code;
      publish({ ...state, result, preview: undefined, operation: event.code === 'applied' ? 'refresh' : undefined,
        stale: state.stale || Object.hasOwn(REQUIRES_NEW_SOURCE, event.code) });
      if (event.code === 'applied') {
        reportDirty(false);
      }
    } else if (event.event === 'policy' && state.document !== undefined) {
      const { document } = state;
      const { requireReview, policyAvailable, directByDefault } = event;
      publish({ ...state, document: { ...document, session: { ...document.session, requireReview, policyAvailable, directByDefault } },
        operation: state.operation === 'policy' ? undefined : state.operation,
        result: state.operation === 'policy' ? 'POLICY_SAVED' : state.result });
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
      publish({ ...state, document: { ...document, draft }, result: state.stale ? state.result : undefined });
      if (wasDirty !== dirty()) {
        reportDirty(!wasDirty);
      }
    },
    reset() {
      const { document } = state;
      if (document === undefined || !dirty(document) || state.operation !== undefined || state.preview !== undefined) {
        return;
      }

      const saved = document.session.text;
      publish({ ...state, document: { ...document, baseline: saved, draft: saved, version: ++version }, result: undefined });
      reportDirty(false);
    },
    apply() {
      const { document, preview } = state;
      if (document === undefined || !document.session.editable || !dirty(document)) {
        return;
      }

      const { draft } = document;
      if (preview === undefined) {
        request('apply', { op: 'apply', draft });
      } else {
        request('confirm', { op: 'confirm', previewId: preview.previewId, draft });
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
    setPolicy(op: 'setRequireReview' | 'enrollDirect', required: boolean) {
      if (state.document?.session.policyAvailable !== true || state.preview !== undefined) {
        return;
      }

      request('policy', { op, required });
    },
    command(command: ShellCommand) {
      if (state.lease !== '') {
        send({ op: 'command', command });
      }
    },
  };
}
