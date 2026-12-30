import type {
  ColumnChooserColumn,
  DataTableLayout,
  IconName,
  KindTileTone,
  PopoverWidth,
  StatusRole,
} from '@omniviewdev/kit';
import type { ComponentType, ReactNode, RefObject } from 'react';

// What the window's bars ask of their host. The shell knows no plugin and no extension authority: it is given faces and callbacks, as it is given a panel, a palette and notices. The host's item controller (`plugins/host/placements`) makes these from what plugins
// offer and what the host itself says, and the code that draws them is a chunk of its own, one for both bars: the host reads it after the window's first paint and only for a window whose bars have something to arrange, and gives the shell the component it drew with
// (`ChromeSeat.Items`) for each bar. The shell keeps each bar as it always was, and seats that component where the bar says: in the status bar between the path and the bell, in the top row between the scope and the window actions.

/** The colour of an item's glyph and text: one of the kit's visual tones, or a status role. */
export type ChromeTone = KindTileTone | StatusRole;

/** What a bar draws of one item. Every member is optional here: which of them a bar draws is its own (the status bar: `text`, `icon`, `tone`, `tip` and `busy`; the top row: `icon`, `tip`, `tone` and `count`). */
export type ChromeFace = {
  readonly text?: string | undefined;
  readonly icon?: IconName | undefined;
  readonly tone?: ChromeTone | undefined;
  readonly tip?: string | undefined;
  readonly busy?: boolean | undefined;
  /** How many, a whole number from 0 to 99: the top row draws it as a badge on the glyph, and none for 0. */
  readonly count?: number | undefined;
};

/** One item of a bar: what it is, what it shows, and what a press on it does. */
export type ChromeEntry = {
  /** The qualified id the person's arrangement is filed under. */
  readonly id: string;
  /** The item's name: its accessible name, and its name in a menu. */
  readonly label: string;
  /** What it shows; nothing for an item that failed, which draws its failure look. */
  readonly face: ChromeFace | undefined;
  readonly failed: boolean;
  /** Its command runs now: the bar draws its busy mark whatever the item shows, and a press does nothing until the run ends. */
  readonly busy?: boolean | undefined;
  /** `none`: the item is a mark. `popover`: it draws information in a popover. `press`: it acts, through `ChromeBar.activate`. */
  readonly press: 'none' | 'popover' | 'press';
  /** What a host item's popover draws; an item with none draws its tip. */
  readonly content?: ReactNode;
  /** How wide the popover is: narrow where an item says nothing. */
  readonly width?: PopoverWidth | undefined;
};

/** What the list of Customize layout shows, and whether a choice can be kept. */
export type ChromeChoices = {
  /** Every item the person can arrange, in the order the bar draws them when they arranged nothing: the offers there are now, the ones they hid included, and the host's own. */
  readonly items: readonly ColumnChooserColumn[];
  /** What they arranged, in the words of the chooser (`order` and `hidden`); absent when they arranged nothing. */
  readonly layout: DataTableLayout | undefined;
  /** Why no choice can be kept now; absent when one can. */
  readonly unwritable: string | undefined;
};

/** The list of Customize layout while it is open: the control that had the focus when it was asked for, which takes the focus back when the list closes. */
export type ChromeCustomizing = { readonly from: Element | null };

/** One bar: its items as an external store, and what the person can do with them. */
export type ChromeBar = {
  /** Calls `listener` when the items, one of them, or whether there is something to arrange may have changed. */
  readonly subscribe: (listener: () => void) => () => void;
  /** The ids of the items in the order they are drawn, without the ones the person hid: the same array until an item comes, goes or moves. */
  readonly ids: () => readonly string[];
  /** One item: the same object until that item changes, so an item that did not change is not drawn again. */
  readonly entry: (id: string) => ChromeEntry | undefined;
  /** Whether there is something for the person to arrange: an offer admitted at the bar's point, hidden or not, or an item of the host's own. A bar that has nothing has no menu of its own. */
  readonly arrangeable: () => boolean;
  /** A press on an item whose `press` is `press`. */
  readonly activate: (id: string) => void;
  /** The person hid an item from the bar. It does not turn the item off anywhere else. */
  readonly hide: (id: string) => void;
  /** The drawing of an item threw. */
  readonly failed: (id: string, error: unknown) => void;
  /** The list of Customize layout, as an external store, and where its choices are written. */
  readonly arrangement: {
    readonly subscribe: (listener: () => void) => () => void;
    readonly getSnapshot: () => ChromeChoices;
    readonly write: (next: DataTableLayout) => void;
  };
  /** Whether the list is open, as an external store: the bar's own menu opens it, and so does the palette's command, so both reach the one list. `getSnapshot` is `undefined` while it is closed. */
  readonly customize: {
    readonly subscribe: (listener: () => void) => () => void;
    readonly getSnapshot: () => ChromeCustomizing | undefined;
    /** Opens the list, from the control that has the focus now. Open already: nothing. */
    readonly open: () => void;
    readonly close: () => void;
  };
};

/** What the shell gives the component that draws a bar's items. */
export type ChromeSeatProps = {
  readonly bar: ChromeBar;
  /** The part of the bar that gives way before an item does, and the items take their width from: the status bar's path, down to a floor of its own, and the top row's drag lane, down to its 48 px. */
  readonly yields: RefObject<HTMLElement | null>;
  /** The bar itself: the status bar's footer, the top row's header. The component makes it the trigger of the bar's own menu while the bar has something to arrange, and the list of Customize layout opens against it. */
  readonly region: RefObject<HTMLElement | null>;
};

/** A bar's seat: the component the host loaded to draw its items, and the bar it draws. The shell seats it where the bar says: the status bar after the path and before the bell, the top row after the scope and before the window actions. */
export type ChromeSeat = {
  readonly bar: ChromeBar;
  readonly Items: ComponentType<ChromeSeatProps>;
};

/** What the host gives the shell for its bars, once it has them. A window that has none draws its bars as they were: no element, no width, no gap and no menu. */
export type ChromeBindings = { readonly statusBar: ChromeSeat; readonly topBar: ChromeSeat };
