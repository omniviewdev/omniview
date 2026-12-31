import { dateFromInstant, parseInstant, type Cell } from '@omniviewdev/kit';
import {
  graphHintAttributes,
  NAME_FACT,
  useGraphBinding,
  type GraphBinding,
} from '@omniviewdev/runtime/api';
import type {
  GraphHistoryTypeState,
  GraphNeighbourhood,
  GraphNode,
} from '@omniviewdev/runtime/models';
import {
  typeVisualKey,
  visualSource,
  type DataState,
  type ResourceReference,
  type VisualKey,
} from '@omniviewdev/runtime/ui/v2';
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { useGraphPacks, type GraphPacks } from '../../../graph/view/useGraphPacks';
import { OF_OBJECT } from './lenses';
import { useRecordingActivity } from '../../../graph/recordingActivity';
import { line } from '../../../shell/core/notices/text';
import { useRelationshipActivity } from './activity';
import {
  calledIn,
  catalogKey,
  NO_CALLED,
  relationshipsOf,
  polledTypesOf,
  trustedOf,
  type Called,
  type Group,
  type KindNames,
  type OtherKindNames,
  type Relationships,
  type Relistable,
} from './model';
import type { GraphWalk } from '../../../page';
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
// what the host records of the connection), and tells this window only an answer that differs from the last. The section holds no follower and no read of its own, and no timer but the wait after a reset and the one of a kind that is not read yet (both below), and a window that stays hidden for 5 s is read for by nobody (the host closes its
// view, and the hook opens one again when the window is shown). It says that it is not live when the binding says that nothing keeps it current (`state.freshness`).
//
// THE LINKS THAT KEYS MAKE. The binding follows the sure ones (`links: 'strong'`) and, when the person turned on `graphHistory.weakLinks`, the probable ones as well (`'all'`): the binding is made again when the setting changes. The hub decides what is linked and what the caller may read of it,
// and the section draws what it says. It asks a connection to list its keys again (`RefreshLinks`) only when the person presses the button, once for each press, and reads nothing from the answer but whether the host refused and when it may be asked again: the change that a list makes
// when it lands comes as any change of what the binding reads does.
//
// WHEN IT ASKS AGAIN. When the page's Refresh is asked, and when the person asks again after a failure: the host reads again, and the section makes the binding again with the authority that is current. A watch that the hub could not give does not make
// the read fail: the host says by the state that the answer is not live, and the person's Refresh asks the hub for a watch again.
//
// It asks once by itself where the host says that what the read stood on changed (the class `retrying`, a `RESET_REQUIRED`), since the runtime asks again only for a busy host: the host reads again, and the binding is made again, because the authority may be another one. What is
// drawn stands meanwhile, also while the view of another authority is read. The host tells nothing when a read fails as the last one did, so that wait has an end, and the failure is said then. The next answer allows another ask.
//
// It asks as well, every `WAITING_ASK_MS`, while nothing is drawn because the kind is not read yet: the host tells when it is, but only through a watch, which it may have refused or let go of, and an ask takes one again.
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
  /** How far to follow the relationships, and which. Absent: one step each way over all of them, as the section reads. */
  readonly walk?: GraphWalk | undefined;
};

/** What the host said of a read that failed: its code, its sentence, and whether asking again can change the answer. */
export type Problem = {
  readonly code: string;
  readonly reason?: string;
  readonly detail: string;
  readonly retry: boolean;
};

/** The exact read behind the rows. The graph projects it only while the person has that view open. */
export type RelationshipGraphData = {
  readonly request: RelationshipsRequest;
  readonly answer: GraphNeighbourhood;
  readonly centre: GraphNode;
  readonly groups: readonly Group[];
  readonly names: KindNames;
  readonly others: OtherKindNames;
  readonly called: Called;
  /** What the history recorded of the resources, of the read that says what they are called, and the instant that read is of. */
  readonly recorded: Pick<GraphNeighbourhood, 'nodes' | 'settled'> | undefined;
  /** The hints of the types that are drawn. A section reads none. */
  readonly packs: GraphPacks;
  /** The same read with what the host records of the state of each resource, for the graph alone. None where the connection is not recorded: there the host would list whole kinds of the connection to answer it. */
  readonly states: NeighbourhoodBinding | undefined;
};

/**
 * What a person calls the resources, read apart from the relationships, so that a read of the names that fails or lags takes nothing from them: the ids stand. Read only where the connection is recorded, as the states are. The names of what the history keeps are good whether or not anything keeps them current.
 */
const NAME_FACTS: readonly string[] = [NAME_FACT];

/** The types of an answer that a pack can hint, once each and in a stable order. */
const typesOf = ({ nodes }: GraphNeighbourhood): readonly VisualKey[] =>
  [
    ...new Set(
      nodes.flatMap(({ stub, unresolved, resource }) =>
        stub !== undefined || unresolved
          ? []
          : [typeVisualKey(resource.reference.address.provider, resource.reference.address.type)],
      ),
    ),
  ].sort();

/** What the state of a resource means. The word that comes with it is not asked for: it is current from a plugin that tracks `status` as `changes`, and may be an earlier one from a plugin that tracks it as `latest`,
 * for then a change of the word alone is not recorded. */
const STATE_FACTS = ['statusRole'];

/**
 * The read that counts what is related to the resource, for an answer that a bound cut and for no other: to count, the host lists the kind of the resource itself, which the relationships alone do not need. It holds the resource
 * and no neighbour, and follows no key, for a link by key is in no count.
 */
export type Counting = {
  readonly binding: NeighbourhoodBinding;
  readonly names: KindNames;
  readonly walk: GraphWalk | undefined;
};

export type RelationshipsState =
  /** The first read has not answered: nothing is drawn. */
  | { readonly kind: 'loading' }
  /** The host is not reading this kind yet. Nothing failed and nothing is drawn: the host reads again by itself, and tells, once it has a listing. */
  | { readonly kind: 'waiting' }
  /** What is recorded does not have the object, which the page has read. */
  | { readonly kind: 'unlisted' }
  /** The object named by the page is no longer at this address. */
  | { readonly kind: 'missing' }
  /** The hub reads no relationships for objects of this kind: nothing failed, and asking again answers the same. */
  | { readonly kind: 'outside' }
  /** The read failed. `busy`: the person asked again and the new read has not answered. */
  | { readonly kind: 'failed'; readonly problem: Problem; readonly busy: boolean }
  | {
      readonly kind: 'ready';
      readonly relationships: Relationships;
      readonly graph: RelationshipGraphData | undefined;
      readonly counting: Counting | undefined;
    };

/** What stands in for the names of the kinds when the catalog cannot be read: the types name themselves. */
const NO_NAMES: KindNames = new Map();

/** What the host records of a kind while a listing of it can still come. With any other word it will not come by itself, and a read that finds no listing has failed. */
const LISTING_TO_COME: Readonly<Partial<Record<GraphHistoryTypeState, true>>> = {
  starting: true,
  recording: true,
  interrupted: true,
};

/** The failures that asking again cannot change: the request, what the connection supports, and the caller's reach are the same each time. */
const NOT_ASKED_AGAIN =
  /^(INVALID_REQUEST|UNSUPPORTED|FORBIDDEN|UNAUTHORIZED|PERMISSION_DENIED|GRANT_DENIED|DELEGATION_NOT_ACTIVE)$/;

/** How long the read that the section asks for after a reset may take before the reset is said as a failure, in ms. */
export const RESET_WAIT_MS = 3000;

/** How often a section that waits for a listing asks the host to read again, in ms: the host's watch tells it sooner, and this is for a watch that the host refused or let go of. */
export const WAITING_ASK_MS = 30_000;

/** What a failed binding says: the host's sentence, cleaned to one line, and a Retry unless asking again is no use. */
export function problemOf({ error, phase }: DataState): Problem {
  const code = error?.code ?? '';
  return {
    code,
    ...(error?.reason ? { reason: error.reason } : {}),
    detail: line(error?.message ?? '', 300),
    retry: phase !== 'denied' && !NOT_ASKED_AGAIN.test(code),
  };
}

/** Authority failures are outside the binding's sanitized error channel. Never display raw plugin text. */
const AUTHORITY_FAILURE: Problem = {
  code: 'AUTHORITY_RESOLUTION',
  detail: 'Could not resolve the resource authority. Check the connection and retry.',
  retry: true,
};

/**
 * What the person's ask for connections to list their keys again came to: under way, kept by the host until a time because a list was asked for a moment ago, or failed. That is gone when the next answer of the binding comes, which is what a list that landed makes.
 */
export type Relisting = {
  readonly busy: boolean;
  /** When the host lists what was asked and is kept. */
  readonly scheduled: { readonly until: Cell | undefined } | undefined;
  /** What the host made of the last ask of the page's own connection. */
  readonly own: Feedback['kind'] | undefined;
  readonly failed: boolean;
  readonly ask: (connections: readonly Relistable[]) => Promise<void>;
};

/** What one connection said of the ask: the host keeps it until a time (when it said), lists now, has nothing to list, or the call failed. */
type Feedback =
  | { readonly kind: 'scheduled'; readonly until: number | undefined }
  | { readonly kind: 'listing' }
  | { readonly kind: 'none' }
  | { readonly kind: 'failed' };

/** What the connections said of the asks, for the answer (`at`, its `generation`) that was there when they said it: the next answer ends it. */
type Said = { readonly at: number; readonly byConnection: ReadonlyMap<string, Feedback> };

const NO_SAYING: Said = { at: 0, byConnection: new Map() };

const NONE: ReadonlySet<string> = new Set();

const listedOf = ({ plugin, connection }: Relistable): string =>
  JSON.stringify([plugin, connection]);

/** The connections that the answer reaches other than the page's own, as the catalogs of their kinds are asked: one for each plugin and connection. A stub has none: it is named by a catalog of a connection of its plugin that the answer holds. */
function otherConnectionsOf(
  answer: GraphNeighbourhood | undefined,
  home: Relistable,
): readonly Relistable[] {
  const found = new Map<string, Relistable>();
  for (const { resource, stub } of answer?.nodes ?? []) {
    if (
      stub === undefined &&
      resource.pluginID !== '' &&
      listedOf({ plugin: resource.pluginID, connection: resource.route.connection }) !==
        listedOf(home)
    ) {
      const one = { plugin: resource.pluginID, connection: resource.route.connection };
      found.set(listedOf(one), one);
    }
  }

  return [...found.values()].sort((a, b) => listedOf(a).localeCompare(listedOf(b)));
}

export type Relationship = {
  readonly state: RelationshipsState;
  /** Whether the host keeps the answer current. */
  readonly live: boolean;
  /** The person's Refresh or Retry. */
  readonly refresh: () => void;
  /** The person's Retry where a list can bring what is missing: the kinds it can come of are listed, and then the object is read. */
  readonly relistAndRead: () => void;
  /** The person's ask for the connections whose keys have no source of updates to list them again. */
  readonly relisting: Relisting;
};

/** What the section's own ask after a reset came to: none was made since the last answer, one is waited for, or the wait is over. `drawn` is the answer that was there, read with the probable links or without (`weak`). */
type Reset = {
  readonly ask: 'none' | 'asked' | 'over';
  readonly drawn:
    | {
        readonly relationships: Relationships;
        readonly graph: RelationshipGraphData | undefined;
        readonly counting: Counting | undefined;
      }
    | undefined;
  readonly weak: boolean;
};

const NO_RESET: Reset = { ask: 'none', drawn: undefined, weak: false };

/** What the hub says of the connection: the one read whose change says that what the host records of it changed. */
type InfoBinding = Extract<GraphBinding, { readonly read: 'info' }>;

/** Reads the object's neighbourhood and draws nothing itself. The page's Refresh is `refreshes`. A section is for ONE object: the caller keys it by the object's identity. */
export function useRelationships(
  port: RelationshipsPort,
  request: RelationshipsRequest,
  refreshes: Refreshes,
  present = false,
): Relationship {
  const [held] = useState(request);
  const [attempt, setAttempt] = useState(0);
  // The section's own asks for the authority, after a reset. They ask for the binding alone, not for the names of the kinds.
  const [renewal, setRenewal] = useState(0);
  const renewed = useRef(renewal);
  // The mode of the links that the binding was made with.
  const boundWeak = useRef<boolean>(undefined);
  const [recorded, setRecorded] = useState(0);
  const [binding, setBinding] = useState<NeighbourhoodBinding>();
  const [names, setNames] = useState<KindNames>();
  const [failure, setFailure] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const [flyingNow, setFlyingNow] = useState<ReadonlySet<string>>(NONE);
  const [spoken, setSpoken] = useState<Said>(NO_SAYING);
  const [others, setOthers] = useState<OtherKindNames>(new Map());
  // Whether the person turned on the probable links: the binding is made again, with the other mode, when they change it.
  const weak = useSyncExternalStore(port.weakLinks.subscribe, port.weakLinks.getSnapshot);

  // The binding of the object, with the authority that is current for its kind: asked once for as long as the section is drawn, and again with a Refresh and when the person turns the probable links on or off.
  useEffect(() => {
    const call = port.binding(held, weak);
    // An ask that also stands for a change of the links that has not been answered is the person's.
    const own = renewed.current !== renewal && boundWeak.current === weak;
    renewed.current = renewal;
    let active = true;
    Promise.resolve(call).then(
      (made) => {
        if (active) {
          setFailure(undefined);
          setBinding(made);
          boundWeak.current = weak;
        }
      },
      () => {
        // The binding that there is still says how it stands: the person asked for nothing that failed.
        if (active && !own) {
          setFailure(AUTHORITY_FAILURE);
          setBusy(false);
        }
      },
    );
    return () => {
      active = false;
      call.cancel();
    };
  }, [port, held, attempt, renewal, weak]);

  // What the hub says of the connection: its answer changes when what the host records of the connection does.
  const infoBinding = useMemo<InfoBinding>(
    () => ({
      source: 'graph',
      read: 'info',
      request: { pluginID: held.plugin, route: { connection: held.connection } },
    }),
    [held],
  );
  const { data: connection, state: infoState } = useGraphBinding(infoBinding);
  useRecordingActivity(
    held.plugin,
    held.connection,
    infoState.freshness === 'paused' ? undefined : connection?.recording,
  );
  // Type startup changes progress, not names. Do not serialize the entire recording or fetch
  // another catalog for each type that becomes ready.
  const recordedNow = connection === undefined ? undefined : (connection.recording ?? null);
  const seen = useRef<typeof recordedNow>(undefined);
  useEffect(() => {
    // What the hub says of the connection first is what it records now: nothing changed. A later answer that records something else is a change.
    if (recordedNow === undefined) {
      return;
    }

    const previous = seen.current;
    if (
      previous !== undefined &&
      (previous?.connected !== recordedNow?.connected ||
        previous?.types.length !== recordedNow?.types.length ||
        previous?.types.some(({ type }, index) => type !== recordedNow?.types[index]?.type))
    ) {
      setRecorded((count) => count + 1);
    }

    seen.current = recordedNow;
  }, [recordedNow]);

  // The names of the kinds. The types name themselves when the catalog cannot be read, and the next ask reads it again.
  useEffect(() => {
    const call = port.kinds(held.plugin, held.connection);
    let active = true;
    Promise.resolve(call).then(
      (made) => {
        if (active) {
          setNames(made);
        }
      },
      () => {
        if (active) {
          setNames(NO_NAMES);
        }
      },
    );
    return () => {
      active = false;
      call.cancel();
    };
  }, [port, held, attempt, recorded]);

  // The answer that holds the probable links is withheld the moment the person turns them off, and not when the strong links have been read: nothing of what they made is drawn in between.
  const withheld = binding?.request.links === 'all' && !weak;
  const {
    data,
    state,
    generation,
    refresh: refreshBinding,
  } = useGraphBinding(withheld ? undefined : binding);
  /** The read that the person asked for last. */
  const reading = useRef(Promise.resolve());
  const refresh = useMemo(
    () => () => {
      setBusy(true);
      setAttempt((count) => count + 1);
      reading.current = refreshBinding()
        .catch(() => undefined)
        .finally(() => {
          setBusy(false);
        });
    },
    [refreshBinding],
  );
  useEffect(() => refreshes.subscribe(refresh), [refreshes, refresh]);

  const isRecorded =
    connection?.recording?.connected === true &&
    connection.recording.types.some(
      ({ type, state: following }) =>
        type === held.reference.address.type && following === 'recording',
    );
  // An answer that was walked live holds no recorded edge: naming a fact would make the host list whole kinds of the connection.
  const isAnswered = data !== undefined;
  const isWalked = data?.edges.some(({ origin }) => origin === 'live') === true;
  // The cards of a walk say the chips that the packs of its types declare and the host's own, as the Graph page's do: their facts come with the names, in one read.
  const walked = held.walk !== undefined;
  const typeText = useMemo(
    () => JSON.stringify(walked && data !== undefined ? typesOf(data) : []),
    [walked, data],
  );
  const types = useMemo(() => JSON.parse(typeText) as VisualKey[], [typeText]);
  const packs = useGraphPacks(types, visualSource);
  const factText = JSON.stringify(
    walked && data !== undefined
      ? graphHintAttributes(OF_OBJECT, false, data, packs, true)
      : NAME_FACTS,
  );
  const nameBinding = useMemo<NeighbourhoodBinding | undefined>(
    () =>
      isRecorded && binding !== undefined && isAnswered && !withheld && !isWalked
        ? {
            ...binding,
            request: { ...binding.request, attributes: JSON.parse(factText) as string[] },
          }
        : undefined,
    [isRecorded, binding, isAnswered, withheld, isWalked, factText],
  );
  const { data: factsNow, refresh: refreshNames } = useGraphBinding(nameBinding);
  // Another type in the answer asks for other facts, which is another read: what was read stands until it has answered.
  const [factsBefore, setFactsBefore] = useState<GraphNeighbourhood>();
  if (factsNow !== undefined && factsNow !== factsBefore) {
    setFactsBefore(factsNow);
  }

  const facts = nameBinding === undefined ? undefined : (factsNow ?? factsBefore);
  const called = useMemo(() => (facts === undefined ? NO_CALLED : calledIn(facts.nodes)), [facts]);
  const hasNames = nameBinding !== undefined;
  useEffect(
    () =>
      hasNames
        ? refreshes.subscribe(() => {
            void refreshNames().catch(() => undefined);
          })
        : undefined,
    [refreshes, hasNames, refreshNames],
  );

  // The names of the kinds of the other connections that the answer reaches, each from its own catalog: asked once for each plugin and connection, and again when the page's names are. The section draws at once, with the types as their names, and each catalog names its
  // rows as it arrives, so that a slow one hides nothing. A catalog that cannot be read names nothing: its rows keep the types, and take no name from another connection.
  const wanted = JSON.stringify(
    otherConnectionsOf(data, { plugin: held.plugin, connection: held.connection }),
  );
  useEffect(() => {
    let active = true;
    const calls = (JSON.parse(wanted) as Relistable[]).map(({ plugin, connection }) => {
      const key = catalogKey(plugin, connection);
      const call = port.kinds(plugin, connection);
      Promise.resolve(call).then(
        (made) => {
          if (active) {
            setOthers((before) => new Map(before).set(key, made));
          }
        },
        () => {
          if (active) {
            setOthers((before) => {
              const next = new Map(before);
              return next.delete(key) ? next : before;
            });
          }
        },
      );
      return call;
    });
    return () => {
      active = false;
      for (const call of calls) {
        call.cancel();
      }
    };
  }, [port, wanted, attempt, recorded]);

  // The person's ask for connections to list their keys again, one call for each connection and none while the same is being asked: what the host is asked too soon it keeps, and says when it runs. The calls settle on their own, and what each says is said as it settles: one that
  // is slow holds back none, and one that failed takes nothing of what another answered.
  const drawn = useRef(true);
  const flying = useRef(new Set<string>());
  useEffect(() => {
    drawn.current = true;
    return () => {
      drawn.current = false;
    };
  }, []);
  // What the section says of the ask is of the answer that was there when it was said: the next answer, which a list that landed makes, ends it.
  const answered = useRef(generation);
  useEffect(() => {
    answered.current = generation;
  }, [generation]);
  const ask = useCallback(
    async (connections: readonly Relistable[]) => {
      const due = connections.filter((one) => !flying.current.has(JSON.stringify(one)));
      if (due.length === 0) {
        return;
      }

      // What is said is of this answer: the connections asked now say it anew, and the ones that said something of an earlier answer say nothing of it.
      const say = (change: (byConnection: Map<string, Feedback>) => void): void => {
        setSpoken((before) => {
          const byConnection = new Map(before.at === answered.current ? before.byConnection : []);
          change(byConnection);
          return { at: answered.current, byConnection };
        });
      };

      for (const one of due) {
        flying.current.add(JSON.stringify(one));
      }

      setFlyingNow(new Set(flying.current));
      say((byConnection) => {
        for (const one of due) {
          byConnection.delete(listedOf(one));
        }
      });
      const calls = due.map(async (one) => {
        const key = listedOf(one);
        const settle = (feedback: Feedback): void => {
          flying.current.delete(JSON.stringify(one));
          if (!drawn.current) {
            return;
          }

          setFlyingNow(new Set(flying.current));
          say((byConnection) => byConnection.set(key, feedback));
        };

        await Promise.resolve(port.refreshLinks(one.plugin, one.connection, one.types)).then(
          (result) => {
            if (result.outcome === 'scheduled') {
              const until = parseInstant(result.retryAt);
              settle({
                kind: 'scheduled',
                until:
                  until === undefined ? undefined : dateFromInstant(until.toString()).getTime(),
              });
            } else {
              settle({ kind: result.outcome === 'none' ? 'none' : 'listing' });
            }
          },
          () => {
            settle({ kind: 'failed' });
          },
        );
      });
      await Promise.all(calls);
    },
    [port],
  );
  const { plugin, connection: connectionID } = held;
  const { type } = held.reference.address;
  // The person's Refresh and Retry list again what nothing keeps current of what is drawn: the read that goes with it says what the last list held, and the host tells when the new one has landed. The ask is made once that read has answered, for what the host says of an
  // ask is said until the next answer. An object that no list has had yet has its own kind listed.
  const relist = useCallback(
    (isRetry: boolean) => {
      const kinds = polledTypesOf(data, { plugin, connection: connectionID, type });
      const types = kinds.length === 0 && isRetry ? [type] : kinds;
      if (types.length > 0) {
        void reading.current.then(async () => ask([{ plugin, connection: connectionID, types }]));
      }
    },
    [ask, data, plugin, connectionID, type],
  );
  useEffect(
    () =>
      refreshes.onPress(() => {
        relist(false);
      }),
    [refreshes, relist],
  );
  const relistAndRead = useCallback(() => {
    refresh();
    relist(true);
  }, [refresh, relist]);

  const states = useMemo<NeighbourhoodBinding | undefined>(
    () =>
      isRecorded && binding !== undefined && !withheld
        ? { ...binding, request: { ...binding.request, attributes: STATE_FACTS } }
        : undefined,
    [isRecorded, binding, withheld],
  );
  const counted = useMemo<NeighbourhoodBinding | undefined>(
    () =>
      binding !== undefined && !withheld
        ? { ...binding, request: { ...binding.request, counts: true, maxNodes: 1, links: 'off' } }
        : undefined,
    [binding, withheld],
  );
  const ready = useMemo(() => {
    if (data === undefined || names === undefined) {
      return undefined;
    }

    const relationships = relationshipsOf(data, names, others, called);
    const centre = data.nodes[0];
    const graph =
      centre === undefined ||
      centre.stub !== undefined ||
      (held.walk === undefined && relationships.groups.length === 0)
        ? undefined
        : {
            request: held,
            answer: { ...data, coverage: trustedOf(data.coverage).coverage },
            centre,
            groups: relationships.groups,
            names,
            others,
            called,
            recorded: facts,
            packs,
            states: relationships.live ? undefined : states,
          };
    const counting =
      relationships.cut.length === 0 || counted === undefined
        ? undefined
        : { binding: counted, names, walk: held.walk };
    return { relationships, graph, counting };
  }, [data, names, held, others, called, facts, packs, states, counted]);

  // A reset is asked again once until the next answer. A read under another authority is another view, which begins with nothing: what was drawn stands until it has said something.
  const isReset = state.phase === 'failed' && state.error?.class === 'retrying';
  const [reset, setReset] = useState<Reset>(NO_RESET);
  if (isReset && reset.ask === 'none') {
    setReset({ ask: 'asked', drawn: ready, weak });
    setRenewal((count) => count + 1);
  } else if (
    !isReset &&
    reset.ask !== 'none' &&
    state.phase !== 'loading' &&
    state.phase !== 'idle'
  ) {
    setReset(NO_RESET);
  }

  useEffect(() => {
    if (reset.ask !== 'asked') {
      return;
    }

    void refreshBinding().catch(() => undefined);
    const timer = setTimeout(() => {
      setReset((before) => (before.ask === 'asked' ? { ...before, ask: 'over' } : before));
    }, RESET_WAIT_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [reset.ask, refreshBinding]);
  const asking = isReset && reset.ask !== 'over';
  const drawnBefore =
    (state.phase === 'loading' || asking) && reset.weak === weak ? reset.drawn : undefined;
  const shown = ready ?? drawnBefore;

  // What the connections said of the asks, of the connections that this answer holds and of this answer only.
  const relistable = shown?.relationships.relistable;
  const relisting = useMemo<Relisting>(() => {
    const own = listedOf({ plugin, connection: connectionID });
    const here = new Set([own, ...(relistable ?? []).map(listedOf)]);
    const heard =
      spoken.at === generation
        ? [...spoken.byConnection].filter(([key]) => here.has(key)).map(([, feedback]) => feedback)
        : [];
    const kept = heard.filter((feedback) => feedback.kind === 'scheduled');
    const ends = kept.flatMap((feedback) => (feedback.until === undefined ? [] : [feedback.until]));
    return {
      busy: flyingNow.size > 0,
      own: spoken.at === generation ? spoken.byConnection.get(own)?.kind : undefined,
      scheduled:
        kept.length === 0
          ? undefined
          : { until: ends.length === 0 ? undefined : { kind: 'time', at: Math.max(...ends) } },
      failed: heard.some((feedback) => feedback.kind === 'failed'),
      ask,
    };
  }, [relistable, plugin, connectionID, spoken, generation, flyingNow, ask]);
  const incarnation = held.reference.incarnation;
  // A read that lost to a newer version of what it was reading is no failure: the host reads again for that version, and until it has, the answer there is stands. A read that stays behind is marked as not live.
  // Nor is a kind that the host has not listed, or is listing again: that is not a failure either. Until the hub has said what the connection records, it is not known to be one that will not be listed.
  const recording = connection?.recording?.types.find(
    ({ type }) => type === held.reference.address.type,
  )?.state;
  const unlisted =
    (state.phase === 'failed' || state.phase === 'unavailable') &&
    state.error?.reason === 'not_observed' &&
    (recording === undefined || LISTING_TO_COME[recording] === true);
  const superseded =
    shown !== undefined &&
    (asking ||
      drawnBefore !== undefined ||
      unlisted ||
      (state.error?.reason === 'population_changed' &&
        (state.phase === 'failed' || state.phase === 'unavailable')));
  let said: RelationshipsState = { kind: 'loading' };
  if (failure !== undefined) {
    said = { kind: 'failed', problem: failure, busy };
  } else if (present && (state.phase === 'replaced' || state.phase === 'not-found')) {
    // The page's own read is the newer word on its object.
    said = { kind: 'unlisted' };
  } else if (
    state.phase === 'replaced' ||
    (state.phase === 'not-found' && incarnation !== undefined && incarnation !== '')
  ) {
    said = { kind: 'missing' };
  } else if (state.phase === 'not-found') {
    said = {
      kind: 'failed',
      problem: { code: 'NOT_FOUND', detail: FAILED.notFound, retry: true },
      busy,
    };
  } else if (unlisted && shown === undefined) {
    said = { kind: 'waiting' };
  } else if (
    !superseded &&
    !asking &&
    (state.phase === 'failed' || state.phase === 'unavailable' || state.phase === 'denied')
  ) {
    const problem = problemOf(state);
    said =
      problem.reason === 'outside_graph' ? { kind: 'outside' } : { kind: 'failed', problem, busy };
  } else if (shown !== undefined) {
    said = {
      kind: 'ready',
      relationships: shown.relationships,
      counting: shown.counting,
      // The section's list stands in while its graph is withheld. A walk has nothing else to show: its graph stands, and is marked as not live.
      graph:
        held.walk !== undefined ||
        ((superseded || state.phase === 'ready') && state.freshness !== 'paused')
          ? shown.graph
          : undefined,
    };
  }

  // The ask takes the watch again where there is none, so a section that nothing would tell still gets its answer. None is made for a window that is hidden.
  const waiting = said.kind === 'waiting' && state.freshness !== 'paused';
  useEffect(() => {
    if (!waiting) {
      return;
    }

    const timer = setInterval(() => {
      void refreshBinding().catch(() => undefined);
    }, WAITING_ASK_MS);
    return () => {
      clearInterval(timer);
    };
  }, [waiting, refreshBinding]);

  const { address } = held.reference;
  useRelationshipActivity(
    JSON.stringify([
      held.plugin,
      held.connection,
      address.provider,
      address.authority,
      address.type,
      address.scope.map(({ dimension, value }) => [dimension, value]),
      address.id,
    ]),
    said,
    binding !== undefined && failure === undefined,
    state,
    data,
  );
  return {
    state: said,
    live: state.freshness === 'live' && state.phase === 'ready',
    refresh,
    relistAndRead,
    relisting,
  };
}
