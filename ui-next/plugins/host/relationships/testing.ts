import type { Cancellable } from '@omniviewdev/runtime/api';
import type { GraphHistoryEdge, GraphHistoryNeighbourhood, GraphHistoryNeighbourhoodRequest } from '@omniviewdev/runtime/models';
import type { ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { createGraphDouble, type FollowerDouble, type GraphDouble } from '../../../testing/graphDouble';
import type { KindNames } from './model';
import type { RelationshipsPort, RelationshipsSource } from './port';
import type { RelationshipsRequest } from './read';

// Test support for the Relationships section: invented resources (widgets, gadgets, sprockets), and the section's port and the window's sources made over the one double of the host's graph history (`createGraphDouble`). Nothing but tests imports this.

export const NAMES: KindNames = new Map([
  ['widgets', 'Widget'],
  ['gadgets', 'Gadget'],
  ['sprockets', 'Sprocket'],
]);

/** An edge as the hub answers it: it reads from `source` to `target`, in the sense its relationship has. */
export const link = (source: number, target: number, type: string, over: Partial<GraphHistoryEdge> = {}): GraphHistoryEdge => ({ source, target, type, label: '', from: '1700000000000000', to: '', sense: 'forward', origin: 'stored', ...over });

export const REFERENCE: ResourceReference = { address: { provider: 'acme', authority: 'saved', type: 'widgets', scope: [], id: 'alpha' } };

export const REQUEST: RelationshipsRequest = { plugin: 'acme', connection: 'north', reference: REFERENCE };

export type PortDouble = {
  readonly port: RelationshipsPort;
  /** The window's follower of the host's signal: it tells the section about the connection the section is for, unless the test names another. */
  readonly follower: FollowerDouble;
  /** Every read the hub was asked, in order, with the means to answer it. */
  readonly asked: GraphDouble['calls']['neighbourhood'];
  /** How many times the names of the kinds were asked of the plugin. */
  readonly named: () => number;
};

const answered = <T>(value: T): Cancellable<T> => Object.assign(Promise.resolve(value), { cancel: () => undefined });

/** The window's sources over a hub that answers a neighbourhood with `around`, at once or when the promise it gives is settled, and keeps what it was asked. The plugin they are of is `acme`, whose catalog names one kind. */
export function createSourceDouble(around: (request: GraphHistoryNeighbourhoodRequest) => GraphHistoryNeighbourhood | Promise<GraphHistoryNeighbourhood>) {
  const graph = createGraphDouble({ neighbourhood: around });
  const source: RelationshipsSource = {
    reads: graph.reads,
    changes: graph.changes.follower,
    authority: { resolve: () => answered({ target: { authority: 'current', provider: 'acme' } }) },
    catalog: () => answered({ provider: 'acme', types: [{ type: 'gadgets', displayName: 'Gadget' }] } as never),
  };
  return { source, asked: graph.calls.neighbourhood, follower: graph.changes };
}

/** A port over a hub that answers nothing until the test says so. `catalog: 'fails'` is a plugin that cannot give its catalog. */
export function createPortDouble(options: { readonly names?: KindNames; readonly catalog?: 'answers' | 'fails' } = {}): PortDouble {
  const { reads, calls, changes } = createGraphDouble();
  // The host's signal is about a connection: the double tells the pages that follow the one the section is for, unless the test names another.
  const follower: FollowerDouble = { ...changes, signal: (flags, target = { pluginID: REQUEST.plugin, connectionID: REQUEST.connection }) => {
    changes.signal(flags, target);
  } };
  let named = 0;
  const names = options.names ?? NAMES;
  return {
    follower,
    asked: calls.neighbourhood,
    named: () => named,
    port: {
      neighbourhood: reads.neighbourhood,
      // eslint-disable-next-line @typescript-eslint/promise-function-async -- a read answers a promise that has a `cancel` of its own, as the host's calls do, which an async function would wrap away
      kinds: () => {
        named += 1;
        return Object.assign(options.catalog === 'fails' ? Promise.reject(new Error('The catalog cannot be read.')) : Promise.resolve(names), { cancel: () => undefined });
      },
      changes: changes.follower,
    },
  };
}
