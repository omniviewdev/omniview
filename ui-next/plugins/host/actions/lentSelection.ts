import {
  addressKey,
  typeVisualKey,
  type HostRecord,
  type ResourceReference,
  type TypeActionTarget,
} from '@omniviewdev/runtime/ui/v2';
import { HOST_OWNER } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ListPageDefinition } from '@omniviewdev/runtime/ui/pages/v1';
import {
  useCallback,
  useContext,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import { identityName, rowName } from '../../../page/rowName';
import type { ListSelectionAction, ListSelectionBatch } from '../../../page/selection';
import type { ActivityFeed } from '../../../shell/panel/activity';
import type { PluginSource } from '../../loader/pluginSource';
import { namedBy, placeNow, type PlaceHost } from '../detail/detailScope';
import { bindingLabel } from '../detail/detailPlacements';
import type { ExtensionAuthority, ExtensionBinding } from '../extensions/extensionAuthority';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import { asksUpdate, chosenReference } from '../extensions/extensionMenu';
import { contributorName } from '../notices/notices';
import { needOf, resourceFacts } from '../detail/resourceFacts';
import { rowOutletOf, useRowOffers } from '../detail/rowOffers';
import { awayOf } from '../detail/serverAway';
import { clearOnSuccess } from './bulk';
import { useActionHost } from './context';
import { projectExtensionAction } from './project/extension';
import { actionFace } from './project/face';
import { actionPendingKey, triggerAction } from './run';
import type { ActionStore } from './store';
import type { ActionItemV1 } from './types';

// The actions other plugins offer to a list's rows that accept several of them (`accepts.selection: 'many'`), beside the page's own in the selection bar. Each stands for as long as it is offered to the list, and
// is dimmed with a reason where the chosen rows cannot all take it. Where one is offered at the host's point of a resource, the chosen rows are read, also those the table never drew. On a press the host checks each
// object itself and asks.

/** The most objects a run on chosen objects takes (the host's bound). */
export const MAX_LENT_TARGETS = 64;
const LIMIT = {
  max: MAX_LENT_TARGETS,
  reason: `Select at most ${String(MAX_LENT_TARGETS)} resources for this action.`,
};
/** As many as a row's menu takes of one contributor and in all. */
const CONTRIBUTOR_CAP = 3;
const SURFACE_CAP = 12;

type Candidate = {
  readonly binding: ExtensionBinding;
  readonly item: ActionItemV1;
  readonly types: readonly string[];
  readonly requires: Parameters<typeof asksUpdate>[0];
};

const NONE: readonly Candidate[] = Object.freeze([]);
const NO_NEEDS: ReadonlySet<string> = new Set();
const idle = () => () => undefined;
const noPending = () => undefined;
const sameCandidates = (a: readonly Candidate[], b: readonly Candidate[]) =>
  a.length === b.length &&
  a.every(
    (one, at) =>
      one.binding === b[at].binding &&
      one.item.descriptor === b[at].item.descriptor &&
      one.item.disabledReason === b[at].item.disabledReason,
  );

/** A store's snapshot of `read`: the same list for as long as it says the same. */
function steady(read: () => readonly Candidate[]): () => readonly Candidate[] {
  let held = NONE;
  return () => {
    const next = read();
    return sameCandidates(held, next) ? held : (held = next);
  };
}

/**
 * Has the chosen rows read for as long as they are chosen, also those the table does not draw. A row already read is not asked about again, and what one turn wants is asked in one call (`askShown`).
 */
function createKeeper(authority: ExtensionAuthority) {
  const held = new Map<string, () => void>();
  return (needs: ReadonlySet<string>) => {
    for (const [need, release] of held) {
      if (!needs.has(need)) {
        held.delete(need);
        release();
      }
    }

    for (const need of needs) {
      if (!held.has(need)) {
        held.set(need, authority.want(need));
      }
    }
  };
}

/** The row's object as the list's record names it in this connection; nothing where the record says none. */
function objectOf<TRow>(
  row: TRow,
  recordOf: (row: TRow) => HostRecord | undefined,
  connection: string,
) {
  try {
    const record = recordOf(row);
    const named = namedBy(() => record);
    return record !== undefined && named?.connection === connection
      ? { named, reference: record.record.reference }
      : undefined;
  } catch {
    return undefined;
  }
}

type Options<TRow> = {
  readonly host: PlaceHost;
  readonly plugins: PluginSource;
  readonly definition: Pick<
    ListPageDefinition<TRow>,
    'columns' | 'nouns' | 'rowLabel' | 'rowOutlet'
  >;
  readonly readIn: string | undefined;
  readonly typeTarget: TypeActionTarget | undefined;
  readonly recordOf: ((row: TRow) => HostRecord | undefined) | undefined;
  readonly rows: readonly TRow[] | undefined;
  /** The labels of the list's own selection actions: one of the same name is told apart. */
  readonly reserved: ReadonlySet<string>;
  readonly activity: ActivityFeed;
};

export type LentSelection<TRow> = {
  readonly actions: ReadonlyArray<ListSelectionAction<TRow>> | undefined;
  /** Says when a `refuses` of an action may answer otherwise. */
  readonly subscribe: (changed: () => void) => () => void;
  /** Told the chosen rows, none where they are more than any action takes. */
  readonly chosen: (rows: readonly TRow[]) => void;
};

export function useLentSelectionActions<TRow>({
  host,
  plugins,
  definition,
  readIn,
  typeTarget,
  recordOf,
  rows,
  reserved,
  activity,
}: Options<TRow>): LentSelection<TRow> {
  const { entry, route, tabs, tabId, connections } = host;
  const authority = useContext(ExtensionAuthorityContext);
  const actions = useActionHost();
  const store: ActionStore | undefined = actions?.store;
  const runner = actions?.runner;
  const listed = readIn !== undefined && typeTarget !== undefined && recordOf !== undefined;
  const offers = useRowOffers(entry, listed);
  // A page may make its target anew at each draw: what is offered holds to what it says.
  const provider = listed ? typeTarget.provider : undefined;
  const type = listed ? typeTarget.type : undefined;
  // Which of the owner's points the list's rows have, only a row says: the first one is asked, and only where an
  // action is offered at one of them. The owner's facts of a row are otherwise asked when its menu opens.
  const point = offers.own.some((one) => authority?.backendActionOf(one) !== undefined)
    ? rowOutletOf(entry.id, definition, rows?.[0])?.point
    : undefined;

  const read = useCallback((): readonly Candidate[] => {
    if (
      !authority ||
      !store ||
      readIn === undefined ||
      provider === undefined ||
      type === undefined
    ) {
      return NONE;
    }

    const lent = { owner: entry.id, connection: readIn };
    const page = {
      owner: HOST_OWNER,
      connection: readIn,
      context: {
        plugin: entry.id,
        connection: readIn,
        resourceType: typeVisualKey(provider, type),
      },
    };
    const found: Candidate[] = [];
    const taken = new Map<string, number>();
    for (const binding of [...offers.own.filter((one) => one.point === point), ...offers.host]) {
      const action = authority.backendActionOf(binding);
      if (action === undefined) {
        continue;
      }

      const item = projectExtensionAction(
        store.items({ pluginID: action.pluginID, route: { connection: readIn }, owner: entry.id }),
        action.pluginID,
        action.id,
        lent,
      );
      const accepts = item?.descriptor.accepts;
      const count = taken.get(action.pluginID) ?? 0;
      // What no row of this list can take is not offered to it at all: its type is not accepted or not lent for the change, or the offer is of another type.
      if (
        item === undefined ||
        accepts?.selection !== 'many' ||
        !accepts.types.includes(type) ||
        !asksUpdate(action.requires, entry.id, type) ||
        (binding.placement === 'resource-item' && authority.neverHolds(binding, page)) ||
        count === CONTRIBUTOR_CAP ||
        found.length === SURFACE_CAP
      ) {
        continue;
      }

      taken.set(action.pluginID, count + 1);
      found.push({ binding, item, types: accepts.types, requires: action.requires });
    }

    return found;
  }, [authority, store, readIn, provider, type, entry.id, offers, point]);
  const snapshot = useMemo(() => steady(read), [read]);
  const candidates = useSyncExternalStore(store?.subscribe ?? idle, snapshot);
  const waiting = useSyncExternalStore(runner?.subscribe ?? idle, runner?.getPending ?? noPending);
  const away = useMemo(() => awayOf(entry.id, readIn ?? ''), [entry.id, readIn]);
  const silent = useSyncExternalStore(candidates.length === 0 ? idle : away.subscribe, () =>
    candidates.length === 0 ? undefined : away.now(),
  );

  const [keep] = useState(() => (authority ? createKeeper(authority) : undefined));
  const hosted = candidates.some(({ binding }) => binding.placement === 'resource-item');
  const held = useRef<readonly TRow[]>([]);
  const needs = useCallback(
    (chosen: readonly TRow[]): ReadonlySet<string> => {
      if (
        !hosted ||
        readIn === undefined ||
        recordOf === undefined ||
        chosen.length === 0 ||
        chosen.length > MAX_LENT_TARGETS
      ) {
        return NO_NEEDS;
      }

      return new Set(
        chosen.flatMap((row) => {
          const object = objectOf(row, recordOf, readIn);
          return object ? [needOf(entry.id, readIn, object.named.key)] : [];
        }),
      );
    },
    [hosted, readIn, recordOf, entry.id],
  );
  // What is kept follows what is offered and where the list reads, and is let go with the list.
  const latest = useRef(needs);
  useLayoutEffect(() => {
    latest.current = needs;
    keep?.(needs(held.current));
  }, [keep, needs]);
  useLayoutEffect(
    () => () => {
      keep?.(NO_NEEDS);
    },
    [keep],
  );
  const chosen = useCallback(
    (some: readonly TRow[]) => {
      held.current = some;
      keep?.(latest.current(some));
    },
    [keep],
  );

  /** Why these rows cannot all take the action: a row that cannot is said first, and one still being read last. */
  const refusal = useCallback(
    ({ binding, types, requires }: Candidate, some: Iterable<TRow>): string | undefined => {
      if (!authority || readIn === undefined || recordOf === undefined) {
        return undefined;
      }

      const { one, other } = definition.nouns;
      const failed = `Not every selected ${one} could be read.`;
      let replaced = false;
      let unread = false;
      let unchecked = false;
      let reading = false;
      for (const row of some) {
        const object = objectOf(row, recordOf, readIn);
        if (object === undefined) {
          unread = true;
          continue;
        }

        const { named, reference } = object;
        if (
          !types.includes(reference.address.type) ||
          !asksUpdate(requires, entry.id, reference.address.type)
        ) {
          return `Not every selected ${one} is of a type it takes.`;
        }

        let holds: boolean | undefined;
        if (binding.placement === 'resource-item') {
          // The host's reading of the object, as the row's menu tells it: nothing yet, none, or one of another object at the row's key.
          const held = authority.heldReading(needOf(entry.id, readIn, named.key));
          if (held === undefined) {
            reading = true;
            continue;
          }

          if (held === null) {
            unread = true;
            continue;
          }

          if (held.reference.incarnation !== named.incarnation) {
            replaced = true;
            continue;
          }

          holds = authority.answers(binding, {
            owner: HOST_OWNER,
            connection: readIn,
            context: resourceFacts(entry.id, readIn, named.key, held),
          });
          // What the host could not say of a resource it read: a label it was not told.
          unread ||= holds === undefined;
        } else {
          const outlet = rowOutletOf(entry.id, definition, row);
          holds =
            outlet?.point === binding.point &&
            authority.answers(binding, {
              owner: entry.id,
              connection: readIn,
              context: outlet.context,
            });
          // At the owner's own point only an open menu asks what a row's facts do not say.
          unchecked ||= holds === undefined;
        }

        if (holds === false) {
          return `It does not apply to every selected ${one}.`;
        }
      }

      if (replaced) {
        return `A selected ${one} was replaced since it was listed.`;
      }

      if (unread) {
        return failed;
      }

      if (unchecked) {
        return `It cannot be checked for a selection. Use the menu of each ${one}.`;
      }

      return reading ? `Reading the selected ${other}…` : undefined;
    },
    [authority, readIn, recordOf, definition, entry.id],
  );

  const press = useCallback(
    (candidate: Candidate, batch: ListSelectionBatch<TRow>) => {
      const some = batch.current();
      const { binding } = candidate;
      const place = placeNow({ entry, route, tabs, tabId, connections }, false);
      const item = read().find((one) => one.binding === binding)?.item;
      if (
        !authority ||
        !runner ||
        !recordOf ||
        readIn === undefined ||
        some === undefined ||
        some.length === 0 ||
        some.length > MAX_LENT_TARGETS ||
        item === undefined ||
        item.disabledReason !== undefined ||
        away.now() !== undefined ||
        place?.connection !== readIn ||
        !plugins.getSnapshot().includes(entry) ||
        refusal(candidate, some) !== undefined
      ) {
        return;
      }

      const objects = new Map<string | undefined, ResourceReference>();
      for (const row of some) {
        const reference = chosenReference(objectOf(row, recordOf, readIn)!.reference)!;
        // Two rows of one object are one object.
        objects.set(addressKey(reference.address), reference);
      }

      // The run holds to the place and to the offer, not to the rows: its own writes change them, and the host holds each object to what it is.
      const stands = () =>
        place.current() &&
        plugins.getSnapshot().includes(entry) &&
        authority.point(binding.point).includes(binding);
      const watch = (notify: () => void) => {
        const stops = [
          place.watch(notify),
          plugins.subscribe(notify),
          authority.subscribePoint(binding.point, notify),
        ];
        return () => {
          for (const stop of stops) {
            stop();
          }
        };
      };

      const { rowKeys, clear } = batch;
      // One object is named in the question, as from its row's menu.
      const subject =
        objects.size === 1
          ? (rowName(definition.rowLabel, some[0]) ??
            identityName(definition.columns.find((column) => column.fit === 'id')?.text, some[0]))
          : undefined;
      triggerAction(runner, item, {
        current: stands,
        watch,
        signal: authority.contributorOf(binding)?.signal,
        planned: [...objects.values()],
        subject,
        recorded: (record) => {
          clearOnSuccess(
            activity,
            record.id,
            stands,
            (notify) => {
              const stopRows = batch.watch(notify);
              const stopPlace = watch(notify);
              return () => {
                stopRows();
                stopPlace();
              };
            },
            () => {
              clear(new Set(rowKeys), undefined, { sameIntent: true });
            },
          );
        },
      });
    },
    [
      authority,
      runner,
      recordOf,
      readIn,
      entry,
      route,
      tabs,
      tabId,
      connections,
      plugins,
      read,
      away,
      refusal,
      activity,
      definition,
    ],
  );

  const lent = useMemo(() => {
    if (!authority || candidates.length === 0) {
      return undefined;
    }

    const installed = plugins.getSnapshot();
    const offered = candidates.map(({ binding }) => binding);
    return candidates.map((candidate): ListSelectionAction<TRow> => {
      const { binding, item } = candidate;
      const whose = contributorName(installed, authority, item.ref.target.pluginID);
      return {
        id: `omniview.lent:${binding.point}:${binding.offer}`,
        label: `${bindingLabel(
          binding,
          offered.filter((other) => other.point === binding.point),
          reserved,
        )} · ${whose}`,
        icon: 'puzzle',
        tone: actionFace(item.descriptor).destructive ? 'danger' : undefined,
        busy: waiting?.has(actionPendingKey(item)) === true,
        disabledReason: item.disabledReason ?? silent,
        limit: LIMIT,
        refuses: (some) => refusal(candidate, some),
        onSelect: (batch) => {
          press(candidate, batch);
        },
      };
    });
  }, [authority, candidates, plugins, reserved, waiting, silent, refusal, press]);

  const subscribe = useCallback(
    (changed: () => void) => authority?.subscribeSlots(changed) ?? idle(),
    [authority],
  );
  return useMemo(() => ({ actions: lent, subscribe, chosen }), [lent, subscribe, chosen]);
}
