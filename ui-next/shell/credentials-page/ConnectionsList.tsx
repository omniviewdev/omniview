import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  IconButton,
  IdentityCell,
  MissingValue,
  type DataTableColumn,
  Avatar,
} from '@omniviewdev/kit';
import { createContext, useContext, useMemo } from 'react';
import type { ListFilterDefinition } from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage, type PageMemory } from '../../page';
import { HOST_SCOPES, useColumnLayoutWait, useHostColumnLayout } from '../../page/columnLayout';
import { pluginChoicesOf, slotFiltersOf, slotSearchTextOf } from './catalog';
import type { SlotRow } from './core/slots';
import { SLOTS } from './core/words';
import { CredentialState } from './CredentialState';
import { Clipped } from './CredentialsList';
import { useMarks } from './marks';
import { slotSourceOf } from './source';
import type { CredentialsSnapshot, CredentialsStore } from './store';

// The list of slots: one row for each slot of each connection of a plugin that keeps credentials, and what is bound to it (`core/slots.ts`), drawn by the host's list page as the list of credentials is: its header and Refresh, its search and filter bar, its sortable
// table, its footer count. A connection is named by what the window calls it and never by its key, which is in no cell, no label and no attribute.

/** What the cells of the table need that is not their row: which row the detail shows and how to choose another. A cell is a function of its row alone, so this comes down by context. */
type Choice = { readonly selected: string | undefined; readonly select: (key: string) => void };

const ChoiceContext = createContext<Choice | null>(null);

function useChoice(): Choice {
  const choice = useContext(ChoiceContext);
  if (choice === null) {
    throw new Error("A cell of the connections' table was rendered outside its page.");
  }

  return choice;
}

function NameCell({ row }: { readonly row: SlotRow }) {
  return (
    <IdentityCell
      lead={
        <Avatar
          identity={connectionIdentity({ plugin: row.plugin, key: row.connection, name: row.name })}
          size={16}
        />
      }
      name={row.name}
      detail={row.pluginName}
    />
  );
}

/** The control that shows the slot in the detail: the row is not a Tab stop, so the control is (a click on the row does the same). */
function DetailsCell({ row }: { readonly row: SlotRow }) {
  const { selected, select } = useChoice();
  return (
    <IconButton
      icon="chevron-right"
      variant="ghost"
      size="row"
      label={
        row.slot === ''
          ? `Show details of ${row.name}`
          : `Show details of ${row.name}, slot ${row.slot}`
      }
      pressed={selected === row.key}
      data-cu-part="row-details"
      onClick={() => {
        select(row.key);
      }}
    />
  );
}

const COLUMNS: ReadonlyArray<DataTableColumn<SlotRow>> = [
  {
    id: 'name',
    header: 'Connection',
    fit: 'id',
    width: 220,
    lead: 24,
    text: (row) => row.name,
    sortKey: (row) => row.name.toLowerCase(),
    cell: (row) => <NameCell row={row} />,
  },
  {
    id: 'slot',
    header: 'Slot',
    fit: 'fixed',
    width: 150,
    sortKey: (row) => row.slotTitle.toLowerCase(),
    cell: (row) =>
      row.slot === '' ? <MissingValue name="No slot" /> : <Clipped>{row.slotTitle}</Clipped>,
  },
  {
    id: 'credential',
    header: 'Credential',
    fit: 'flex',
    width: 160,
    sortKey: (row) => row.label.toLowerCase(),
    cell: (row) =>
      row.bound === undefined ? (
        <MissingValue name="No credential" />
      ) : (
        <Clipped>{row.label}</Clipped>
      ),
  },
  {
    id: 'state',
    header: 'State',
    fit: 'fixed',
    width: 150,
    sortKey: (row) => row.face.word,
    cell: (row) => <CredentialState face={row.face} />,
  },
  {
    id: 'details',
    header: 'Details',
    hideHeader: true,
    fit: 'fixed',
    width: 36,
    cell: (row) => <DetailsCell row={row} />,
  },
];

/** The page's definition but its filters, which are made of the plugins the rows are of (`slotFiltersOf`). */
const DEFINITION: Omit<ListFilterDefinition<SlotRow>, 'filters'> = {
  title: SLOTS.title,
  nouns: SLOTS.nouns,
  tile: { icon: 'plug', tone: 'blue' },
  columns: COLUMNS,
  defaultSort: { column: 'name', direction: 'ascending' },
  lines: 2,
  getRowKey: (row) => row.key,
  searchText: slotSearchTextOf,
  refreshNotice: 'none',
};

/** The page's own key for the list's saved filters: the host's page memory keeps them for the tab. */
const OWNER = JSON.stringify(['host', 'credentials', 'connections']);

type ListProps = {
  readonly snapshot: CredentialsSnapshot;
  readonly store: Pick<CredentialsStore, 'refresh'>;
  readonly memory: PageMemory | undefined;
  readonly rows: readonly SlotRow[];
  /** What each plugin declares has been read: until it has, the slots that nothing is bound to are not known. */
  readonly declared: boolean;
  readonly selected: string | undefined;
  readonly onSelect: (key: string) => void;
  /** The header's command: back to the credentials. */
  readonly onCredentials: () => void;
};

export function ConnectionsList({
  snapshot,
  store,
  memory,
  rows,
  declared,
  selected,
  onSelect,
  onCredentials,
}: ListProps) {
  const source = useMemo(
    () => slotSourceOf(snapshot, rows, declared, store),
    [snapshot, rows, declared, store],
  );
  const marks = useMarks();
  // The Plugin filter offers the plugins the slots are of, each with its mark, as the credentials' does.
  const filters = slotFiltersOf(pluginChoicesOf(rows, marks));
  const definition = useMemo<ListFilterDefinition<SlotRow>>(
    () => ({
      ...DEFINITION,
      filters,
      commands: {
        secondary: [
          { id: 'credentials', label: SLOTS.leave, icon: 'key-round', onSelect: onCredentials },
        ],
      },
    }),
    [filters, onCredentials],
  );
  const choice = useMemo<Choice>(() => ({ selected, select: onSelect }), [selected, onSelect]);
  // The columns the person chose are the host's own: its store, under this list's scope. The list is not drawn while the host's first read of them is out (at most `FIRST_READ_MS`), so that it is never drawn with the columns it declares and then moved.
  const columnLayout = useHostColumnLayout(HOST_SCOPES.connections);
  const choosing = useColumnLayoutWait(columnLayout);
  if (choosing) {
    return null;
  }

  return (
    <ChoiceContext value={choice}>
      <ListPage<SlotRow>
        kind="filter-list"
        definition={definition}
        source={source}
        memory={memory}
        ownerKey={OWNER}
        columnLayout={columnLayout}
        onRowActivate={(row) => {
          onSelect(row.key);
        }}
        onRowFocus={(row) => {
          // What is shown beside the list follows the choice; a choice alone opens nothing.
          if (row !== undefined && selected !== undefined && row.key !== selected) {
            onSelect(row.key);
          }
        }}
      />
    </ChoiceContext>
  );
}
