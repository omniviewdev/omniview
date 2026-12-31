import {
  Avatar,
  BrandMark,
  Button,
  Icon,
  Line,
  RovingGroup,
  SectionCard,
  Stack,
  Text,
  menuTrigger,
  PageLineProvider,
  type CollectionFooterAction,
  type DataColor,
  type IconName,
  type KindTileTone,
  type StatusRole,
  type IdentityRef,
} from '@omniviewdev/kit';
import {
  memo,
  type FocusEvent,
  type KeyboardEvent,
  type PointerEvent,
  type RefObject,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import type { ModifierEvent } from '../../../shell';
import { AddPlugin } from '../pages/AddPlugin';
import { Middle } from '../pages/Middle';
import type { HomeModel } from './homeModel';
import { Cancel } from './Cancel';
import { ConnectionName } from './ConnectionName';
import { EnvironmentMark } from './EnvironmentMark';
import { HomeList } from './HomeList';
import { DISMISSED, NeedsYou, useStandingNeeds } from './NeedsYou';
import type { Need } from './needs';
import { saidOf } from './homeRows';
import { StateOf } from './StateOf';
import { NEEDS_YOU, PartsColumn, useRoom, useStanding, type HomePart } from './parts';
import type { Environment, HomeLook, SortedBy } from '../../../shell/organization/types';
import styles from './Home.module.css';

// The Home page: every connection in one list, under the folders or the apps (`HomeList.tsx`), and beside it the parts (`parts.tsx`): what needs the person, the connections opened last, the plugins you can open, and under them what was left open and what resolved. The host says
// what there is and in what order (`organization/types.ts`); a part with nothing in it is not drawn.
//
// It draws what it is given: plain data in, what was chosen out. It reads no store of its own (its connections' tiles follow the window's visual store through the kit's `Avatar`) and knows no plugin; the host makes the rows (`homeModel.ts`), owns the menu a row opens, and does what a choice means (`homePage.tsx`).
//
// WHAT IT COSTS, counted by `Home.test.tsx` and never by the clock: a store that changes one connection draws that connection's row and no other, because a row is `memo`ised on plain data that is the same object for as long as the connection is the same
// (`homeModel.ts` keeps it so) and on handlers that the host keeps the same. The one thing in it that listens is the tile, which follows the window's visual store for its own connection's key (`Avatar`).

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
  /** It can be disconnected (`canDisconnect`): its menu offers it. */
  readonly runs?: boolean | undefined;
  /** Its login was refused, or is not done yet: what the button beside the row says. It signs in, and opens nothing. */
  readonly signIn?: string | undefined;
  /** Its environment. A label: nothing asks or blocks because of it. */
  readonly environment?: Environment | undefined;
  /** It cannot be opened now, and `word` says why. */
  readonly closed?: boolean | undefined;
  /** It can be taken off Home: its app does not list it. */
  readonly removable?: boolean | undefined;
  readonly favourite?: boolean | undefined;
  /** When a person opened it last, in words. */
  readonly opened?: string | undefined;
  /** What else it is found by: the name that its source gave it, its tags (a line each), and where it is. */
  readonly source?: string | undefined;
  readonly tags?: string | undefined;
  readonly provider?: string | undefined;
  readonly account?: string | undefined;
  readonly region?: string | undefined;
  /** Why it stands where it does, where nothing else in its row says it. Before its details. */
  readonly why?: string | undefined;
};

/** A list of connections in the host's order. `waiting` and `unlisted` count those of which nobody knows the name: their app has not listed them yet, or does not. */
export type HomeShelf = {
  readonly rows: readonly HomeConnectionRow[];
  readonly waiting: number;
  readonly unlisted: number;
  /** Its heading is closed. */
  readonly closed?: boolean | undefined;
};

/** A folder. `count` is how many connections are in it, and absent where nobody knows. `note` says what is not known of its rule. */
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
  readonly count?: number | undefined;
  readonly note?: string | undefined;
  /** A rule adds connections to it. */
  readonly ruled?: boolean | undefined;
  /** The person wrote a note on it. */
  readonly noted?: boolean | undefined;
};

/** The connections of which the same is said: of their environment, their account or their region. */
export type HomeSorted = HomeShelf & {
  readonly id: string;
  readonly by: SortedBy;
  readonly name: string;
  readonly text?: string | undefined;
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
    | 'by'
    | 'favourites'
    | 'folders'
    | 'loose'
    | 'sorted'
    | 'offers'
    | 'untold'
    | 'recent'
    | 'groups'
    | 'notes'
  >;
  /**
   * What the host knows of the connections: `loading` while it has not read them yet (the section says so, and is busy), `failed` when it could not (the section says so and offers a Retry); the rows, when there are any, stay.
   * `ready` otherwise, and `absent` in a window that has none, which then has no list.
   */
  readonly connections: 'loading' | 'ready' | 'failed' | 'absent';
  /** The names of the plugins whose first list is still being read: the section says so beside what it has, and the page does not wait for them. */
  readonly reading?: string | undefined;
  /**
   * The menu a connection's row opens (the id `useMenu` gave the host's definition): each row is made a context trigger of it, keyed by its record, so a right click, the Menu key and Shift+F10 open it. Absent: the rows have none. The page
   * draws no menu and decides nothing of what is in it.
   */
  readonly menu?: string | undefined;
  /** The menu of the page as a whole. Absent: it offers nothing. */
  readonly pageMenu?: string | undefined;
  /** The person chose what the connections are grouped by, or closed or opened a heading. */
  readonly onLook: (look: HomeLook) => void;
  /** The person asked for the note of a folder. */
  readonly onNote?: ((folder: HomeFolder) => void) | undefined;
  /** Absent: no row can be ticked. */
  readonly selection?: HomeSelection | undefined;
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
  /** What waits for the person, each with its one press. */
  readonly needs?: readonly Need[] | undefined;
  readonly onNeed?: ((need: Need) => void) | undefined;
  /** Puts one away until it is another. */
  readonly onDismiss?: ((need: Need) => void) | undefined;
  /** The change of many connections that is under way, in words, once it takes long. */
  readonly underWay?: string | undefined;
  /** What became of one that waits no longer. */
  readonly endOf?: ((need: Need) => string) | undefined;
  /** The host's parts that come after the page is drawn: what was left open and what resolved. They stand last, so that nothing that is there leaves its place. */
  readonly late?: readonly HomePart[] | undefined;
  /** Signs in to a connection whose login was refused, its plugin and its key. Absent: no row offers it. */
  readonly onSignIn?: ((plugin: string, key: string) => void) | undefined;
  /** The button beside a connection whose start is under way. Absent: no row has it. */
  readonly onCancel?: ((plugin: string, key: string) => void) | undefined;
};

/** The connections that are ticked, by the ids of their rows, and what is done with all of them. */
export type HomeSelection = {
  readonly selected: ReadonlySet<string>;
  readonly onSelect: (ids: readonly string[], on: boolean) => void;
  readonly onClear: () => void;
  /** Which connections are to be seen now. Keep one function. */
  readonly onShown: (ids: ReadonlySet<string>) => void;
  /** The commands for what is ticked, for the foot of the list. */
  readonly actions: readonly CollectionFooterAction[];
  /** Takes the row, or what is ticked with it, out of the folder that it stands in. Absent: it cannot be taken out. */
  readonly onTakeOut?: ((row: HomeConnectionRow, folder: string) => void) | undefined;
};

/** What a row that is given no menu is made a trigger by: nothing. */
const NO_TRIGGER = {};

type PluginsProps = {
  readonly entries: readonly HomeEntry[];
  readonly onOpen: HomeProps['onOpenPlugin'];
};

/** The plugins that can be opened: one native button each, in a roving list (one Tab stop, the arrows, Home and End move the focus). The state word, when there is one, follows the name on its baseline. */
const Plugins = memo(function Plugins({ entries, onOpen }: PluginsProps) {
  return (
    <section aria-label="Plugins you can open">
      <SectionCard title="Plugins you can open">
        <RovingGroup label="Plugins you can open" kind="column" gap={2}>
          {entries.map((entry) => (
            <button
              key={entry.id}
              type="button"
              className={styles.row}
              data-home-part="plugin"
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
  readonly onCancel: HomeProps['onCancel'];
  readonly menu: string | undefined;
  readonly onOpen: HomeProps['onOpenConnection'];
};

/**
 * One connection opened last: ONE native button, never an interactive element inside another: its tile, and beside it its name, which has a line to itself, and below it the state, the word of its environment and the plugin's secondary text in the muted caption (the host's reason for the
 * last failed start takes that place). What it needs of the person stands in the list and under Needs you, with its press. A line that is cut says its whole text when it is pointed at (`data-ov-clip`).
 * The row is named by its text, the spaces between its parts standing where a flex container draws none. A start under way is `aria-busy`, and a press on it does nothing; neither does one on a connection that cannot be opened now, which says so, and has its menu all the same. With a menu it is a
 * context trigger of it, by its record.
 *
 * It is `memo`ised, and it is a function of its props alone: no hook of its own. It is drawn again only when its row is another object, which the host makes it only when the connection changed, or when its handlers or menu changed.
 */
const ConnectionRow = memo(function ConnectionRow({ row, menu, onOpen, onCancel }: RowProps) {
  const busy = row.busy === true;
  const closed = row.closed === true;
  const secondary = [row.app, saidOf(row)].filter(Boolean).join(' · ');
  const opens = (
    <button
      type="button"
      className={styles.row}
      aria-busy={busy ? 'true' : undefined}
      aria-disabled={closed ? 'true' : undefined}
      data-home-part="connection"
      data-home-plugin={row.plugin}
      {...(menu === undefined
        ? NO_TRIGGER
        : { ...menuTrigger(menu, row.id, 'context'), 'data-ov-menu-label': `${row.name} actions` })}
      onClick={(event) => {
        // A start under way is not started again: the row's state says so, in the host's words.
        if (!busy && !closed) {
          onOpen(row.plugin, row.key, event);
        }
      }}
    >
      <Avatar identity={row.identity} size={20} />
      <span className={styles.text}>
        <ConnectionName row={row} variant="title" />{' '}
        <span className={styles.below}>
          <StateOf row={row} />{' '}
          {row.environment === undefined ? null : (
            <>
              <EnvironmentMark environment={row.environment} />{' '}
            </>
          )}
          <span className={styles.line} data-ov-clip="">
            <Text variant="caption" tone="muted">
              {secondary}
            </Text>
          </span>
        </span>
      </span>
    </button>
  );
  // A button cannot hold another, so it stands beside the row. The row stays the same element whether it has one or not, and keeps the focus.
  return (
    <div className={busy ? styles.signIn : undefined}>
      {opens}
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

/** What could not be read of what the person organized. */
function Notes({
  notes,
  unread,
  onReadAgain,
}: Pick<HomeProps['model'], 'notes'> & Pick<HomeProps, 'unread' | 'onReadAgain'>) {
  return notes.length === 0 && unread !== true ? null : (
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
  );
}

const FIELD = '[data-page-entry]';

/** A printable character typed on a connection or a heading goes to the field, and so does a Backspace, which is where they were meant to go: the focus moves there during the key's own event, so the browser enters the character in the field. Space is the row's
 * own, a chord is somebody's shortcut, and a key that is not a character (an arrow, Enter, Tab) is the list's. */
function typeIntoField(event: KeyboardEvent<HTMLElement>): void {
  if (
    event.defaultPrevented ||
    event.nativeEvent.isComposing ||
    event.ctrlKey ||
    event.metaKey ||
    event.altKey ||
    event.key === ' ' ||
    !([...event.key].length === 1 || event.key === 'Backspace')
  ) {
    return;
  }

  if (
    event.target instanceof Element &&
    event.target.matches('[data-home-part="connection"], tr')
  ) {
    event.currentTarget.querySelector<HTMLElement>(FIELD)?.focus();
  }
}

/** What had the focus may leave the page with it, and nothing beside it took it: it goes to the field then, and never to the top of the window. The table keeps it in itself while it has a row. */
function useKeptFocus(
  page: RefObject<HTMLElement | null>,
): (event: FocusEvent<HTMLElement>) => void {
  const kept = useRef<HTMLElement>(undefined);
  useLayoutEffect(() => {
    if (kept.current?.isConnected === false) {
      kept.current = undefined;
      if (document.activeElement === document.body) {
        page.current?.querySelector<HTMLElement>(FIELD)?.focus();
      }
    }
  });
  return (event) => {
    kept.current = event.target;
  };
}

/**
 * The Home page: the list of every connection, and beside it, where there is room, the parts that say what was done last and what waits. Its title is for assistive technology: the tab and the window say it to the eye.
 */
export function Home({
  entries,
  model,
  menu,
  announcement,
  onOpenPlugin,
  onAddPlugin,
  onOpenConnection,
  onSignIn,
  onCancel,
  unread,
  onReadAgain,
  needs = NO_NEEDS,
  onNeed,
  onDismiss,
  endOf = () => 'Gone',
  late = [],
  ...list
}: HomeProps) {
  const page = useRef<HTMLDivElement>(null);
  const keepFocus = useKeptFocus(page);
  const { recent, notes } = model;
  const [isPointed, setPointed] = useState(false);
  const point = (isOver: boolean): void => {
    if (isOver !== isPointed) {
      setPointed(isOver);
    }
  };

  // A page that is hidden is not told that the pointer left it.
  const { wide, gone, scale, own, snug } = useRoom(page, () => {
    point(false);
  });
  const [dismissed, setDismissed] = useState<Need>();
  const waiting = useStandingNeeds(needs, isPointed, (need) =>
    need.id === dismissed?.id ? DISMISSED : endOf(need),
  );
  // It is said of the line that left then, and not of one that comes back and leaves again.
  if (dismissed !== undefined && !needs.some(({ id }) => id === dismissed.id)) {
    setDismissed(undefined);
  }

  const row = { menu, onOpen: onOpenConnection, onCancel };
  // One that comes late stands after those that are there: what a person is about to press keeps its place.
  const parts = useStanding(
    [
      ...(waiting.lines.length === 0
        ? []
        : [
            {
              id: NEEDS_YOU,
              title: 'Needs you',
              count: waiting.count,
              body: (
                <NeedsYou
                  needs={waiting}
                  onAct={(need) => {
                    onNeed?.(need);
                  }}
                  onDismiss={
                    onDismiss === undefined
                      ? undefined
                      : (need) => {
                          setDismissed(need);
                          onDismiss(need);
                        }
                  }
                />
              ),
            },
          ]),
      ...(recent.length === 0
        ? []
        : [
            {
              id: 'host/recent',
              title: 'Recent',
              body: (
                <section aria-label="Recent">
                  <SectionCard title="Recent">
                    <RovingGroup label="Recent connections" kind="column" gap={2}>
                      {recent.map((one) => (
                        <ConnectionRow key={one.id} row={one} {...row} />
                      ))}
                    </RovingGroup>
                  </SectionCard>
                </section>
              ),
            },
          ]),
      ...(entries.length === 0
        ? []
        : [
            {
              id: 'host/plugins',
              title: 'Plugins you can open',
              face: 'Plugins',
              body: <Plugins entries={entries} onOpen={onOpenPlugin} />,
            },
          ]),
      ...late,
    ],
    isPointed,
  );
  const isListed = list.connections !== 'absent';
  const aside = wide && isListed && parts.length > 0;
  // With no plugin and nothing of one there is nothing to search or to list: the way to the first plugin is the page.
  const isFirst =
    onAddPlugin !== undefined &&
    (list.connections === 'ready' || !isListed) &&
    unread !== true &&
    parts.length + notes.length + model.groups.length + model.folders.length === 0;
  return (
    <section
      ref={page}
      className={styles.home}
      data-ov-inset=""
      aria-label="Home"
      data-home-part="page"
      onKeyDown={typeIntoField}
      onFocus={keepFocus}
      onPointerOver={({ target }: PointerEvent) => {
        point(target instanceof Element && target.closest(PARTS) !== null);
      }}
      onPointerLeave={() => {
        point(false);
      }}
    >
      {isListed && !isFirst ? null : (
        <h1 className={styles.said} tabIndex={-1}>
          Home
        </h1>
      )}
      {onAddPlugin === undefined ? null : isFirst ? (
        <Middle>
          <AddPlugin onBrowse={onAddPlugin} />
        </Middle>
      ) : (
        <AddPlugin onBrowse={onAddPlugin} />
      )}
      {isFirst ? null : (
        <div className={styles.grid} data-aside={aside ? '' : undefined}>
          <div className={styles.main} data-home-part="main">
            {isListed ? (
              // The line of its lane is where every list has it. The tab says the name.
              <PageLineProvider said="Home">
                <HomeList
                  model={model}
                  gone={gone}
                  scale={scale}
                  own={own}
                  snug={snug}
                  menu={menu}
                  parts={wide ? NO_PARTS : parts}
                  onOpenPlugin={onOpenPlugin}
                  onOpenConnection={onOpenConnection}
                  onSignIn={onSignIn}
                  onCancel={onCancel}
                  {...list}
                />
              </PageLineProvider>
            ) : (
              <PartsColumn parts={parts} />
            )}
            <Notes notes={notes} unread={unread} onReadAgain={onReadAgain} />
          </div>
          {aside ? (
            <div className={styles.side} data-home-part="side" data-ov-scrolls="view">
              <PartsColumn parts={parts} />
            </div>
          ) : null}
        </div>
      )}
      {/* The page's one live region: there from the first render and empty until something is told (one that appears with its text is not reliably announced). It carries `aria-live` and no role, so that a page that has a status of its own is found by that role; a sentence told twice in a row is two nodes. */}
      <div
        className={styles.said}
        aria-live="polite"
        aria-atomic="true"
        data-home-part="announcement"
      >
        <span key={announcement?.serial}>{announcement?.text}</span>
      </div>
    </section>
  );
}

const NO_PARTS: readonly HomePart[] = [];
const NO_NEEDS: readonly Need[] = [];
/** Where something that leaves moves what stands below it. */
const PARTS = '[data-home-part="side"], [data-home-part="opened"], [data-home-part="part"]';
