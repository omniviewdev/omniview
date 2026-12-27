import React from 'react';
import { LinkProvider } from '@omniviewdev/kit';
import type { HostRecord } from '../resource/v2/host';
import type { LinkedRowV2, LinkedV2 } from '../ui/extensions/v2';
import type { BindingProjection } from './binding';
import { LentReaderContext } from './lentReader';
import type { ObjectRow, TypeValue } from './lentHooks';
import { ReadsDoubleContext, type DoubledRead } from './readsDouble';
import { idleState, ownState, type DataPhase, type DataState } from './state';
import type { BindingResult } from './useBinding';

// A contributed view in a test: it is drawn with the object of its page, the objects of types, rows that open and links, each in the state the test says. It is as strict as the host: a record holds what the read asked for, and a read that the test did not
// describe throws.

/** One object of a test: a record as the host tells it, or its body as its owner writes it (`{ metadata: { name: 'a' }, spec: {} }`), which the double makes a record of. */
export type DoubledObject = HostRecord | { readonly [member: string]: unknown };

/** The state a test says a read is in: a phase of the host's, or `stale` for data that was confirmed earlier and is still shown. */
export type DoubledState = Exclude<DataPhase, 'idle'> | 'stale';

/** What a read answers: the data, ready; or a state, with the data that is shown in it. */
export type DoubledAnswer<Data> = Data | Exclude<DoubledState, 'stale'> | { readonly state: DoubledState; readonly data?: Data; readonly covered?: readonly string[] };

export type ViewAnswers = {
  /** The object of the page. */
  readonly object?: DoubledAnswer<DoubledObject>;
  /** The objects of a type, for `useObjects`. A listed row opens to its whole object. */
  readonly objects?: ReadonlyArray<readonly [TypeValue, DoubledAnswer<readonly DoubledObject[]>]>;
  /** The object that each row of `linked` opens, for `useObject`. A row with none is one that the test does not expect to be read. */
  readonly rows?: ReadonlyArray<readonly [ObjectRow, DoubledAnswer<DoubledObject>?]>;
  /** What the view's `linked` is: the rows, all listed and complete; a state with no rows; or the whole of it. */
  readonly linked?: readonly LinkedRowV2[] | Exclude<LinkedV2['state'], 'ready'> | LinkedV2;
};

export type ViewDouble = {
  /** For the `linked` prop of the view, as the answers now say. */
  readonly linked: LinkedV2;
  /** What was read, each once: `object`, `row <name> (<type>)`, `objects <type>`. */
  readonly reads: readonly string[];
  /** The view inside the double: its hooks read the answers, a link to a row has `#<handle>` as its address, and the `linked` it was given from the double is the current one. */
  draw(view: React.ReactElement): React.ReactElement;
  /** Changes what is answered, member by member; a mounted tree draws again. */
  answer(more: ViewAnswers): void;
};

const STATES: Readonly<Record<DoubledState, true>> = { loading: true, ready: true, failed: true, denied: true, unavailable: true, 'not-found': true, replaced: true, stale: true };
const isState = (value: unknown): value is DoubledState => typeof value === 'string' && Object.hasOwn(STATES, value);

type Said = { readonly state: DoubledState; readonly data?: unknown; readonly covered?: readonly string[] };

/** What a test wrote, as a state and its data. */
function said(answer: unknown): Said {
  if (isState(answer)) {
    return { state: answer };
  }

  const written = answer as Partial<Said> | undefined;
  // A body may have a member `state` of its own: only an object of a state's members alone is one.
  return typeof written === 'object' && written !== null && isState(written.state) && Object.keys(written).every(member => member === 'state' || member === 'data' || member === 'covered')
    ? written as Said
    : { state: 'ready', data: answer };
}

const stateOf = (state: DoubledState): DataState => state === 'ready' || state === 'stale'
  ? { phase: 'ready', freshness: state === 'stale' ? 'stale' : 'live', coverage: 'complete', source: idleState.source }
  : ownState(state);

type Body = { readonly [member: string]: unknown };

/** The body with the values at the pointers alone, as the host cuts it for a reader that names `fields`. */
function cut(body: Body, fields: readonly string[]): Body {
  const out: Record<string, unknown> = {};
  for (const pointer of fields) {
    const path = pointer.split('/').slice(1).map(part => part.replaceAll('~1', '/').replaceAll('~0', '~'));
    let from: unknown = body, to: Record<string, unknown> = out;
    for (const [i, name] of path.entries()) {
      if (typeof from !== 'object' || from === null || !Object.hasOwn(from, name)) {
        break;
      }

      from = (from as Body)[name];
      if (i === path.length - 1) {
        to[name] = from;
      } else {
        to = (Object.hasOwn(to, name) ? to[name] : (to[name] = Array.isArray(from) ? [] : {})) as Record<string, unknown>;
      }
    }
  }

  return out;
}

const isHostRecord = (object: DoubledObject): object is HostRecord => typeof (object as Partial<HostRecord>).record?.body === 'object';

/** The record a reader is told of an object, holding what its projection asks for. */
function told(object: DoubledObject, handle: string, covered: readonly string[] | undefined, projection: BindingProjection | undefined): HostRecord {
  const metadata = (isHostRecord(object) ? (object.record.body as Body).metadata : object.metadata) as { readonly name?: string } | undefined;
  const whole: HostRecord = isHostRecord(object) ? object : {
    key: handle, addressKey: handle, targetId: 'double', route: { connection: 'double' } as HostRecord['route'], target: { linked: handle },
    ...(metadata?.name === undefined ? {} : { displayName: metadata.name }),
    record: { body: object, coverage: { kind: 'complete', paths: [] }, reference: {}, representation: {} } as unknown as HostRecord['record'],
  };
  const held = covered === undefined ? whole : { ...whole, covered };
  if (projection?.fields === undefined && !projection?.noBody) {
    return held;
  }

  const { displayName, facts, ...rest } = held;
  return {
    ...rest,
    ...(projection.displayName && displayName !== undefined ? { displayName } : {}),
    ...(projection.facts && facts ? { facts: Object.fromEntries(Object.entries(facts).filter(([name]) => projection.facts!.includes(name))) } : {}),
    record: { ...held.record, body: cut(held.record.body as Body, projection.fields ?? []) as HostRecord['record']['body'], coverage: { kind: 'summary', paths: [], projectedFrom: held.record.coverage.kind } },
  };
}

const handleOf = (row: ObjectRow): string | undefined => ('handle' in row ? row.handle : row.target?.linked);

const listedHandle = (type: string, object: DoubledObject, at: number): string => {
  if (isHostRecord(object) && object.target) {
    return object.target.linked;
  }

  const metadata = (isHostRecord(object) ? (object.record.body as Body).metadata : object.metadata) as { readonly name?: string; readonly namespace?: string } | undefined;
  return `${type}/${metadata?.namespace ?? ''}/${metadata?.name ?? String(at)}`;
};

const unlisted = (what: string): never => {
  throw new Error(`createViewDouble: ${what}`);
};

function linkedOf(written: ViewAnswers['linked']): LinkedV2 {
  if (written === undefined) {
    return { state: 'loading' };
  }

  if (typeof written === 'string') {
    return { state: written };
  }

  return Array.isArray(written)
    ? { state: 'ready', rows: written as readonly LinkedRowV2[], coverage: { partial: false, skipped: [] } as unknown as Extract<LinkedV2, { state: 'ready' }>['coverage'], truncated: false }
    : written as LinkedV2;
}

export function createViewDouble(initial: ViewAnswers = {}): ViewDouble {
  let answers = initial, linked = linkedOf(initial.linked), version = 1;
  const listeners = new Set<() => void>();
  const reads: string[] = [];
  const handed = new WeakSet<LinkedV2>();
  // The same result for the same read while the answers stand, as the host's hook gives the same objects while nothing changes.
  let results = new Map<string, BindingResult<unknown>>();

  const result = (data: unknown, state: DataState): BindingResult<unknown> => ({ data, state, generation: state.phase === 'ready' ? version : 0, refresh: async () => undefined });

  /** The object a handle opens: of a row that the test listed, or of one that a type lists. */
  function opened(handle: string): { readonly name: string; readonly answer: unknown } {
    const row = answers.rows?.find(([one]) => handleOf(one) === handle);
    if (row) {
      const [one, answer] = row;
      const name = 'handle' in one ? `row "${one.name}" (${one.type})` : `row "${one.displayName ?? handle}"`;
      return { name, answer: answer ?? unlisted(`no object was described for the ${name}`) };
    }

    for (const [type, listed] of answers.objects ?? []) {
      const list = said(listed).data as readonly DoubledObject[] | undefined;
      const found = list?.find((object, i) => listedHandle(type.type, object, i) === handle);
      if (found) {
        return { name: `row "${handle}"`, answer: found };
      }
    }

    const known = linked.state === 'ready' ? linked.rows.find(one => one.handle === handle) : undefined;
    return unlisted(`no object was described for the ${known ? `row "${known.name}" (${known.type})` : `row "${handle}"`}: add it to rows`);
  }

  function answered(read: DoubledRead, projection: BindingProjection | undefined): BindingResult<unknown> {
    if (read === undefined) {
      return result(undefined, idleState);
    }

    if (read.source === 'resources') {
      const found = answers.objects?.find(([type]) => type.type === read.type) ?? unlisted(`no objects were described for ${read.type}: add it to objects`);
      reads.includes(`objects ${read.type}`) || reads.push(`objects ${read.type}`);
      const { state, data, covered } = said(found[1]);
      return result(((data ?? []) as readonly DoubledObject[]).map((object, i) => told(object, listedHandle(read.type, object, i), covered, projection)), stateOf(state));
    }

    const handle = 'handle' in read ? read.handle : undefined;
    const { name, answer } = handle === undefined ? { name: 'object', answer: answers.object ?? unlisted('no object was described for the page: add object') } : opened(handle);
    reads.includes(name) || reads.push(name);
    const { state, data, covered } = said(answer);
    return result(data === undefined ? undefined : told(data as DoubledObject, handle ?? 'page', covered, projection), stateOf(state));
  }

  const subscribe = (listener: () => void) => {
    listeners.add(listener);
    return () => { listeners.delete(listener); };
  };
  const current = () => version;

  // A hook: the hooks of the view call it at each of their draws.
  function useAnswer(read: DoubledRead, projection: BindingProjection | undefined): BindingResult<unknown> {
    // The answers are changed from outside a draw, which a compiler's cache does not see.
    'use no memo';
    React.useSyncExternalStore(subscribe, current, current);
    const key = JSON.stringify([read ?? null, projection ?? null]);
    let held = results.get(key);
    if (held === undefined) {
      results.set(key, held = answered(read, projection));
    }

    return held;
  }

  function Drawn({ view }: { readonly view: React.ReactElement<{ linked?: LinkedV2 }> }) {
    // The answers are changed from outside a draw, which a compiler's cache does not see.
    'use no memo';
    React.useSyncExternalStore(subscribe, current, current);
    // What the view was given from here follows the answers.
    return view.props.linked && handed.has(view.props.linked) ? React.cloneElement(view, { linked }) : view;
  }

  const links = { hrefOf: () => '', onOpen: () => {}, linked: (handle: string) => ({ href: `#${handle}`, open: () => {} }) };
  const reader = { contributor: 'view-double', page: JSON.stringify({ plugin: 'page-double', connection: 'double' }) };

  return {
    get linked() {
      handed.add(linked);
      return linked;
    },
    get reads() {
      return reads;
    },
    draw: view => React.createElement(ReadsDoubleContext.Provider, { value: useAnswer },
      React.createElement(LentReaderContext.Provider, { value: reader },
        React.createElement(LinkProvider, { handler: links as unknown as React.ComponentProps<typeof LinkProvider>['handler'], children: React.createElement(Drawn, { view: view as React.ReactElement<{ linked?: LinkedV2 }> }) }))),
    answer(more) {
      answers = { ...answers, ...more };
      if (more.linked !== undefined) {
        linked = linkedOf(more.linked);
      }

      version += 1;
      results = new Map();
      for (const listener of listeners) {
        listener();
      }
    },
  };
}
