import { useMenu, type MenuItem, type MenuSource } from '@omniviewdev/kit';
import { addressKey, parseAppError, useBinding, useConnectionReadiness, type DataState, type ResourceAddress } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import { useActionHost } from '../actions/context';
import type { ActionHost } from '../actions/host';
import { joinRowMenu, projectRowMenu } from '../actions/project/rowMenu';
import { triggerAction } from '../actions/run';
import type { ActionItemV1 } from '../actions/types';
import type { Group, Row } from './model';
import type { LinkedKind, RelationshipsPort } from './port';
import { ACTIONS } from './words';

// The actions of a resource the section names (`Row.acts`): the resource's own row menu, made only when the menu opens, on the row's plugin and connection (never the page's). Opening one asks what the kind is, discovers the actions of the kind, and then
// reads the one record WITHOUT its body: only the fields the actions' conditions name, and none of a sensitive kind, whose conditions are not judged here. A kind that cannot be read by ID is not read at all, for that read would list its collection, and a
// connection that is not connected is said and not connected. The first incarnation that is read is the one the opening stands for: an action runs on it, and only while the row stands and the record read is still it.

/** What one opening retains, outside what is drawn: the menu's own callbacks reach it after the menu has closed. */
type Hold = ReturnType<typeof createHold>;

function createHold() {
  let chosen = false;
  let release: (() => void) | undefined;
  // Unasked, the ask to make; once made or once the menu has closed, what ends it.
  let stopAccess: (() => void) | undefined;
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
    /** Asks about access, once for the opening. */
    askOnce(ask: () => () => void): boolean {
      if (stopAccess !== undefined) {
        return false;
      }

      stopAccess = () => undefined;
      stopAccess = ask();
      return true;
    },
    /** The menu has closed: the ask about access was for the menu, and is not made again. */
    closed(selected: boolean) {
      chosen = selected;
      stopAccess?.();
      stopAccess = () => undefined;
    },
    /** The opening is gone, or is drawn again as a development build does. A chosen action holds what was retained until its run is over. */
    gone() {
      stopAccess?.();
      stopAccess = undefined;
      if (!chosen) {
        this.release();
      }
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
type Standing = {
  readonly rows: Map<string, Row>;
  readonly listeners: Set<() => void>;
};

export type LinkedActions = {
  /** The id of the menu the rows' buttons open. Absent outside the plugin host, where nothing can run. */
  readonly menu: string | undefined;
  /** What reads for the menus that are open, and for the runs they started. */
  readonly reader: ReactNode;
};

const said = (label: string): readonly MenuItem[] => [{ kind: 'action', id: 'said', label, disabled: true, onSelect: () => undefined }];
const subjectOf = (row: Row): string => `${row.kind} ${row.name}`;
const headed = (row: Row, items: readonly MenuItem[]): readonly MenuItem[] => [{ kind: 'group', id: 'subject', label: subjectOf(row), items }];

function tell(listeners: ReadonlySet<() => void>): void {
  for (const listener of [...listeners]) {
    listener();
  }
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
  useLayoutEffect(() => () => {
    standing.rows.clear();
    tell(standing.listeners);
  }, [standing]);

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
          hold.closed(selected !== undefined);
          if (selected === undefined) {
            drop(id);
          }
        };
      },
    };
  });

  return {
    menu: host === undefined ? undefined : menu,
    reader: host === undefined ? null : openings.map((opening) => <Reader key={opening.id} port={port} host={host} standing={standing} opening={opening} drop={drop} />),
  };
}

type ReaderProps = {
  readonly port: RelationshipsPort;
  readonly host: ActionHost;
  readonly standing: Standing;
  readonly opening: Opening;
  readonly drop: (id: number) => void;
};

type Found = { readonly address: ResourceAddress; readonly kind: LinkedKind; readonly retained: boolean } | { readonly refusal: string };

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

/** The fields the conditions of the actions name, as the pointers a projection takes. */
function conditionFields(items: readonly ActionItemV1[]): readonly string[] {
  const fields = new Set<string>();
  for (const { descriptor } of items) {
    for (const { field } of descriptor.availability?.when ?? []) {
      fields.add(field.map((name) => `/${name.replaceAll('~', '~0').replaceAll('/', '~1')}`).join(''));
    }
  }

  return [...fields].sort();
}

const NO_ITEMS: readonly ActionItemV1[] = [];

function Reader({ port, host, standing, opening, drop }: ReaderProps) {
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
    call.then((kind) => {
      if (closed) {
        return;
      }

      const address = { ...reference.address, authority: kind.authority };
      // The actions of the kind are retained before anything is read: they say what has to be read. A kind that is not read has none to offer here.
      if (kind.pointRead) {
        hold.retain(store.retain({ pluginID: plugin, route: { connection }, reference: { address } }));
      }

      setFound({ address, kind, retained: kind.pointRead });
    }, (error: unknown) => {
      if (!closed) {
        setFound({ refusal: parseAppError(error).code === 'CONNECTION_NOT_STARTED' ? ACTIONS.offline : ACTIONS.unreadable });
      }
    });
    return () => {
      closed = true;
      call.cancel();
    };
  }, [connected, port, plugin, connection, reference, store, hold]);
  useEffect(() => () => {
    hold.gone();
  }, [hold]);

  const address = found !== undefined && 'address' in found && found.retained ? found.address : undefined;
  const sensitive = found !== undefined && 'address' in found && found.kind.sensitive;

  const version = useSyncExternalStore(store.subscribe, store.snapshot);
  const declared = address === undefined ? NO_ITEMS : store.items({ pluginID: plugin, route: { connection }, reference: { address } });
  const fields = sensitive ? [] : conditionFields(declared);
  const { data, state } = useBinding(
    declared.length === 0 || address === undefined ? undefined : { source: 'object', plugin, subject: { route: { connection }, reference: { address } } },
    { noBody: true, ...(fields.length === 0 ? {} : { fields }) },
  );
  const record = data?.record;

  const lostByState = state.phase === 'not-found' || state.phase === 'replaced' || state.phase === 'denied';
  const sameAddress = record === undefined || address === undefined || addressKey(record.reference.address) === addressKey(address);
  // The first incarnation that is read stands for the opening, when the row named none.
  const [pin, setPin] = useState<{ readonly incarnation: string | undefined }>();
  if (pin === undefined && record !== undefined && sameAddress) {
    setPin({ incarnation: reference.incarnation ?? record.reference.incarnation });
  }

  const incarnation = pin === undefined ? reference.incarnation ?? record?.reference.incarnation : pin.incarnation;
  const replaced = record !== undefined && (!sameAddress || record.reference.incarnation !== incarnation);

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
    refusal = catalog === 'unread' ? undefined : catalog === 'ready' ? ACTIONS.none : ACTIONS.unreadable;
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

  const [current] = useState(() => () => !lost.current && standing.rows.get(row.key)?.acts === true);
  const [watch] = useState(() => (changed: () => void) => {
    standing.listeners.add(changed);
    watchers.add(changed);
    return () => {
      standing.listeners.delete(changed);
      watchers.delete(changed);
    };
  });

  // The menu goes with its row.
  useEffect(() => {
    const listener = () => {
      if (standing.rows.get(row.key)?.acts !== true) {
        update(null);
      }
    };

    standing.listeners.add(listener);
    return () => {
      standing.listeners.delete(listener);
    };
  }, [standing, row, update]);

  const answer = refusal === undefined ? data : undefined;
  useEffect(() => {
    if (refusal !== undefined) {
      update(headed(row, said(refusal)));
      return;
    }

    if (answer === undefined) {
      return;
    }

    const target = { pluginID: plugin, route: { connection }, reference: answer.record.reference, record: answer.record };
    let items = store.items(target);
    // The ask itself tells the store's readers, this one among them.
    if (hold.askOnce(() => store.requestAccess(target))) {
      items = store.items(target);
    }

    if (sensitive) {
      // Its values are not read, so a condition on them cannot be judged here. A disabled item runs nothing.
      items = items.map((item) => (item.descriptor.availability?.when?.length ? { ...item, disabledReason: ACTIONS.openAction } : item));
    }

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

    const sections = projectRowMenu(items, (item) => {
      run(item, false);
    }, (item) => {
      run(item, true);
    });
    update(headed(row, sections === undefined ? said(ACTIONS.none) : joinRowMenu([], sections)));
  }, [refusal, answer, version, store, runner, plugin, connection, sensitive, row, id, hold, update, drop, current, watch]);

  return null;
}
