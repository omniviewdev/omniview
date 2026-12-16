import type { Cancellable } from '@omniviewdev/runtime/api';
import type { GraphHistoryEdge, GraphHistoryInfo, GraphHistoryNeighbourhood, GraphHistoryNeighbourhoodRequest, GraphHistoryNode } from '@omniviewdev/runtime/models';
import type { ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { createFollowerDouble, type FollowerDouble } from '../../../testing/followerDouble';
import type { KindNames } from './model';
import type { RelationshipsPort, RelationshipsSource } from './port';
import type { RelationshipsRequest } from './read';

// Test support for the Relationships section: invented resources (widgets, gadgets, sprockets), a port whose every read waits for the test to answer it, and the window's follower as a double. Nothing but tests imports this.

export const NAMES: KindNames = new Map([
  ['widgets', 'Widget'],
  ['gadgets', 'Gadget'],
  ['sprockets', 'Sprocket'],
]);

/** An edge as the hub answers it: it reads from `source` to `target`, in the sense its relationship has. */
export const link = (source: number, target: number, type: string, over: Partial<GraphHistoryEdge> = {}): GraphHistoryEdge => ({ source, target, type, label: '', from: '1700000000000000', to: '', sense: 'forward', origin: 'stored', ...over });

/** A node as the history names it when it knows which object of that name it is: the same resource, with its incarnation. */
export const incarnate = (target: GraphHistoryNode, incarnation: string): GraphHistoryNode => ({ ...target, resource: { ...target.resource, reference: { ...target.resource.reference, incarnation } } });

export const REFERENCE: ResourceReference = { address: { provider: 'acme', authority: 'saved', type: 'widgets', scope: [], id: 'alpha' } };

export const REQUEST: RelationshipsRequest = { plugin: 'acme', connection: 'north', reference: REFERENCE };

/** A read that has been asked of the hub and not answered: the test answers it, or fails it, and says whether it was ended. */
export type Asked = {
  readonly request: GraphHistoryNeighbourhoodRequest;
  readonly answer: (value: GraphHistoryNeighbourhood) => void;
  readonly fail: (error: unknown) => void;
  cancelled: boolean;
};

export type PortDouble = {
  readonly port: RelationshipsPort;
  readonly follower: FollowerDouble;
  /** Every read the hub was asked, in order. */
  readonly asked: Asked[];
  /** How many times the names of the kinds were asked of the plugin. */
  readonly named: () => number;
};

const answered = <T>(value: T): Cancellable<T> => Object.assign(Promise.resolve(value), { cancel: () => undefined });
const settling = <T>(value: Promise<T>): Cancellable<T> => Object.assign(value, { cancel: () => undefined });
const never = (): Cancellable<never> => Object.assign(new Promise<never>(() => undefined), { cancel: () => undefined });
const INFO: GraphHistoryInfo = { available: true, usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' }, size: { usedBytes: 0, capBytes: 0, overCap: false }, historyStart: '1700000000000000', settings: [], neighbourhoodDepth: 2, skipped: [] };

/** The window's sources over a hub that answers a neighbourhood with `around`, at once or when the promise it gives is settled, and keeps what it was asked. The plugin they are of is `acme`, whose catalog names one kind. */
export function createSourceDouble(around: (request: GraphHistoryNeighbourhoodRequest) => GraphHistoryNeighbourhood | Promise<GraphHistoryNeighbourhood>) {
  const asked: GraphHistoryNeighbourhoodRequest[] = [];
  const follower = createFollowerDouble();
  const source: RelationshipsSource = {
    reads: {
      info: () => answered(INFO),
      neighbourhood: (request) => {
        asked.push(request);
        return settling(Promise.resolve(around(request)));
      },
      changes: never,
      coverage: never,
      history: never,
      actionRuns: never,
      find: never,
    },
    changes: follower.follower,
    authority: { resolve: () => answered({ target: { authority: 'current', provider: 'acme' } }) },
    catalog: () => answered({ provider: 'acme', types: [{ type: 'gadgets', displayName: 'Gadget' }] } as never),
  };
  return { source, asked, follower };
}

/** A port over a hub that answers nothing until the test says so. `catalog: 'fails'` is a plugin that cannot give its catalog. */
export function createPortDouble(options: { readonly names?: KindNames; readonly catalog?: 'answers' | 'fails' } = {}): PortDouble {
  const base = createFollowerDouble();
  // The host's signal is about a connection: the double tells the pages that follow the one the section is for, unless the test names another.
  const follower: FollowerDouble = { ...base, signal: (flags, target = { pluginID: REQUEST.plugin, connectionID: REQUEST.connection }) => {
    base.signal(flags, target);
  } };
  const asked: Asked[] = [];
  let named = 0;
  const names = options.names ?? NAMES;
  return {
    follower,
    asked,
    named: () => named,
    port: {
      // eslint-disable-next-line @typescript-eslint/promise-function-async -- a read answers a promise that has a `cancel` of its own, as the host's calls do, which an async function would wrap away
      neighbourhood: (request) => {
        const { promise, resolve: answer, reject: fail } = Promise.withResolvers<GraphHistoryNeighbourhood>();
        const read: Asked = { request, answer, fail, cancelled: false };
        asked.push(read);
        return Object.assign(promise, {
          cancel: () => {
            read.cancelled = true;
          },
        });
      },
      // eslint-disable-next-line @typescript-eslint/promise-function-async -- a read answers a promise that has a `cancel` of its own, as the host's calls do, which an async function would wrap away
      kinds: () => {
        named += 1;
        return Object.assign(options.catalog === 'fails' ? Promise.reject(new Error('The catalog cannot be read.')) : Promise.resolve(names), { cancel: () => undefined });
      },
      changes: base.follower,
    },
  };
}
