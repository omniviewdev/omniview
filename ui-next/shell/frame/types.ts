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
  /** What it is of: the name of its app. */
  readonly app: string;
  /** The tile of a connection. */
  readonly identity?: IdentityRef | undefined;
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
  readonly folder?: { readonly name: string } | undefined;
  readonly places: readonly Place[];
};

export type ShellPlaces = {
  readonly units: readonly PlaceUnit[];
  /** The place on screen. Absent: a page of the window itself, or none. */
  readonly chosen?: Place | undefined;
};

export type PlacesSource = {
  /** The same object until something in it changes. */
  readonly getSnapshot: () => ShellPlaces;
  readonly subscribe: (listener: () => void) => () => void;
  /** The place of a tab, by the id of its area. */
  readonly of: (tab: TabId) => AreaKey;
  /** The place on screen, by its id: `HOME_AREA` where it is no place of `units`. */
  readonly here: () => AreaKey;
  /** Goes to a place: its tab that was used last, else what the place opens with. */
  readonly choose: (place: AreaKey) => void;
  readonly home: () => void;
  /** What can be done with a place, as it is when its menu opens. */
  readonly itemsOf: (place: AreaKey) => readonly MenuItem[];
};
