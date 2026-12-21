import type { Cancellable, GraphBinding } from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphHistoryInfo, GraphHistoryInfoRequest, GraphNeighbourhood, GraphNeighbourhoodRequest } from '@omniviewdev/runtime/models';
import type { BindingResult, DataState, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { replaceEqualDeep } from '@tanstack/react-query';
import { useSyncExternalStore } from 'react';
import { GraphRefreshOutcome, type GraphRefreshLinksResult } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/models';
import { freshAnswers, type FreshAnswers } from '../../../../packages/omniviewdev-runtime/src/viewdata/freshness';
import { withdraws } from '../../../../packages/omniviewdev-runtime/src/viewdata/state';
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

type Said<Data> = { readonly data: Data | undefined; readonly state: DataState; readonly generation: number; readonly refresh: () => Promise<void> };

/**
 * What a binding says after the host's word, as the runtime's views make it: an answer that equals the data held is that object, a state that equals the one held is that object, a denial or a subject that is gone clears the data
 * for good, the generation moves by the runtime's own rule, and a word that changes nothing a page reads is the very object that was said before (so that nothing is told).
 */
function after<Data>(prior: Said<Data>, count: FreshAnswers, word: { readonly data: Data | undefined; readonly state: DataState; readonly answer: boolean }): Said<Data> {
  const cleared = word.state.phase === 'denied' || word.state.phase === 'not-found';
  const data = cleared ? undefined : replaceEqualDeep(prior.data, word.data);
  const generation = count.applied({ accepted: word.answer && !withdraws(word.state), changed: data !== prior.data, phase: word.state.phase });
  const state = replaceEqualDeep(prior.state, word.state);
  return data === prior.data && state === prior.state && generation === prior.generation ? prior : { data, state, generation, refresh: prior.refresh };
}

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
  /** Says what the neighbourhood binding is now, as an answer of the host, and draws the sections again (inside `act`). Its `generation` goes up as the runtime's does: for an answer that is not withheld by `state` and that differs or comes after a state that was not ready. */
  readonly say: (answer: GraphNeighbourhood | undefined, state?: DataState) => void;
  /** Says only the state of the neighbourhood binding, as a status event does: the data is kept, and the `generation` does not move. */
  readonly sayState: (state: DataState) => void;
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

  // Each binding counts its fresh answers with the runtime's own rule (`freshAnswers`).
  const neighbours = freshAnswers();
  const infoCount = freshAnswers();
  let neighbourhood: Said<GraphNeighbourhood> = {
    data: around, state, generation: around === undefined ? 0 : neighbours.applied({ accepted: !withdraws(state), changed: true, phase: state.phase }), refresh,
  };
  let info: Said<GraphHistoryInfo> = { data: undefined, state: stateOf(), generation: 0, refresh };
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
      const next = after(neighbourhood, neighbours, { data: answer, state: now, answer: true });
      if (next !== neighbourhood) {
        neighbourhood = next;
        tell();
      }
    },
    sayState: (now) => {
      const next = after(neighbourhood, neighbours, { data: neighbourhood.data, state: now, answer: false });
      if (next !== neighbourhood) {
        neighbourhood = next;
        tell();
      }
    },
    sayInfo: (answer) => {
      const next = after(info, infoCount, { data: answer, state: stateOf(), answer: true });
      if (next !== info) {
        info = next;
        tell();
      }
    },
    use: (binding) => {
      // A double of a hook is a hook: what the test says draws the sections again, as what the host tells does.
      useSyncExternalStore(subscribe, () => version);
      if (binding === undefined) {
        return { data: undefined, state: IDLE, generation: 0, refresh };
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
  /** The `links` of each binding that was made, in order: what the section follows of the links that keys make. */
  readonly linksBound: Array<string | undefined>;
  /** Says whether the person turned on the probable links, and tells the sections (inside `act`). */
  readonly turnWeak: (on: boolean) => void;
  /** The connections that were asked to list their keys again, in order. */
  readonly relisted: Array<{ readonly plugin: string; readonly connection: string }>;
  /** How many times the names of the kinds were asked of the plugin. */
  readonly named: () => number;
};

/** What the host answers a request to list again, when it did nothing, or refused: `retryAt` is an instant of the wire. */
export type RelistAnswer = Partial<GraphRefreshLinksResult>;

/** A port that makes its binding at once, over the reference it is given. `catalog: 'fails'` is a plugin that cannot give its catalog. `relist` is what the host answers a request to list again. */
export function createPortDouble(options: { readonly names?: KindNames; readonly catalog?: 'answers' | 'fails'; readonly relist?: RelistAnswer } = {}): PortDouble {
  const bound: RelationshipsRequest[] = [];
  const linksBound: Array<string | undefined> = [];
  const relisted: Array<{ readonly plugin: string; readonly connection: string }> = [];
  const listeners = new Set<() => void>();
  let weak = false;
  let named = 0;
  const names = options.names ?? NAMES;
  return {
    bound,
    linksBound,
    relisted,
    turnWeak: (on) => {
      weak = on;
      for (const listener of [...listeners]) {
        listener();
      }
    },
    named: () => named,
    port: {
      weakLinks: {
        subscribe: (listener) => {
          listeners.add(listener);
          return () => {
            listeners.delete(listener);
          };
        },
        getSnapshot: () => weak,
      },
      refreshLinks: (plugin, connection) => {
        relisted.push({ plugin, connection });
        return answered<GraphRefreshLinksResult>({ outcome: GraphRefreshOutcome.GraphRefreshStarted, retryAt: '', ...options.relist });
      },
      binding: (request, mode) => {
        bound.push(request);
        const links = mode ? 'all' : 'strong';
        linksBound.push(links);
        return answered<NeighbourhoodBinding>({ source: 'graph', read: 'neighbourhood', request: { target: { pluginID: request.plugin, route: { connection: request.connection }, reference: request.reference }, up: 1, down: 1, links } });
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
    weakLinks: { subscribe: () => () => undefined, getSnapshot: () => false },
    refreshLinks: () => answered<GraphRefreshLinksResult>({ outcome: GraphRefreshOutcome.GraphRefreshNone, retryAt: '' }),
  };
  return { source, double, asked: double.asked, calls: graph.calls };
}
