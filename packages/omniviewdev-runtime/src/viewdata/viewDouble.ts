import React from 'react';
import { LinkProvider } from '@omniviewdev/kit';
import type { OpenPageTargetV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { classOf } from '../errors/failureClass';
import type { HostRecord } from '../resource/v2/host';
import { createGraphDouble, type GraphDouble } from '../ui/graphDouble';
import { readViewParams, VIEW_ADDRESS_BYTES, type ViewParams } from '../ui/extensions/viewParams';
import type { LinkedRowV2, LinkedV2 } from '../ui/extensions/v2';
import type { BindingProjection } from './binding';
import { LentReaderContext } from './lentReader';
import type { ObjectRow, TypeValue } from './lentHooks';
import {
  OwnViewDoubleContext,
  ReadsDoubleContext,
  type DoubledRead,
  type OwnViewDouble,
} from './readsDouble';
import {
  idleState,
  type DataCoverage,
  type DataPhase,
  type DataState,
  type DataTruncation,
} from './state';
import type { BindingResult } from './useBinding';

// A contributed view in a test: it is drawn with the object of its page, the objects of types, rows that open and links, each in the state the test says. It is as strict as the host with what a view is told: a record holds what the read asked for and what a
// lent record carries, a read that the host refuses is refused, and a read that the test did not describe throws.

/** One object of a test: a record as the host tells it, or its body as its owner writes it (`{ metadata: { name: 'a' }, spec: {} }`), which the double makes a record of. */
export type DoubledObject = HostRecord | { readonly [member: string]: unknown };

/** The state a test says a read is in: a phase of the host's, or `stale` for data that was confirmed earlier and is still shown. */
export type DoubledState = Exclude<DataPhase, 'idle'> | 'stale';

/** Why a read is refused or does not answer, as `state.error.reason` says it: not shared with the plugin, the owner not running, or a limit. */
export type DoubledReason = 'not_lent' | 'not_running' | 'read_limit';

/** What a read answers: the data, ready; or a state, with what the host says of it. */
export type DoubledAnswer<Data> =
  | Data
  | Exclude<DoubledState, 'stale'>
  | {
      readonly state: DoubledState;
      /** Shown in the states that keep data; the host takes it away in `denied`, `not-found` and `replaced`, and so does the double. */
      readonly data?: Data;
      /** The JSON pointers of the values the host covers: each is `null` in the body. */
      readonly covered?: readonly string[];
      readonly reason?: DoubledReason;
      /** When the owner last confirmed the data. */
      readonly asOf?: string;
      /** Whether it is all there is, and which bound cut it: of a list. */
      readonly coverage?: DataCoverage;
      readonly truncated?: DataTruncation;
    };

export type ViewAnswers = {
  /** The plugin whose page the view is on: the owner of the first type in `objects` where it is left out. A list of another plugin's type is refused, as the host refuses it. */
  readonly page?: string;
  /** The object of the page. */
  readonly object?: DoubledAnswer<DoubledObject>;
  /** The objects of a type, for `useObjects`. A listed row opens to its whole object. */
  readonly objects?: ReadonlyArray<readonly [TypeValue, DoubledAnswer<readonly DoubledObject[]>]>;
  /** The object that each row of `linked` opens, for `useObject`. A row with none is one that the test does not expect to be read. */
  readonly rows?: ReadonlyArray<readonly [ObjectRow, DoubledAnswer<DoubledObject>?]>;
  /** What the view's `linked` is: the rows, all listed and complete; a state with no rows; or the whole of it. */
  readonly linked?: readonly LinkedRowV2[] | Exclude<LinkedV2['state'], 'ready'> | LinkedV2;
  /** A panel's: how often the person pressed the page's Refresh. */
  readonly refreshes?: number;
  /** What the address of a sidebar view holds, which `useViewParams` hands to the view's `parse`. */
  readonly params?: Readonly<Record<string, string>>;
};

/** What the double gives a view itself, so that a test does not. */
type Given = 'graph' | 'linked' | 'refreshes';

export type ViewDouble = {
  /** What was read, each once: `object`, `row <name> (<type>)`, `objects <type>`, with the scope of a narrowed list. */
  readonly reads: readonly string[];
  /** What the view's address holds now: of `params`, or of the view's `setParams`. */
  readonly params: Readonly<Record<string, string>> | undefined;
  /** The views of its own plugin that the view asked to open, by a `Link` or by `useOpenPage`, in order. Nothing is opened, no person's press is asked for, and a view the plugin does not have is listed as well. One whose parameters the app refuses is not: a console line says why. */
  readonly opened: ReadonlyArray<OpenPageTargetV1 & { readonly newTab?: true }>;
  /** The view's `graph`, to answer what it reads of its own plugin's. */
  readonly graph: GraphDouble;
  /** The view inside the double: its hooks read the answers, a link to a row has `#<handle>` as its address, and its `graph`, `linked` and `refreshes` are the double's, where the test gives none. */
  draw<Props extends object>(
    view: React.ComponentType<Props>,
    props: Omit<Props, Given> & Partial<Pick<Props, Extract<keyof Props, Given>>>,
  ): React.ReactElement;
  /** Changes what is answered, member by member; a mounted tree draws again. */
  answer(more: ViewAnswers): void;
};

const STATES: Readonly<Record<DoubledState, true>> = {
  loading: true,
  ready: true,
  failed: true,
  denied: true,
  unavailable: true,
  'not-found': true,
  replaced: true,
  stale: true,
};
const MEMBERS: Readonly<Record<string, true>> = {
  state: true,
  data: true,
  covered: true,
  reason: true,
  asOf: true,
  coverage: true,
  truncated: true,
};
/** The states in which the host takes away what it told. */
const WITHDRAWN: Partial<Record<DoubledState, true>> = {
  denied: true,
  'not-found': true,
  replaced: true,
};

const isState = (value: unknown): value is DoubledState =>
  typeof value === 'string' && Object.hasOwn(STATES, value);

type Said = {
  readonly state: DoubledState;
  readonly data?: unknown;
  readonly covered?: readonly string[];
  readonly reason?: DoubledReason;
  readonly asOf?: string;
  readonly coverage?: DataCoverage;
  readonly truncated?: DataTruncation;
};

const refused = (what: string): never => {
  throw new Error(`createViewDouble: ${what}`);
};

/** What a test wrote, as a state and its data. */
function said(answer: unknown): Said {
  if (isState(answer)) {
    return { state: answer };
  }

  const written = answer as { readonly state?: unknown } | null | undefined;
  if (typeof written !== 'object' || written === null || !isState(written.state)) {
    return { state: 'ready', data: answer };
  }

  // A body may have a member `state` of its own: one whose `state` is one of these is said as `{ state: 'ready', data: body }`.
  const other = Object.keys(written).find((member) => !Object.hasOwn(MEMBERS, member));
  return other === undefined
    ? (written as Said)
    : refused(`{ state: '${written.state}' } has no member "${other}"`);
}

const WHY: Readonly<Record<DoubledReason, readonly [string, string]>> = {
  not_lent: ['GRANT_DENIED', 'This is not shared with this plugin.'],
  not_running: ['OWNER_UNAVAILABLE', 'This data cannot be reached right now.'],
  read_limit: ['RESOURCE_LIMIT', 'This plugin has 16 reads open here, the most it may.'],
};
const PLAIN: Partial<Record<DoubledState, readonly [string, string]>> = {
  denied: ['FORBIDDEN', 'Access to this data was refused.'],
  unavailable: ['UNAVAILABLE', 'This data cannot be reached right now.'],
  failed: ['INTERNAL', 'This data could not be read.'],
};

function stateOf({ state, reason, asOf, coverage, truncated }: Said): DataState {
  const phase: DataPhase = state === 'stale' ? 'ready' : state;
  const why = reason ? WHY[reason] : PLAIN[state];
  return {
    phase,
    freshness: state === 'ready' ? 'live' : 'stale',
    coverage: coverage ?? (phase === 'ready' ? 'complete' : 'unknown'),
    source: idleState.source,
    ...(truncated ? { truncated } : {}),
    ...(asOf === undefined ? {} : { asOf }),
    ...(why
      ? {
          error: {
            code: why[0],
            class: classOf(why[0]),
            message: why[1],
            ...(reason ? { reason } : {}),
          },
        }
      : {}),
  };
}

type Body = { readonly [member: string]: unknown };

/** The pointers a projection names, as a tree: `null` takes the whole value, also where another pointer names a part of it. */
type Mask = { [name: string]: Mask | null };

const segments = (pointer: string): string[] =>
  pointer.startsWith('/')
    ? pointer
        .slice(1)
        .split('/')
        .map((part) => part.replaceAll('~1', '/').replaceAll('~0', '~'))
    : refused(`"${pointer}" is no JSON pointer: a field is written "/metadata/name"`);

function maskOf(fields: readonly string[]): Mask {
  const root = Object.create(null) as Mask;
  for (const pointer of fields) {
    let node = root;
    const path = segments(pointer);
    for (const [i, name] of path.entries()) {
      if (i === path.length - 1) {
        node[name] = null;
      } else if (node[name] === null) {
        break;
      } else {
        node = node[name] ??= Object.create(null) as Mask;
      }
    }
  }

  return root;
}

/** What either mask takes. */
function both(a: Mask | null, b: Mask | null): Mask | null {
  if (a === null || b === null) {
    return null;
  }

  const out = Object.assign(Object.create(null) as Mask, a);
  for (const [name, mask] of Object.entries(b)) {
    out[name] = Object.hasOwn(a, name) ? both(a[name]!, mask) : mask;
  }

  return out;
}

/** What a mask takes of an element of a list: what is named of it by its index, and with `*` of every element. */
function elementOf(mask: Mask, at: number): Mask | null | undefined {
  const own = Object.hasOwn(mask, at) ? mask[at]! : undefined;
  const every = Object.hasOwn(mask, '*') ? mask['*']! : undefined;
  return own === undefined ? every : every === undefined ? own : both(own, every);
}

const isObject = (value: unknown): value is object => typeof value === 'object' && value !== null;

/** As the host cuts a body: the maps and the lists on the way to a named field stay, also when they do not hold it. An element of a list that is not named is `null`, and the list ends with its last that is. */
function cut(value: unknown, mask: Mask | null): unknown {
  if (mask === null) {
    return value;
  }

  if (Array.isArray(value)) {
    let end = 0;
    const kept = value.map((element: unknown, at) => {
      const next = elementOf(mask, at);
      if (next === undefined || (next !== null && !isObject(element))) {
        return null;
      }

      end = at + 1;
      return cut(element, next);
    });
    return kept.slice(0, end);
  }

  // A body that is no object gives a reader of members none of it.
  return !isObject(value)
    ? {}
    : Object.fromEntries(
        Object.entries(value).flatMap(([name, child]: [string, unknown]) => {
          const next = Object.hasOwn(mask, name) ? mask[name]! : undefined;
          return next === undefined || (next !== null && !isObject(child))
            ? []
            : [[name, cut(child, next)] as const];
        }),
      );
}

/** Whether one of two pointers into the body lies at or beneath the other, where a `*` of the field stands for each element of a list. */
function meet(body: unknown, mark: string, field: string): boolean {
  const named = segments(field);
  let value = body;
  return segments(mark).every((step, at) => {
    const isElement = Array.isArray(value);
    value =
      isObject(value) && Object.hasOwn(value, step)
        ? (value as Record<string, unknown>)[step]
        : undefined;
    return at >= named.length || named[at] === step || (named[at] === '*' && isElement);
  });
}

/** The body with `null` in the place of each value the host covers. */
function covering(value: unknown, path: readonly string[]): unknown {
  const [name, ...rest] = path;
  if (name === undefined) {
    return null;
  }

  if (typeof value !== 'object' || value === null || !Object.hasOwn(value, name)) {
    return value;
  }

  const out = (Array.isArray(value) ? [...(value as unknown[])] : { ...value }) as Record<
    string,
    unknown
  >;
  out[name] = covering(out[name], rest);
  return out;
}

const isHostRecord = (object: DoubledObject): object is HostRecord =>
  typeof (object as Partial<HostRecord>).record?.body === 'object';

const metadataOf = (object: DoubledObject) =>
  (isHostRecord(object) ? (object.record.body as Body).metadata : object.metadata) as
    | { readonly name?: string; readonly namespace?: string }
    | undefined;

/** The record a lent reader is told of an object: its body, covered and cut as the host does it, and no display name, facts or visuals. */
function told(
  object: DoubledObject,
  handle: string,
  covered: readonly string[] | undefined,
  projection: BindingProjection | undefined,
): HostRecord {
  const whole: HostRecord = isHostRecord(object)
    ? object
    : {
        key: handle,
        addressKey: handle,
        targetId: 'double',
        route: { connection: 'double' } as HostRecord['route'],
        record: {
          body: object,
          coverage: { kind: 'complete', paths: [] },
          reference: {},
          representation: {},
        } as unknown as HostRecord['record'],
      };
  const {
    displayName: _displayName,
    facts: _facts,
    visuals: _visuals,
    covered: held,
    ...rest
  } = whole;
  const marks = covered ?? held;
  let body: unknown = whole.record.body;
  for (const pointer of marks ?? []) {
    body = covering(body, segments(pointer));
  }

  const cuts =
    projection !== undefined &&
    (projection.noBody === true || (projection.fields?.length ?? 0) > 0);
  const fields = projection?.fields ?? [];
  if (cuts) {
    body = cut(body, maskOf(fields));
  }

  // Of a cut record the host names what it covers of the fields that are drawn.
  const named =
    marks &&
    (cuts
      ? marks.filter((mark) => fields.some((field) => meet(whole.record.body, mark, field)))
      : marks);
  return {
    ...rest,
    target: { linked: whole.target?.linked ?? handle },
    ...(named?.length ? { covered: named } : {}),
    record: {
      ...whole.record,
      body: body as HostRecord['record']['body'],
      coverage: cuts
        ? {
            kind: 'partial',
            paths: [],
            projectedFrom: whole.record.coverage.kind,
            ...(projection.fields && { fields }),
          }
        : whole.record.coverage,
    },
  };
}

const handleOf = (row: ObjectRow): string | undefined =>
  'handle' in row ? row.handle : row.target?.linked;

const listedHandle = (type: string, object: DoubledObject, at: number): string => {
  if (isHostRecord(object) && object.target) {
    return object.target.linked;
  }

  const metadata = metadataOf(object);
  return `${type}/${metadata?.namespace ?? ''}/${metadata?.name ?? String(at)}`;
};

function linkedOf(written: ViewAnswers['linked']): LinkedV2 {
  if (written === undefined) {
    return { state: 'loading' };
  }

  if (typeof written === 'string') {
    return { state: written };
  }

  return Array.isArray(written)
    ? {
        state: 'ready',
        rows: written as readonly LinkedRowV2[],
        coverage: { partial: false, skipped: [] } as unknown as Extract<
          LinkedV2,
          { state: 'ready' }
        >['coverage'],
        truncated: false,
      }
    : (written as LinkedV2);
}

/** What the address takes of parameters, by the host's rule, or why the app takes none of them. The bound of the whole address is held to the query alone: the double has no path. */
function takenOf(
  input: unknown,
): { readonly params: ViewParams | undefined } | { readonly problem: string } {
  const read = readViewParams(input ?? {});
  if ('problem' in read) {
    return read;
  }

  const entries = Object.entries(read.params);
  if (
    entries
      .map(([name, value]) => `${encodeURIComponent(name)}=${encodeURIComponent(value)}`)
      .join('&').length > VIEW_ADDRESS_BYTES
  ) {
    return { problem: `the address of the view would be over ${String(VIEW_ADDRESS_BYTES)} bytes` };
  }

  return { params: entries.length === 0 ? undefined : read.params };
}

/** `takenOf`, with the console line of the app where it takes nothing. */
function taken(input: unknown, what: string): ReturnType<typeof takenOf> {
  const read = takenOf(input);
  if ('problem' in read) {
    console.warn(`createViewDouble: ${what}: ${read.problem}`);
  }

  return read;
}

/** The parameters that a view opens with: none where the app would drop them. */
function openedWith(input: unknown): ViewParams | undefined {
  const read = taken(input, 'the view opens without its parameters');
  return 'problem' in read ? undefined : read.params;
}

export function createViewDouble(initial: ViewAnswers = {}): ViewDouble {
  let answers = initial,
    linked = linkedOf(initial.linked),
    version = 1,
    revision = 1;
  let params = openedWith(initial.params);
  const askedFor: Array<ViewDouble['opened'][number]> = [];
  const listeners = new Set<() => void>();
  const reads: string[] = [];
  const graph = createGraphDouble();
  // The same result for the same read while the answers stand, as the host's hook gives the same objects while nothing changes.
  let results = new Map<string, BindingResult<unknown>>();

  const result = (data: unknown, state: DataState): BindingResult<unknown> => ({
    data,
    state,
    generation: state.phase === 'ready' ? version : 0,
    refresh: async () => undefined,
  });
  const note = (read: string): void => {
    if (!reads.includes(read)) {
      reads.push(read);
    }
  };

  /** The object a handle opens: of a row that the test listed, or of one that a type lists. */
  function opened(handle: string): { readonly name: string; readonly answer: unknown } {
    const row = answers.rows?.find(([one]) => handleOf(one) === handle);
    if (row) {
      const [one, answer] = row;
      const name =
        'handle' in one ? `row "${one.name}" (${one.type})` : `row "${one.displayName ?? handle}"`;
      return { name, answer: answer ?? refused(`no object was described for the ${name}`) };
    }

    for (const [type, listed] of answers.objects ?? []) {
      const list = said(listed).data as readonly DoubledObject[] | undefined;
      const found = list?.find((object, i) => listedHandle(type.type, object, i) === handle);
      if (found) {
        return { name: `row "${handle}"`, answer: found };
      }
    }

    const known =
      linked.state === 'ready' ? linked.rows.find((one) => one.handle === handle) : undefined;
    return refused(
      `no object was described for the ${known ? `row "${known.name}" (${known.type})` : `row "${handle}"`}: add it to rows`,
    );
  }

  function answered(
    read: DoubledRead,
    projection: BindingProjection | undefined,
  ): BindingResult<unknown> {
    if (read === undefined) {
      return result(undefined, idleState);
    }

    if (read.source === 'resources') {
      const narrowed = read.scope === undefined ? '' : ` in ${JSON.stringify(read.scope)}`;
      note(`objects ${read.type}${narrowed}`);
      const page = answers.page ?? answers.objects?.[0]?.[0].owner;
      if (page !== undefined && read.of !== page) {
        return result([], stateOf({ state: 'denied', reason: 'not_lent' }));
      }

      const found =
        answers.objects?.find(([type]) => type.type === read.type && type.owner === read.of) ??
        refused(`no objects were described for ${read.type} of ${read.of}: add it to objects`);
      const answer = said(found[1]);
      const list = WITHDRAWN[answer.state] ? [] : ((answer.data ?? []) as readonly DoubledObject[]);
      return result(
        list.map((object, i) =>
          told(object, listedHandle(read.type, object, i), answer.covered, projection),
        ),
        stateOf(answer),
      );
    }

    const handle = 'handle' in read ? read.handle : undefined;
    const { name, answer: written } =
      handle === undefined
        ? {
            name: 'object',
            answer: answers.object ?? refused('no object was described for the page: add object'),
          }
        : opened(handle);
    note(name);
    const answer = said(written);
    const data = WITHDRAWN[answer.state] ? undefined : (answer.data as DoubledObject | undefined);
    return result(
      data === undefined ? undefined : told(data, handle ?? 'page', answer.covered, projection),
      stateOf(answer),
    );
  }

  const subscribe = (listener: () => void) => {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  };
  const current = () => revision;
  const redraw = () => {
    revision += 1;
    for (const listener of listeners) {
      listener();
    }
  };

  const setParams = (next: Readonly<Record<string, string>>) => {
    const read = taken(next, 'setParams was ignored');
    if (!('problem' in read)) {
      params = read.params;
      redraw();
    }
  };

  const open = (target: ViewDouble['opened'][number]) => {
    if (!('problem' in taken(target.params, 'the view was not opened'))) {
      askedFor.push(target);
    }
  };

  // A hook, which answers as the host's does: `parse` answers once for what the address holds, and one that throws reads nothing.
  function useViewParams<T>(parse: (kept: unknown) => T | undefined) {
    // The parameters are changed from outside a draw, which a compiler's cache does not see.
    'use no memo';
    React.useSyncExternalStore(subscribe, current, current);
    const read = () => {
      try {
        return params && parse(params);
      } catch {
        return undefined;
      }
    };
    const [held, setHeld] = React.useState(() => ({ params, value: read() }));
    const now = held.params === params ? held : { params, value: read() };
    if (now !== held) {
      setHeld(now);
    }

    return [now.value, setParams] as const;
  }

  const own: OwnViewDouble = {
    useViewParams,
    openPage: (target, options) => {
      open(options?.newTab ? { ...target, newTab: true } : target);
    },
  };

  // A hook: the hooks of the view call it at each of their draws.
  function useAnswer(
    read: DoubledRead,
    projection: BindingProjection | undefined,
  ): BindingResult<unknown> {
    // The answers are changed from outside a draw, which a compiler's cache does not see.
    'use no memo';
    React.useSyncExternalStore(subscribe, current, current);
    const key = JSON.stringify([read ?? null, projection ?? null]);
    let held = results.get(key);
    if (held === undefined) {
      results.set(key, (held = answered(read, projection)));
    }

    return held;
  }

  function Drawn({
    view,
    props,
  }: {
    readonly view: React.ComponentType<Record<string, unknown>>;
    readonly props: object;
  }) {
    // The answers are changed from outside a draw, which a compiler's cache does not see.
    'use no memo';
    React.useSyncExternalStore(subscribe, current, current);
    return React.createElement(view, {
      graph: graph.host,
      linked,
      refreshes: answers.refreshes ?? 0,
      ...props,
    });
  }

  const links = {
    hrefOf: () => '',
    onOpen: open,
    linked: (handle: string) => ({ href: `#${handle}`, open: () => {} }),
  };
  const reader = {
    contributor: 'view-double',
    page: JSON.stringify({ plugin: 'page-double', connection: 'double' }),
  };

  return {
    get reads() {
      return reads;
    },
    get params() {
      return params;
    },
    opened: askedFor,
    graph,
    draw: (view, props) =>
      React.createElement(
        ReadsDoubleContext.Provider,
        { value: useAnswer },
        React.createElement(
          LentReaderContext.Provider,
          { value: reader },
          React.createElement(
            OwnViewDoubleContext.Provider,
            { value: own },
            React.createElement(LinkProvider, {
              handler: links as unknown as React.ComponentProps<typeof LinkProvider>['handler'],
              children: React.createElement(Drawn, {
                view: view as React.ComponentType<Record<string, unknown>>,
                props,
              }),
            }),
          ),
        ),
      ),
    answer(more) {
      answers = { ...answers, ...more };
      if (more.linked !== undefined) {
        linked = linkedOf(more.linked);
      }

      if (more.params !== undefined) {
        params = openedWith(more.params);
      }

      version += 1;
      results = new Map();
      redraw();
    },
  };
}
