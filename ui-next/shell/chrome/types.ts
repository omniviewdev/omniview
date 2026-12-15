import type { ColumnChooserColumn, DataTableLayout, IconName, KindTileTone, StatusRole } from '@omniviewdev/kit';
import type { ComponentType, ReactNode, RefObject } from 'react';

// What the window's bars ask of their host. The shell knows no plugin and no extension authority: it is given faces and callbacks, as it is given a panel, a palette and notices. The host's item controller (`plugins/host/placements`) makes these from what plugins
// offer and what the host itself says, and the code that draws them is a chunk of its own: the host reads it after the window's first paint and only for a bar that has something to arrange, and gives the shell the component it drew with (`ChromeSeat.Items`). The
// shell keeps the bar as it always was, and seats that component between the path and the host's own node.

/** The colour of an item's glyph and text: one of the kit's visual tones, or a status role. */
export type ChromeTone = KindTileTone | StatusRole;

/** What a bar draws of one item. Every member is optional here: which of them a bar draws is its own (the status bar: `text`, `icon`, `tone`, `tip` and `busy`). */
export type ChromeFace = {
  readonly text?: string | undefined;
  readonly icon?: IconName | undefined;
  readonly tone?: ChromeTone | undefined;
  readonly tip?: string | undefined;
  readonly busy?: boolean | undefined;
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

/** One bar: its items as an external store, and what the person can do with them. */
export type ChromeBar = {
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
};

/** What the shell gives the component that draws a bar's items. */
export type ChromeSeatProps = {
  readonly bar: ChromeBar;
  /** The bar's path, which gives way before an item does: its width is what the items may take beyond a floor. */
  readonly path: RefObject<HTMLElement | null>;
  /** The bar itself. The component makes it the trigger of the bar's own menu while it has something to arrange, and the list of Customize layout opens against it. */
  readonly footer: RefObject<HTMLElement | null>;
};

/** A bar's seat: the component the host loaded to draw its items, and the bar it draws. The shell seats it after the path and before the host's own node. */
export type ChromeSeat = {
  readonly bar: ChromeBar;
  readonly Items: ComponentType<ChromeSeatProps>;
};

/** What the host gives the shell for its bars, once it has them. A window that has none draws its bars as they were: no element, no width, no gap and no menu. */
export type ChromeBindings = {
  readonly statusBar: ChromeSeat;
};
