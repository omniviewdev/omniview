import {
  Avatar,
  BrandMark,
  Button,
  Chip,
  Icon,
  IconButton,
  Line,
  PageHeader,
  Pending,
  RovingGroup,
  SearchField,
  SectionCard,
  Stack,
  Status,
  Text,
  tip,
  ViewFrame,
  menuTrigger,
  scoreTextMatch as scoreCandidate,
  searchWords as wordsOf,
  type DataColor,
  type IconName,
  type KindTileTone,
  type PageHeaderMenuItem,
  type StatusRole,
  type IdentityRef,
} from '@omniviewdev/kit';
import {
  memo,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
  useLayoutEffect,
  useRef,
} from 'react';
import type { ModifierEvent } from '../../../shell';
import { AddPlugin } from '../pages/AddPlugin';
import { CutName } from '../../../shell/CutName';
import type { HomeModel } from './homeModel';
import { asOfWords } from './asOf';
import { useLongStart } from '../pages/longStart';
import type { SaidAsk } from '../../../shell/organization/types';
import styles from './Home.module.css';

// The Home page (HM1, HM2; ch16 S8, S9, S34): what needs an answer, the favourites, the folders, the connections opened last and the plugins you can open, and under them what was left open and what resolved; and beside them every connection, by app. The host says which
// blocks there are and what is in them (`organization/types.ts`); one with nothing in it is not drawn, so that a person with one connection sees the connection and the plugin and nothing else.
//
// It draws what it is given: plain data in, what was chosen out. It reads no store of its own (its connections' tiles follow the window's visual store through the kit's `Avatar`) and knows no plugin; the host makes the rows (`homeModel.ts`), owns the menu a row opens, and does what a choice means (`homePage.tsx`).
//
// WHAT IT COSTS (HM2), counted by `Home.test.tsx` and never by the clock: a page of 200 connections of one plugin is ONE render commit; a character typed in the field is at most TWO; and a store that changes one connection draws that
// connection's row and no other, because a row is `memo`ised on plain data that is the same object for as long as the connection is the same (`homeModel.ts` keeps it so) and on handlers that the host keeps the same. A row is a function of its
// props: the one thing in it that listens is the tile, which follows the window's visual store for its own connection's key (`Avatar`), so a change of one connection's look draws that tile and no other.

/** One plugin the page offers: what it is called, its glyph and colour, and a word when it cannot open to its page. */
export type HomeEntry = {
  readonly id: string;
  readonly label: string;
  readonly icon: IconName;
  readonly tone: KindTileTone;
  /** The brand the plugin is the product of: its mark is the tile's, in place of the glyph. */
  readonly brand?: string | undefined;
  /** "Loading", "Did not load", "Stopped" or "Starting again": the plugin opens, to a page that says so (ch16 S65, degraded). Absent for a plugin that is ready. */
  readonly state: string | undefined;
};

/** One connection of a plugin, as a row: plain data, so that a row that has not changed is the same object and is not drawn again. */
export type HomeConnectionRow = {
  /** The identity of the record: its plugin and the plugin's key for it, made once and never drawn. The row's key in a list, and the context key of its menu (a record, not an element). */
  readonly id: string;
  readonly plugin: string;
  /** The plugin's id for the connection: what `onOpenConnection` hands back. Never drawn. */
  readonly key: string;
  /** The name of its app: said before the detail where the connections of several apps stand together. */
  readonly app: string;
  /** What a person reads: its label. */
  readonly name: string;
  /** The name it was given, which is what Copy name copies. Absent: `name`. */
  readonly given?: string | undefined;
  /** The plugin's own secondary text for the connection (a provider, a region), one line. Absent: none. */
  readonly detail?: string | undefined;
  /** The connection's identity: its tile, which follows the window's visual store. */
  readonly identity: IdentityRef;
  /** The state's role and the host's word for it: the glyph and the word of the kit's `Status`. */
  readonly role: StatusRole;
  readonly word: string;
  /** Why the last start failed, in one line the host made safe to show. It takes the second line from `detail`. Absent: nothing to say. */
  readonly reason?: string | undefined;
  /** A start is under way: the row says so, and is not started again. */
  readonly busy?: boolean | undefined;
  /** Its login was refused, or is not done yet: what the button beside the row says. It signs in, and opens nothing. */
  readonly signIn?: string | undefined;
  /** The word of its environment, beside the name. A label: nothing asks or blocks because of it, so nothing here looks as if it did. */
  readonly mark?: string | undefined;
  /** The word of its environment may not be of the system that is there now: it is drawn quietly, and `detail` says why. */
  readonly doubted?: boolean | undefined;
  /** It cannot be opened now, and `word` says why. */
  readonly closed?: boolean | undefined;
  /** It can be taken off Home: its app does not list it. */
  readonly removable?: boolean | undefined;
};

/** A list of connections in the host's order. `waiting` and `unlisted` count those of which nobody knows the name: their app has not listed them yet, or does not. */
export type HomeShelf = {
  readonly rows: readonly HomeConnectionRow[];
  readonly waiting: number;
  readonly unlisted: number;
};

/** A folder: the connections that were put into it by hand. `more` says where those are that a rule adds; the folder then says no number. */
export type HomeFolder = HomeShelf & {
  /** The host's id of it, or one that is made for a folder that an app keeps. */
  readonly key: string;
  /** The app that keeps the folder itself: nothing is changed of it here. */
  readonly keeper?: { readonly plugin: string; readonly name: string } | undefined;
  /** The folder that it stands in. */
  readonly parent?: string | undefined;
  readonly name: string;
  readonly colour?: DataColor | undefined;
  readonly icon: IconName;
  readonly more?: string | undefined;
};

/** The connections of one plugin: those that are listed, and then those that are not and that the person marked. */
export type HomeConnectionGroup = HomeShelf & {
  readonly plugin: string;
  /** The plugin's name: the label of the group while there are several. */
  readonly label: string;
  /** Whether the plugin's name stands over its rows: when more than one plugin has a connection, counted in the host's whole list and not in what a query left. */
  readonly named: boolean;
};

/** What the page tells a person who cannot see it, politely. A sentence told twice in a row has two serials, so that it is said twice. */
export type HomeAnnouncement = { readonly serial: number; readonly text: string };

export type HomeProps = {
  /** The plugins that can be opened, in the order to show them. */
  readonly entries: readonly HomeEntry[];
  /** The blocks of the page. One with nothing in it is not drawn. */
  readonly model: Pick<
    HomeModel,
    'asks' | 'favourites' | 'folders' | 'recent' | 'groups' | 'notes'
  >;
  /**
   * What the host knows of the connections: `loading` while it has not read them yet (the section says so, and is busy), `failed` when it could not (the section says so and offers a Retry); the rows, when there are any, stay.
   * `ready` otherwise.
   */
  readonly connections: 'loading' | 'ready' | 'failed';
  /** The names of the plugins whose first list is still being read: the section says so beside what it has, and the page does not wait for them. */
  readonly reading?: string | undefined;
  /** The window has no tab: the page says so under its title. Absent in a tab of its own. */
  readonly empty: boolean;
  /**
   * The menu a connection's row opens (the id `useMenu` gave the host's definition): each row is made a context trigger of it, keyed by its record, so a right click, the Menu key and Shift+F10 open it. Absent: the rows have none. The page
   * draws no menu and decides nothing of what is in it.
   */
  readonly menu?: string | undefined;
  /** The menu of a folder, keyed by the folder. Absent: the folders have none. */
  readonly folderMenu?: string | undefined;
  /** What the page as a whole offers. */
  readonly commands?: readonly PageHeaderMenuItem[] | undefined;
  /** What to say politely to a person who cannot see the page (the host's "Copied <name>"). Absent: nothing was said. */
  readonly announcement?: HomeAnnouncement | undefined;
  /** A plugin was chosen: its id, and the click or key that chose it (the open model reads its modifiers). */
  readonly onOpenPlugin: (id: string, event: ModifierEvent | undefined) => void;
  /** No plugin is installed: the page says so, with the way to one. Absent: one is, or it is not known yet. */
  readonly onAddPlugin?: (() => void) | undefined;
  /** A connection was chosen, its plugin and its key, and the click or key that chose it. A failed one is chosen again the same way: that is its retry. The host keeps this function the same between renders, or every row is drawn again. */
  readonly onOpenConnection: (
    plugin: string,
    key: string,
    event: ModifierEvent | undefined,
  ) => void;
  /** The connections could not be read and the person asked again. */
  readonly onRetry: () => void;
  /** The host cannot say what the person organized. */
  readonly unread?: boolean | undefined;
  /** Asks the host again for it. */
  readonly onReadAgain?: (() => void) | undefined;
  /** The person knows of a loss, by its number. */
  readonly onConfirm?: ((noted: number) => void) | undefined;
  /** The host's sections that come after the page is drawn, or absent: what was left open and what resolved. They stand last in their column, so that nothing that is there leaves its place. */
  readonly late?: ReactNode;
  /** Signs in to a connection whose login was refused, its plugin and its key. Absent: no row offers it. */
  readonly onSignIn?: ((plugin: string, key: string) => void) | undefined;
  /** The button beside a connection whose start is under way. Absent: no row has it. */
  readonly onCancel?: ((plugin: string, key: string) => void) | undefined;
};

/** With more connections than this the page has a field to narrow the list of all of them by name: a short list is read, a long one is searched. */
const FILTER_ABOVE = 6;

const NO_WORDS: readonly string[] = [];
/** What the menu of a row is opened for: the connection, and the folder that it stands in. The host's id of a folder has no line break. */
const rowMenuKey = (id: string, folder: string | undefined): string =>
  folder === undefined ? id : `${folder}\n${id}`;

export function rowOfMenu(key: string): {
  readonly id: string;
  readonly folder?: string | undefined;
} {
  const cut = key.indexOf('\n');
  return cut < 0 ? { id: key } : { folder: key.slice(0, cut), id: key.slice(cut + 1) };
}

/** What a row that is given no menu is made a trigger by: nothing. */
const NO_TRIGGER = {};

/**
 * The rows whose name matches every word of the query, or failing that the plugin's secondary text under it (so that a region finds the connections of that region), best match first and equal matches in the order they came in.
 * The matcher and the ranking are the command palette's, so a name is found here as it is found there; the name weighs six times what the text under it does. Only the state and the reason are never matched: they are not what
 * a connection is called.
 */
function rank(rows: readonly HomeConnectionRow[], words: readonly string[]): HomeConnectionRow[] {
  const ranked: Array<{ readonly row: HomeConnectionRow; readonly score: number }> = [];
  for (const row of rows) {
    const score = scoreCandidate(words, { title: row.name, context: row.detail ?? '' });
    if (score !== undefined) {
      ranked.push({ row, score });
    }
  }

  // `sort` is stable: rows that match alike stay in the order the host gave them.
  ranked.sort((a, b) => b.score - a.score);
  return ranked.map(({ row }) => row);
}

/** The groups with only the rows a query keeps, the best match first; a group left with no row is gone. The rows are the objects the host gave, never copies. */
function narrow(
  groups: readonly HomeConnectionGroup[],
  words: readonly string[],
): HomeConnectionGroup[] {
  return groups.flatMap((group): HomeConnectionGroup[] => {
    const rows = rank(group.rows, words);
    return rows.length === 0 ? [] : [{ ...group, rows, waiting: 0, unlisted: 0 }];
  });
}

type PluginsProps = {
  readonly entries: readonly HomeEntry[];
  readonly pageEntry: boolean;
  readonly onOpen: HomeProps['onOpenPlugin'];
};

/** The plugins that can be opened: one native button each, in a roving list (one Tab stop, the arrows, Home and End move the focus). The state word, when there is one, follows the name on its baseline. */
const Plugins = memo(function Plugins({ entries, pageEntry, onOpen }: PluginsProps) {
  return (
    <section aria-label="Plugins you can open">
      <SectionCard title="Plugins you can open">
        <RovingGroup label="Plugins you can open" kind="column" gap={2}>
          {entries.map((entry, index) => (
            <button
              key={entry.id}
              type="button"
              className={styles.row}
              data-home-part="plugin"
              data-page-entry={pageEntry && index === 0 ? '' : undefined}
              onClick={(event) => {
                onOpen(entry.id, event);
              }}
            >
              <BrandMark brand={entry.brand} icon={entry.icon} tone={entry.tone} />
              <Line gap={8}>
                <Text variant="title">{entry.label}</Text>
                {entry.state === undefined ? null : (
                  <Text variant="caption" tone="muted">
                    {entry.state}
                  </Text>
                )}
              </Line>
              <Icon name="chevron-right" />
            </button>
          ))}
        </RovingGroup>
      </SectionCard>
    </section>
  );
});

type RowProps = {
  readonly row: HomeConnectionRow;
  readonly onSignIn: HomeProps['onSignIn'];
  readonly onCancel: HomeProps['onCancel'];
  readonly menu: string | undefined;
  /** The folder that it stands in, where its menu can take it out of that. */
  readonly folder?: string | undefined;
  readonly onOpen: HomeProps['onOpenConnection'];
  /** The focus comes to it when the page comes on screen. */
  readonly entry?: boolean | undefined;
  /** It stands among the connections of several apps: its app is said on its second line. */
  readonly mixed?: boolean | undefined;
};

/**
 * One connection: ONE native button, never an interactive element inside another (the mock's `H.listrow`, core.js:1092): its tile, the name in the title weight with the word of its environment beside it and the plugin's secondary text under it in the
 * muted caption (the host's reason for the last failed start takes that line), and the state at the end. Both lines are one line and give way to the state, which never shrinks; a line that is cut says its whole text when it is pointed at (`data-ov-clip`).
 * The row is named by its text, the spaces between its parts standing where a flex container draws none. A start under way is `aria-busy`, and a press on it does nothing; neither does one on a connection that cannot be opened now, which says so, and has its menu all the same. With a menu it is a
 * context trigger of it, by its record.
 *
 * It is `memo`ised, and it is a function of its props alone: no hook of its own. It is drawn again only when its row is another object, which the host makes it only when the connection changed, or when its handlers or menu changed.
 */
const ConnectionRow = memo(function ConnectionRow({
  row,
  entry,
  menu,
  folder,
  onOpen,
  onSignIn,
  onCancel,
  mixed,
}: RowProps) {
  const busy = row.busy === true;
  const closed = row.closed === true;
  const said = row.reason !== undefined && row.reason !== '' ? row.reason : (row.detail ?? '');
  const secondary = mixed === true ? [row.app, said].filter((one) => one !== '').join(' · ') : said;
  const nameLine = (
    /* A name that another connection has too: the host's label says which this is at its end, so it is cut in its middle, and said whole when pointed at. */
    <span
      className={styles.line}
      data-home-part="name"
      data-ov-clip=""
      {...(row.given === undefined ? {} : tip(row.name))}
    >
      {row.given === undefined ? (
        <Text variant="title" tone={closed ? 'muted' : undefined}>
          {row.name}
        </Text>
      ) : (
        <CutName text={row.name} variant="title" tone={closed ? 'muted' : undefined} />
      )}
    </span>
  );
  const opens = (
    <button
      type="button"
      className={styles.row}
      aria-busy={busy ? 'true' : undefined}
      aria-disabled={closed ? 'true' : undefined}
      data-home-part="connection"
      data-home-plugin={row.plugin}
      data-page-entry={entry === true ? '' : undefined}
      {...(menu === undefined
        ? NO_TRIGGER
        : {
            ...menuTrigger(menu, rowMenuKey(row.id, folder), 'context'),
            'data-ov-menu-label': `${row.name} actions`,
          })}
      onClick={(event) => {
        // A start under way is not started again: the row's state says so, in the host's words.
        if (!busy && !closed) {
          onOpen(row.plugin, row.key, event);
        }
      }}
    >
      <Avatar identity={row.identity} size={20} />
      <span className={styles.text}>
        {row.mark === undefined ? (
          nameLine
        ) : (
          <span className={styles.name}>
            {nameLine}{' '}
            <Chip
              size="small"
              tone={row.doubted === true ? 'muted' : undefined}
              data-home-part="mark"
            >
              {row.mark}
            </Chip>
          </span>
        )}
        {secondary === '' ? null : (
          <>
            {' '}
            <span className={styles.line} data-ov-clip="">
              <Text variant="caption" tone="muted">
                {secondary}
              </Text>
            </span>
          </>
        )}
      </span>{' '}
      {/* A connection that is not connected is as it should be: only what differs from that stands out. */}
      <Status role={row.role} tone={row.role === 'stopped' && !closed ? 'muted' : undefined}>
        {row.word}
      </Status>
    </button>
  );
  // A button cannot hold another, so it stands beside the row. The row stays the same element whether it has one or not, and keeps the focus.
  return (
    <div className={row.signIn !== undefined || busy ? styles.signIn : undefined}>
      {opens}
      {row.signIn === undefined || onSignIn === undefined ? null : (
        <Button
          size="compact"
          description={row.name}
          onClick={() => {
            onSignIn(row.plugin, row.key);
          }}
        >
          {row.signIn}
        </Button>
      )}
      {busy && onCancel !== undefined ? (
        <Cancel
          name={row.name}
          onCancel={() => {
            onCancel(row.plugin, row.key);
          }}
        />
      ) : null}
    </div>
  );
});

function Cancel({ name, onCancel }: { readonly name: string; readonly onCancel: () => void }) {
  return useLongStart(true) ? (
    <Button size="compact" description={name} onClick={onCancel}>
      Cancel
    </Button>
  ) : null;
}

type RowsProps = Omit<RowProps, 'row'> & {
  /** The list's accessible name: what the rows are. */
  readonly label: string;
  readonly rows: readonly HomeConnectionRow[];
};

/** A list of connection rows: one roving group, so one Tab stop whatever it holds. */
function Rows({ label, rows, entry, ...row }: RowsProps) {
  return (
    <RovingGroup label={label} kind="column" gap={2}>
      {rows.map((one, index) => (
        <ConnectionRow key={one.id} row={one} entry={entry === true && index === 0} {...row} />
      ))}
    </RovingGroup>
  );
}

const Muted = ({ children }: { readonly children: string }) => (
  <Stack pad={12}>
    <Text as="p" variant="caption" tone="muted">
      {children}
    </Text>
  </Stack>
);

const counted = (count: number, what: string): string =>
  `${String(count)} ${count === 1 ? 'connection is' : 'connections are'} ${what}`;

/** How many rows of a folder are drawn before the person asks for the others. */
const SHOWN = 200;

/** The rows of a folder. A long one says how many more there are, and draws them when it is asked. */
function Members({ label, rows, ...row }: RowsProps) {
  const [all, setAll] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (all) {
      // The button that had the focus is gone: the first row that it brought has it.
      ref.current?.querySelectorAll<HTMLElement>('[data-home-part="connection"]')[SHOWN]?.focus();
    }
  }, [all]);
  return (
    <div ref={ref}>
      <Rows label={label} rows={all ? rows : rows.slice(0, SHOWN)} {...row} />
      {all || rows.length <= SHOWN ? null : (
        <Stack pad={12} align="start">
          <Button
            size="compact"
            description={label}
            onClick={() => {
              setAll(true);
            }}
          >{`${String(rows.length - SHOWN)} more`}</Button>
        </Stack>
      )}
    </div>
  );
}

/** The rows of a shelf, and a line for those that have no name yet. `folder`: the rows are of one, and it may be long. */
function Shelf({
  label,
  shelf: { rows, waiting, unlisted },
  more,
  folder = false,
  row,
}: {
  readonly label: string;
  readonly shelf: HomeShelf;
  readonly more?: string | undefined;
  readonly folder?: boolean;
  readonly row: Omit<RowProps, 'row'>;
}) {
  const lines = [
    ...(waiting > 0 ? [counted(waiting, 'not read yet')] : []),
    ...(unlisted > 0 ? [counted(unlisted, 'not listed now')] : []),
    ...(more === undefined ? [] : [more]),
  ];
  return (
    <>
      {rows.length === 0 ? null : folder ? (
        <Members label={label} rows={rows} {...row} />
      ) : (
        <Rows label={label} rows={rows} {...row} />
      )}
      {lines.map((line) => (
        <Muted key={line}>{line}</Muted>
      ))}
      {rows.length === 0 && lines.length === 0 ? <Muted>No connections</Muted> : null}
    </>
  );
}

/** The hue of a mark in the heading of a card, for each colour that a folder can have. */
export const FOLDER_TONES: Readonly<Record<DataColor, KindTileTone>> = {
  blue: 'blue',
  green: 'green',
  amber: 'orange',
  red: 'red',
  purple: 'purple',
  cyan: 'teal',
  gray: 'neutral',
};

/** What was lost, and what the person's word does. */
function askWords({ state, asOf }: SaidAsk): { readonly text: string; readonly answer: string } {
  if (state === 'recovered') {
    const when = asOfWords(asOf, new Date());
    return {
      text:
        when === undefined
          ? 'What you organized comes from an older copy. Later changes are lost.'
          : `What you organized comes from a copy of ${when}. Later changes are lost.`,
      answer: 'Keep this copy',
    };
  }

  return {
    text:
      state === 'lost'
        ? 'What you organized could not be read. The damaged file is kept.'
        : 'What you organized in the other channel was not copied to this one.',
    answer: 'Dismiss',
  };
}

type YoursProps = Pick<HomeProps, 'model' | 'unread' | 'onReadAgain' | 'onConfirm'> & {
  readonly folderMenu: string | undefined;
  readonly row: Omit<RowProps, 'row'>;
};

/** What the person made of their connections, and what they did last. */
function Yours({
  model: { asks, favourites, folders, recent, notes },
  unread,
  onReadAgain,
  onConfirm,
  folderMenu,
  row,
}: YoursProps) {
  return (
    <div className={styles.yours} data-home-part="yours">
      {asks.length === 0 ? null : (
        <section aria-label="Needs an answer">
          <SectionCard title="Needs an answer">
            {asks.map((ask) => {
              const { text, answer } = askWords(ask);
              return (
                <div key={ask.noted} className={styles.ask}>
                  <Text as="p">{text}</Text>
                  <Button
                    size="compact"
                    onClick={() => {
                      onConfirm?.(ask.noted);
                    }}
                  >
                    {answer}
                  </Button>
                </div>
              );
            })}
          </SectionCard>
        </section>
      )}
      {favourites.rows.length + favourites.waiting + favourites.unlisted === 0 ? null : (
        <section aria-label="Favorites">
          <SectionCard title="Favorites">
            <Shelf label="Favorite connections" shelf={favourites} row={{ ...row, mixed: true }} />
          </SectionCard>
        </section>
      )}
      {folders.length === 0 ? null : (
        <section className={styles.folders} aria-label="Folders">
          {folders.map((folder) => (
            <SectionCard
              key={folder.key}
              title={folder.name}
              count={
                folder.more === undefined
                  ? folder.rows.length + folder.waiting + folder.unlisted
                  : undefined
              }
              mark={{
                icon: folder.icon,
                tone: folder.colour === undefined ? 'neutral' : FOLDER_TONES[folder.colour],
              }}
              actions={
                folderMenu === undefined ? undefined : (
                  <IconButton
                    icon="ellipsis"
                    label={`${folder.name} actions`}
                    variant="ghost"
                    size="row"
                    data-home-part="folder-menu"
                    {...menuTrigger(folderMenu, folder.key)}
                  />
                )
              }
              collapse={OPEN}
              data-home-part="folder"
            >
              <Shelf
                label={`Connections in ${folder.name}`}
                shelf={folder}
                more={folder.more}
                folder
                row={{
                  ...row,
                  mixed: true,
                  folder: folder.keeper === undefined ? folder.key : undefined,
                }}
              />
            </SectionCard>
          ))}
        </section>
      )}
      {recent.length === 0 ? null : (
        <section aria-label="Recent">
          <SectionCard title="Recent">
            <Rows label="Recent connections" rows={recent} {...row} mixed />
          </SectionCard>
        </section>
      )}
      {notes.length === 0 && unread !== true ? null : (
        <div className={styles.notes} data-home-part="notes">
          {notes.map((note) => (
            <Text key={note} as="p" variant="caption" tone="muted">
              {note}
            </Text>
          ))}
          {unread === true ? (
            <Stack gap={8} align="start">
              <Text as="p" variant="caption" tone="muted">
                What you organized can&apos;t be read.
              </Text>
              <Button icon="rotate-cw" onClick={onReadAgain}>
                Read again
              </Button>
            </Stack>
          ) : null}
        </div>
      )}
    </div>
  );
}

const OPEN = { defaultOpen: true } as const;

type ConnectionsProps = Pick<HomeProps, 'onRetry'> & {
  readonly groups: readonly HomeConnectionGroup[];
  readonly searchable: boolean;
  readonly state: HomeProps['connections'];
  /** The plugins at whose first list the host still is: it says so over the rows of the others. */
  readonly reading: string | undefined;
  readonly row: Omit<RowProps, 'row'>;
};

/**
 * Every connection, one block for each plugin with the plugin's name over it when the host says to name them, and the field that narrows them by name when there are many. The query is this component's: a character typed re-renders this
 * and nothing else of the page, and draws only the rows that come or go.
 */
function Connections({ groups, searchable, state, reading, onRetry, row }: ConnectionsProps) {
  const [query, setQuery] = useState('');
  // The words of a query that cannot be typed (the field is gone) narrow nothing.
  const words = searchable ? wordsOf(query) : NO_WORDS;
  const narrowed = words.length > 0;
  const shown = narrowed ? narrow(groups, words) : groups;
  return (
    <>
      {searchable ? (
        <div className={styles.find}>
          <div className={styles.search}>
            <SearchField
              label="Search connections"
              value={query}
              onValueChange={setQuery}
              data-home-part="search"
              data-page-entry=""
            />
          </div>
          {/* Kept in the page while the field is, so that what a query finds, or does not, is said when it changes. */}
          <output className={styles.status}>
            {narrowed && shown.length === 0 ? (
              <Text as="p" variant="caption" tone="muted">
                {`Nothing matches "${query.trim()}"`}
              </Text>
            ) : null}
          </output>
        </div>
      ) : null}
      {/* The section stands over its rows, or over what it says of reading them: never over nothing. */}
      {state === 'ready' && reading === undefined && shown.length === 0 ? null : (
        <section
          className={styles.connections}
          aria-label="Connections"
          aria-busy={state === 'loading' ? 'true' : undefined}
        >
          <SectionCard title="Connections">
            {state === 'loading' || reading !== undefined ? (
              <Stack pad={12}>
                <Text as="p" variant="caption" tone="muted">
                  <Pending>
                    {reading === undefined
                      ? 'Reading connections…'
                      : `Reading connections of ${reading}…`}
                  </Pending>
                </Text>
              </Stack>
            ) : null}
            {state === 'failed' ? (
              <Stack pad={12} gap={8} align="start">
                <Text as="p" variant="caption" tone="muted">
                  Connections could not be read.
                </Text>
                <Button
                  icon="rotate-cw"
                  onClick={() => {
                    onRetry();
                  }}
                >
                  Retry
                </Button>
              </Stack>
            ) : null}
            {shown.length === 0 ? null : (
              <div className={styles.groups}>
                {shown.map((group) => (
                  <div key={group.plugin} className={styles.group}>
                    {group.named ? (
                      <div className={styles.named}>
                        <Text as="h3" variant="caption" tone="muted">
                          {group.label}
                        </Text>
                      </div>
                    ) : null}
                    <Shelf label={`${group.label} connections`} shelf={group} row={row} />
                  </div>
                ))}
              </div>
            )}
          </SectionCard>
        </section>
      )}
    </>
  );
}

/** A printable character typed on a connection goes to the field, which is where it was meant to go: the focus moves there during the key's own event, so the browser enters the character in the field. Space is the row's own (it opens
 * it), a chord is somebody's shortcut, and a key that is not a character (an arrow, Enter, Tab) is the list's. */
function typeIntoField(event: KeyboardEvent<HTMLDivElement>): void {
  if (
    event.defaultPrevented ||
    event.nativeEvent.isComposing ||
    event.ctrlKey ||
    event.metaKey ||
    event.altKey ||
    event.key === ' ' ||
    [...event.key].length !== 1
  ) {
    return;
  }

  if (
    event.target instanceof Element &&
    event.target.closest('[data-home-part="connection"]') !== null
  ) {
    event.currentTarget.querySelector<HTMLElement>('[data-home-part="search"]')?.focus();
  }
}

const ROW = '[data-home-part="connection"]';
const FOLDER = '[data-home-part="folder"]';
const FOLDER_MENU = '[data-home-part="folder-menu"]';

/** Who has the focus after something of a folder that goes: the next of its kind, else the one before it, else what is at hand. */
function heirsOf(target: HTMLElement): readonly HTMLElement[] | undefined {
  const card = target.closest(FOLDER);
  const isRow = target.matches(ROW);
  if (card === null || !(isRow || target.matches(FOLDER_MENU))) {
    return undefined;
  }

  const all = [
    ...(isRow ? card : card.parentElement!).querySelectorAll<HTMLElement>(
      isRow ? ROW : FOLDER_MENU,
    ),
  ];
  const at = all.indexOf(target);
  const menu = isRow ? [...card.querySelectorAll<HTMLElement>(FOLDER_MENU)] : [];
  return [...all.slice(at + 1), ...all.slice(0, at).reverse(), ...menu];
}

/** A connection that leaves its folder, and a folder that is deleted, take the focus with them: it goes on beside them, and never to the top of the window. */
function useKeptFocus(
  page: RefObject<HTMLElement | null>,
): (event: FocusEvent<HTMLElement>) => void {
  const kept = useRef<
    { readonly target: HTMLElement; readonly heirs: readonly HTMLElement[] } | undefined
  >(undefined);
  useLayoutEffect(() => {
    const { target, heirs } = kept.current ?? {};
    if (target?.isConnected === false) {
      kept.current = undefined;
      if (document.activeElement === document.body) {
        const next =
          heirs?.find((heir) => heir.isConnected) ??
          page.current?.querySelector<HTMLElement>('[data-page-entry]');
        next?.focus();
      }
    }
  });
  return (event) => {
    const heirs = heirsOf(event.target);
    kept.current = heirs === undefined ? undefined : { target: event.target, heirs };
  };
}

/**
 * The Home page: the title, a muted line when the window has no tab, and the blocks in their fixed order, in one column; from 760 px of the page's own width in two, what the person made and did beside every connection and the plugins. A person who has made nothing has
 * the connections and the plugins side by side.
 */
export function Home({
  entries,
  model,
  connections,
  reading,
  empty,
  menu,
  folderMenu,
  commands,
  announcement,
  onOpenPlugin,
  onAddPlugin,
  onOpenConnection,
  onRetry,
  onSignIn,
  onCancel,
  unread,
  onReadAgain,
  onConfirm,
  late,
}: HomeProps) {
  const { groups } = model;
  const searchable = groups.reduce((sum, group) => sum + group.rows.length, 0) > FILTER_ABOVE;
  const gridRef = useRef<HTMLDivElement>(null);
  const keepFocus = useKeptFocus(gridRef);
  // The focus comes to the first thing of the page that has a row, or to the field where there is one: the first of them in the document is the one.
  const entry = !searchable && connections !== 'loading';
  const row = { menu, onOpen: onOpenConnection, onSignIn, onCancel, entry };
  const { asks, favourites, folders, recent, notes } = model;
  const yours =
    asks.length +
      favourites.rows.length +
      favourites.waiting +
      favourites.unlisted +
      folders.length +
      recent.length +
      notes.length >
      0 || unread === true;
  return (
    <ViewFrame
      label="Home content"
      data-ov-entry-pending={connections === 'loading' ? '' : undefined}
      header={
        <Stack gap={12}>
          <PageHeader
            title="Home"
            tile={{ icon: 'house' }}
            commands={commands === undefined ? undefined : { menu: commands }}
          />
          {empty ? (
            <Text as="p" tone="muted">
              No tabs are open.
            </Text>
          ) : null}
        </Stack>
      }
    >
      <div className={styles.home}>
        {onAddPlugin === undefined ? null : <AddPlugin onBrowse={onAddPlugin} />}
        <div ref={gridRef} className={styles.grid} onKeyDown={typeIntoField} onFocus={keepFocus}>
          {yours ? (
            <Yours
              model={model}
              unread={unread}
              onReadAgain={onReadAgain}
              onConfirm={onConfirm}
              folderMenu={folderMenu}
              row={row}
            />
          ) : null}
          <div className={styles.all} data-home-part="side">
            <Connections
              groups={groups}
              searchable={searchable}
              state={connections}
              reading={reading}
              onRetry={onRetry}
              row={row}
            />
            {entries.length > 0 || Boolean(late) ? (
              <div className={styles.main} data-home-part="main">
                {entries.length === 0 ? null : (
                  <Plugins entries={entries} pageEntry={entry} onOpen={onOpenPlugin} />
                )}
                {late}
              </div>
            ) : null}
          </div>
        </div>
        {/* The page's one live region: there from the first render and empty until something is told (one that appears with its text is not reliably announced). It carries `aria-live` and no role, so that a page that has a status of its own is found by that role; a sentence told twice in a row is two nodes. */}
        <div
          className={styles.said}
          aria-live="polite"
          aria-atomic="true"
          data-home-part="announcement"
        >
          <span key={announcement?.serial}>{announcement?.text}</span>
        </div>
      </div>
    </ViewFrame>
  );
}
