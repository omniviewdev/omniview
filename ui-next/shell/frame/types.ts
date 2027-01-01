import type { Environment } from '../organization/types';
import type { IconName, IdentityRef, MenuItem, StatusRole } from '@omniviewdev/kit';
import type { AreaKey, TabId } from '../core/tabs';

// What the host says of the places of the window: the connections a person works in, in the order that Home has them. The shell draws them and knows nothing of what a connection is.

/** What a place says of itself: its connection does not answer, reaches another system than before, waits for a login; a tab of it has unsaved changes; a terminal of it runs. */
export type PlaceMark = {
  readonly kind: 'failed' | 'moved' | 'signIn' | 'unsaved' | 'shell';
  readonly word: string;
};

/** One place: a connection, or the pages of an app that are read in none of its connections. */
export type Place = {
  /** The area of its tabs (`AreaKey`): what a press says. */
  readonly id: AreaKey;
  readonly name: string;
  /** All of the name, where `name` says less: the tip says it. */
  readonly full?: string | undefined;
  /** What it is of: the name of its app. */
  readonly app: string;
  /** The word of its environment, as the person marked it. */
  readonly word?: string | undefined;
  /** Whether that environment is production, of the place on screen. */
  readonly environment?: Environment | undefined;
  /** The tile of a connection. */
  readonly identity?: IdentityRef | undefined;
  /** Of a list over several connections: how many it has, and the tiles of the first two, each with what is to be said of it. */
  readonly several?:
    | {
        readonly count: number;
        readonly tiles: ReadonlyArray<{
          readonly identity: IdentityRef;
          readonly mark?: { readonly role: StatusRole; readonly word: string } | undefined;
        }>;
        /** The end of the name that says how many more there are, which is never cut. The rest is short already. */
        readonly rest?: string | undefined;
        /** The environment that must not be missed, and how many of them are said to have it: production, else one whose word may not hold. */
        readonly marked?: { readonly environment: Environment; readonly count: number } | undefined;
      }
    | undefined;
  /** The mark of an app, where the place is not a connection. */
  readonly icon?: IconName | undefined;
  readonly image?: string | undefined;
  readonly brand?: string | undefined;
  /** The person keeps it in the row: it gives way last. */
  readonly kept: boolean;
  /** How its connection stands, in a word. Absent: it is none, or nothing lists it now. */
  readonly state?: { readonly role: StatusRole; readonly word: string } | undefined;
  /** The worst of what it says. */
  readonly mark?: PlaceMark | undefined;
};

/** What stands in the row as one: a folder with its places, or a place in no folder. */
export type PlaceUnit = {
  readonly id: string;
  /** Absent: a place in no folder, the only one of `places`. */
  readonly folder?:
    | {
        readonly name: string;
        /** Its key on Home, whoever keeps it. */
        readonly id?: string | undefined;
        /** The folder is the person's own: a place can be put into it. */
        readonly key?: string | undefined;
      }
    | undefined;
  readonly places: readonly Place[];
};

/** Where a place is dropped: a folder, and the place in it that it is put beside. Without one it goes to the end. */
export type PlaceDrop = {
  readonly folder: string;
  readonly beside?: { readonly place: AreaKey; readonly side: 'before' | 'after' } | undefined;
};

/** A connection that the switcher can go to. */
export type SwitcherRow = {
  readonly id: AreaKey;
  /** Its app's own id for it. */
  readonly key: string;
  readonly name: string;
  readonly identity: IdentityRef;
  readonly app: string;
  readonly folder?: string | undefined;
  /** The word of its environment. */
  readonly word?: string | undefined;
  /** What its app says beside its name: an account, a region. */
  readonly detail?: string | undefined;
  readonly state: { readonly role: StatusRole; readonly word: string };
  /** It has a tab, which is where a press goes. */
  readonly open: boolean;
};

export type SwitcherSection = {
  readonly id: string;
  readonly label: string;
  readonly rows: readonly SwitcherRow[];
};

/** A connection that can be ticked. */
export type TickRow = {
  readonly id: string;
  readonly name: string;
  /** The name as the row draws it, where it is long: what tells it from the others stays. */
  readonly short?: string | undefined;
  readonly identity: IdentityRef;
  readonly environment?: Environment | undefined;
  readonly detail?: string | undefined;
  readonly state: { readonly role: StatusRole; readonly word: string };
  /** The button would start it. */
  readonly down: boolean;
};

export type TickSection = {
  readonly id: string;
  readonly label: string;
  readonly rows: readonly TickRow[];
  /** It can be ticked whole. */
  readonly whole: boolean;
};

/** The list in which the connections of one list are ticked, in the words of the host. */
export type TickList = {
  readonly title: string;
  readonly find: string;
  readonly empty: string;
  readonly sections: readonly TickSection[];
  /** Those that are ticked when it opens. */
  readonly ticked: readonly string[];
  readonly most: number;
  /** Why no more can be ticked. */
  readonly full: string;
  readonly button: (chosen: ReadonlyArray<Pick<TickRow, 'name' | 'down'>>) => {
    readonly label: string;
    readonly off?: string | undefined;
  };
  readonly apply: (ids: readonly string[]) => void;
};

/** The way from a page to a list over several connections. */
export type SeveralWay = {
  /** The words of the way. Absent: the page on screen has none. */
  readonly label: () => string | undefined;
  readonly shortcut?: (() => string | undefined) | undefined;
  readonly list: () => TickList | undefined;
  /** Opens the list, as its key and the search do. */
  readonly open: () => void;
  /** Follows the requests to open the list that come from elsewhere in the window (a key, the search). */
  readonly asked: (show: () => void) => () => void;
};

export type ShellPlaces = {
  readonly units: readonly PlaceUnit[];
  /** The place on screen. Absent: a page of the window itself, or none. */
  readonly chosen?: Place | undefined;
  /** The connection that the last choice waits for, by its name: it is being started, and the person is still where they chose it. */
  readonly starting?: string | undefined;
};

export type PlacesSource = {
  /** The same object until something in it changes. */
  readonly getSnapshot: () => ShellPlaces;
  readonly subscribe: (listener: () => void) => () => void;
  /** The place of a tab, by the id of its area. */
  readonly of: (tab: TabId) => AreaKey;
  /** The place on screen, by its id: `HOME_AREA` where it is no place of `units`. */
  readonly here: () => AreaKey;
  /** Goes to a place: its tab that was used last, else what the place opens with. `apart`: the latter, in a tab of its own. */
  readonly choose: (place: AreaKey, apart?: boolean) => void;
  /** Puts a place into a folder, and out of the one that it stands in. Absent: the order is not to be changed here. */
  readonly move?: ((place: AreaKey, to: PlaceDrop) => void) | undefined;
  /** Every connection there is to go to, the nearest first. */
  readonly switcher: () => readonly SwitcherSection[];
  /** Absent: the window has no lists over several connections. */
  readonly several?: SeveralWay | undefined;
  /** What can be done with a folder of the row. */
  readonly folderItems?: ((folder: string) => readonly MenuItem[]) | undefined;
  readonly home: () => void;
  /** What can be done with a place, as it is when its menu opens. */
  readonly itemsOf: (place: AreaKey) => readonly MenuItem[];
};
