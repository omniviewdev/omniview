import { dateFromInstant, parseInstant, type Cell } from '@omniviewdev/kit';
import { useGraphBinding, type GraphBinding } from '@omniviewdev/runtime/api';
import type { GraphNeighbourhood, GraphNode } from '@omniviewdev/runtime/models';
import type { DataState, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { GraphRefreshOutcome } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/models';
import { useRecordingActivity } from '../../../graph/recordingActivity';
import { line } from '../../../shell/core/notices/text';
import { useRelationshipActivity } from './activity';
import { relationshipsOf, type Group, type KindNames, type Relationships, type Relistable } from './model';
import type { NeighbourhoodBinding, RelationshipsPort } from './port';
import type { Refreshes } from './refreshes';
import { FAILED } from './words';

// How the Relationships section reads: a hook, one for each object the section is drawn for, and everything it decides.
//
// WHAT IT READS. Two bindings of the hub, and the names of the kinds its plugin gives (so that the rows say "Gadget" and not a token). The first is the neighbourhood of the object, one step each way: the hub answers it from the history of the
// connection when it records one and from the connection as it is now when it does not, in the same model (which one is in the edges: `origin`). The hub holds the read to the incarnation the object names. The second is what the hub says of the
// connection (`info`), which the section reads for what the host records of it. Nothing else is read.
//
// WHAT FOLLOWS IT. The host: it keeps one watch of the hub for every reader of a binding in this window, reads the answer again when the hub says that what it depends on changed (the connection of the object, the connections that its links reach, and
// what the host records of the connection), and tells this window only an answer that differs from the last. The section holds no follower, no timer and no read of its own, and a window that stays hidden for 5 s is read for by nobody (the host closes its
// view, and the hook opens one again when the window is shown). It says that it is not live when the binding says that nothing keeps it current (`state.freshness`).
//
// THE LINKS THAT KEYS MAKE. The binding follows the sure ones (`links: 'strong'`) and, when the person turned on `graphHistory.weakLinks`, the probable ones as well (`'all'`): the binding is made again when the setting changes. The hub decides what is linked and what the caller may read of it,
// and the section draws what it says. It asks a connection to list its keys again (`RefreshLinks`) only when the person presses the button, once for each press, and reads nothing from the answer but whether the host refused and when it may be asked again: the change that a list makes
// when it lands comes as any change of what the binding reads does.
//
// WHEN IT ASKS AGAIN. When the page's Refresh is asked, and when the person asks again after a failure: the host reads again, and the section makes the binding again with the authority that is current. A watch that the hub could not give does not make
// the read fail: the host says by the state that the answer is not live, and the person's Refresh asks the hub for a watch again.
//
// WHAT IT SAYS OF A FAILURE. The host's sentence, and whether asking again can change the answer: a refusal of the request itself, of what the connection supports, or of the caller's reach is the same each time, so it offers no Retry. An object that is not
// found is hidden when its reference names an incarnation, because the hub holds the read to it and another object has taken the address: the section stays hidden until the page supplies a new identity. One that names none may be found by asking again.
//
// THE NAMES OF THE KINDS. Asked of the plugin once for as long as the section is drawn, and again when the person asks (a Refresh or a Retry) and when what the host records of the connection changed (it connected, stopped, or began to record a kind:
// its catalog may be another one). A plugin that loads again is another page, so another section, so another ask: no name outlives the load of the plugin that gave it. One that failed is asked again by the next ask.

/** What the section is about: one object of one connection of a plugin. */
export type RelationshipsRequest = {
  readonly plugin: string;
  readonly connection: string;
  readonly reference: ResourceReference;
};

/** What the host said of a read that failed: its code, its sentence, and whether asking again can change the answer. */
export type Problem = { readonly code: string; readonly reason?: string; readonly detail: string; readonly retry: boolean };

/** The exact read behind the rows. The graph projects it only while the person has that view open. */
export type RelationshipGraphData = {
  readonly request: RelationshipsRequest;
  readonly answer: GraphNeighbourhood;
  readonly centre: GraphNode;
  readonly groups: readonly Group[];
  readonly names: KindNames;
};

export type RelationshipsState =
  /** The first read has not answered: nothing is drawn. */
  | { readonly kind: 'loading' }
  /** The object named by the page is no longer at this address. */
  | { readonly kind: 'missing' }
  /** The read failed. `busy`: the person asked again and the new read has not answered. */
  | { readonly kind: 'failed'; readonly problem: Problem; readonly busy: boolean }
  | { readonly kind: 'ready'; readonly relationships: Relationships; readonly graph: RelationshipGraphData | undefined };

/** What stands in for the names of the kinds when the catalog cannot be read: the types name themselves. */
const NO_NAMES: KindNames = new Map();

/** The failures that asking again cannot change: the request, what the connection supports, and the caller's reach are the same each time. */
const NOT_ASKED_AGAIN = /^(INVALID_REQUEST|UNSUPPORTED|FORBIDDEN|UNAUTHORIZED|PERMISSION_DENIED|GRANT_DENIED|DELEGATION_NOT_ACTIVE)$/;

/** What a failed binding says: the host's sentence, cleaned to one line, and a Retry unless asking again is no use. */
export function problemOf({ error, phase }: DataState): Problem {
  const code = error?.code ?? '';
  return { code, ...(error?.reason ? { reason: error.reason } : {}), detail: line(error?.message ?? '', 300), retry: phase !== 'denied' && !NOT_ASKED_AGAIN.test(code) };
}

/** Authority failures are outside the binding's sanitized error channel. Never display raw plugin text. */
const AUTHORITY_FAILURE: Problem = { code: 'AUTHORITY_RESOLUTION', detail: 'Could not resolve the resource authority. Check the connection and retry.', retry: true };

/** What the person's ask for connections to list their keys again came to: nothing yet, under way, or refused by the host because a list was asked for a moment ago, with when it may be asked again. */
export type Relisting = {
  readonly kind: 'idle' | 'busy' | 'refused';
  /** When a refused ask may be made again, as a time; absent when the host did not say. */
  readonly retryAt: Cell | undefined;
  readonly ask: (connections: readonly Relistable[]) => void;
};

export type Relationship = {
  readonly state: RelationshipsState;
  /** Whether the host keeps the answer current. */
  readonly live: boolean;
  /** The person's Refresh or Retry. */
  readonly refresh: () => void;
  /** The person's ask for the connections whose keys have no source of updates to list them again. */
  readonly relisting: Relisting;
};

/** What the hub says of the connection: the one read whose change says that what the host records of it changed. */
type InfoBinding = Extract<GraphBinding, { readonly read: 'info' }>;

/** Reads the object's neighbourhood and draws nothing itself. The page's Refresh is `refreshes`. A section is for ONE object: the caller keys it by the object's identity. */
export function useRelationships(port: RelationshipsPort, request: RelationshipsRequest, refreshes: Refreshes): Relationship {
  const [held] = useState(request);
  const [attempt, setAttempt] = useState(0);
  const [recorded, setRecorded] = useState(0);
  const [binding, setBinding] = useState<NeighbourhoodBinding>();
  const [names, setNames] = useState<KindNames>();
  const [failure, setFailure] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const [relist, setRelist] = useState<Pick<Relisting, 'kind' | 'retryAt'>>({ kind: 'idle', retryAt: undefined });
  // Whether the person turned on the probable links: the binding is made again, with the other mode, when they change it.
  const weak = useSyncExternalStore(port.weakLinks.subscribe, port.weakLinks.getSnapshot);

  // The binding of the object, with the authority that is current for its kind: asked once for as long as the section is drawn, and again with a Refresh and when the person turns the probable links on or off.
  useEffect(() => {
    const call = port.binding(held, weak);
    let active = true;
    Promise.resolve(call).then((made) => {
      if (active) {
        setFailure(undefined);
        setBinding(made);
      }
    }, () => {
      if (active) {
        setFailure(AUTHORITY_FAILURE);
        setBusy(false);
      }
    });
    return () => {
      active = false;
      call.cancel();
    };
  }, [port, held, attempt, weak]);

  // What the hub says of the connection: its answer changes when what the host records of the connection does.
  const infoBinding = useMemo<InfoBinding>(() => ({ source: 'graph', read: 'info', request: { pluginID: held.plugin, route: { connection: held.connection } } }), [held]);
  const { data: connection, state: infoState } = useGraphBinding(infoBinding);
  useRecordingActivity(held.plugin, held.connection, infoState.freshness === 'paused' ? undefined : connection?.recording);
  // Type startup changes progress, not names. Do not serialize the entire recording or fetch
  // another catalog for each type that becomes ready.
  const recordedNow = connection === undefined ? undefined : connection.recording ?? null;
  const seen = useRef<typeof recordedNow>(undefined);
  useEffect(() => {
    // What the hub says of the connection first is what it records now: nothing changed. A later answer that records something else is a change.
    if (recordedNow === undefined) {
      return;
    }

    const previous = seen.current;
    if (previous !== undefined && (previous?.connected !== recordedNow?.connected
      || previous?.types.length !== recordedNow?.types.length
      || previous?.types.some(({ type }, index) => type !== recordedNow?.types[index]?.type))) {
      setRecorded((count) => count + 1);
    }

    seen.current = recordedNow;
  }, [recordedNow]);

  // The names of the kinds. The types name themselves when the catalog cannot be read, and the next ask reads it again.
  useEffect(() => {
    const call = port.kinds(held.plugin, held.connection);
    let active = true;
    Promise.resolve(call).then((made) => {
      if (active) {
        setNames(made);
      }
    }, () => {
      if (active) {
        setNames(NO_NAMES);
      }
    });
    return () => {
      active = false;
      call.cancel();
    };
  }, [port, held, attempt, recorded]);

  const { data, state, refresh: refreshBinding } = useGraphBinding(binding);
  const refresh = useMemo(() => () => {
    setBusy(true);
    setAttempt((count) => count + 1);
    void refreshBinding().catch(() => undefined).finally(() => {
      setBusy(false);
    });
  }, [refreshBinding]);
  useEffect(() => refreshes.subscribe(refresh), [refreshes, refresh]);

  // The person's ask for connections to list their keys again, one call for each connection and none for any other reason. Its answer is only drawn while the section is.
  const drawn = useRef(true);
  useEffect(() => {
    drawn.current = true;
    return () => {
      drawn.current = false;
    };
  }, []);
  const ask = useCallback((connections: readonly Relistable[]) => {
    setRelist({ kind: 'busy', retryAt: undefined });
    void Promise.all(connections.map(async ({ plugin, connection }) => port.refreshLinks(plugin, connection))).then(
      (answers) => {
        if (!drawn.current) {
          return;
        }

        const retries = answers.filter(({ outcome }) => outcome === GraphRefreshOutcome.GraphRefreshRefused).map(({ retryAt }) => parseInstant(retryAt));
        const latest = retries.reduce<bigint | undefined>((most, at) => (at !== undefined && (most === undefined || at > most) ? at : most), undefined);
        setRelist(retries.length === 0 ? { kind: 'idle', retryAt: undefined } : { kind: 'refused', retryAt: latest === undefined ? undefined : { kind: 'time', at: dateFromInstant(latest.toString()).getTime() } });
      },
      () => {
        if (drawn.current) {
          setRelist({ kind: 'idle', retryAt: undefined });
        }
      },
    );
  }, [port]);
  const relisting = useMemo<Relisting>(() => ({ ...relist, ask }), [relist, ask]);

  const ready = useMemo(() => {
    if (data === undefined || names === undefined) {
      return undefined;
    }

    const relationships = relationshipsOf(data, names);
    const centre = data.nodes[0];
    const graph = centre === undefined || centre.stub !== undefined || relationships.groups.length === 0
      ? undefined
      : { request: held, answer: data, centre, groups: relationships.groups, names };
    return { relationships, graph };
  }, [data, names, held]);
  const incarnation = held.reference.incarnation;
  let said: RelationshipsState = { kind: 'loading' };
  if (failure !== undefined) {
    said = { kind: 'failed', problem: failure, busy };
  } else if (state.phase === 'replaced' || (state.phase === 'not-found' && incarnation !== undefined && incarnation !== '')) {
    said = { kind: 'missing' };
  } else if (state.phase === 'not-found') {
    said = { kind: 'failed', problem: { code: 'NOT_FOUND', detail: FAILED.notFound, retry: true }, busy };
  } else if (state.phase === 'failed' || state.phase === 'unavailable' || state.phase === 'denied') {
    said = { kind: 'failed', problem: problemOf(state), busy };
  } else if (ready !== undefined) {
    said = { kind: 'ready', relationships: ready.relationships, graph: state.phase === 'ready' && state.freshness !== 'paused' ? ready.graph : undefined };
  }

  useRelationshipActivity(said, binding !== undefined && failure === undefined, state, data);
  return { state: said, live: state.freshness === 'live' && state.phase === 'ready', refresh, relisting };
}
