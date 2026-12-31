import {
  createContext,
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IdentityRef } from '../../shared/identityRef';
import { compactAge } from '../../table/age/formatAge';
import { useAge } from '../../table/age/useAge';
import { Avatar } from '../Avatar';
import { Button } from '../Button';
import { Icon, type IconName } from '../Icon';
import { IconButton } from '../IconButton';
import type { LinkTarget } from '../Link';
import type { KindTileTone, TilePlate } from '../KindTile';
import { followedMenu, latestMenuItems } from '../Menu/following';
import { menuTrigger, useMenu, type MenuItem, type MenuSource } from '../Menu';
import { withheldMenuItems } from '../Menu/withheld';
import { PluginIcon } from '../PluginIcon';
import { isBrandMarkId } from '../BrandMark/marks';
import { ResourceGlyph } from '../ResourceGlyph';
import { StaleIndicator } from '../StaleIndicator';
import { Status, type StatusRefinement, type StatusRole } from '../Status';
import { Facts } from './Facts';
import { laneMode } from './lane';
import { HeaderLine, Turn, useLinePlace } from './line';
import line from './line.module.css';
import {
  LAST_GROUP,
  lineItems,
  overflowItems,
  withAdded,
  type LineEntry,
  type OverflowEntry,
} from './overflow';
import type { PageOperation } from './operation';
import styles from './PageHeader.module.css';
import { PageOperationView } from './PageOperation';

/** A command of the header: a native button named by its label, or, with targets, a menu button. */
export type PageHeaderCommand = {
  /** Names the command among the others, stably. An overflow item with the same id is dropped: a menu never repeats a button. */
  readonly id: string;
  /** The verb, in sentence case. It names the button (an icon-only utility is named by it too). */
  readonly label: string;
  readonly onSelect: () => void;
  /** A glyph before the label (the utility is only a glyph: its default is the refresh glyph). */
  readonly icon?: IconName | undefined;
  /** Why the command cannot be used now. The button stays focusable and does nothing; the first reason of a labelled command is also written in the identity line (design 14 P2). */
  readonly disabledReason?: string | undefined;
  /** The reason of a labelled command is its tip and is not written in the identity line: for one that holds for the whole visit and is not what the page is about. */
  readonly tipReason?: boolean | undefined;
  /** The command's own request is in flight: `aria-busy` at once, and the loader after a second. */
  readonly busy?: boolean | undefined;
  /** The danger command alone: it keeps its place and is not there, so that what it was offered for can end and nothing comes under the pointer. */
  readonly gone?: boolean | undefined;
  /**
   * The targets the command can act on, when it acts on one of several: the kit Menu's items, so that a target has its glyph, a state text (`metadata`) and, when it cannot be used, the reason as a `disabled` string (its tip), set in groups
   * and apart by separators as a menu draws them. With at least one item the command is a menu button: its label, a chevron after it, and the window's `MenuHost` opens these items when it is pressed. The press does not call `onSelect`;
   * the chosen target's own `onSelect` runs once the menu has closed. `onSelect` stays: it is what the command does without targets. A command with a `disabledReason` draws the chevron and opens nothing. No `menu`, or an empty one, is the plain
   * button. A secondary command that goes into the overflow menu goes in as a submenu of its targets. The utility is icon-only and does not read it.
   */
  readonly menu?: readonly MenuItem[] | undefined;
};

/** An entry of the overflow menu: one that runs (the kit Menu's action fields: `icon`, `disabled` as a flag or a reason, `destructive`, `onSelect`) or, with `items` and no `onSelect`, one that opens a submenu of the caller's own kit Menu items; with an optional separator before it. */
export type PageHeaderMenuItem = OverflowEntry;

/** The commands of the header, in the one order the design allows (design 12 PH2): they are drawn in this order and no other. */
export type PageHeaderCommands = {
  /** At most one, filled. */
  readonly primary?: PageHeaderCommand | undefined;
  /** At most two are drawn, labelled and bordered; the rest go into the overflow menu. */
  readonly secondary?: readonly PageHeaderCommand[] | undefined;
  /** Bordered, with a red label, never filled; the last of the labelled commands. */
  readonly danger?: PageHeaderCommand | undefined;
  /** One icon-only command, Refresh, before the overflow. */
  readonly utility?: PageHeaderCommand | undefined;
  /** The overflow menu's entries, each one that runs or one that opens a submenu. The trigger is always the last control; with no entry left there is no trigger. */
  readonly menu?: readonly PageHeaderMenuItem[] | undefined;
};

/** One part of the path. The last is the page itself. */
export type PageHeaderCrumb = {
  readonly label: string;
  /** The connection the part names: its tile stands before the words. */
  readonly identity?: IdentityRef | undefined;
  /** Makes the part a link (a native button); a part with nowhere to go is text. */
  readonly onSelect?: (() => void) | undefined;
};

type PageHeaderProgressState = {
  readonly role: 'progress';
  readonly queued?: boolean | undefined;
  readonly motion?: 'auto' | 'still' | undefined;
};
type PageHeaderStaticState = { readonly role: Exclude<StatusRole, 'progress'> };

/** The lifecycle state, first in the identity line: the platform's own word and the role that chooses its glyph (design 13 SR1). */
export type PageHeaderState = {
  readonly label: string;
  readonly refinement?: StatusRefinement | undefined;
} & (PageHeaderProgressState | PageHeaderStaticState);

/** A fact of the identity line: its text, optionally a glyph before it and a Copy button after it. */
export type PageHeaderFact = {
  /** Names the fact whatever its text and target say: a linked fact keeps its link, and the focus on it, by this (without one, by its target). Unique among the facts, and never given to a fact that means something else: an open menu of facts follows it. */
  readonly id?: string | undefined;
  readonly text: string;
  /** An identifier or another run in the code face. */
  readonly mono?: boolean | undefined;
  readonly icon?: IconName | undefined;
  /** Makes the text a link (the kit's `Link`), for a count that leads to what it counts. It is as high as the text. Such a fact is not one of the four: every one is drawn, and they come after the others. */
  readonly to?: LinkTarget | undefined;
  /** The connection the fact names: its tile stands in place of `icon`. */
  readonly identity?: IdentityRef | undefined;
  /** A Copy button named "Copy <label>", whole when the text is cut. The caller copies: the kit reaches no clipboard. */
  readonly copy?: { readonly label: string; readonly onCopy: () => void } | undefined;
};

export type PageHeaderProps = {
  /** The page's title: its one h1 (level 1). A header with no title is refused: a page with no h1 is a defect (design 12 PH1). */
  readonly title: string;
  /** A muted secondary run in the same heading ("checkout"). */
  readonly subtitle?: string | undefined;
  /** 1 for a page; 2 to 4 only for a specimen, because a page has exactly one h1. */
  readonly level?: 1 | 2 | 3 | 4 | undefined;
  /** The back path: a breadcrumb above the title. */
  readonly path?: readonly PageHeaderCrumb[] | undefined;
  /**
   * The tile of the page's kind, before the title: it differs by kind (design 13 GL1). It is 32 px and stands beside the title and the identity line both when the header has an identity line (a state, a fact, a reason or a note), and the
   * 20 px glyph beside the title when it has none. `visual` and `type` are the keys of the object's and its type's resolved visuals (`ResourceGlyph`); the glyph and tone are the fallback, and the tile's geometry never changes with them.
   * A page's header (level 1) that names none takes the one of the `PageTileProvider` it is under, which says nothing to a screen reader beside the title.
   */
  readonly tile?:
    | {
        readonly icon: IconName;
        readonly tone?: KindTileTone | undefined;
        readonly visual?: string | undefined;
        readonly type?: string | undefined;
        /** The glyph stays as a mark in the corner once the object's own visual takes its place (`ResourceGlyph`): for a page whose glyph says what is done with the object, `accent` as for an upgrade or `danger` as for an uninstall. */
        readonly marked?: boolean | TilePlate | undefined;
        /** The id of the brand the page's object is the product of (`BRAND_MARK_IDS`): its mark is drawn in the tile's place. An id the kit has no mark for is no brand. */
        readonly brand?: string | undefined;
        /** A mark the kit does not hold, as a path on the window's own origin: drawn in the tile's place, before `brand`. An image that cannot be loaded leaves the glyph. */
        readonly image?: string | undefined;
      }
    | undefined;
  /** The connection the page is about: its tile stands in place of `tile`, 40 px beside a title with an identity line and 20 px beside a title alone. */
  readonly identity?: IdentityRef | undefined;
  /**
   * What tells the page's object from another of the same name, in a person's words (the name of the place it is from), for a page whose address says it by an id. The header draws nothing of it: the tab says it where two tabs would read alike,
   * and never in its title. A page's header (level 1) says it to the `PageTileProvider` it is under. Absent: the tab says what the address says, or what a header of this page said before; `''` takes that back.
   */
  readonly qualifier?: string | undefined;
  /** The lifecycle state, first in the identity line. */
  readonly state?: PageHeaderState | undefined;
  /** The facts after the state: at most four that only say (an id, a kind, a group, an age), more are not drawn; then every one with `to`. Linked ones that do not fit the line are in one `+n` menu. */
  readonly facts?: readonly PageHeaderFact[] | undefined;
  /** One plain muted line instead of facts (a flow's "Name and group · step 1 of 3"). */
  readonly note?: string | undefined;
  readonly commands?: PageHeaderCommands | undefined;
  /**
   * Change when open command menus belong to a retired scope, or to another object. Dismisses them without remounting the header. While it (and the title) stay, an open command menu stays through new commands: its items are redrawn in place,
   * and one that is chosen runs what the header was last given.
   */
  readonly menuRevision?: string | undefined;
  /**
   * An item was chosen in an open command menu that the commands no longer offer, or offer as unavailable: nothing was done. The header says nothing itself, so a page that does not pass this refuses the choice without a word: pass it, and
   * tell the person that nothing was done.
   */
  readonly onMenuRefused?: (() => void) | undefined;
  /**
   * What a caller adds to the overflow menu: after every item of the header's own and behind one separator, so that it can neither reorder nor remove them. `present` is known while the header renders and says that `items` has something to add, so that a
   * header with no item of its own still draws its trigger for these alone. `items` is called each time the menu opens, with the header's own items to read (a label not to repeat), and answers the items to add or a source of them that keeps the open menu current.
   * Its `data-*` go to the trigger (a probe, an overlay of the places a menu can be extended) and never replace the trigger's own.
   */
  readonly extendMenu?:
    | ({
        readonly present: boolean;
        readonly items: (own: readonly MenuItem[]) => readonly MenuItem[] | MenuSource;
      } & DataAttributes)
    | undefined;
  /**
   * The operation slot. Absent: there is no slot. `null`: the slot, at rest: no width and no line of its own, the anchor at the end of the identity
   * line (of the title row when the header has none). A record: its presenter shows in the slot, 360 px wide (480 px from 1000 px of page width), and
   * nothing below the header moves when it starts, ends, fails, retries or clears.
   */
  readonly operation?: PageOperation | null | undefined;
  /** When what the page shows was read, in epoch milliseconds, where nothing keeps it current: the header says how long ago. */
  readonly readAt?: number | undefined;
  /**
   * Set while the page shows nothing of what it reads: the header then says no time of it (`PageLiveProvider`'s `asOf`). `true`, where a failure stands in the body, offers no choice of live values either; `'loading'`,
   * where the first read is under way, keeps the choice, so that it does not come and go with every page that opens.
   */
  readonly unread?: boolean | 'loading' | undefined;
  /**
   * Set while what the page shows may be out of date: the page keeps showing its rows and says so with `StaleIndicator`, the warning glyph alone, first in the lane (last in one that has dropped under the title), so that its coming moves no command; Refresh is how the person asks again. The mark appears once `stale` has stayed set for `graceMs`
   * (`STALE_GRACE_MS` when absent) and goes with it, so a change that is current again within the grace is never seen. `label` is its accessible name and its tip: what may be out of date and what to do about it.
   * The lane's mode is decided without the mark, in its grace and after it, so that it does not change when the mark comes and goes (a Refresh would move the header at every narrow width): where the lane is full, the mark takes its 28 px from the title, which clips. From the moment `stale` is
   * set the labelled commands and the overflow entries are unavailable for `label`: they act on what may be out of date, and they keep their place and their face, so nothing moves when they go or come back. That reason is the mark's to say, so it is not written in the identity line,
   * where a line that came and went with it would move the page. Refresh is the page's own and is left as it is given.
   */
  readonly stale?: { readonly label: string; readonly graceMs?: number | undefined } | undefined;
  /** Names the group of commands; "<title> commands" when it is not given. */
  readonly label?: string | undefined;
} & DataAttributes;

const MAX_SECONDARY = 2;
const MAX_FACTS = 4;

type OnPageSaid = (value: string | undefined, before: string | undefined) => void;
const PageTile = createContext<PageHeaderProps['tile']>(undefined);
const PageVisual = createContext<OnPageSaid | undefined>(undefined);
const PageQualifier = createContext<OnPageSaid | undefined>(undefined);

/** Tells what a page's header says of itself, with what this header said before. One that never said anything tells nothing, and one that goes takes nothing back. */
function useSaid(tell: OnPageSaid | undefined, value: string | undefined): void {
  const before = useRef<string>(undefined);
  useLayoutEffect(() => {
    if (value !== undefined || before.current !== undefined) {
      tell?.(value, before.current);
      before.current = value;
    }
  }, [tell, value]);
}

/** Gives a page's header the tile of the page it is drawn on, for a header that names none: the host gives the glyph of the page's tab. `onVisual` is told the visual of the tile that a page's header (level 1) names itself, so that the tab can draw it too, with the one that this header named before. A header that never named one says nothing, and one that goes takes nothing back: a page is hidden while its tab is not on screen. `onQualifier` is told the header's `qualifier` in the same way. */
export function PageTileProvider({
  tile,
  onVisual,
  onQualifier,
  children,
}: {
  readonly tile: PageHeaderProps['tile'];
  readonly onVisual?: OnPageSaid | undefined;
  readonly onQualifier?: OnPageSaid | undefined;
  readonly children?: ReactNode;
}) {
  return (
    <PageTile value={tile}>
      <PageVisual value={onVisual}>
        <PageQualifier value={onQualifier}>{children}</PageQualifier>
      </PageVisual>
    </PageTile>
  );
}

/** The person's choice of how live what a page shows is, as a header offers it: one control before Refresh, which opens the choices. */
export type PageLiveChoice = {
  /** What is chosen ("Live metrics"): the control's tip and the group's name in its menu. */
  readonly label: string;
  /** The id of the option that holds. */
  readonly value: string;
  /** `face` is the word on the control while the option holds; `label` names it in the menu. */
  readonly options: ReadonlyArray<{
    readonly id: string;
    readonly label: string;
    readonly face: string;
  }>;
  readonly onChange: (id: string) => void;
  /** The header's Refresh was pressed: a person asks for the values, whatever holds. */
  readonly onRefresh?: (() => void) | undefined;
};

const PageLive = createContext<PageLiveChoice | undefined>(undefined);
const PageAsOf = createContext<string | undefined>(undefined);

/**
 * Offers a choice on the header of the page below. A host gives it to the pages that show live values, and `undefined` to the others. `asOf` is given while what the page shows is old
 * because its server does not answer ("As of 05:56"): it stands where the header says that it is live, so that a page is never said to be live then.
 */
export function PageLiveProvider({
  choice,
  asOf,
  children,
}: {
  readonly choice: PageLiveChoice | undefined;
  readonly asOf?: string | undefined;
  readonly children?: ReactNode;
}) {
  return (
    <PageLive value={choice}>
      <PageAsOf value={asOf}>{children}</PageAsOf>
    </PageLive>
  );
}

/** The control of the choice: a quiet button that says what holds and opens the choices. */
function Live({
  choice,
  asOf,
  glyph = false,
}: {
  readonly choice: PageLiveChoice;
  readonly asOf: string | undefined;
  /** The glyph alone, whose name and tip say what holds: in a line, where each word takes room from the search. */
  readonly glyph?: boolean | undefined;
}) {
  const { label, value, options, onChange } = choice;
  const held = options.find((option) => option.id === value);
  const id = useMenu(
    () => [
      {
        kind: 'radio',
        id: 'live',
        label,
        value,
        options: options.map((option) => ({ id: option.id, label: option.label })),
        onChange,
      },
    ],
    value,
  );
  const said = `${label}: ${held?.label ?? value}`;
  return glyph && asOf === undefined ? (
    <IconButton
      {...dataAttributes(menuTrigger(id))}
      variant="ghost"
      icon="clock"
      label={said}
      data-ov-tip={said}
      aria-haspopup="menu"
    />
  ) : (
    <Button
      {...dataAttributes(menuTrigger(id))}
      variant="ghost"
      icon="clock"
      data-ov-tip={
        asOf === undefined ? said : 'The server does not answer. This is the last that was read.'
      }
      aria-haspopup="menu"
    >
      {asOf ?? held?.face ?? value}
    </Button>
  );
}

type OverflowProps = {
  readonly title: string;
  readonly entries: readonly LineEntry[];
  readonly visible: ReadonlySet<string>;
  readonly extend: PageHeaderProps['extendMenu'];
  readonly menuRevision: PageHeaderProps['menuRevision'];
  readonly onRefused: PageHeaderProps['onMenuRefused'];
  readonly onOpen: (open: boolean) => void;
  /** The menu holds every command that is no button of the line: what is added stands before those that destroy. */
  readonly whole?: boolean | undefined;
};

type CommandMenu = {
  /** The items as the header is given them now. */
  readonly build: () => readonly MenuItem[];
  readonly onRefused: PageHeaderProps['onMenuRefused'];
  readonly onOpen: (open: boolean) => void;
  readonly added?: ((own: readonly MenuItem[]) => readonly MenuItem[] | MenuSource) | undefined;
};

/** Register a command menu that stays open through newer commands, until `revision` changes. */
function useCommandMenu(menu: CommandMenu, revision: string): string {
  const latest = useRef(menu);
  const opening = useRef<(() => void) | undefined>(undefined);
  useLayoutEffect(() => {
    latest.current = menu;
    opening.current?.();
  });
  return useMenu(() => {
    const now = () => latest.current.build();
    const bound = () => latestMenuItems(now(), now, () => latest.current.onRefused?.());
    const { added } = latest.current;
    const own = bound();
    return followedMenu(added === undefined ? own : added(own), ({ restate }) => {
      const say = () => {
        restate(bound());
      };

      opening.current = say;
      latest.current.onOpen(true);
      say();
      return () => {
        if (opening.current === say) {
          opening.current = undefined;
          latest.current.onOpen(false);
        }
      };
    });
  }, revision);
}

/** Overflow registers its own commands; the window's menu host opens and draws them. */
function Overflow({
  title,
  entries,
  visible,
  extend,
  menuRevision,
  onRefused,
  onOpen,
  whole = false,
}: OverflowProps) {
  const name = `More actions for ${title}`;
  const id = useCommandMenu(
    {
      // What is chosen was found in these entries just now (`latestMenuItems`), so it is one of them.
      build: () =>
        (whole ? lineItems : overflowItems)(entries, visible, (key) => {
          entries.find((candidate) => candidate.id === key)?.onSelect?.();
        }),
      onRefused,
      onOpen,
      added:
        extend?.present === true
          ? (own) => withAdded(own, extend.items(own), whole ? LAST_GROUP : undefined)
          : undefined,
    },
    JSON.stringify([title, menuRevision, extend?.present === true]),
  );
  return (
    <IconButton
      {...dataAttributes(extend ?? {})}
      icon="ellipsis"
      label={name}
      data-ov-tip={name}
      data-ov-menu-label={`Actions for ${title}`}
      {...menuTrigger(id)}
    />
  );
}

/** Whether a command acts on one of several targets: it has items to choose from. */
const hasTargets = (
  command: PageHeaderCommand,
): command is PageHeaderCommand & { readonly menu: readonly MenuItem[] } =>
  command.menu !== undefined && command.menu.length > 0;

const NO_TARGETS: readonly MenuItem[] = [];

/** A labelled command. With targets it is a menu button: it registers its items with the window's menu host and opens them as a dropdown instead of running. */
function Labelled({
  command,
  variant,
  tone,
  menuRevision,
  onRefused,
}: {
  readonly command: PageHeaderCommand;
  readonly variant: 'primary' | 'secondary';
  readonly tone?: 'danger';
  readonly menuRevision: PageHeaderProps['menuRevision'];
  readonly onRefused: PageHeaderProps['onMenuRefused'];
}) {
  const targets = hasTargets(command) ? command.menu : undefined;
  const [open, setOpen] = useState(false);
  // An empty reason is no reason, as the button reads it.
  const reason = command.disabledReason?.trim() === '' ? undefined : command.disabledReason;
  // A reason takes the menu away and keeps the face: the button does nothing, as any command that cannot be used. A menu that is open stays, with its targets unavailable for the reason, and the button takes its reason once the menu is gone.
  const opens = open || (targets !== undefined && reason === undefined);
  const id = useCommandMenu(
    {
      build: () =>
        reason === undefined
          ? (targets ?? NO_TARGETS)
          : withheldMenuItems(targets ?? NO_TARGETS, reason),
      onRefused,
      onOpen: setOpen,
    },
    JSON.stringify([command.label, menuRevision]),
  );
  return (
    <Button
      {...dataAttributes(opens ? menuTrigger(id) : {})}
      variant={variant}
      tone={tone}
      icon={command.icon}
      chevron={targets !== undefined}
      busy={command.busy}
      // The window's menu host ends a menu whose trigger cannot be used.
      disabledReason={open ? undefined : command.disabledReason}
      data-ov-tip={command.tipReason === true ? reason : undefined}
      aria-haspopup={opens ? 'menu' : undefined}
      onClick={opens ? undefined : command.onSelect}
    >
      {command.label}
    </Button>
  );
}

/** The first reason a labelled command cannot be used: it is written in the identity line. The utility's is not: it would add a line when it comes and goes. */
function firstReason(commands: ReadonlyArray<PageHeaderCommand | undefined>): string | undefined {
  for (const command of commands) {
    const reason = command?.tipReason === true ? undefined : command?.disabledReason?.trim();
    if (reason !== undefined && reason !== '') {
      return reason;
    }
  }

  return undefined;
}

const HEADINGS = ['h1', 'h2', 'h3', 'h4'] as const;

/**
 * The header of a page (design 12 PH1 to PH3; the mock's `H.pageHeader`): a breadcrumb, a row with the kind tile, the one h1 and the commands,
 * and one identity line that holds the state, at most four facts, the first reason a command cannot be used and the operation slot. The commands
 * are in one fixed order, the stale mark when the page is stale, primary, at most two secondaries, danger, the Refresh utility, the overflow menu last; the identity line is one 28 px
 * line that never wraps, directly under the title, and the tile stands beside the two of them. Overflow commands, and the commands that have targets, use the window's `MenuHost`. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Page structure
 * @icon heading
 */
/** How long ago what the page shows was read, for a page that nothing keeps current. Its words move by themselves, by the clock of the ages. */
function ReadMark({ at }: { readonly at: number }) {
  return (
    <span className={styles.read} data-ov-part="read">{`Read ${useAge(at, compactAge)} ago`}</span>
  );
}

export function PageHeader({
  title,
  subtitle,
  level = 1,
  path,
  tile: named,
  identity: whose,
  qualifier,
  state,
  facts,
  note,
  commands,
  menuRevision,
  extendMenu,
  onMenuRefused,
  operation,
  stale,
  readAt,
  unread = false,
  label,
  ...rest
}: PageHeaderProps) {
  const inherited = useContext(PageTile);
  const offered = useContext(PageLive);
  const live = level === 1 && unread !== true ? offered : undefined;
  const old = useContext(PageAsOf);
  const asOf = level === 1 && !unread ? old : undefined;
  const tile = named ?? (level === 1 ? inherited : undefined);
  useSaid(useContext(PageVisual), level === 1 ? named?.visual : undefined);
  useSaid(useContext(PageQualifier), level === 1 ? qualifier : undefined);
  if (title.trim() === '') {
    throw new TypeError('PageHeader needs a title: a page with no h1 is a defect');
  }

  const place = useLinePlace(level);
  const Heading = HEADINGS[level - 1] ?? 'h1';
  // An open overflow menu keeps its trigger, also while a newer version of the page has nothing for it.
  const [overflowOpen, setOverflowOpen] = useState(false);
  // Whether the commands had the focus as the work took their place in the line, or the other way round.
  const passed = useRef(false);

  const primary = commands?.primary;
  const danger = commands?.danger;
  const utility = commands?.utility;
  const secondary = commands?.secondary ?? [];
  // In a line only the primary command and the utility are buttons.
  const drawn = place === undefined ? secondary.slice(0, MAX_SECONDARY) : [];
  const visible = new Set(
    [primary, ...drawn, place === undefined ? danger : undefined, utility].flatMap((command) =>
      command === undefined ? [] : [command.id],
    ),
  );
  // While the page is stale nothing it offers acts on current data: the labelled commands and the overflow entries stay where they are, unavailable for the mark's label.
  const held = stale?.label;
  const holding = (command: PageHeaderCommand): PageHeaderCommand =>
    held === undefined ? command : { ...command, disabledReason: held };
  const entryOf = (command: PageHeaderCommand): OverflowEntry =>
    hasTargets(command)
      ? {
          id: command.id,
          label: command.label,
          icon: command.icon,
          items: command.menu,
          disabled: held ?? command.disabledReason,
        }
      : {
          id: command.id,
          label: command.label,
          icon: command.icon,
          onSelect: command.onSelect,
          disabled: held ?? command.disabledReason,
        };
  const moved = secondary.slice(drawn.length).map(entryOf);
  const entries = [
    ...moved,
    ...(held === undefined
      ? (commands?.menu ?? [])
      : (commands?.menu ?? []).map((entry): OverflowEntry => ({ ...entry, disabled: held }))),
  ];
  const hasOverflow = entries.some((entry) => !visible.has(entry.id));
  const hasMenu = hasOverflow || extendMenu?.present === true || overflowOpen;

  const labelled = [primary, ...drawn, danger].flatMap((command) =>
    command === undefined ? [] : [command],
  );
  const icons = (utility === undefined ? 0 : 1) + (hasMenu ? 1 : 0);
  // The mark is not counted in the mode (see `stale`); a lane that holds it alone is still a lane.
  const hasLane =
    labelled.length + icons > 0 ||
    readAt !== undefined ||
    stale !== undefined ||
    live !== undefined ||
    asOf !== undefined;
  const liveFace = live?.options.find((option) => option.id === live.value)?.face;
  // The choice is a short word: with Refresh alone it stays on the title's row.
  const mode =
    labelled.length === 0 && icons === 1
      ? 'icon-only'
      : laneMode({
          labels: [
            ...labelled.map((command) => command.label),
            ...(liveFace === undefined ? [] : [liveFace]),
          ],
          chevrons: labelled.filter(hasTargets).length,
          icons,
          titleLength: title.length + (subtitle === undefined ? 0 : subtitle.length + 1),
          hasTile: tile !== undefined || whose !== undefined,
        });

  const reason = firstReason([primary, ...drawn, danger?.gone === true ? undefined : danger]);
  const shownFacts = [
    ...(facts ?? []).filter((fact) => fact.to === undefined).slice(0, MAX_FACTS),
    ...(facts ?? []).filter((fact) => fact.to !== undefined),
  ];
  const plainNote = note !== undefined && note.trim() !== '' ? note : undefined;
  const identity = state !== undefined || shownFacts.length > 0 || reason !== undefined;
  // Facts alone are words, and stand close under the title. A chip or a button is as tall as the line.
  const worded =
    state === undefined &&
    reason === undefined &&
    plainNote === undefined &&
    shownFacts.every((fact) => fact.copy === undefined);
  const hasMeta = identity || plainNote !== undefined;
  // With two lines the tile stands beside both, centred on them (32 px); with the title alone it is the 20 px glyph beside it. Whether there is an identity line is known from the props, so it does not change when the object arrives.
  const marked = tile !== undefined || whose !== undefined;
  const tall = marked && hasMeta;
  const declared = operation !== undefined;
  const open = operation !== undefined && operation !== null;
  const slot = declared ? (
    <div className={styles.slot} data-ov-slot="" data-ov-open={open ? '' : undefined}>
      {open ? <PageOperationView operation={operation} /> : null}
    </div>
  ) : null;
  const inLine = declared && identity;
  const inRow = declared && !identity;

  const liveControl =
    live !== undefined ? (
      <Live choice={live} asOf={asOf} glyph={place !== undefined} />
    ) : asOf === undefined ? null : (
      <span className={styles.read} data-ov-part="read">
        {asOf}
      </span>
    );
  const refresh =
    utility === undefined ? null : (
      <IconButton
        icon={utility.icon ?? 'refresh'}
        label={utility.label}
        busy={utility.busy}
        disabledReason={utility.disabledReason}
        onClick={
          live === undefined
            ? utility.onSelect
            : () => {
                live.onRefresh?.();
                utility.onSelect();
              }
        }
        data-ov-tip={utility.label}
      />
    );

  if (place !== undefined) {
    // One that runs stands where the commands are; the end that a person must see stands under the line, and the commands are back.
    const failed = open && (operation.state === 'failed' || operation.state === 'unknown');
    const runs = open && !failed;
    const busy = (command: PageHeaderCommand): string | undefined =>
      command.busy === true ? `${command.label} is running` : undefined;
    const inMenu = (command: PageHeaderCommand): OverflowEntry => {
      const entry = entryOf(command);
      return { ...entry, disabled: busy(command) ?? entry.disabled };
    };
    const buttons = new Set(
      [primary, utility].flatMap((command) => (command === undefined ? [] : [command.id])),
    );
    const named = new Set([...secondary, danger].flatMap((command) => command?.id ?? []));
    const all: LineEntry[] = [
      ...secondary.map(inMenu),
      ...entries.slice(moved.length).filter((entry) => !named.has(entry.id)),
      ...(danger === undefined || danger.gone === true
        ? []
        : [{ ...inMenu(danger), destructive: true as const }]),
    ];
    const more =
      all.some((entry) => !buttons.has(entry.id)) || extendMenu?.present === true || overflowOpen;
    const some =
      runs ||
      more ||
      primary !== undefined ||
      utility !== undefined ||
      readAt !== undefined ||
      stale !== undefined ||
      live !== undefined ||
      asOf !== undefined;
    return (
      <HeaderLine
        place={place}
        attributes={rest}
        title={title}
        subtitle={subtitle}
        note={plainNote}
        path={path}
        state={state}
        facts={shownFacts.length === 0 ? null : <Facts facts={shownFacts} />}
        outcome={failed ? <PageOperationView operation={operation} /> : null}
        end={
          some ? (
            <div className={line.commands} role="group" aria-label={label ?? `${title} commands`}>
              <span className={line.stale}>
                {stale === undefined ? null : (
                  <StaleIndicator
                    label={stale.label}
                    graceMs={stale.graceMs}
                    data-ov-part="stale"
                  />
                )}
              </span>
              {readAt === undefined ? null : <ReadMark at={readAt} />}
              {runs ? (
                <Turn key="work" passedRef={passed} label={operation.title}>
                  <PageOperationView operation={operation} />
                </Turn>
              ) : (
                <Turn key="commands" passedRef={passed}>
                  {primary === undefined ? null : (
                    <Labelled
                      command={{ ...holding(primary), tipReason: true }}
                      variant="primary"
                      menuRevision={menuRevision}
                      onRefused={onMenuRefused}
                    />
                  )}
                  {liveControl}
                </Turn>
              )}
              {refresh}
              {more ? (
                <Overflow
                  title={title}
                  entries={all}
                  visible={buttons}
                  extend={extendMenu}
                  menuRevision={menuRevision}
                  onRefused={onMenuRefused}
                  onOpen={setOverflowOpen}
                  whole
                />
              ) : null}
            </div>
          ) : null
        }
      />
    );
  }

  return (
    <header {...dataAttributes(rest)} className={styles.root} data-ov-lane={mode}>
      {path === undefined || path.length === 0 ? null : (
        <nav className={styles.crumbs} aria-label="Breadcrumb">
          <ol className={styles.crumbList}>
            {path.map((crumb, index) => {
              const last = index === path.length - 1;
              return (
                <li key={`${String(index)}:${crumb.label}`} className={styles.crumb}>
                  {crumb.identity === undefined ? null : (
                    <Avatar identity={crumb.identity} size={16} />
                  )}
                  {last ? (
                    <span aria-current="page">{crumb.label}</span>
                  ) : crumb.onSelect === undefined ? (
                    <span>{crumb.label}</span>
                  ) : (
                    <button
                      type="button"
                      tabIndex={0}
                      className={styles.crumbLink}
                      onClick={crumb.onSelect}
                    >
                      {crumb.label}
                    </button>
                  )}
                  {last ? null : <Icon name="chevron-right" size={12} />}
                </li>
              );
            })}
          </ol>
        </nav>
      )}
      <div
        className={styles.row}
        data-ov-row=""
        data-ov-tile={marked ? (tall ? 'tall' : '') : undefined}
        data-ov-slot-row={inRow ? '' : undefined}
      >
        {whose !== undefined ? (
          <Avatar data-ov-header-tile="" identity={whose} size={tall ? 40 : 20} />
        ) : tile === undefined ? null : tile.image !== undefined || isBrandMarkId(tile.brand) ? (
          // The mark as a plugin's is drawn: the image, else the brand's mark. It is centred in the tile's width. A brand with no mark is the plain tile.
          <PluginIcon
            data-ov-header-tile=""
            src={tile.image}
            brand={tile.brand}
            fallback={tile.icon}
            tone={tile.tone}
            size={tall ? 24 : 16}
          />
        ) : (
          <ResourceGlyph
            data-ov-header-tile=""
            visual={tile.visual}
            type={tile.type}
            fallback={tile.icon}
            tone={tile.tone}
            marked={tile.marked}
            size={tall ? 32 : 20}
            decorative={!named}
            label={[title, subtitle, ...shownFacts.map(({ text }) => text)].join(' ')}
          />
        )}
        <Heading className={styles.title} tabIndex={level === 1 ? -1 : undefined} data-ov-clip="">
          {title}
          {subtitle === undefined ? null : (
            <>
              {' '}
              <span className={styles.subtitle}>{subtitle}</span>
            </>
          )}
        </Heading>
        {hasMeta ? (
          <div
            className={styles.meta}
            data-ov-meta=""
            data-ov-line={identity ? (worded ? 'text' : undefined) : 'plain'}
            data-ov-op={inLine && open ? '' : undefined}
          >
            {state === undefined ? null : (
              <span className={styles.state} data-ov-state-chip="">
                {state.role === 'progress' ? (
                  <Status
                    role="progress"
                    queued={state.queued}
                    refinement={state.refinement}
                    motion={state.motion}
                  >
                    {state.label}
                  </Status>
                ) : (
                  <Status role={state.role} refinement={state.refinement}>
                    {state.label}
                  </Status>
                )}
              </span>
            )}
            {shownFacts.length === 0 ? null : <Facts facts={shownFacts} />}
            {plainNote === undefined ? null : <span className={styles.note}>{plainNote}</span>}
            {reason === undefined ? null : (
              <span className={styles.reason} data-ov-reason="" data-ov-clip="">
                {reason}
              </span>
            )}
            {inLine ? slot : null}
          </div>
        ) : null}
        {inRow ? slot : null}
        {hasLane ? (
          <div className={styles.commands} role="group" aria-label={label ?? `${title} commands`}>
            {/* First in a lane that lies at the trailing edge: its coming and its words move no command. */}
            {readAt === undefined ? null : <ReadMark at={readAt} />}
            {stale === undefined ? null : (
              <StaleIndicator label={stale.label} graceMs={stale.graceMs} data-ov-part="stale" />
            )}
            {primary === undefined ? null : (
              <Labelled
                command={holding(primary)}
                variant="primary"
                menuRevision={menuRevision}
                onRefused={onMenuRefused}
              />
            )}
            {drawn.map((command) => (
              <Labelled
                key={command.id}
                command={holding(command)}
                variant="secondary"
                menuRevision={menuRevision}
                onRefused={onMenuRefused}
              />
            ))}
            {danger === undefined ? null : danger.gone === true ? (
              <span className={styles.gone} aria-hidden="true">
                <Button variant="secondary" icon={danger.icon}>
                  {danger.label}
                </Button>
              </span>
            ) : (
              <Labelled
                command={holding(danger)}
                variant="secondary"
                tone="danger"
                menuRevision={menuRevision}
                onRefused={onMenuRefused}
              />
            )}
            {liveControl}
            {refresh}
            {hasMenu ? (
              <Overflow
                title={title}
                entries={entries}
                visible={visible}
                extend={extendMenu}
                menuRevision={menuRevision}
                onRefused={onMenuRefused}
                onOpen={setOverflowOpen}
              />
            ) : null}
          </div>
        ) : null}
      </div>
    </header>
  );
}
