import type { ActionOutcome } from '../../../packages/omniviewdev-runtime/src/ui/runAction';
import type { ActionRequest, ResourceReference, Value } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';

/** The host's apply (`actions.ApplyActionID` in Go): the one action of the host a page may run, and only on the record the window shows it with. */
export const APPLY_ACTION = 'omniview/resource.apply.v1';

/** The bounds of the copy of an apply's document: the request encoder's (`requestJSON.ts`), counted before each node is made. */
const MAX_VALUE_NODES = 262_144;
const MAX_VALUE_DEPTH = 64;

/** The members a page's apply may carry: the record, its route, the action and the document. Anything else refuses the call. */
const APPLY_MEMBERS: Readonly<Record<string, true>> = { route: true, action: true, reference: true, input: true };
/** The members of a run's request that the host reads: none of them may be inherited. */
const RUN_MEMBERS = ['route', 'action', 'input', 'reference', 'typeTarget', 'expectedDescriptor'] as const;

/**
 * What a page asked to apply, as the loader read it once: the connection, the document (a deep, frozen copy made from own data, which the page holds no reference to), and `names`, which says whether the
 * page's reference names exactly a given record (it reads the page's object as own data only, never running a getter). The window compares it with the record it shows, and builds the request it sends from
 * its own record and this document.
 */
export type PageApplyAsk = {
  readonly connection: string;
  readonly input: Value;
  readonly names: (reference: ResourceReference) => boolean;
};

/**
 * The window's admission of a page's apply: the request it built (frozen, from its own record), whether the page that asked is still the page on screen with that record (`current`), and a way to be told
 * when that may have changed (`subscribe`).
 */
export type PageApplyAdmission = {
  readonly request: ActionRequest;
  readonly current: () => boolean;
  readonly subscribe: (listener: () => void) => () => void;
};

/** The window's gate for its pages' applies (`host/pageApply.ts`): an admission, or `undefined` for a request it refuses. */
export type PageApplyGate = (pluginID: string, ask: PageApplyAsk) => PageApplyAdmission | undefined;

let gate: PageApplyGate | undefined;

/** The window gives the gate its pages' applies are held to, while it shows pages. The function it returns takes it back. A page of a loader with no window applies nothing. */
export function providePageApplyGate(next: PageApplyGate): () => void {
  gate = next;
  return () => {
    if (gate === next) {
      gate = undefined;
    }
  };
}

const REFUSED = Symbol('refused');

/** A member of `holder` that is its own data, or `undefined` when it has none: an accessor or an inherited member is `REFUSED`, and no getter runs. */
function own(holder: unknown, key: string): unknown {
  if (typeof holder !== 'object' || holder === null) {
    return REFUSED;
  }

  const member = Object.getOwnPropertyDescriptor(holder, key);
  if (member === undefined) {
    return key in holder ? REFUSED : undefined;
  }

  return 'value' in member ? member.value : REFUSED;
}

/**
 * The own enumerable data members of a plain object, each read once, as a null-prototype snapshot; `undefined` for anything else, an object with an accessor or a symbol key, and an object that inherits one of
 * `inheritable`'s members instead of holding it.
 */
function snapshotOf(holder: unknown, inheritable: readonly string[] = []): Readonly<Record<string, unknown>> | undefined {
  if (typeof holder !== 'object' || holder === null || Array.isArray(holder)) {
    return undefined;
  }

  const snapshot: Record<string, unknown> = Object.create(null) as Record<string, unknown>;
  for (const key of Reflect.ownKeys(holder)) {
    const member = Object.getOwnPropertyDescriptor(holder, key);
    if (typeof key !== 'string' || member === undefined || !('value' in member)) {
      return undefined;
    }

    if (member.enumerable === true) {
      snapshot[key] = member.value;
    }
  }

  return inheritable.some(key => !(key in snapshot) && key in holder) ? undefined : Object.freeze(snapshot);
}

/** A deep, frozen copy of a document made from own data, bounded before each node is made; `undefined` for anything that is not a `Value`. */
function copyValue(value: unknown): Value | undefined {
  let nodes = 0;
  const copy = (node: unknown, depth: number): Value | undefined => {
    if (++nodes > MAX_VALUE_NODES || depth > MAX_VALUE_DEPTH) {
      return undefined;
    }

    const kind = own(node, 'kind');
    const inner = own(node, 'value');
    switch (kind) {
      case 'null':
        return inner === undefined ? Object.freeze({ kind }) : undefined;
      case 'bool':
        return typeof inner === 'boolean' ? Object.freeze({ kind, value: inner }) : undefined;
      case 'double':
        return typeof inner === 'number' ? Object.freeze({ kind, value: inner }) : undefined;
      case 'string':
      case 'int64':
      case 'uint64':
      case 'timestamp':
        return typeof inner === 'string' ? Object.freeze({ kind, value: inner }) : undefined;
      case 'list': {
        const length = own(inner, 'length');
        if (!Array.isArray(inner) || typeof length !== 'number' || nodes + length > MAX_VALUE_NODES) {
          return undefined;
        }

        const items: Value[] = [];
        for (let index = 0; index < length; index++) {
          const item = copy(own(inner, String(index)), depth + 1);
          if (item === undefined) {
            return undefined;
          }

          items.push(item);
        }

        return Object.freeze({ kind, value: Object.freeze(items) });
      }

      case 'map': {
        const members = snapshotOf(inner);
        const keys = members === undefined ? undefined : Object.keys(members);
        if (members === undefined || keys === undefined || nodes + keys.length > MAX_VALUE_NODES) {
          return undefined;
        }

        const entries: Record<string, Value> = {};
        for (const key of keys) {
          const item = copy(members[key], depth + 1);
          if (item === undefined) {
            return undefined;
          }

          Object.defineProperty(entries, key, { value: item, enumerable: true });
        }

        return Object.freeze({ kind, value: Object.freeze(entries) });
      }

      default:
        return undefined;
    }
  };

  return copy(value, 0);
}

/** Whether the page's reference (read as own data, once for each member) names exactly `shown`: the same address, scope entry by scope entry, and the same incarnation. */
function namesRecord(asked: unknown, shown: ResourceReference): boolean {
  const address = own(asked, 'address');
  const incarnation = own(asked, 'incarnation');
  if (incarnation !== shown.incarnation || shown.incarnation === undefined) {
    return false;
  }

  for (const key of ['provider', 'authority', 'type', 'id'] as const) {
    if (own(address, key) !== shown.address[key]) {
      return false;
    }
  }

  const scope = own(address, 'scope');
  if (!Array.isArray(scope) || own(scope, 'length') !== shown.address.scope.length) {
    return false;
  }

  return shown.address.scope.every((entry, index) => {
    const asked = own(scope, String(index));
    return own(asked, 'dimension') === entry.dimension && own(asked, 'value') === entry.value;
  });
}

/** What the page asked to apply, from its snapshot; `undefined` when it carries anything but the record, its route, the action and the document, or any of those is not own data of the right form. */
function applyAsk(request: Readonly<Record<string, unknown>>): PageApplyAsk | undefined {
  const route = snapshotOf(request.route);
  const reference = snapshotOf(request.reference, ['address', 'incarnation']);
  if (Object.keys(request).some(key => !Object.hasOwn(APPLY_MEMBERS, key)) || route === undefined || Object.keys(route).some(key => key !== 'connection')
    || typeof route.connection !== 'string' || route.connection === '' || reference === undefined) {
    return undefined;
  }

  const { connection } = route;
  const input = copyValue(request.input);
  return input === undefined ? undefined : Object.freeze({ connection, input, names: (shown: ResourceReference) => namesRecord(reference, shown) });
}

const denied: ActionOutcome = Object.freeze({ status: 'denied' });

/**
 * Runs a page's request through `send`, admitted once. The members of the request are read as own data (an accessor or an inherited member refuses the call, and no getter runs) and the request that is sent
 * is a copy of them: the action that is classified is the action that is sent. The host's apply is sent only as the window admits it, as the request the window built, and only while the page that asked is
 * the page on screen with that record: when it stops being so, before the send or while the person is asked, the call is stopped (which withdraws the host's question) and the page reads `denied`.
 */
export async function runPageRequest(
  pluginID: string, request: unknown, signal: AbortSignal, send: (request: ActionRequest, signal: AbortSignal) => Promise<ActionOutcome>,
): Promise<ActionOutcome> {
  const snapshot = snapshotOf(request, RUN_MEMBERS);
  if (snapshot === undefined) {
    return denied;
  }

  if (snapshot.action !== APPLY_ACTION) {
    // A run of the page's own plugin: what is sent is a copy of what was classified, with its route's connection read once.
    const connection = own(snapshot.route, 'connection');
    if (connection === REFUSED) {
      return denied;
    }

    return send(Object.freeze({ ...snapshot, route: Object.freeze({ connection }) }) as ActionRequest, signal);
  }

  const ask = applyAsk(snapshot);
  const admission = ask === undefined ? undefined : gate?.(pluginID, ask);
  if (admission === undefined || !admission.current()) {
    return denied;
  }

  const moved = new AbortController();
  const stop = () => {
    moved.abort(new DOMException('The page on screen changed.', 'AbortError'));
  };

  const watch = () => {
    if (!admission.current()) {
      stop();
    }
  };

  const unsubscribe = admission.subscribe(watch);
  if (signal.aborted) {
    stop();
  } else {
    signal.addEventListener('abort', stop, { once: true });
  }

  try {
    const outcome = await send(admission.request, moved.signal);
    return moved.signal.aborted && !signal.aborted ? denied : outcome;
  } finally {
    unsubscribe();
    signal.removeEventListener('abort', stop);
  }
}
