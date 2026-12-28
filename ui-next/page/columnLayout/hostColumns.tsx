import {
  ColumnChooser,
  tip,
  type ColumnChooserColumn,
  type DataTableLayout,
} from '@omniviewdev/kit';
import { useContext, useMemo, type ReactNode } from 'react';
import { columnsReason } from '../ColumnsSeat';
import {
  ColumnLayoutsContext,
  useColumnLayout,
  useColumnLayoutUnreadable,
  useColumnLayoutWait,
  type ColumnLayoutBinding,
} from './useColumnLayout';

// The tables the host draws for itself, which no plugin owns (the panel's Problems and Operations, the Extensions page, the Credentials and Connections lists), keep the columns a person chose in the store of an owner of their own, under a scope
// of their own, as a plugin's lists do in the store of the plugin (`store.ts`). This is how such a table meets it: the binding for a list page (`useHostColumnLayout`), and, for a table the host lays out itself, what the table draws, what it
// tells, the Columns command in the form its seat takes, and whether it waits (`useHostColumns`). The store is the window's (`ColumnLayoutsContext`), the same one the plugins' lists read; where the window keeps none (a test, a standalone page)
// the table is drawn with the columns it declares and no way to change them, and the seat is not drawn.

/**
 * The owner of the host's own tables in the window's stores (`ColumnLayouts.of`). A plugin's id is made of letters, digits, dots, hyphens and underscores (the host refuses any other, `ValidateComponent`), so an owner with a colon is never a
 * plugin's: no plugin's list reads or writes the host's, whose choices are filed in the window's layout document like every other owner's (`plugins/host/layout/windowLayouts.ts`).
 */
export const HOST_OWNER = 'host:tables';

/**
 * The scopes the host's own tables are filed under: the names a document keeps their choices by, so a name is never reused for another table and never changed (a person's choices would be left under the old one). The same scope in every window
 * and every tab, as a list of a plugin has one for each type it lists.
 */
export const HOST_SCOPES = {
  operations: 'host:operations',
  problems: 'host:problems',
  extensions: 'host:extensions',
  credentials: 'host:credentials',
  connections: 'host:connections',
} as const;

/** What a list page is told of where the choices of one of the host's lists are kept: the host's store and the list's scope. `undefined` where the window keeps none. The same binding for as long as the window and the scope are. */
export function useHostColumnLayout(scope: string): ColumnLayoutBinding | undefined {
  const layouts = useContext(ColumnLayoutsContext);
  return useMemo(
    () => (layouts === undefined ? undefined : { store: layouts.of(HOST_OWNER), scope }),
    [layouts, scope],
  );
}

/** Where the Columns command stands: `lane`, the labelled button at the end of a toolbar lane; `tools`, the icon command of a column of tools. */
export type HostColumnsSeat = 'lane' | 'tools';

export type HostColumns = {
  /** What the person chose for the table, in the kit table's words; `undefined` for the columns the table declares. The same object until its content changes. */
  readonly layout: DataTableLayout | undefined;
  /** What the table tells when the person changes the layout; `undefined` while a choice cannot be kept (the host has not answered, or what it holds cannot be read). */
  readonly onLayoutChange: ((next: DataTableLayout) => void) | undefined;
  /** The Columns command for the seat, the same element for as long as nothing it draws has changed; `undefined` where the window keeps no choices. */
  readonly chooser: ReactNode;
  /** The host's first read is out and has not run out of time (`FIRST_READ_MS`): the table is not drawn yet, so that it is never drawn with the columns it declares and then moved (docs/ui-next/optimisations.md T-17, MNR-T18). */
  readonly waiting: boolean;
};

const NOTHING = (): void => undefined;

/**
 * What a table of the host's own needs of the person's choices of columns, from the store of the host's owner under `scope`: the layout and the way to change it, to hand to the kit's table; the Columns command (`seat`), made of the table's own
 * `columns`, which says why it cannot change anything while the host's answer is late or cannot be read; and the wait for the first read. A table re-rendering for another reason (a tick of its rows) is handed the same layout, the same function and
 * the same command: it is drawn again only when ITS scope's content changes (`useColumnLayout`).
 */
export function useHostColumns(
  scope: string,
  columns: readonly ColumnChooserColumn[],
  seat: HostColumnsSeat = 'lane',
): HostColumns {
  const binding = useHostColumnLayout(scope);
  const { layout, onLayoutChange } = useColumnLayout(binding);
  const unreadable = useColumnLayoutUnreadable(binding);
  const waiting = useColumnLayoutWait(binding);
  const chooser = useMemo<ReactNode>(
    () =>
      binding === undefined ? undefined : (
        <ColumnChooser
          label="Columns"
          iconOnly={seat === 'tools'}
          columns={columns}
          layout={layout}
          onLayoutChange={onLayoutChange ?? NOTHING}
          disabledReason={onLayoutChange === undefined ? columnsReason(unreadable) : undefined}
          {...(seat === 'tools' ? tip('Columns') : {})}
        />
      ),
    [binding, seat, columns, layout, onLayoutChange, unreadable],
  );
  return { layout, onLayoutChange, chooser, waiting };
}
