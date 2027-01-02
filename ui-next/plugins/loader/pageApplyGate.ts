import type { PageApplyHooks } from '../../../packages/omniviewdev-runtime/src/ui/callAction';
import type { Approval } from '../../../packages/omniviewdev-runtime/src/action/hostTypes';
import type { ActionOutcome } from '../../../packages/omniviewdev-runtime/src/ui/runAction';
import type {
  ActionRequest,
  PluginActionRequest,
  ResourceReference,
  Value,
} from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';

/** The host's apply (`actions.ApplyActionID` in Go): the one action of the host a page may run, and only on the record the window shows it with. */
export const APPLY_ACTION = 'omniview/resource.apply.v1';

/** The bounds of the copy of an apply's document: the request encoder's (`requestJSON.ts`), counted before each member is read or copied. */
const MAX_VALUE_NODES = 262_144;
const MAX_VALUE_DEPTH = 64;
/** UTF-16 units of the document's text, keys included: the encoder's 32 MiB of UTF-8 is at least this many units' worth. */
const MAX_VALUE_UNITS = (32 << 20) / 3;

/** The members a page's apply may carry: the record, its route, the action and the document. Anything else refuses the call. */
const APPLY_MEMBERS: Readonly<Record<string, true>> = {
  route: true,
  action: true,
  reference: true,
  input: true,
};
/** The members of a run's request that the host reads: none of them may be inherited. */
const RUN_MEMBERS = [
  'route',
  'action',
  'input',
  'reference',
  'typeTarget',
  'expectedDescriptor',
] as const;

/**
 * What a page asked to apply, as the loader read it once: the connection, the document (a deep, frozen copy made from own data, which the page holds no reference to), and `names`, which says whether the
 * page's reference names exactly a given record (it reads the page's reference as own data only, never running a getter, and any failure is a no). The window compares it with the record it shows, and
 * builds the request it sends from its own record and this document.
 */
export type PageApplyAsk = {
  readonly connection: string;
  readonly input: Value;
  readonly names: (reference: ResourceReference) => boolean;
};

/**
 * The window's admission of a page's apply: the request it built (frozen, from its own record), whether the page that asked is still the page on screen with that object (`current`, whatever version of it),
 * whether another object of the same name stands there (`replaced`), what tells the person that the window took the apply back (`closed`), and a way to be told when `current` may have changed (`subscribe`).
 */
export type PageApplyAdmission = {
  readonly request: ActionRequest;
  readonly current: () => boolean;
  readonly replaced: () => boolean;
  readonly closed: (replaced: boolean) => void;
  readonly subscribe: (listener: () => void) => () => void;
};

/** The window's gate for its pages' applies (`host/pages/pageApply.ts`): an admission, or `undefined` for a request it refuses. */
export type PageApplyGate = (pluginID: string, ask: PageApplyAsk) => PageApplyAdmission | undefined;

/**
 * How a page's runs reach the host: a run of the page's own plugin (`run`), the host's apply (`apply`, which checks the page at send and says when it sent), and the withdrawal of an apply that was sent and not
 * yet approved (`withdraw`, which answers whether the host withdrew it).
 */
export type PageRunTransport = {
  readonly run: (
    request: ActionRequest | PluginActionRequest,
    signal: AbortSignal,
  ) => Promise<ActionOutcome>;
  readonly apply: (
    request: ActionRequest,
    signal: AbortSignal,
    hooks: PageApplyHooks,
  ) => Promise<ActionOutcome>;
  readonly withdraw: (request: ActionRequest) => Promise<boolean>;
};

/**
 * The window's side of a run of its page in front (`host/pages/pageFront.ts`): how a question the host answers is put to the person in the window, or `undefined` where the page is not in front, and the host then asks
 * in its own window.
 */
export type PageFront = (
  pluginID: string,
  request: ActionRequest | PluginActionRequest,
  signal: AbortSignal,
) => Approval['ask'] | undefined;

let front: PageFront | undefined;

export function providePageFront(next: PageFront): () => void {
  front = next;
  return () => {
    if (front === next) {
      front = undefined;
    }
  };
}

export const pageFront: PageFront = (pluginID, request, signal) =>
  front?.(pluginID, request, signal);

/** The window's watch of its pages' runs (`host/window/useViewNavigation.tsx`): told that one is out, it answers what to call once the host has answered it. A run that is out may still write, whatever the person leaves. */
export type PageRuns = (pluginID: string, connection: string) => (() => void) | undefined;

let runs: PageRuns | undefined;

export function providePageRuns(next: PageRuns): () => void {
  runs = next;
  return () => {
    if (runs === next) {
      runs = undefined;
    }
  };
}

/** `call`, the run of a page as it goes to the host, watched until it is answered. */
export async function watchedRun<T>(
  pluginID: string,
  connection: string,
  call: () => Promise<T>,
): Promise<T> {
  const done = runs?.(pluginID, connection);
  try {
    return await call();
  } finally {
    done?.();
  }
}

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

/** What a page handed the loader that is not plain data: an accessor, an inherited member, an exotic object, a trap that threw, or past a bound. Caught where the call is admitted, and read as a denial. */
class NotData extends Error {}

const notData = (): never => {
  throw new NotData();
};

/** Whether `value` is a plain object (of `Object.prototype` or none) or, with `array`, a plain array. A Proxy's trap that throws throws here, and is not data. */
function plain(value: unknown, array: boolean): value is Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value) !== array) {
    return false;
  }

  const prototype: unknown = Object.getPrototypeOf(value);
  return array
    ? prototype === Array.prototype
    : prototype === Object.prototype || prototype === null;
}

/** The own data member `key` of a plain object, or `undefined` when it has none; an accessor or an inherited member is not data, and no getter runs. */
function member(holder: Record<string, unknown>, key: string): unknown {
  const descriptor = Object.getOwnPropertyDescriptor(holder, key);
  if (descriptor === undefined) {
    return key in holder ? notData() : undefined;
  }

  return 'value' in descriptor ? descriptor.value : notData();
}

/**
 * The own enumerable data members of a plain object, each read once, as a frozen null-prototype snapshot, holding no more than `limit` members (counted before any is read); an object that inherits one of
 * `inheritable`'s members instead of holding it is not data.
 */
function snapshotOf(
  holder: unknown,
  limit: number,
  inheritable: readonly string[] = [],
): Readonly<Record<string, unknown>> {
  if (!plain(holder, false)) {
    return notData();
  }

  const keys = Reflect.ownKeys(holder);
  if (keys.length > limit) {
    return notData();
  }

  const snapshot: Record<string, unknown> = Object.create(null) as Record<string, unknown>;
  for (const key of keys) {
    const descriptor =
      typeof key === 'string' ? Object.getOwnPropertyDescriptor(holder, key) : undefined;
    if (typeof key !== 'string' || descriptor === undefined || !('value' in descriptor)) {
      return notData();
    }

    if (descriptor.enumerable === true) {
      snapshot[key] = descriptor.value;
    }
  }

  for (const key of inheritable) {
    if (!(key in snapshot) && key in holder) {
      return notData();
    }
  }

  return Object.freeze(snapshot);
}

/**
 * A deep, frozen copy of a document made from plain data: each list and map is counted against the node bound before any of its members is read, each string against the text bound before it is kept, and the
 * depth bounds a cycle.
 */
function copyValue(value: unknown): Value {
  let nodes = 0;
  let units = 0;
  const text = (string: unknown): string => {
    if (typeof string !== 'string' || (units += string.length) > MAX_VALUE_UNITS) {
      return notData();
    }

    return string;
  };

  const copy = (node: unknown, depth: number): Value => {
    if (++nodes > MAX_VALUE_NODES || depth > MAX_VALUE_DEPTH || !plain(node, false)) {
      return notData();
    }

    const kind = member(node, 'kind');
    const inner = member(node, 'value');
    switch (kind) {
      case 'null':
        return inner === undefined ? Object.freeze({ kind }) : notData();
      case 'bool':
        return typeof inner === 'boolean' ? Object.freeze({ kind, value: inner }) : notData();
      case 'double':
        return typeof inner === 'number' ? Object.freeze({ kind, value: inner }) : notData();
      case 'string':
      case 'int64':
      case 'uint64':
      case 'timestamp':
        return Object.freeze({ kind, value: text(inner) });
      case 'list': {
        if (!plain(inner, true)) {
          return notData();
        }

        const length = member(inner, 'length');
        if (
          typeof length !== 'number' ||
          !Number.isSafeInteger(length) ||
          length < 0 ||
          nodes + length > MAX_VALUE_NODES
        ) {
          return notData();
        }

        const items: Value[] = [];
        for (let index = 0; index < length; index++) {
          items.push(copy(member(inner, String(index)), depth + 1));
        }

        return Object.freeze({ kind, value: Object.freeze(items) });
      }

      case 'map': {
        const members = snapshotOf(inner, MAX_VALUE_NODES - nodes);
        const entries: Record<string, Value> = {};
        for (const key of Object.keys(members)) {
          Object.defineProperty(entries, text(key), {
            value: copy(members[key], depth + 1),
            enumerable: true,
          });
        }

        return Object.freeze({ kind, value: Object.freeze(entries) });
      }

      default:
        return notData();
    }
  };

  return copy(value, 0);
}

/** Whether the page's reference (a snapshot of its own data) names exactly `shown`: the same address, scope entry by scope entry, and the same incarnation. Anything that is not data names nothing. */
function namesRecord(asked: Readonly<Record<string, unknown>>, shown: ResourceReference): boolean {
  try {
    const address = snapshotOf(asked.address, 6);
    if (
      asked.incarnation !== shown.incarnation ||
      shown.incarnation === undefined ||
      (['provider', 'authority', 'type', 'id'] as const).some(
        (key) => address[key] !== shown.address[key],
      )
    ) {
      return false;
    }

    const { scope } = address;
    if (!plain(scope, true) || member(scope, 'length') !== shown.address.scope.length) {
      return false;
    }

    return shown.address.scope.every((entry, index) => {
      const asked = snapshotOf(member(scope, String(index)), 2);
      return asked.dimension === entry.dimension && asked.value === entry.value;
    });
  } catch {
    return false;
  }
}

/** What the page asked to apply, from its snapshot; it refuses (throws `NotData`) a request that carries anything but the record, its route, the action and the document, or any of those in another form. */
function applyAsk(request: Readonly<Record<string, unknown>>): PageApplyAsk {
  const route = snapshotOf(request.route, 1);
  const reference = snapshotOf(request.reference, 2, ['address', 'incarnation']);
  const { connection } = route;
  if (
    Object.keys(request).some((key) => !Object.hasOwn(APPLY_MEMBERS, key)) ||
    typeof connection !== 'string' ||
    connection === ''
  ) {
    return notData();
  }

  const input = copyValue(request.input);
  return Object.freeze({
    connection,
    input,
    names: (shown: ResourceReference) => namesRecord(reference, shown),
  });
}

const denied: ActionOutcome = Object.freeze({ status: 'denied' });
/** What the window itself took back is told apart from a decline: nobody answered it. */
const withdrawnByWindow: ActionOutcome = Object.freeze({ status: 'denied', withdrawn: true });
/** Another object of the same name stands where the question was asked from: said as the host says an object that no longer holds what was shown. */
const objectChanged: ActionOutcome = Object.freeze({
  status: 'error',
  code: 'CONFLICT',
  message: 'The object changed. Review again.',
  unchanged: true,
});

/** The request read once: a frozen snapshot of the run, or the admitted apply. `undefined` for anything that is not plain data or past a bound: the call is denied, and nothing of the page's is said. */
function admitRequest(
  pluginID: string,
  request: unknown,
):
  | { readonly run: ActionRequest | PluginActionRequest }
  | { readonly apply: PageApplyAdmission }
  | undefined {
  try {
    const snapshot = snapshotOf(request, 16, RUN_MEMBERS);
    if (snapshot.action !== APPLY_ACTION) {
      // A run of the page's own plugin: what is sent is a copy of what was classified, with its route's connection read once.
      const { connection } = snapshotOf(snapshot.route, 1);
      return {
        run: Object.freeze({ ...snapshot, route: Object.freeze({ connection }) }) as ActionRequest,
      };
    }

    const admission = gate?.(pluginID, applyAsk(snapshot));
    return admission === undefined ? undefined : { apply: admission };
  } catch {
    return undefined;
  }
}

/**
 * Runs a page's request, admitted once. The members of the request are read as plain own data (an accessor, an inherited member, an exotic object or a trap that throws denies the call, and no getter runs)
 * and the request that is sent is a copy of them: the action that is classified is the action that is sent. The host's apply is sent only as the window admits it, as the request the window built, and only
 * while the page that asked is the page on screen with that record.
 *
 * What the page is told is what the host knows. Only a move of the page (another tab, page, connection or object) takes the apply back, never a newer version of the object: that is the host's to judge, after
 * the person's answer. A move before the send means nothing is sent. After it, the window asks the host to withdraw the question; where the host did, before the person's yes, nothing was written, and after the
 * yes the page reads the apply's real outcome. Of what was not sent, or was taken back, the window tells the person. What was taken back reads `denied` with `withdrawn`, and for another object of the same name, a `CONFLICT` that says so.
 */
export async function runPageRequest(
  pluginID: string,
  request: unknown,
  signal: AbortSignal,
  transport: PageRunTransport,
): Promise<ActionOutcome> {
  const admitted = admitRequest(pluginID, request);
  if (admitted === undefined) {
    return denied;
  }

  if ('run' in admitted) {
    return transport.run(admitted.run, signal);
  }

  const admission = admitted.apply;
  // The window says it in either case: a page that predates `withdrawn` would leave the person with a decline they never gave.
  const takenBack = (replaced: boolean): ActionOutcome => {
    admission.closed(replaced);
    return replaced ? objectChanged : withdrawnByWindow;
  };

  if (!admission.current()) {
    return takenBack(admission.replaced());
  }

  // A fresh nonce names this apply: sent with it, and repeated on its withdrawal, so that a withdrawal meant for an earlier apply of the same record matches nothing.
  const operationId = crypto.randomUUID();
  const named: ActionRequest & { readonly operationId: string } = Object.freeze({
    ...admission.request,
    operationId,
  });
  const beforeSend = new AbortController();
  let sent = false;
  let moved = false;
  /** Whether the move was to another object of the same name, as it was when the page moved. */
  let replaced = false;
  let withdrawal: Promise<boolean> | undefined;
  const watch = () => {
    if (moved || withdrawal !== undefined || admission.current()) {
      return;
    }

    replaced = admission.replaced();
    if (!sent) {
      moved = true;
      beforeSend.abort(new DOMException('The page on screen changed.', 'AbortError'));
      return;
    }

    // Sent: only the host can say whether it was written. It is asked to withdraw what the person has not approved, and the apply answers what came of it.
    const taken: ActionRequest & { readonly operationId: string } = Object.freeze({
      ...admission.request,
      input: Object.freeze({ kind: 'null' }),
      operationId,
    });
    withdrawal = transport.withdraw(taken).catch(() => false);
  };

  const stop = () => {
    beforeSend.abort(signal.reason);
  };

  const unsubscribe = admission.subscribe(watch);
  if (signal.aborted) {
    stop();
  } else {
    signal.addEventListener('abort', stop, { once: true });
  }

  try {
    const outcome = await transport.apply(named, beforeSend.signal, {
      current: () => {
        if (!moved && !admission.current()) {
          moved = true;
          replaced = admission.replaced();
        }

        return !moved;
      },
      sent: () => {
        sent = true;
      },
    });
    if (moved && !sent && !signal.aborted) {
      return takenBack(replaced);
    }

    // Only the host knows whether its denial is the person's answer or the withdrawal.
    if (outcome.status === 'denied' && (await withdrawal) === true) {
      return takenBack(replaced);
    }

    return outcome;
  } finally {
    unsubscribe();
    signal.removeEventListener('abort', stop);
  }
}
