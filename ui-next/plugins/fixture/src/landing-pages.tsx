import {
  Avatar,
  Button,
  CardGrid,
  DataView,
  Line,
  Link,
  Notice,
  PageHeader,
  ResourceCard,
  SearchField,
  SegmentedControl,
  Select,
  Stack,
  Status,
  Text,
  TextInput,
  WorkspaceToolbar,
  useMenu,
  type DataTableColumn,
  type MenuItem,
  type SegmentedOption,
  type StatusRole,
} from '@omniviewdev/kit';
import { useState, useSyncExternalStore } from 'react';
import type {
  ConnectionBusyV1,
  ConnectionV1,
  ConnectionVerbResultV1,
  ConnectionsHostV1,
  CustomPageContextV1,
  CustomPageV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import {
  FILTERS,
  inFilter,
  isFilter,
  isSort,
  paramsOf,
  SORTS,
  type Filter,
  type Sort,
} from './landing-navigator';

// The pages of the connections fixture's landing variant (KL2; `entry-landing.tsx`): two custom pages that are read in no connection, drawn whole from the kit. The landing is the page the host opens when the plugin is opened and no connection is named; it lists the plugin's
// connections as cards in the host's own words and opens one (`context.connections`, which is the window's store: nothing here reads the host or holds a list of its own). The second page, `all`, is the same connections as a table in a page that owns its scrolling
// (`layout: 'pane'`: a kit data view takes the height it is given), and the two link to each other with the kit's `Link`, which is how a page of a plugin goes to another of its own. The landing reads the two parameters of its route (KL5, `context.route.params`,
// `landing-navigator.ts`): the filter the navigator's entries open it with, and the order its cards are listed in. It changes them itself with `context.setParams` (KL7: the strip of filters pushes an entry in the tab's history, so Back returns to the filter it left; the order
// takes the tab's entry), and the host keeps the page where it is: what is typed into its search is the page's own state, and it stays through every one of those changes, by a press on the page, an entry of the sidebar, a link and Back and Forward. The menu of a card offers the host's
// verbs on the connection (KL4: connect, check, disconnect and remove, which the host confirms itself), and the page says what each answered, in a notice: it holds no state of the connection of its own, and it leaves the choice of what is refused to the host.
// A card's `Rename…` (LH3b) opens a plain text field, which the page draws itself (the host has no rename dialog): `Rename` sends what was typed to `context.connections.rename` and the page says the host's answer in the same notice, its sentence when it refuses; an empty text
// is the host's way to give the source's own name back. A host that has no `rename` shows no control. Where the connection has a source name of its own (LH8) the field shows it as its placeholder and offers `Reset to original name`. A card's `Settings` opens a third page, `settings`, in a new tab of its own
// with `context.openPage`: it is read in no connection and is ABOUT one, which it declares (`subject: 'id'`), so two of its tabs are told apart by the connection's name.

export const PLUGIN_NAME = 'Seam Connections';

/** The tab of the landing, and the title of the page the link to it says. */
export const LANDING_TITLE = 'Landing';
export const ALL_TITLE = 'Connections';

/** What the page says while the window has not read the connections, when it could not, and when the plugin has none. */
export const READING_WORDS = 'Reading connections…';
export const FAILED_WORDS = 'The connections could not be read.';
export const NONE_WORDS = 'This plugin has no connections.';
export const NO_CONNECTION_WORDS = 'This page is about a connection the plugin does not list.';

/** The border of a card tells a connection in trouble from one that is not, and the word beside it says the same: a tone is never the only cue. */
const toneOf = (role: StatusRole): 'warning' | 'error' | undefined =>
  role === 'error' ? 'error' : role === 'attention' ? 'warning' : undefined;

/** What the card says while the host is doing something to the connection: the verb that holds it, over the state's word. */
const BUSY_WORDS: Readonly<Record<ConnectionBusyV1, string>> = {
  connecting: 'Connecting…',
  checking: 'Checking…',
  disconnecting: 'Disconnecting…',
  removing: 'Removing…',
};

/** The verbs of `context.connections` that a card's menu offers, with the words of the item. */
const VERBS = [
  { verb: 'connect', label: 'Connect' },
  { verb: 'check', label: 'Check' },
  { verb: 'disconnect', label: 'Disconnect…' },
  { verb: 'remove', label: 'Remove…', destructive: true },
] as const;

/** What the page says of the answer a verb got: done, the person said no (nothing to report), or the host's sentence. */
type Answer = { readonly tone: 'success' | 'info' | 'warning'; readonly text: string };

function answerOf(verb: string, result: ConnectionVerbResultV1): Answer {
  if (result.ok) {
    return { tone: 'success', text: `${verb}: done.` };
  }

  return result.cancelled === true
    ? { tone: 'info', text: `${verb}: cancelled.` }
    : { tone: 'warning', text: `${verb}: ${result.reason}` };
}

/** The items of the menu a connection opens (right click, the Menu key, Shift+F10), for the connection whose key the host resolves. */
const itemsOf =
  (connections: ConnectionsHostV1, say: (answer: Answer) => void) =>
  (key: string | undefined): readonly MenuItem[] | undefined =>
    key === undefined
      ? undefined
      : [
          {
            kind: 'action',
            id: 'open',
            label: 'Open',
            onSelect: () => {
              void connections.open(key);
            },
          },
          {
            kind: 'action',
            id: 'open-new',
            label: 'Open in new tab',
            onSelect: () => {
              void connections.open(key, { newTab: true });
            },
          },
          { kind: 'separator', id: 'verbs' },
          ...VERBS.map((entry): MenuItem => ({
            kind: 'action',
            id: entry.verb,
            label: entry.label,
            destructive: 'destructive' in entry,
            onSelect: () => {
              void connections[entry.verb](key).then((result) => {
                say(answerOf(entry.verb, result));
              });
            },
          })),
        ];

/** The value of the choice that filters nothing: no filter has an empty id. */
const ALL = '';

/** A choice with its count, once the host has read the connections. */
const labelled = (label: string, count: number | undefined): string =>
  count === undefined ? label : `${label} (${String(count)})`;

function Landing({ context }: { readonly context: CustomPageContextV1 }) {
  const { connections } = context;
  const view = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  const [answer, setAnswer] = useState<Answer | undefined>(undefined);
  const filter = isFilter(context.route.params.filter) ? context.route.params.filter : undefined;
  const sort: Sort = isSort(context.route.params.sort) ? context.route.params.sort : 'name';
  // The search is the page's own: it is no parameter of the route, and a change of one does not take it away.
  const [query, setQuery] = useState('');
  const matching = view.connections.filter(
    (connection) =>
      (filter === undefined || inFilter(connection, filter)) &&
      connection.name.toLowerCase().includes(query.trim().toLowerCase()),
  );
  const shown =
    sort === 'state'
      ? [...matching].sort((a, b) => a.word.localeCompare(b.word) || a.name.localeCompare(b.name))
      : matching;
  const counted = (chosen: Filter): number | undefined =>
    view.loaded
      ? view.connections.filter((connection) => inFilter(connection, chosen)).length
      : undefined;
  const menu = useMenu(itemsOf(connections, setAnswer));
  // The name being typed for a connection once a card's `Rename…` opened the field (LH3b): the host has no rename dialog, so the page draws its own plain text field and sends the text to the host's verb, which says why it refuses a name. The field offers the name the source gave the connection
  // as its placeholder, and a button that gives it back, only for a connection a person named (LH8, `ConnectionV1.sourceName`): `submitRename('')` is the host's way to give the source's own name back.
  const { rename } = connections;
  const { openPage } = context;
  const [renaming, setRenaming] = useState<
    { readonly key: string; readonly draft: string } | undefined
  >(undefined);
  const renamingConnection = view.connections.find(
    (connection) => connection.key === renaming?.key,
  );
  const submitRename = (text?: string) => {
    if (renaming === undefined || rename === undefined) {
      return;
    }

    const sent = renaming;
    void rename(sent.key, text ?? sent.draft).then((result) => {
      setAnswer(answerOf('rename', result));
      if (result.ok) {
        // What was typed since is the person's: only the draft that was sent is closed.
        setRenaming((current) => (current === sent ? undefined : current));
      }
    });
  };

  const refresh = () => {
    void connections.refresh();
  };

  return (
    <Stack gap={12}>
      <PageHeader
        title={PLUGIN_NAME}
        tile={{ icon: 'server', tone: 'blue' }}
        commands={{
          utility: {
            id: 'refresh',
            label: 'Refresh connections',
            icon: 'refresh',
            onSelect: refresh,
          },
        }}
      />
      <WorkspaceToolbar
        label="Landing tools"
        end={
          <SegmentedControl<Sort>
            label="Sort connections"
            options={(Object.keys(SORTS) as Sort[]).map((value): SegmentedOption<Sort> => ({
              value,
              label: SORTS[value],
            }))}
            value={sort}
            onValueChange={(next) => {
              context.setParams(paramsOf(filter, next));
            }}
          />
        }
      >
        <SearchField label="Search connections" value={query} onValueChange={setQuery} />
        <Select
          label="Connection state"
          width="normal"
          value={filter ?? ALL}
          options={[
            {
              value: ALL,
              label: labelled('All', view.loaded ? view.connections.length : undefined),
            },
            ...(Object.keys(FILTERS) as Filter[]).map((id) => ({
              value: id,
              label: labelled(FILTERS[id], counted(id)),
            })),
          ]}
          onValueChange={(id) => {
            context.setParams(paramsOf(isFilter(id) ? id : undefined, sort), { history: 'push' });
          }}
        />
      </WorkspaceToolbar>
      {renaming === undefined ? null : (
        <Stack direction="row" gap={8} align="center">
          <TextInput
            label="New name"
            width="normal"
            value={renaming.draft}
            placeholder={renamingConnection?.sourceName}
            onValueChange={(draft) => {
              setRenaming({ key: renaming.key, draft });
            }}
            onCommit={() => {
              submitRename();
            }}
          />
          <Button
            onClick={() => {
              submitRename();
            }}
          >
            Rename
          </Button>
          {renamingConnection?.sourceName === undefined ? null : (
            <Button
              variant="ghost"
              onClick={() => {
                submitRename('');
              }}
            >
              Reset to original name
            </Button>
          )}
          <Button
            variant="ghost"
            onClick={() => {
              setRenaming(undefined);
            }}
          >
            Cancel
          </Button>
        </Stack>
      )}
      {view.loaded ? null : (
        <Text as="p" tone="muted">
          {READING_WORDS}
        </Text>
      )}
      {answer === undefined ? null : (
        <Notice tone={answer.tone} live="status" data-landing-part="answer">
          {answer.text}
        </Notice>
      )}
      {view.failed ? (
        <Text as="p" tone="muted">
          {FAILED_WORDS}
        </Text>
      ) : null}
      {filter === undefined ? null : (
        <Text as="p" tone="muted">
          {`Showing: ${FILTERS[filter]}`}
        </Text>
      )}
      {view.loaded && !view.failed && view.connections.length === 0 ? (
        <Text as="p" tone="muted">
          {NONE_WORDS}
        </Text>
      ) : null}
      <CardGrid<ConnectionV1>
        label="Connections"
        items={shown}
        getKey={(connection) => connection.key}
        renderCard={(connection) => (
          <ResourceCard
            title={connection.name}
            lead={connection.identity && <Avatar identity={connection.identity} size={28} />}
            status={
              <Status role={connection.busy === undefined ? connection.role : 'progress'}>
                {connection.busy === undefined ? connection.word : BUSY_WORDS[connection.busy]}
              </Status>
            }
            metrics={
              Object.keys(connection.labels).length === 0
                ? undefined
                : [
                    {
                      label: 'Labels',
                      value: Object.entries(connection.labels)
                        .map(([name, value]) => `${name}=${value}`)
                        .join(', '),
                    },
                  ]
            }
            meta={connection.reason ?? connection.description}
            tone={toneOf(connection.role)}
            menu={{ id: menu, key: connection.key }}
            actions={
              <>
                <Button
                  size="row"
                  onClick={() => {
                    void connections.open(connection.key);
                  }}
                >
                  Open
                </Button>
                <Button
                  size="row"
                  variant="ghost"
                  onClick={() => {
                    void connections.open(connection.key, { newTab: true });
                  }}
                >
                  Open in new tab
                </Button>
                {rename === undefined ? null : (
                  <Button
                    size="row"
                    variant="ghost"
                    onClick={() => {
                      setRenaming({ key: connection.key, draft: connection.name });
                    }}
                  >
                    Rename…
                  </Button>
                )}
                {openPage === undefined ? null : (
                  <Button
                    size="row"
                    variant="ghost"
                    onClick={() => {
                      openPage(
                        { page: 'settings', params: { id: connection.key } },
                        { newTab: true },
                      );
                    }}
                  >
                    Settings
                  </Button>
                )}
              </>
            }
          />
        )}
      />
      <Link to={{ page: 'all' }}>All connections</Link>
    </Stack>
  );
}

function All({ context }: { readonly context: CustomPageContextV1 }) {
  const { connections } = context;
  const view = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  const open = (key: string) => {
    void connections.open(key);
  };

  const columns: ReadonlyArray<DataTableColumn<ConnectionV1>> = [
    {
      id: 'name',
      header: 'Name',
      fit: 'flex',
      width: 160,
      text: (row) => row.name,
      cell: (row) => (
        <Line gap={4}>
          {row.identity && <Avatar identity={row.identity} size={16} />}
          <Button
            variant="ghost"
            size="row"
            onClick={() => {
              open(row.key);
            }}
          >
            {row.name}
          </Button>
        </Line>
      ),
    },
    {
      id: 'state',
      header: 'State',
      fit: 'fixed',
      width: 160,
      text: (row) => row.word,
      cell: (row) => <Status role={row.role}>{row.word}</Status>,
    },
    {
      id: 'description',
      header: 'Description',
      fit: 'flex',
      width: 200,
      text: (row) => row.description ?? '',
      cell: (row) => <Text tone="muted">{row.description ?? ''}</Text>,
    },
  ];
  return (
    <DataView<ConnectionV1>
      label={ALL_TITLE}
      header={<PageHeader title={ALL_TITLE} tile={{ icon: 'server', tone: 'blue' }} />}
      toolbar={
        <WorkspaceToolbar label="Connections tools">
          <Link to={{ page: 'landing' }}>Back to the landing</Link>
        </WorkspaceToolbar>
      }
      table={{
        rows: view.connections,
        getRowKey: (row) => row.key,
        columns,
        lines: 1,
        rowsAreImmutable: true,
      }}
      footer={{
        shown: view.connections.length,
        total: { kind: 'exact', value: view.connections.length },
        noun: 'Connection',
        plural: 'Connections',
      }}
      state={
        view.loaded
          ? view.connections.length === 0
            ? { kind: 'empty' }
            : { kind: 'ready' }
          : { kind: 'loading' }
      }
    />
  );
}

/** What the page of a connection's settings is called: its tab, which the host tells from another tab of the same page by the connection's name. */
export const SETTINGS_TITLE = 'Connection settings';

/**
 * The page of one connection's settings (LH8): a page read in no connection that is ABOUT one of the plugin's, which its route names by `id` (the card's `Settings` opens it with `openPage`) and its declaration says (`subject`), so the host says the connection's name in the tab of each
 * page and follows a rename by itself. The page repeats nothing to the host: it draws the name from its own view of the connections, and the key nowhere.
 */
function Settings({ context }: { readonly context: CustomPageContextV1 }) {
  const view = useSyncExternalStore(context.connections.subscribe, context.connections.getSnapshot);
  const connection = view.connections.find(
    (candidate) => candidate.key === context.route.params.id,
  );
  return (
    <Stack gap={12}>
      <PageHeader title={SETTINGS_TITLE} tile={{ icon: 'settings-2', tone: 'blue' }} />
      <Text as="p" tone="muted">
        {connection === undefined ? NO_CONNECTION_WORDS : `Settings of ${connection.name}`}
      </Text>
      <Link to={{ page: 'landing' }}>Back to the landing</Link>
    </Stack>
  );
}

/** The landing: the page the host opens for the plugin when no connection is named. A document, as a page of a header and cards is. */
export const landingPage = {
  kind: 'custom',
  scope: 'plugin',
  title: LANDING_TITLE,
  icon: 'house',
  Body: Landing,
} satisfies CustomPageV1;

/** The plugin's connections as a table: a page of the plugin that owns its scrolling. */
export const allPage = {
  kind: 'custom',
  scope: 'plugin',
  title: ALL_TITLE,
  icon: 'server',
  layout: 'pane',
  Body: All,
} satisfies CustomPageV1;

/** The settings of one connection: a page read in no connection that declares which parameter of its route holds the connection's key (`subject`). */
export const settingsPage = {
  kind: 'custom',
  scope: 'plugin',
  title: SETTINGS_TITLE,
  icon: 'settings-2',
  subject: 'id',
  Body: Settings,
} satisfies CustomPageV1;
