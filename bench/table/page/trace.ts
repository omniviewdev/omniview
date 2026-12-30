// Diagnostic only: built into a page with OV_BENCH_TRACE=1 (columns.mjs `--trace`, which also builds without minifying so that the stacks have names). It answers what a commit
// count cannot: WHO asked for a commit. It writes `window.__trace`, in the order things happened, in the page's own clock (`performance.now()`, the one the Profiler's
// `startTime` and `commitTime` and the harness's `opRecords` use):
//   set     a state setter of a component was called (useState, useReducer): the hook as the stack of its first render names it, what it held and what it was given
//   store   a useSyncExternalStore's store told React it changed: whether the snapshot is a different one by now
//   observe a ResizeObserver callback ran: the boxes it was told about
//   event   a pointer event reached the window (capture)
//   commit  the Profiler's own record of a commit (written by main.tsx)
//   schedule  React was asked for an update, by whoever (a setter, a store, React's own retry): the fiber, the lane and the stack of the asker (the build puts calls into react-dom: vite.config.ts)
//   seam    how the root took work up: the lanes it had pending, finished and had left (the same calls)
//   render  a component that holds state or a store was rendered (what a bail-out looks like: a render with no change of what it holds)
// The setters are wrapped at React's own seam, the dispatcher every hook call goes through (`ReactSharedInternals.H`): no alias for `react`, no change to the kit.
import * as React from 'react';

export type TraceEntry = { readonly t: number; readonly k: string } & Record<string, unknown>;

type Dispatcher = Record<string, (...args: never[]) => unknown>;
type Internals = { H: Dispatcher | null };

declare global {
  interface Window {
    /** What happened, in order (`trace.ts`): present only in a page built with OV_BENCH_TRACE=1. */
    __trace: TraceEntry[];
  }
}

// React's shared internals are not in its types: a view of the module that has them, to read the one object the dispatcher lives on.
const withInternals: typeof React & {
  readonly __CLIENT_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE: Internals;
} = React as never;
const internals = withInternals.__CLIENT_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE;
const trace: TraceEntry[] = [];
window.__trace = trace;
// The stacks the trace keeps are of React's own render and scheduling: deeper than the default ten frames.
Error.stackTraceLimit = 60;

export const note = (entry: Record<string, unknown> & { readonly k: string }) => {
  // The first render of a burst says how React came to it (a microtask for a discrete update, a scheduler task for the rest): the stack from the hook to the task.
  const opens = entry.k === 'render' && trace.at(-1)?.k !== 'render';
  trace.push({
    t: Math.round(performance.now() * 1000) / 1000,
    ...entry,
    ...(opens
      ? {
          stack: (new Error().stack ?? '')
            .split('\n')
            .slice(1, 40)
            .map((line) => line.trim().replace(/\(?https?:\/\/[^/]*\//, '('))
            .join(' | '),
        }
      : {}),
  });
};

const SKIP =
  /^(Error|useState|useReducer|useSyncExternalStore|traced|tracedStore|wrapped|mountState|mountReducer|mountSyncExternalStore|updateState|updateReducer|renderWithHooks|updateFunctionComponent|beginWork|performUnitOfWork|workLoop\w*|renderRoot\w*|performWork\w*|<anonymous>)$/;

/** The names of the functions that called a hook, nearest first, without the machinery of the wrapper and of React's render. */
function callers(): string {
  const names: string[] = [];
  for (const line of (new Error().stack ?? '').split('\n').slice(1)) {
    const name =
      /^\s*at (?:async )?([^\s(]+)/.exec(line)?.[1] ?? /^([^@\s]*)@/.exec(line.trim())?.[1] ?? '';
    const bare = name.replace(/^.*\./, '');
    if (bare !== '' && !SKIP.test(bare) && names.length < 5) {
      names.push(bare);
    }
  }

  return names.join(' < ');
}

function describe(value: unknown): unknown {
  if (
    value === null ||
    typeof value === 'number' ||
    typeof value === 'string' ||
    typeof value === 'boolean' ||
    value === undefined
  ) {
    return value ?? null;
  }

  if (typeof value === 'function') {
    return 'fn';
  }

  if (Array.isArray(value)) {
    return `Array(${value.length})`;
  }

  if (value instanceof Set || value instanceof Map) {
    return `${value.constructor.name}(${value.size})`;
  }

  return `{${Object.keys(value as object)
    .slice(0, 6)
    .join(',')}}`;
}

type Slot = { value: unknown; readonly where: string };
const slots = new WeakMap<object, Slot>();
const setters = new WeakMap<object, (...args: unknown[]) => void>();

function traced(
  setter: (...args: unknown[]) => void,
  kind: string,
  value: unknown,
): (...args: unknown[]) => void {
  const known = slots.get(setter);
  if (known !== undefined) {
    known.value = value;
    note({ k: 'render', hook: kind, where: known.where, value: describe(value) });
    return setters.get(setter) ?? setter;
  }

  const slot: Slot = { value, where: callers() };
  slots.set(setter, slot);
  note({ k: 'render', hook: kind, where: slot.where, value: describe(value) });
  const wrapped = (...args: unknown[]) => {
    const action = args[0];
    note({
      k: 'set',
      hook: kind,
      where: slot.where,
      prev: describe(slot.value),
      next: typeof action === 'function' ? 'updater' : describe(action),
      same: typeof action !== 'function' && Object.is(action, slot.value),
      caller: callers(),
    });
    setter(...args);
  };
  setters.set(setter, wrapped);
  return wrapped;
}

const stores = new WeakMap<object, (onChange: () => void) => () => void>();

function tracedStore(
  subscribe: (onChange: () => void) => () => void,
  getSnapshot: () => unknown,
  where: string,
): (onChange: () => void) => () => void {
  const known = stores.get(subscribe);
  if (known !== undefined) {
    return known;
  }

  const wrapped = (onChange: () => void) => {
    let seen = getSnapshot();
    return subscribe(() => {
      const now = getSnapshot();
      note({ k: 'store', where, changed: !Object.is(seen, now) });
      seen = now;
      onChange();
    });
  };
  stores.set(subscribe, wrapped);
  return wrapped;
}

const wrappers = new WeakMap<object, Dispatcher>();
const wrapperSet = new WeakSet<object>();

function wrap(dispatcher: Dispatcher): Dispatcher {
  const known = wrappers.get(dispatcher);
  if (known !== undefined) {
    return known;
  }

  const wrapped: Dispatcher = {
    ...dispatcher,
    useState: ((initial: unknown) => {
      const pair = (
        dispatcher.useState as (initial: unknown) => [unknown, (...args: unknown[]) => void]
      )(initial);
      return [pair[0], traced(pair[1], 'useState', pair[0])];
    }) as never,
    useReducer: ((reducer: unknown, initial: unknown, init: unknown) => {
      const pair = (
        dispatcher.useReducer as (
          a: unknown,
          b: unknown,
          c: unknown,
        ) => [unknown, (...args: unknown[]) => void]
      )(reducer, initial, init);
      return [pair[0], traced(pair[1], 'useReducer', pair[0])];
    }) as never,
    useSyncExternalStore: ((
      subscribe: (onChange: () => void) => () => void,
      getSnapshot: () => unknown,
      server: unknown,
    ) => {
      const where = callers();
      const snapshot = (
        dispatcher.useSyncExternalStore as (a: unknown, b: unknown, c: unknown) => unknown
      )(tracedStore(subscribe, getSnapshot, where), getSnapshot, server);
      note({ k: 'render', hook: 'useSyncExternalStore', where, value: describe(snapshot) });
      return snapshot;
    }) as never,
  };
  wrappers.set(dispatcher, wrapped);
  wrapperSet.add(wrapped);
  return wrapped;
}

let current: Dispatcher | null = internals.H;
Object.defineProperty(internals, 'H', {
  configurable: true,
  get: () => (current === null || wrapperSet.has(current) ? current : wrap(current)),
  set: (dispatcher: Dispatcher | null) => {
    current = dispatcher;
  },
});

const NativeObserver = window.ResizeObserver;
window.ResizeObserver = class TracedObserver extends NativeObserver {
  constructor(callback: ResizeObserverCallback) {
    super((entries, observer) => {
      note({
        k: 'observe',
        entries: entries.map((entry) => {
          const element = entry.target;
          return {
            tag: element.tagName.toLowerCase(),
            cls: String(element.getAttribute('class') ?? '').slice(0, 40),
            w: Math.round(entry.contentRect.width * 100) / 100,
            h: Math.round(entry.contentRect.height * 100) / 100,
          };
        }),
      });
      callback(entries, observer);
    });
  }
};

for (const type of [
  'pointerdown',
  'pointerup',
  'pointercancel',
  'lostpointercapture',
  'mousedown',
  'mouseup',
  'click',
  'dblclick',
  'focusin',
  'focusout',
  'scroll',
  'keydown',
]) {
  window.addEventListener(
    type,
    (event) => {
      const target = event.target instanceof Element ? event.target : null;
      note({
        k: 'event',
        type,
        target:
          target === null
            ? null
            : `${target.tagName.toLowerCase()}${target.hasAttribute('data-ov-resize') ? '[data-ov-resize]' : ''}`,
      });
    },
    true,
  );
}

// The animation frames: a callback that a component or the table's controller asked for shows here by its name (the harness's own loop is `tick`).
const nativeFrame = window.requestAnimationFrame.bind(window);
window.requestAnimationFrame = (callback) =>
  nativeFrame((time) => {
    note({ k: 'frame', callback: callback.name === '' ? 'anonymous' : callback.name });
    callback(time);
  });

// React's Scheduler asks for its tasks through a message port: a render that comes from a task (not a microtask after a discrete event) has a post before it.
const nativePost = MessagePort.prototype.postMessage;
function post(this: MessagePort, ...args: unknown[]): void {
  note({
    k: 'post',
    stack: (new Error().stack ?? '')
      .split('\n')
      .slice(2, 12)
      .map((line) => line.trim().replace(/\(?https?:\/\/[^/]*\//, '('))
      .join(' | '),
  });
  Reflect.apply(nativePost, this, args);
}

MessagePort.prototype.postMessage = post;
