import type {
  ColumnChooserColumn,
  DataTableLayout,
  IconName,
  MenuItem,
  ScopePickerModel,
  StatusRole,
  TreeNode,
} from '@omniviewdev/kit';
import type {
  ShellAccent,
  ShellRowStatus,
  ShellScopeFace,
  ShellTreeNode,
} from '@omniviewdev/runtime/ui/pages/v1';
import type { ReactNode } from 'react';
import type { ModifierEvent } from './core/tabs';

// What the tab on screen tells the shell about its plugin's frame (decision R11, plan 2.4). Plain data, but for the right region's content and `onClose`. The shell
// reads it and knows nothing of the plugin behind it; a plugin never reaches into the shell's DOM (ch16 S1). Every field is one line
// of the contribution table of ch16 S10; ui-next/shell/README.md lists the limits S10 sets. What a tab is called and where it sits (the tab's title and glyph, the status bar's path)
// is not here: it is the tab model's (core/tabs), which asks the plugin through `Contributions.describe`.

export type ShellSidebar = {
  /** Names the navigation landmark and its tree. */
  readonly label: string;
  /** The title of the sidebar's header. */
  readonly title: string;
  readonly nodes: readonly ShellTreeNode[];
  /** The host's own entries in this sidebar: `group`, the one of its main tree (empty where there is none), is excluded from the ordinary node hook's open groups. `leaves`, in whichever tree, also support middle-button activation. */
  readonly auxiliary?: { readonly group: string; readonly leaves: readonly string[] } | undefined;
  /** The groups open at first. Every ancestor of `current` is open as well. */
  readonly open?: readonly string[];
  /** The entry of the page on screen: selected, and where the tree's tab stop starts. Absent when no entry stands for the page: none is selected. */
  readonly current?: string | undefined;
  /** The colour of the tree's glyphs (the mock's tile colour, one per plugin). Absent: the icon colour of the theme. */
  readonly accent?: ShellAccent | undefined;
  /** More trees under this one, each in a pane the person sizes, closes and opens. Absent: one tree, with no pane around it. Empty: a sidebar whose panes have nothing now, so the main tree stands alone in its pane and stays the same tree when they come. A sidebar that has panes and no `nodes` draws the panes alone. */
  readonly panes?: readonly ShellSidebarPane[] | undefined;
  /** Every tree from the top, by its pane's id, the main one (`MAIN_PANE`) among them. Absent: the main one first, then `panes`. */
  readonly order?: readonly string[] | undefined;
  /** What the person can show, hide and move of this sidebar. Absent: nothing. */
  readonly views?: ShellSidebarViews | undefined;
};

/** The trees of a sidebar as a person arranges them, in the words of the kit's chooser: the ones that are hidden included. */
export type ShellSidebarViews = {
  readonly items: readonly ColumnChooserColumn[];
  readonly layout: DataTableLayout | undefined;
  /** Something the list says of what it does. */
  readonly note?: string | undefined;
  /** The whole next choice. Absent, with `onMove`: a choice cannot be kept now. */
  readonly onChange?: ((next: DataTableLayout) => void) | undefined;
  /** A pane was moved in the sidebar itself: it now stands before another that is drawn, or last. */
  readonly onMove?: ((id: string, before: string | undefined) => void) | undefined;
  /** The list is open. */
  readonly open: boolean;
  readonly onOpen: () => void;
  readonly onClose: () => void;
};

/** One more tree of the sidebar, in a pane of its own. The id of a node is unique in this tree: the shell says the pane with it. */
export type ShellSidebarPane = {
  /** What the window keeps the pane's size and open groups under, with the rail entry. */
  readonly id: string;
  /** The pane's header, the name of its tree and the heading of its flyout. */
  readonly title: string;
  /** Its one item in the collapsed sidebar. */
  readonly icon: IconName;
  readonly visual?: string | undefined;
  /** Muted words after the title, for whose the tree is when it is not the sidebar's own ("from Acme"). */
  readonly note?: string | undefined;
  readonly nodes: readonly ShellTreeNode[];
  /** What asks for the nodes and draws nothing. The shell mounts it while the tree can be seen (the pane is open, or its flyout is), and only then. A pane that has one is there while it has no nodes. */
  readonly source?: ReactNode;
  /** What the window says in the place of a tree that is not there, or under one that is not whole. */
  readonly say?:
    | {
        readonly text: string;
        /** The tree is on its way. */ readonly busy?: boolean | undefined;
        readonly onRetry?: (() => void) | undefined;
      }
    | undefined;
  /** The entry of the page on screen, when it is in this tree. */
  readonly current?: string | undefined;
  /** Its share of the height against the 100 of the main tree, until the person sizes it. */
  readonly weight: number;
  /** Closed until the person opens it. */
  readonly collapsed?: boolean | undefined;
  /** What it still has to say while it is closed. */
  readonly status?: ShellRowStatus | undefined;
  /** The commands of its header: the first two are buttons, the others are in its More menu. */
  readonly actions?: readonly ShellPaneAction[] | undefined;
  /** Whose the tree is, where it is another's than the sidebar's: that owner's mark in its header. */
  readonly mark?: TreeNode['mark'];
  /** The pane is one entry: its header opens it, and there is nothing under it to show. */
  readonly onPress?: ((event: ModifierEvent | undefined) => void) | undefined;
  /** A closed pane opens when the page on screen becomes one of its entries, and stays as the person leaves it. */
  readonly revealed?: boolean | undefined;
};

export type ShellPaneAction = {
  readonly id: string;
  readonly label: string;
  readonly icon: IconName;
  readonly disabledReason?: string | undefined;
  readonly busy?: boolean | undefined;
  /** The command was chosen: by the click, whose modifiers pick where a page opens, or from the menu. */
  readonly onSelect: (event?: ModifierEvent) => void;
};

/** The shell's picker can refresh its options when the trigger opens it. */
export type ShellScopePicker = ScopePickerModel & {
  /** The choice the page waits for: the face says it is connecting, and to what, and the current option can be chosen to take it back. */
  readonly pending?: { readonly id: string; readonly label: string } | undefined;
  readonly onOpen?: (() => void) | undefined;
  /** Follows the requests to open this picker that come from elsewhere in the window, and answers the function that stops it. */
  readonly asked?: ((show: () => void) => () => void) | undefined;
  /** The items of an option's own menu. Absent: an option has none. */
  readonly itemsOf?: ((id: string) => readonly MenuItem[]) | undefined;
};

/** A face as the shell draws it: the plugin's (`ShellScopeFace`) and, for the face the host made a control, its picker. A plugin never supplies one: the host copies the members it reads. */
export type ShellLaneFace = ShellScopeFace & { readonly picker?: ShellScopePicker | undefined };

/** One entry of the window's rail: a place the window can show. The shell knows it by its id, its name and its mark (an image, else a glyph), and nothing of what stands behind it. */
export type ShellRailEntry = {
  /** What the host is told when the entry is chosen. */
  readonly id: string;
  /** The entry's accessible name and its tooltip. */
  readonly label: string;
  /** The glyph that draws while the entry has no image, and when its image cannot be loaded. */
  readonly icon: IconName;
  /** The entry's own image, a path on the window's origin that the host serves (the plugin's icon). Absent: the entry draws `icon`. */
  readonly image?: string | undefined;
  /** The brand the entry is the product of: its mark is drawn in place of `icon` while there is no image, or it cannot be loaded. */
  readonly brand?: string | undefined;
  /** What has happened to the place, as a badge on its mark: it is never replaced by one (the plugin that did not load is still drawn as itself). Absent: nothing to say. */
  readonly status?: StatusRole | undefined;
  /** How many things behind the place need a person to act, as a number in the corner of its mark and in its name (a count and the words that say it). Absent: nothing to say. */
  readonly badge?: { readonly count: number; readonly label: string } | undefined;
  /** What is wrong with the place, in a sentence of its own (a plugin that did not load): the tip says it under the name, so the problem is found from the rail by hover, by focus and by a screen reader. */
  readonly problem?: string | undefined;
  /** The person took the entry off the rail: it is not drawn on the rail, and the rail's overflow menu lists it (where it can be chosen, and put back). It keeps its place in `entries`. Absent: it is on the rail. */
  readonly hidden?: boolean | undefined;
};

/**
 * The rail (ch16 R5, ch12 section 4): the 40 px column left of the sidebar, one entry for each place the window can show, in the order they are drawn. Choosing an entry
 * tells the host (`ShellProps.onSelectRail`); the host shows a page of it and registers the entry as `current`, and only then is it selected. The rail is one tab stop: the
 * arrows move the focus and select nothing. The order is the host's: the shell draws `entries` as they come, and says what the person does with them (`ShellProps.onMoveRail`, `onHideRail`): an entry
 * dragged before another, or moved with Alt and the arrows, and an entry taken off the rail or put back. The entries that do not fit the column, and those that were taken off it, are in one overflow menu.
 */
export type ShellRail = {
  /** Names the group of entries. */
  readonly label: string;
  /** Names the overflow menu that lists the entries that are not on the rail (the button that opens it, and its tip). Absent: "More". */
  readonly moreLabel?: string | undefined;
  readonly entries: readonly ShellRailEntry[];
  /** The entry of the page on screen, an `id` of `entries`: selected (`aria-current`), and where the tab stop starts. Absent: none is, and the first holds the tab stop. */
  readonly current?: string | undefined;
  /** The bottom group (CU7): places that are not plugins, pinned to the bottom of the column, apart from the entries. Absent or with no entries: none. */
  readonly footer?: ShellRailFooter | undefined;
};

/**
 * The rail's bottom group: a named group of its own and one more tab stop, with the keys of the rest. Its entries are chosen through `ShellProps.onSelectRailFooter`, which is told the entry's id among these and not among the plugins'. They have no overflow menu, no
 * menu of their own and no move: the host decides which are there and in what order, and the column always has room for them (the entries above give way).
 */
export type ShellRailFooter = {
  /** Names the group. */
  readonly label: string;
  readonly entries: readonly ShellRailEntry[];
  /** The entry whose page is on screen: `aria-current`. Absent: none. */
  readonly current?: string | undefined;
};

/**
 * The right region (LH4b): a quick view of one thing the page shows, in a fixed 360 px column at the right of the page island. It sits beside the page (the page narrows) and never over it. The owner draws what is in it (a kit
 * `InspectorPanel` fills the box it is given) and decides whether it is open: the shell draws the region while the registration has one and never closes it itself. It is the one member of a registration that is not plain data,
 * because the content is the owner's to draw and the owner is asked to close.
 *
 * What the region does, so that its content need not: it is the landmark (`complementary`, named by `label`); its own element takes the focus when it OPENS (its registration appears by an action in the page, with the focus in the page or nowhere), once, and not when the content changes (but for a content that removes the control that had the focus inside it, which the region's own element then takes), another tab is shown or the window widens; Escape pressed inside it asks the owner to
 * close it, unless a menu, a dialog or a control inside took the key; when it goes away with the focus inside it, the focus returns to the element that had it when the region opened, or to the page when that is gone; and it is removed with the
 * registration (the page or the tab changed). Not built: resize, saving of the open state, an overlay for a narrow window. The window must be 1,029 px wide for the page to keep 360 px beside the rail, the sidebar and this region (the mock's
 * least page width): in a narrower one the region is not drawn and the owner is asked to close it, when it is registered and when the window narrows.
 */
export type ShellInspector = {
  /** Names the landmark. */
  readonly label: string;
  /** What fills the region. A new element of the same kind replaces the old in place: the focus does not move. */
  readonly content: ReactNode;
  /** Escape was pressed inside the region, or the window is too narrow to draw it: the owner stops registering it. The shell does not close the region itself. */
  readonly onClose: () => void;
};

export type ShellRegistration = {
  /** The plugin the screen belongs to: its name names the frame's landmarks ("<name> workspace", "<name> scope"). */
  readonly plugin: { readonly name: string };
  /** The rail: the 40 px column of entries left of the sidebar. Absent, or with no entries: no rail, no track. */
  readonly rail?: ShellRail;
  /** Absent: no sidebar, no track. */
  readonly sidebar?: ShellSidebar;
  /** The page's scope faces in the window header. Absent or empty: no scope group or reserved space. A face with a picker is a control (HM1). */
  readonly scope?: readonly ShellLaneFace[];
  /**
   * Who scrolls the page (ch12 section 5; the mock's `AWS.page(id, render, { layout })`). `document` (the default): the shell's page scrolls, the
   * content flows at its natural height. `pane`: the page owns its scrolling (a collection view), so the shell scrolls nothing: the content fills
   * the island, its bottom inset is the page's own (a collection's footer is the last lane of the pane), and the page has no
   * tab stop of its own. `frame` is a pane whose root is a kit `ViewFrame`: the frame owns its inline inset, so the shell pads the page by none. `split` scrolls like a pane but draws its own islands over the window rather than over another
   * content fill. The page declares its layout; a page whose layout depends on its state re-registers.
   */
  readonly layout?: 'document' | 'pane' | 'frame' | 'split';
  /**
   * The frame of the page's plugin is on its way: its interface is loading and the window does not wait for it, or its sidebar comes with a rail that is `held`. The shell draws the regions a plugin's frame has, empty, at the rectangles the
   * frame will have (the rail's track and the sidebar with no tree). Scope only appears once contributed and never affects page height.
   */
  readonly pending?: true;
  /**
   * The window has not listed its rail: it waits until every plugin has settled once, so a plugin that registers late and sorts first moves no entry that is drawn
   * (a tab restored from a session is on screen long before the last plugin is). The rail's track is drawn empty at its rectangle; a page that will have a sidebar is `pending` as well.
   */
  readonly held?: true;
  /** The quick view at the right of the page: a fixed region beside it, with the page's own width taking the rest. Absent: no region, no track. */
  readonly inspector?: ShellInspector;
};
