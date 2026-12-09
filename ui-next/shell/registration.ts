import type { DataColor, IconName, StatusRole } from '@omniviewdev/kit';
import type { ReactNode } from 'react';

// What the tab on screen tells the shell about its plugin's frame: the seed of the contribution contract (decision R11, plan 2.4). Plain data, but for the right region's content and `onClose`. The shell
// reads it and knows nothing of the plugin behind it; a plugin never reaches into the shell's DOM (ch16 S1). Every field is one line
// of the contribution table of ch16 S10; ui-next/shell/README.md lists the limits S10 sets, which review holds until a contribution
// API checks them at registration. What a tab is called and where it sits (the tab's title and glyph, the status bar's path) is not here: it is the tab model's (core/tabs), which
// asks the plugin through `Contributions.describe`.

/**
 * A count that is only about right: the number of entries the source estimates there are (the API's own count of a collection it did not read to the end). It is drawn with a tilde before its
 * digits ("~1,234") and named "about 1,234" (Q2a; the owner approved the tilde). `approximate` is always `true`: an exact count is a plain number, and there is no third thing to say.
 */
export type ShellApproximateCount = { readonly value: number; readonly approximate: true };

/** What the number in an entry's count slot is: the number of entries there are, or about how many. */
export type ShellCount = number | ShellApproximateCount;

/**
 * The state a row stands in, as a badge at the end of its row (KL5): the glyph the kit's `Status` draws for the role, and nothing beside it. What the glyph says is the label, which is the row's accessible text (it is read
 * after the row's name and its count) and the glyph's tooltip, so a state is never colour alone (design 13 SR1). The row of a tree is one line and its name is the room: the word is not drawn.
 */
export type ShellRowStatus = {
  /** The role of the kit's `Status` that draws the glyph. */
  readonly role: StatusRole;
  /** What the glyph stands for, in the plugin's own words ("Needs sign-in"). Never empty: a badge with no words is a glyph nobody can read. */
  readonly label: string;
};

/** A node of the sidebar's tree: an entry, or a group when it has children. */
export type ShellTreeNode = {
  readonly id: string;
  readonly label: string;
  readonly icon: IconName;
  /**
   * The key of the visual the window's store draws this entry as: a resource type's (`type:<provider>/<type>`, the default of every resource of it), a connection's or a folder's. The plugin gives the key and the store, fed by the backend, gives what it looks like, so a rule or a
   * pack that styles a type styles the entry in the sidebar too. `icon` is what draws until the store has a visual for it, and for an entry with no key. Absent: the entry draws `icon` as it is.
   */
  readonly visual?: string | undefined;
  /**
   * The 12 px count slot at the end of an entry's row (ch12 SB1: every collection row has one). Absent: the row has no count and no slot. A number is drawn in grouped digits ("1,234"), an approximate
   * count with a tilde before them ("~1,234") and is named "about 1,234". `null`: a count is expected, draw nothing yet (the count is on its way, the source cannot say one, the user may not
   * read it): the row has the slot and no number in it, and the slot is held at the width of a count, so that a number which arrives moves no label. A value that is not a count (negative, a fraction, `NaN`) draws an empty slot, as `null` does.
   */
  readonly count?: ShellCount | null | undefined;
  /** A badge at the end of the row, after the count: the state the entry is in (KL5; `ShellRowStatus`). At most one. Absent: none. */
  readonly status?: ShellRowStatus | undefined;
  /**
   * The colour of the row's glyph (KL5): a hue of the kit's data palette, which is what the kit's avatars and swatches are painted from, so a row can say what it is (one connection from another) by a colour that follows the theme.
   * The hue never carries a meaning alone: the label beside it does. Absent: the glyph takes the tree's accent, else the icon colour of the theme.
   */
  readonly tone?: DataColor | undefined;
  /**
   * A group that starts open (KL7): the tree opens it once, the first time it has the group on screen (when it mounts, when the group arrives with a later answer of the plugin, or when it comes into view inside a group that was closed), and from then on what the person did with it is theirs: a group
   * they closed is not opened again by a later answer, nor by the tree coming back (the window's memory of its trees). Initial state only; a leaf has no use for it. Absent: the group starts closed, unless it is one of `ShellSidebar.open` or holds the current entry.
   */
  readonly expanded?: boolean | undefined;
  readonly children?: readonly ShellTreeNode[];
};

/** The colours the design gives a plugin's glyphs: the brand roles of the token manifest (ch01 palette policy). */
export type ShellAccent = 'orange' | 'green' | 'blue' | 'purple' | 'pink' | 'red' | 'teal';

export type ShellSidebar = {
  /** Names the navigation landmark and its tree. */
  readonly label: string;
  /** The title of the sidebar's header. */
  readonly title: string;
  readonly nodes: readonly ShellTreeNode[];
  /** The host-owned group, excluded from the ordinary node hook's open groups. Its leaves also support middle-button activation. */
  readonly auxiliary?: { readonly group: string; readonly leaves: readonly string[] } | undefined;
  /** The groups open at first. Every ancestor of `current` is open as well. */
  readonly open?: readonly string[];
  /** The entry of the page on screen: selected, and where the tree's tab stop starts. Absent when the page on screen is not this sidebar's (the rail shows another plugin's sidebar): no entry is selected. */
  readonly current?: string | undefined;
  /** The colour of the tree's glyphs (the mock's tile colour, one per plugin). Absent: the icon colour of the theme. */
  readonly accent?: ShellAccent | undefined;
};

/**
 * One contributed value describing the scope the page is read in. The host can add a picker when it draws a face.
 *
 * `role: 'connection'` (C1g) says this face is the connection the page is read in, whatever its label: the host says a connection by this face's text (its NAME) wherever it says one, and never by the key a route carries.
 * It is optional and additive: a plugin written before it is read by the face's label, Connection.
 */
export type ShellScopeFace = {
  /** What the value is, for assistive technology: read before the value. */
  readonly label: string;
  readonly icon: IconName;
  /** The value, at most 24 characters (ch16 S10). */
  readonly text: string;
  /** `connection`: this face says the connection the page is read in. Absent: the face's label says what it is (a face labelled Connection is read as the connection). */
  readonly role?: 'connection' | undefined;
  /**
   * The scope dimension this face is the control of (SC1): the host writes the face's text from what is chosen and gives it a picker of the dimension's values. The plugin's own `text` is drawn only by a host that predates it. Absent: the face is
   * what the plugin says, as it was.
   */
  readonly dimension?: string | undefined;
  /** One line beside the face, at most 40 characters, in the plugin's words: what the choice does not do on this page ("Does not filter Nodes"). Absent: none. */
  readonly cue?: string | undefined;
};

/** What one option of a face's picker says of its state: the word, and the role of the kit's `Status` that draws its glyph (design 13 SR1: a state is never colour alone). */
export type ShellPickerState = {
  readonly role: StatusRole;
  readonly word: string;
};

/** One thing a face's picker offers. Its id is the host's own and is never drawn. */
export type ShellPickerOption = {
  readonly id: string;
  /** What a person reads: the name. */
  readonly label: string;
  /** The plugin's secondary text for it, one line under the label (a provider, a region): muted, clipped with its whole text on a tip, and matched by what a person types after the name does. A `reason` takes the line when there is one. Absent: none. */
  readonly detail?: string | undefined;
  readonly state: ShellPickerState;
  /** Why the last attempt to use it failed, in one line under the label. Absent: none failed, or none is known. */
  readonly reason?: string | undefined;
  /** An attempt to use it is running: the row says so, is not chosen again, and the picker stays open until the attempt ends. */
  readonly busy?: boolean | undefined;
};

/**
 * What makes a picker one of several choices (SC1): each option is a checkbox, a first row says every value, and a choice is applied as it is made, so the picker stays open until the person leaves it. With it `current` and `onChoose` are not
 * read. The shell knows nothing of what is chosen from: ids and a row's words.
 */
export type ShellPickerMany = {
  /** What the first row says: every value ("All zones"). It is the checked one while `chosen` is empty. */
  readonly all: string;
  /** The ids chosen now, in no order. Empty: every value. An id that no option has is a choice whose value is not known now; the host gives it an option with a `reason`. */
  readonly chosen: readonly string[];
  /** The whole choice after a press, never a difference. Empty: every value. */
  readonly onChange: (ids: readonly string[]) => void;
  /** `true`: what is typed and matches no option can be chosen as a value (the values could not be listed). Absent: only an option can be. */
  readonly accept?: boolean | undefined;
};

/**
 * What makes a face a control (HM1): a list the person picks from, with the words it needs. The shell draws the face as a button with a chevron, opens the list under it (type to filter, the arrows and Home and
 * End to move, Enter to choose, Escape to close) and tells the host what was chosen; the host decides what that does. The shell knows nothing of what the options are: a name, a state and an id.
 */
export type ShellScopePicker = {
  /** Names the list and its landmark ("Connections"). */
  readonly title: string;
  /** What the empty input says ("Search connections"). */
  readonly placeholder: string;
  /** What the list says when there is nothing to pick ("No connections"). */
  readonly empty: string;
  readonly icon: IconName;
  readonly options: readonly ShellPickerOption[];
  /** The option the face says now. Absent: none is known. The list opens on it. */
  readonly current: string | undefined;
  /** One line above the list about the list itself ("Only some zones loaded."). Absent: none. */
  readonly note?: string | undefined;
  /** Several can be chosen (SC1). Absent: one, by `current` and `onChoose`. */
  readonly many?: ShellPickerMany | undefined;
  /** The picker opened: the host may read again what it knows. */
  readonly onOpen?: (() => void) | undefined;
  /** An option was chosen. The picker stays open while the option is busy and closes when it is the current one. */
  readonly onChoose: (id: string) => void;
};

/** A face as the shell draws it: the plugin's (`ShellScopeFace`) and, for the face the host made a control, its picker. A plugin never supplies one: the host copies the members it reads. */
export type ShellLaneFace = ShellScopeFace & { readonly picker?: ShellScopePicker | undefined };

/** One entry of the window's rail: a place whose sidebar the window can show. The shell knows it by its id, its name and its mark (an image, else a glyph), and nothing of what stands behind it. */
export type ShellRailEntry = {
  /** What the host is told when the entry is chosen. */
  readonly id: string;
  /** The entry's accessible name and its tooltip. */
  readonly label: string;
  /** The glyph that draws while the entry has no image, and when its image cannot be loaded. */
  readonly icon: IconName;
  /** The entry's own image, a path on the window's origin that the host serves (the plugin's icon). Absent: the entry draws `icon`. */
  readonly image?: string | undefined;
  /** What has happened to the place, as a badge on its mark: it is never replaced by one (the plugin that did not load is still drawn as itself). Absent: nothing to say. */
  readonly status?: StatusRole | undefined;
  /** What is wrong with the place, in a sentence of its own (a plugin that did not load): the tip says it under the name, so the problem is found from the rail by hover, by focus and by a screen reader. */
  readonly problem?: string | undefined;
  /** The person took the entry off the rail: it is not drawn on the rail, and the rail's overflow menu lists it (where it can be chosen, and put back). It keeps its place in `entries`. Absent: it is on the rail. */
  readonly hidden?: boolean | undefined;
};

/**
 * The rail (ch16 R5, ch12 section 4): the 40 px column left of the sidebar, one entry for each place the window can show the sidebar of, in the order they are drawn. Choosing an entry
 * tells the host (`ShellProps.onSelectRail`); the host registers that entry as `current` and the sidebar it hands over with it, and only then is it selected. The rail is one tab stop: the
 * arrows move the focus and select nothing. The order is the host's: the shell draws `entries` as they come, and says what the person does with them (`ShellProps.onMoveRail`, `onHideRail`): an entry
 * dragged before another, or moved with Alt and the arrows, and an entry taken off the rail or put back. The entries that do not fit the column, and those that were taken off it, are in one overflow menu.
 */
export type ShellRail = {
  /** Names the group of entries. */
  readonly label: string;
  /** Names the overflow menu that lists the entries that are not on the rail (the button that opens it, and its tip). Absent: "More". */
  readonly moreLabel?: string | undefined;
  readonly entries: readonly ShellRailEntry[];
  /** The entry whose sidebar is shown, an `id` of `entries`: selected (`aria-current`), and where the tab stop starts. Absent: none is, and the first holds the tab stop. */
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
 * registration (the page or the tab changed). Not built: resize, saving of the open state, an overlay for a narrow window. The window must be 1,024 px wide for the page to keep 360 px beside the rail, the sidebar and this region (the mock's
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
   * The plugin's frame is on its way: its interface is loading and the window does not wait for it. The shell draws the regions a plugin's frame has, empty, at the rectangles the
   * frame will have (the rail's track and the sidebar with no tree). Scope only appears once contributed and never affects page height.
   */
  readonly pending?: true;
  /**
   * The window has not chosen what its rail lists and its sidebar shows: it waits until every plugin has settled once, so a plugin that registers late and sorts first moves no entry that is drawn
   * (a tab restored from a session is on screen long before the last plugin is). The rail's track and the sidebar are drawn empty at their rectangles, as for `pending`.
   */
  readonly held?: true;
  /** The quick view at the right of the page: a fixed region beside it, with the page's own width taking the rest. Absent: no region, no track. */
  readonly inspector?: ShellInspector;
};
