import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  Avatar,
  BrandMark,
  Button,
  Chip,
  IconButton,
  IdentityCell,
  MissingValue,
  compactAge,
  tip,
  useAge,
  type DataTableColumn,
  type PageHeaderCommands,
} from '@omniviewdev/kit';
import { createContext, useContext, useMemo, type ReactNode } from 'react';
import type { ListFilterDefinition } from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage, type PageMemory } from '../../page';
import { ConnectionLabel } from '../ConnectionLabel';
import { HOST_SCOPES, useColumnLayoutWait, useHostColumnLayout } from '../../page/columnLayout';
import { filtersOf, pluginChoicesOf, searchTextOf } from './catalog';
import { stampOf } from './core/text';
import type { Row } from './core/types';
import { PAGE } from './core/words';
import { CredentialState } from './CredentialState';
import styles from './CredentialsPage.module.css';
import { tileOf } from './look';
import { PluginMarkIcon, useMark, useMarks } from './marks';
import { sourceOf } from './source';
import type { CredentialsSnapshot, CredentialsStore } from './store';

// The list of credentials: every credential of every credential-capable plugin, entered or issued, drawn by the host's list page (`ui-next/page`), the page the plugins' resource lists are drawn by: its header and Refresh, its search and filter bar, its
// sortable table, its footer count. This file gives it the table's columns and the filters (`catalog.ts`) and nothing else: which rows there are, and what each says of its state and of the connections that use it, are the model's (`core/model.ts`).

/** What the cells of the table need that is not their row: which row the detail shows, how to choose another, and how to read a plugin whose credentials could not be read. A cell is a function of its row alone, so this comes down by context. */
type Choice = {
  readonly selected: string | undefined;
  readonly select: (key: string) => void;
  readonly retry: (plugin: string) => void;
};

const ChoiceContext = createContext<Choice | null>(null);

function useChoice(): Choice {
  const choice = useContext(ChoiceContext);
  if (choice === null) {
    throw new Error('A cell of the Credentials table was rendered outside its page.');
  }

  return choice;
}

/** A text that may be cut: the cell cuts it with an ellipsis, and the window's one tooltip says it whole while it is cut. */
export function Clipped({ children }: { readonly children: ReactNode }) {
  return (
    <span className={styles.line} data-ov-clip="">
      {children}
    </span>
  );
}

/** What is said under the name: the type of a credential by its title, and the id of a record that has no name. */
const detailOf = (row: Row): string | undefined =>
  row.form === 'credential'
    ? row.typeWord !== ''
      ? row.typeWord
      : undefined
    : row.id === ''
      ? undefined
      : row.id;

function NameCell({ row }: { readonly row: Row }) {
  const tile = tileOf(row);
  return (
    <IdentityCell
      lead={<BrandMark brand={tile.brand} icon={tile.icon} tone={tile.tone} size={16} />}
      name={row.label}
      detail={detailOf(row)}
    />
  );
}

/** The plugin: the mark the rail draws for it (its own image, else its glyph in its hue) before its name, which is cut where it is long. */
function PluginCell({ row }: { readonly row: Row }) {
  const mark = useMark(row.plugin);
  return (
    <span className={styles.plugin}>
      <PluginMarkIcon mark={mark} size={20} data-cu-part="plugin-mark" />
      <Clipped>{row.pluginName}</Clipped>
    </span>
  );
}

function KindCell({ row }: { readonly row: Row }) {
  return row.form === 'credential' && row.kindWord !== '' ? (
    <Chip size="small">{row.kindWord}</Chip>
  ) : (
    <MissingValue name="No kind" />
  );
}

/** The time a lease ends, as the page's one age clock reads it: `in 42m`, or `3m ago` after it passed. The WORD of the state is the host's and is never changed by this: at zero the word stays until the host says another. */
function Countdown({ at }: { readonly at: number }) {
  const age = useAge(at, compactAge);
  return (
    <span className={styles.muted} data-cu-part="countdown" {...tip(stampOf(at))}>
      {age.startsWith('in ') ? age : `${age} ago`}
    </span>
  );
}

/** The state in the host's word and glyph, and, for a lease that is being served, when it ends. */
function StateCell({ row }: { readonly row: Row }) {
  const expires = row.form === 'credential' ? row.issued?.lease.expires : undefined;
  return (
    <span className={styles.state}>
      <CredentialState face={row.face} />
      {expires === undefined ? null : <Countdown at={expires} />}
    </span>
  );
}

function UsedByCell({ row }: { readonly row: Row }) {
  const { retry } = useChoice();
  if (row.form === 'problem') {
    return (
      <Button
        size="compact"
        variant="ghost"
        onClick={() => {
          retry(row.plugin);
        }}
      >
        {PAGE.retry}
      </Button>
    );
  }

  const connections = [...new Set(row.usedBy.map((use) => use.connection))].length;
  // A recipe that reads the credential through two inputs is one recipe, as the connection that uses it through two slots is one connection.
  const recipes = new Set(row.readBy.map((reader) => reader.key)).size;
  if (connections === 0 && recipes === 0) {
    return row.form === 'credential' ? (
      <span className={styles.muted}>Not used</span>
    ) : (
      <MissingValue name="No connection" />
    );
  }

  const first = row.usedBy[0];
  if (recipes === 0 && connections === 1 && first !== undefined) {
    return (
      <ConnectionLabel
        connection={{ plugin: row.plugin, key: first.connection, name: first.name }}
      />
    );
  }

  const said = [
    connections === 0
      ? ''
      : connections === 1 && first !== undefined
        ? first.name
        : `${String(connections)} connections`,
    recipes === 0 ? '' : `${String(recipes)} ${recipes === 1 ? 'recipe' : 'recipes'}`,
  ].filter((part) => part !== '');
  const words = (
    <span
      className={styles.line}
      data-ov-clip=""
      {...tip(
        [...row.usedBy.map((use) => use.name), ...row.readBy.map((reader) => reader.label)].join(
          ', ',
        ),
      )}
    >
      {said.join(', ')}
    </span>
  );
  return connections === 1 && first !== undefined ? (
    <span className={styles.facet}>
      <Avatar
        identity={connectionIdentity({
          plugin: row.plugin,
          key: first.connection,
          name: first.name,
        })}
        size={16}
      />
      {words}
    </span>
  ) : (
    words
  );
}

function UpdatedCell({ at }: { readonly at: number | undefined }) {
  const age = useAge(at, compactAge);
  return at === undefined ? (
    <MissingValue name="No time known" />
  ) : (
    <time dateTime={new Date(at).toISOString()} {...tip(stampOf(at))}>
      {age}
    </time>
  );
}

/** The row's one control: it shows the credential in the detail. The row is not a Tab stop, so the control is (a click on the row does the same). */
function DetailsCell({ row }: { readonly row: Row }) {
  const { selected, select } = useChoice();
  return (
    <IconButton
      icon="chevron-right"
      variant="ghost"
      size="row"
      label={`Show details of ${row.label}`}
      pressed={selected === row.key}
      data-cu-part="row-details"
      onClick={() => {
        select(row.key);
      }}
    />
  );
}

/** The columns, made once: the table renders a cell again only when its row changes. The name takes the room the others leave and is cut last. */
const COLUMNS: ReadonlyArray<DataTableColumn<Row>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    width: 220,
    lead: 24,
    text: (row) => row.label,
    sortKey: (row) => row.label.toLowerCase(),
    cell: (row) => <NameCell row={row} />,
  },
  {
    id: 'plugin',
    header: 'Plugin',
    fit: 'fixed',
    width: 152,
    text: (row) => row.pluginName,
    sortKey: (row) => row.pluginName.toLowerCase(),
    cell: (row) => <PluginCell row={row} />,
  },
  {
    id: 'kind',
    header: 'Kind',
    fit: 'fixed',
    width: 92,
    sortKey: (row) => row.kindWord,
    cell: (row) => <KindCell row={row} />,
  },
  {
    id: 'state',
    header: 'State',
    fit: 'fixed',
    width: 160,
    sortKey: (row) => row.face.word,
    cell: (row) => <StateCell row={row} />,
  },
  {
    id: 'used',
    header: 'Used by',
    fit: 'flex',
    width: 130,
    sortKey: (row) => row.usedBy.length + row.readBy.length,
    sortKind: 'number',
    cell: (row) => <UsedByCell row={row} />,
  },
  {
    id: 'updated',
    header: 'Updated',
    fit: 'fixed',
    width: 72,
    sortKey: (row) => row.updated,
    sortKind: 'number',
    cell: (row) => <UpdatedCell at={row.updated} />,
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

/** The page's definition but its filters, which are made of the plugins the rows are of (`filtersOf`). */
const DEFINITION: Omit<ListFilterDefinition<Row>, 'filters'> = {
  title: PAGE.title,
  nouns: { one: 'Credential', other: 'Credentials' },
  tile: { icon: 'key-round', tone: 'orange' },
  columns: COLUMNS,
  defaultSort: { column: 'name', direction: 'ascending' },
  lines: 2,
  getRowKey: (row) => row.key,
  searchText: searchTextOf,
  // The list says its own state (the countdowns, the times, the footer): a refresh that ended well is not acknowledged in the header.
  refreshNotice: 'none',
};

/** The page's own key for the list's saved filters: the host's page memory keeps them for the tab. */
const OWNER = JSON.stringify(['host', 'credentials']);

type ListProps = {
  readonly snapshot: CredentialsSnapshot;
  readonly store: CredentialsStore;
  readonly memory: PageMemory | undefined;
  /** The header's commands, which the page builds: a new credential (filled), a new issued one, and the connections' side. A panel that has no list keeps the same. */
  readonly commands: Pick<PageHeaderCommands, 'primary' | 'secondary'>;
};

export function CredentialsList({ snapshot, store, memory, commands }: ListProps) {
  const source = useMemo(() => sourceOf(snapshot, store), [snapshot, store]);
  const marks = useMarks();
  // The Plugin filter offers the plugins the rows are of, each with its mark: the catalog is made of them, and is the same one while they are the same.
  const filters = filtersOf(pluginChoicesOf(snapshot.rows, marks));
  const definition = useMemo<ListFilterDefinition<Row>>(
    () => ({ ...DEFINITION, filters, commands }),
    [filters, commands],
  );
  const choice = useMemo<Choice>(
    () => ({ selected: snapshot.selected?.key, select: store.select, retry: store.retry }),
    [snapshot.selected?.key, store],
  );
  // The columns the person chose are the host's own: its store, under this list's scope. The list is not drawn while the host's first read of them is out (at most `FIRST_READ_MS`), so that it is never drawn with the columns it declares and then moved.
  const columnLayout = useHostColumnLayout(HOST_SCOPES.credentials);
  const choosing = useColumnLayoutWait(columnLayout);
  if (choosing) {
    return null;
  }

  return (
    <ChoiceContext value={choice}>
      <ListPage<Row>
        kind="filter-list"
        definition={definition}
        source={source}
        memory={memory}
        ownerKey={OWNER}
        columnLayout={columnLayout}
        onRowActivate={(row) => {
          store.select(row.key);
        }}
        onRowFocus={(row) => {
          // What is shown beside the list follows the choice; a choice alone opens nothing.
          const shown = snapshot.selected?.key;
          if (row !== undefined && shown !== undefined && row.key !== shown) {
            store.select(row.key);
          }
        }}
      />
    </ChoiceContext>
  );
}
