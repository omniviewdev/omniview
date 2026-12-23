import { useMenu, type MenuItem, type MenuSource } from '@omniviewdev/kit';
import { addressKey, parseAppError, useBinding, type ResourceAddress } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { useActionHost } from '../actions/context';
import type { ActionHost } from '../actions/host';
import { joinRowMenu, projectRowMenu } from '../actions/project/rowMenu';
import { triggerAction } from '../actions/run';
import type { Group, Row } from './model';
import type { RelationshipsPort } from './port';
import { ACTIONS } from './words';

// The actions of a resource the section names (`Row.acts`): the resource's own row menu, read only when the menu opens. Opening one reads the one record, on the row's plugin and connection (never the page's), checks that it is still the resource the row
// named, and lists what the plugin declares for it; nothing is read or discovered before, and nothing connects a connection. An action runs on the reference of the record that was read, and only while the row still stands in the section.

/** One opening of one row's menu. `chosen` says that an item was chosen, so that what was retained for it is the run's to release. */
type Opening = {
  readonly id: number;
  readonly row: Row;
  readonly update: (items: readonly MenuItem[] | null) => void;
  readonly hold: { chosen: boolean };
};

/** The rows as the section draws them now, and who is told when they change. */
type Standing = {
  readonly rows: Map<string, Row>;
  readonly listeners: Set<() => void>;
};

export type LinkedActions = {
  /** The id of the menu the rows' buttons open. Absent outside the plugin host, where nothing can run. */
  readonly menu: string | undefined;
  /** What reads for the menu that is open. */
  readonly reader: ReactNode;
};

const said = (label: string): readonly MenuItem[] => [{ kind: 'action', id: 'said', label, disabled: true, onSelect: () => undefined }];

export function useLinkedActions(port: RelationshipsPort, groups: readonly Group[]): LinkedActions {
  const host = useActionHost();
  const [standing] = useState<Standing>(() => ({ rows: new Map(), listeners: new Set() }));
  const [opening, setOpening] = useState<Opening>();
  const openings = useRef(0);
  useLayoutEffect(() => {
    standing.rows.clear();
    for (const group of groups) {
      for (const row of group.rows) {
        standing.rows.set(row.key, row);
      }
    }

    for (const listener of [...standing.listeners]) {
      listener();
    }
  }, [standing, groups]);
  // A confirmation may still be open when the section goes: it runs nothing then.
  useLayoutEffect(() => () => {
    standing.rows.clear();
    for (const listener of [...standing.listeners]) {
      listener();
    }
  }, [standing]);

  const menu = useMenu((key): MenuSource | undefined => {
    const row = key === undefined ? undefined : standing.rows.get(key);
    if (row?.acts !== true) {
      return undefined;
    }

    return {
      items: said(ACTIONS.reading),
      subscribe(update) {
        const hold = { chosen: false };
        openings.current += 1;
        setOpening({ id: openings.current, row, update, hold });
        return (selected) => {
          hold.chosen = selected !== undefined;
          setOpening(undefined);
        };
      },
    };
  });

  return {
    menu: host === undefined ? undefined : menu,
    reader: host === undefined || opening === undefined ? null : <Reader key={opening.id} port={port} host={host} standing={standing} opening={opening} />,
  };
}

type ReaderProps = { readonly port: RelationshipsPort; readonly host: ActionHost; readonly standing: Standing; readonly opening: Opening };

const refusalOf = (code: string | undefined): string => {
  if (code === 'CONNECTION_NOT_STARTED') {
    return ACTIONS.offline;
  }

  return code === 'NOT_FOUND' ? ACTIONS.changed : ACTIONS.unreadable;
};

function Reader({ port, host, standing, opening }: ReaderProps) {
  const { row, update, hold } = opening;
  const { plugin, connection, reference } = row.resource!;
  const [resolved, setResolved] = useState<{ readonly address: ResourceAddress } | { readonly refusal: string }>();
  useEffect(() => {
    let closed = false;
    const call = port.authority(plugin, connection, reference.address.type);
    call.then((authority) => {
      if (!closed) {
        setResolved({ address: { ...reference.address, authority } });
      }
    }, (error: unknown) => {
      if (!closed) {
        setResolved({ refusal: refusalOf(parseAppError(error).code) });
      }
    });
    return () => {
      closed = true;
      call.cancel();
    };
  }, [port, plugin, connection, reference]);

  const address = resolved !== undefined && 'address' in resolved ? resolved.address : undefined;
  const { data, state } = useBinding(address === undefined ? undefined : { source: 'object', plugin, subject: { route: { connection }, reference: { address } } });
  const record = data?.record;

  // Why there is nothing to run, once that is known: the read was refused, or what it read is not the resource the row named.
  let refusal: string | undefined;
  if (resolved !== undefined && 'refusal' in resolved) {
    refusal = resolved.refusal;
  } else if (record === undefined) {
    refusal = address === undefined || state.phase === 'idle' || state.phase === 'loading' ? undefined : state.phase === 'not-found' || state.phase === 'replaced' ? ACTIONS.changed : refusalOf(state.error?.code);
  } else if (addressKey(record.reference.address) !== addressKey(address!) || (reference.incarnation !== undefined && record.reference.incarnation !== reference.incarnation)) {
    refusal = ACTIONS.changed;
  }

  useEffect(() => {
    if (refusal !== undefined) {
      update(said(refusal));
    }
  }, [refusal, update]);

  const offered = refusal === undefined ? record : undefined;
  useEffect(() => {
    if (offered === undefined) {
      return;
    }

    const { store, runner } = host;
    const target = { pluginID: plugin, route: { connection }, reference: offered.reference, record: offered };
    const release = store.retain(target);
    let stopAccess: (() => void) | undefined;

    const current = () => {
      const now = standing.rows.get(row.key);
      return now?.acts === true && now.resource?.reference.incarnation === reference.incarnation;
    };

    const watch = (changed: () => void) => {
      standing.listeners.add(changed);
      return () => {
        standing.listeners.delete(changed);
      };
    };

    const run = (item: Parameters<typeof triggerAction>[1], preview: boolean) => {
      triggerAction(runner, item, { current, watch, release, ...(preview ? { preview } : {}) });
    };

    const show = () => {
      let items = store.items(target);
      if (items.length > 0 && stopAccess === undefined) {
        // Ask once for this opening; the ask itself tells the store's readers, this one among them.
        stopAccess = () => undefined;
        stopAccess = store.requestAccess(target);
        items = store.items(target);
      }

      const sections = projectRowMenu(items, (item) => {
        run(item, false);
      }, (item) => {
        run(item, true);
      });
      if (sections !== undefined) {
        update(joinRowMenu([], sections));
        return;
      }

      const catalog = store.typeCatalog(plugin, connection, offered.reference.address.type).state;
      update(said(catalog === 'unread' ? ACTIONS.reading : catalog === 'ready' ? ACTIONS.none : ACTIONS.unreadable));
    };

    const stopCatalog = store.subscribe(show);
    const stopRows = watch(() => {
      if (!current()) {
        update(null);
      }
    });
    show();
    return () => {
      stopCatalog();
      stopRows();
      stopAccess?.();
      // A chosen action holds what was retained until its run is over.
      if (!hold.chosen) {
        release();
      }
    };
  }, [host, standing, row, plugin, connection, reference, offered, update, hold]);

  return null;
}
