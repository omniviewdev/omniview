import { useMenu, type MenuItem, type MenuSource } from '@omniviewdev/kit';
import {
  addressKey,
  parseAppError,
  useBinding,
  useConnectionReadiness,
  type DataState,
  type ResourceAddress,
} from '@omniviewdev/runtime/ui/v2';
import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import { preloadDialogPart } from '../actions/dialogPart';
import { useActionHost } from '../actions/context';
import type { ActionHost } from '../actions/host';
import { joinRowMenu, projectRowMenu } from '../actions/project/rowMenu';
import { triggerAction } from '../actions/run';
import type { ActionItemV1 } from '../actions/types';
import { pointerOf } from '../../../shell/core/actions/pointer';
import type { Group, Row } from './model';
import type { LinkedKind, RelationshipsPort } from './port';
import { ACTIONS } from './words';
import { tellAll } from '../../../listen';

// The actions of a resource the section names (`Row.acts`): the resource's own row menu, made only when the menu opens, on the row's plugin and connection (never the page's). Opening one asks what the kind is, discovers the actions of the kind, and then
// reads the one record WITHOUT its body: only the fields the actions' conditions name, and none of a sensitive kind, whose conditions are not judged here. A kind that cannot be read by ID is not read at all, for that read would list its collection, and a
// connection that is not connected is said and not connected. The first incarnation that is read is the one the opening stands for: an action runs on it, and only while the row stands and the record read is still it.

/** What one opening retains, outside what is drawn: the menu's own callbacks reach it after the menu has closed. */
type Hold = ReturnType<typeof createHold>;

function createHold() {
  let release: (() => void) | undefined;
  let stopAccess: (() => void) | undefined;
  let closed = false;
  return {
    /** Keeps the actions of the kind retained, in place of what was retained before. */
    retain(next: () => void) {
      release?.();
      release = next;
    },
    release() {
      release?.();
      release = undefined;
    },
    /** Asks about access for as long as the menu is open. The store asks the plugin once for one list and one version of the object: the new hold is taken before the old one goes, so that the same is not asked twice. */
    ask(request: () => () => void) {
      if (closed) {
        return;
      }

      const next = request();
      stopAccess?.();
      stopAccess = next;
    },
    /** The menu has closed: the ask about access was for the menu, and is not made again. */
    closed() {
      closed = true;
      stopAccess?.();
      stopAccess = undefined;
    },
    /** The opening is gone (its menu closed with nothing chosen, its run is over, or the section went, which leaves a waiting run nothing to run on), or is drawn again as a development build does. */
    gone() {
      stopAccess?.();
      stopAccess = undefined;
      this.release();
    },
  };
}

type Opening = {
  readonly id: number;
  readonly row: Row;
  readonly update: (items: readonly MenuItem[] | null) => void;
  readonly hold: Hold;
};

/** The rows as the section draws them now, and who is told when they change. */
type Standing = { readonly rows: Map<string, Row>; readonly listeners: Set<() => void> };

export type LinkedActions = {
  /** The id of the menu the rows' buttons open. Absent outside the plugin host, where nothing can run. */
  readonly menu: string | undefined;
  /** What reads for the menus that are open, and for the runs they started. */
  readonly reader: ReactNode;
};

const said = (label: string): readonly MenuItem[] => [
  { kind: 'action', id: 'said', label, disabled: true, onSelect: () => undefined },
];
const subjectOf = (row: Row): string => `${row.kind} ${row.name}`;
const headed = (row: Row, items: readonly MenuItem[]): readonly MenuItem[] => [
  { kind: 'group', id: 'subject', label: subjectOf(row), items },
];

function tell(listeners: ReadonlySet<() => void>): void {
  tellAll(listeners);
}

export function useLinkedActions(port: RelationshipsPort, groups: readonly Group[]): LinkedActions {
  const host = useActionHost();
  const [standing] = useState<Standing>(() => ({ rows: new Map(), listeners: new Set() }));
  const [openings, setOpenings] = useState<readonly Opening[]>([]);
  const opened = useRef(0);
  useLayoutEffect(() => {
    standing.rows.clear();
    for (const group of groups) {
      for (const row of group.rows) {
        standing.rows.set(row.key, row);
      }
    }

    tell(standing.listeners);
  }, [standing, groups]);
  // A confirmation may still be open when the section goes: it runs nothing then.
  useLayoutEffect(
    () => () => {
      standing.rows.clear();
      tell(standing.listeners);
    },
    [standing],
  );

  const [drop] = useState(() => (id: number) => {
    setOpenings((now) => now.filter((one) => one.id !== id));
  });

  const menu = useMenu((key): MenuSource | undefined => {
    const row = key === undefined ? undefined : standing.rows.get(key);
    if (row === undefined) {
      return undefined;
    }

    return {
      items: headed(row, said(ACTIONS.reading)),
      subscribe(update) {
        const hold = createHold();
        opened.current += 1;
        const id = opened.current;
        setOpenings((now) => [...now, { id, row, update, hold }]);
        return (selected) => {
          hold.closed();
          if (selected === undefined) {
            drop(id);
          }
        };
      },
    };
  });

  return {
    menu: host === undefined ? undefined : menu,
    reader:
      host === undefined
        ? null
        : openings.map((opening) => (
            <Reader
              key={opening.id}
              port={port}
              host={host}
              standing={standing}
              opening={opening}
              drop={drop}
            />
          )),
  };
}

type ReaderProps = {
  readonly port: RelationshipsPort;
  readonly host: ActionHost;
  readonly standing: Standing;
  readonly opening: Opening;
  readonly drop: (id: number) => void;
};

type Found =
  | { readonly address: ResourceAddress; readonly kind: LinkedKind; readonly retained: boolean }
  | { readonly refusal: string };

/** Why a read that has no answer has none, or nothing while it is still being read. */
function unread({ phase, error }: DataState): string | undefined {
  switch (phase) {
    case 'idle':
    case 'loading':
      return undefined;
    case 'not-found':
      return ACTIONS.gone;
    case 'replaced':
      return ACTIONS.changed;
    case 'denied':
      return ACTIONS.denied;
    case 'ready':
    case 'failed':
    case 'unavailable':
      return error?.code === 'CONNECTION_NOT_STARTED' ? ACTIONS.offline : ACTIONS.unreadable;
  }
}

/** The most fields a projection names (the host's `MaxProjectionFields`). */
const MOST_FIELDS = 64;

/** The fields the conditions of the actions name, as pointers, as many as one read takes. */
const conditionFields = (items: readonly ActionItemV1[]): ReadonlySet<string> =>
  new Set(
    [
      ...new Set(
        items.flatMap(({ descriptor }) =>
          (descriptor.availability?.when ?? []).map(({ field }) => pointerOf(field)),
        ),
      ),
    ].slice(0, MOST_FIELDS),
  );

const NO_ITEMS: readonly ActionItemV1[] = [];
const NO_FIELDS: ReadonlySet<string> = new Set();

function Reader({ port, host, standing, opening, drop }: ReaderProps) {
  // It asks the store for what it holds now at each draw. The compiler would keep the answer by what it was asked with, and the first one is empty: the list of actions comes later.
  'use no memo';
  const { id, row, update, hold } = opening;
  const { store, runner } = host;
  // The resource as the row named it when the menu opened: another answer of the section does not move what this opening is for.
  const [{ plugin, connection, reference }] = useState(() => row.resource!);
  const { phase } = useConnectionReadiness({ pluginID: plugin, connectionID: connection });
  const connected = phase === 'connected';
  const offline = !connected && phase !== 'checking' && phase !== 'connecting';

  const [found, setFound] = useState<Found>();
  useEffect(() => {
    if (!connected) {
      return;
    }

    let closed = false;
    const call = port.kindOf(plugin, connection, reference.address.type);
    call.then(
      (kind) => {
        if (closed) {
          return;
        }

        const address = { ...reference.address, authority: kind.authority };
        // The actions of the kind are retained before anything is read: they say what has to be read. A kind that is not read has none to offer here.
        if (kind.pointRead) {
          hold.retain(
            store.retain({ pluginID: plugin, route: { connection }, reference: { address } }),
          );
        }

        setFound({ address, kind, retained: kind.pointRead });
      },
      (error: unknown) => {
        if (!closed) {
          setFound({
            refusal:
              parseAppError(error).code === 'CONNECTION_NOT_STARTED'
                ? ACTIONS.offline
                : ACTIONS.unreadable,
          });
        }
      },
    );
    return () => {
      closed = true;
      call.cancel();
    };
  }, [connected, port, plugin, connection, reference, store, hold]);
  useEffect(
    () => () => {
      hold.gone();
    },
    [hold],
  );

  const address =
    found !== undefined && 'address' in found && found.retained ? found.address : undefined;
  const sensitive = found !== undefined && 'address' in found && found.kind.sensitive;

  const version = useSyncExternalStore(store.subscribe, store.snapshot);
  const declared =
    address === undefined
      ? NO_ITEMS
      : store.items({ pluginID: plugin, route: { connection }, reference: { address } });
  const fields = sensitive ? NO_FIELDS : conditionFields(declared);
  const { data, state } = useBinding(
    // A kind that is not sensitive is held to that by the host as well, which asks its own catalog at every open.
    declared.length === 0 || address === undefined
      ? undefined
      : {
          source: 'object',
          plugin,
          subject: { route: { connection }, reference: { address } },
          ...(sensitive ? {} : { require: 'pointNotSensitive' }),
        },
    { noBody: true, ...(fields.size === 0 ? {} : { fields: [...fields].sort() }) },
  );
  const record = data?.record;

  const lostByState =
    state.phase === 'not-found' || state.phase === 'replaced' || state.phase === 'denied';
  const sameAddress =
    record === undefined ||
    address === undefined ||
    addressKey(record.reference.address) === addressKey(address);
  // The first incarnation that is read stands for the opening, when the row named none.
  const [pin, setPin] = useState<{ readonly incarnation: string | undefined }>();
  if (pin === undefined && record !== undefined && sameAddress) {
    setPin({ incarnation: reference.incarnation ?? record.reference.incarnation });
  }

  const incarnation =
    pin === undefined ? (reference.incarnation ?? record?.reference.incarnation) : pin.incarnation;
  const replaced =
    record !== undefined && (!sameAddress || record.reference.incarnation !== incarnation);

  // Why there is nothing to run, once that is known.
  let refusal: string | undefined;
  if (offline) {
    refusal = ACTIONS.offline;
  } else if (found !== undefined && 'refusal' in found) {
    refusal = found.refusal;
  } else if (found !== undefined && !found.kind.pointRead) {
    refusal = ACTIONS.open;
  } else if (address !== undefined && declared.length === 0) {
    const catalog = store.typeCatalog(plugin, connection, address.type).state;
    refusal =
      catalog === 'unread' ? undefined : catalog === 'ready' ? ACTIONS.none : ACTIONS.unreadable;
  } else if (replaced) {
    refusal = ACTIONS.changed;
  } else if (declared.length > 0 && (record === undefined || lostByState)) {
    refusal = unread(state);
  }

  // A run that waits on a form or a question asks again whether what it was chosen on still stands.
  const lost = useRef(false);
  const [watchers] = useState(() => new Set<() => void>());
  useLayoutEffect(() => {
    lost.current = replaced || lostByState;
    if (lost.current) {
      tell(watchers);
    }
  }, [replaced, lostByState, watchers]);

  const [current] = useState(
    () => () => !lost.current && standing.rows.get(row.key)?.acts === true,
  );
  const [watch] = useState(() => (changed: () => void) => {
    standing.listeners.add(changed);
    watchers.add(changed);
    return () => {
      standing.listeners.delete(changed);
      watchers.delete(changed);
    };
  });

  const answer = refusal === undefined ? data : undefined;
  useEffect(() => {
    if (refusal !== undefined || answer === undefined) {
      // Also when a list that was offered no longer holds: nothing of it can be chosen while the new one is read.
      update(headed(row, said(refusal ?? ACTIONS.reading)));
      return;
    }

    const target = {
      pluginID: plugin,
      route: { connection },
      reference: answer.record.reference,
      record: answer.record,
    };
    // Before the items are read, so that they say that they wait for the answer.
    hold.ask(() => store.requestAccess(target));
    let items = store.items(target);

    preloadDialogPart();

    // A condition on a field that was not read (a sensitive kind's, or one past what a read takes) cannot be judged here. A disabled item runs nothing.
    items = items.map((item) =>
      item.descriptor.availability?.when?.some(({ field }) => !fields.has(pointerOf(field)))
        ? { ...item, disabledReason: ACTIONS.openAction }
        : item,
    );

    const run = (item: ActionItemV1, preview: boolean) => {
      triggerAction(runner, item, {
        current,
        watch,
        subject: subjectOf(row),
        release: () => {
          hold.release();
          drop(id);
        },
        ...(preview ? { preview } : {}),
      });
    };

    const sections = projectRowMenu(
      items,
      (item) => {
        run(item, false);
      },
      (item) => {
        run(item, true);
      },
    );
    update(headed(row, sections === undefined ? said(ACTIONS.none) : joinRowMenu([], sections)));
  }, [
    refusal,
    answer,
    version,
    fields,
    store,
    runner,
    plugin,
    connection,
    row,
    id,
    hold,
    update,
    drop,
    current,
    watch,
  ]);

  return null;
}
