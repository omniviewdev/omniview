import type { Cancellable, GraphBinding } from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphHistoryInfo, GraphHistoryInfoRequest, GraphNeighbourhood, GraphNeighbourhoodRequest } from '@omniviewdev/runtime/models';
import type { BindingResult, DataState, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { useSyncExternalStore } from 'react';
import { createGraphDouble } from '../../../testing/graphDouble';
import type { KindNames } from './model';
import type { NeighbourhoodBinding, RelationshipsPort } from './port';
import type { RelationshipsRequest } from './read';

// Test support for the Relationships section: invented resources (widgets, gadgets, sprockets), a port whose binding is made at once, and `useGraphBinding` as a double that says what the test says. Nothing but tests imports this.

export const NAMES: KindNames = new Map([
  ['widgets', 'Widget'],
  ['gadgets', 'Gadget'],
  ['sprockets', 'Sprocket'],
]);

/** An edge as the hub answers it: it reads from `source` to `target`, in the sense its relationship has. */
export const link = (source: number, target: number, type: string, over: Partial<GraphEdge> = {}): GraphEdge => ({ source, target, type, label: '', from: '1700000000000000', to: '', sense: 'forward', origin: 'stored', ...over });

export const REFERENCE: ResourceReference = { address: { provider: 'acme', authority: 'saved', type: 'widgets', scope: [], id: 'alpha' } };

export const REQUEST: RelationshipsRequest = { plugin: 'acme', connection: 'north', reference: REFERENCE };

/** The state of a binding that the host answered and keeps current, with what the test changes of it. */
export const stateOf = (over: Partial<DataState> = {}): DataState => ({ phase: 'ready', freshness: 'live', coverage: 'complete', source: { owner: 'graph', key: 'test' }, ...over });

const IDLE = stateOf({ phase: 'idle', freshness: 'stale', coverage: 'unknown' });

const answered = <T>(value: T): Cancellable<T> => Object.assign(Promise.resolve(value), { cancel: () => undefined });

type Said<Data> = { readonly data: Data | undefined; readonly state: DataState; readonly refresh: () => Promise<void> };

export type BindingDouble = {
  /** What `useGraphBinding` is in the test: what the double says of the binding it is given, and the same `refresh` each time. */
  readonly use: (binding: GraphBinding | undefined) => BindingResult<unknown>;
  /** The neighbourhood requests that were bound, each once, in order. */
  readonly asked: GraphNeighbourhoodRequest[];
  /** The info requests that were bound, each once, in order. */
  readonly infos: GraphHistoryInfoRequest[];
  /** How many Refreshes reached the neighbourhood binding. */
  readonly refreshed: () => number;
  /** Holds every Refresh that comes next until the function it answers is called: the host has not taken the request. */
  readonly holdRefresh: () => () => void;
  /** Says what the neighbourhood binding is now, and draws the sections again (inside `act`). */
  readonly say: (answer: GraphNeighbourhood | undefined, state?: DataState) => void;
  /** Says what the info binding is now. */
  readonly sayInfo: (answer: GraphHistoryInfo | undefined) => void;
};

/** A binding that says `around` of the neighbourhood, in `state`, and nothing of what the hub says of the connection until `sayInfo`. What it says is the same object until the test says another. */
export function createBindingDouble(around: GraphNeighbourhood | undefined, state: DataState = stateOf()): BindingDouble {
  const asked: GraphNeighbourhoodRequest[] = [];
  const infos: GraphHistoryInfoRequest[] = [];
  const seen = new Set<string>();
  const listeners = new Set<() => void>();
  let version = 0;
  let refreshed = 0;
  let held: Promise<void> | undefined;
  const refresh = async (): Promise<void> => {
    refreshed += 1;
    await held;
  };

  let neighbourhood: Said<GraphNeighbourhood> = { data: around, state, refresh };
  let info: Said<GraphHistoryInfo> = { data: undefined, state: stateOf(), refresh };
  const subscribe = (listener: () => void) => {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  };

  const tell = () => {
    version += 1;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  return {
    asked,
    infos,
    refreshed: () => refreshed,
    holdRefresh: () => {
      const { promise, resolve } = Promise.withResolvers<void>();
      held = promise;
      return resolve;
    },
    say: (answer, now = state) => {
      neighbourhood = { data: answer, state: now, refresh };
      tell();
    },
    sayInfo: (answer) => {
      info = { data: answer, state: stateOf(), refresh };
      tell();
    },
    use: (binding) => {
      // A double of a hook is a hook: what the test says draws the sections again, as what the host tells does.
      useSyncExternalStore(subscribe, () => version);
      if (binding === undefined) {
        return { data: undefined, state: IDLE, refresh };
      }

      const text = JSON.stringify(binding);
      if (!seen.has(text)) {
        seen.add(text);
        if (binding.read === 'neighbourhood') {
          asked.push(binding.request);
        } else if (binding.read === 'info') {
          infos.push(binding.request);
        }
      }

      if (binding.read === 'neighbourhood') {
        return neighbourhood;
      }

      if (binding.read === 'info') {
        return info;
      }

      throw new Error(`The section binds a neighbourhood and what the hub says of the connection, not ${binding.read}.`);
    },
  };
}

export type PortDouble = {
  readonly port: RelationshipsPort;
  /** Every object a binding was asked for, in order. */
  readonly bound: RelationshipsRequest[];
  /** How many times the names of the kinds were asked of the plugin. */
  readonly named: () => number;
};

/** A port that makes its binding at once, over the reference it is given. `catalog: 'fails'` is a plugin that cannot give its catalog. */
export function createPortDouble(options: { readonly names?: KindNames; readonly catalog?: 'answers' | 'fails' } = {}): PortDouble {
  const bound: RelationshipsRequest[] = [];
  let named = 0;
  const names = options.names ?? NAMES;
  return {
    bound,
    named: () => named,
    port: {
      binding: (request) => {
        bound.push(request);
        return answered<NeighbourhoodBinding>({ source: 'graph', read: 'neighbourhood', request: { target: { pluginID: request.plugin, route: { connection: request.connection }, reference: request.reference }, up: 1, down: 1 } });
      },
      kinds: () => {
        named += 1;
        return options.catalog === 'fails' ? Object.assign(Promise.reject<KindNames>(new Error('The catalog cannot be read.')), { cancel: () => undefined }) : answered(names);
      },
    },
  };
}

/** The window's sources over a binding that says `around` of a neighbourhood. The plugin they are of is `acme`, whose catalog names one kind. The history handle the window gives plugins reads nothing in these tests. */
export function createSourceDouble(around: GraphNeighbourhood | undefined) {
  const double = createBindingDouble(around);
  const graph = createGraphDouble();
  const source = {
    reads: graph.reads,
    changes: graph.changes.follower,
    authority: { resolve: () => answered({ target: { authority: 'current', provider: 'acme' } }) },
    catalog: () => answered({ provider: 'acme', types: [{ type: 'gadgets', displayName: 'Gadget' }] } as never),
  };
  return { source, double, asked: double.asked, calls: graph.calls };
}
