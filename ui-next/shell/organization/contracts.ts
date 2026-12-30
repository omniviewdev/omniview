import type {
  OrganizationState,
  SaidPage,
  SaidCard,
  SaidFolderCard,
  CardChange,
  CardConflict,
  CardResult,
  CardStep,
  Environment,
  HomeLook,
} from './types';

export type OrganizationStore = Omit<OrganizationApi, 'follow'> & {
  readonly getSnapshot: () => OrganizationState;
  readonly subscribe: (listener: () => void) => () => void;
  /** Follows the host until the function it answers is called. */
  readonly attach: () => () => void;
  /** Asks again after the host could not say it. */
  readonly retry: () => void;
  /** The connection of a plugin that was opened last. */
  readonly last: (plugin: string) => string | undefined;
};

// The window's one copy of what the host says of the connections as a person organized them. It holds what it was told last, for Home, which then draws at once, and for what a plugin opened with no connection falls back to. It keeps nothing of its own.

/** What the store asks of the host. */
export type OrganizationApi = {
  /** Follows one page. `told` is called with each answer, and with nothing when the host cannot give one. Answers the end of it. */
  readonly follow: (page: number, told: (answer: SaidPage | undefined) => void) => () => void;
  /** The person opened the connection, or went to a tab of it. */
  readonly opened: (plugin: string, key: string) => Promise<unknown>;
  /** Takes a connection that is not listed off Home until it is listed again, or brings it back. */
  readonly putAway: (plugin: string, key: string, away: boolean) => Promise<unknown>;
  /** Keeps how the person wants Home to look, for all windows. */
  readonly setLook: (look: HomeLook) => Promise<unknown>;
  /** The person knows of what was lost, up to this one. */
  readonly confirm: (noted: number) => Promise<unknown>;
  /** Follows one card, as `follow` does a page. */
  readonly followCard: (
    plugin: string,
    key: string,
    told: (answer: SaidCard | undefined) => void,
  ) => () => void;
  /** The card as it is now. */
  readonly card: (plugin: string, key: string) => Promise<SaidCard>;
  /** The same for a folder of the host's. */
  readonly followFolder: (
    id: string,
    told: (answer: SaidFolderCard | undefined) => void,
  ) => () => void;
  readonly folder: (id: string) => Promise<SaidFolderCard>;
  /** A rejection that `isRefusal` knows wrote nothing. After any other nobody knows, and the same change is sent again. */
  readonly change: (change: CardChange) => Promise<CardResult>;
  /** Takes back the change that made a revision, under an operation of its own. */
  readonly undo: (operation: string, revision: number) => Promise<CardResult>;
};

export type Cards = {
  readonly getSnapshot: () => CardTarget | undefined;
  readonly subscribe: (listener: () => void) => () => void;
  /** Where the card of a connection of the plugin is edited: here, or in the app, which keeps it. Nothing until the host has said it. */
  readonly where: (plugin: string) => 'here' | 'app' | undefined;
  readonly edit: (plugin: string, key: string) => void;
  /** Closes the sheet of that serial, and no other: an answer that is late may come when another one is open. */
  readonly close: (serial: number) => void;
  readonly saved: (card: SavedCard) => void;
  readonly unsaved: (card: UnsavedCard) => void;
  /** Whether it was done. Why not is in a notice. */
  readonly favourites: (
    connections: ReadonlyArray<Pick<ConnectionNamed, 'plugin' | 'key'>>,
    on: boolean,
    left?: string,
  ) => Promise<boolean>;
};

/** The card that is open. */
export type CardTarget = {
  /** Two openings are two sheets. */
  readonly serial: number;
  readonly plugin: string;
  readonly key: string;
  /** What the person reads for the connection, and for its app. */
  readonly name: string;
  readonly app: string;
  /** The name it has by now: another window may rename it while the sheet is open. */
  readonly follow?:
    | { readonly subscribe: (listener: () => void) => () => void; readonly name: () => string }
    | undefined;
};

/** What was saved. */
export type SavedCard = {
  readonly plugin: string;
  readonly key: string;
  readonly name: string;
  readonly revision?: number | undefined;
  readonly final?: boolean | undefined;
};

/** What was not saved after its sheet was closed, and why. */
export type UnsavedCard = { readonly name: string; readonly reason: string };

/** A folder, and a connection, as the person reads them. */
export type FolderNamed = { readonly key: string; readonly name: string };
export type ConnectionNamed = {
  readonly plugin: string;
  readonly key: string;
  readonly name: string;
};

/** What the host made of a change. Only `saved` wrote something. `taken`: the folder that has the name already. After `unknown` nobody knows: `again` sends the very same change, which is made once. */
export type FolderAnswer =
  | { readonly kind: 'saved' }
  | { readonly kind: 'taken'; readonly folder: string }
  | { readonly kind: 'conflicts'; readonly conflicts: readonly CardConflict[] }
  | { readonly kind: 'refused'; readonly reason: string }
  | { readonly kind: 'unknown'; readonly again: () => Promise<FolderAnswer> };

export type Folders = {
  readonly follow: OrganizationStore['followFolder'];
  readonly card: OrganizationStore['folder'];
  readonly add: (
    folder: FolderNamed,
    connections: readonly ConnectionNamed[],
  ) => Promise<FolderAnswer>;
  /** Makes a folder with these connections in it. `from`: they are taken out of that one. */
  readonly create: (
    name: string,
    connections: readonly ConnectionNamed[],
    from?: FolderNamed,
  ) => Promise<FolderAnswer>;
  /** Takes connections out of one folder and puts them into another, in one change. */
  readonly transfer: (
    from: FolderNamed,
    to: FolderNamed,
    connections: readonly ConnectionNamed[],
  ) => Promise<FolderAnswer>;
  /** Changes what is said of a folder. */
  readonly save: (folder: FolderNamed, steps: readonly CardStep[]) => Promise<FolderAnswer>;
  /** Puts a connection into a folder and out of `from`, beside another one of it or at its end, in one change. Whether it was done: why not is in a notice. */
  readonly put: (
    connection: ConnectionNamed,
    to: FolderNamed,
    how: {
      readonly from?: FolderNamed | undefined;
      readonly beside?:
        | {
            readonly connection: Pick<ConnectionNamed, 'plugin' | 'key'>;
            readonly side: 'before' | 'after';
          }
        | undefined;
    },
  ) => Promise<boolean>;
  /** Whether it was done. Why not is in a notice. */
  readonly remove: (
    folder: FolderNamed,
    connections: readonly ConnectionNamed[],
  ) => Promise<boolean>;
  /** Deletes a folder. `count` is how many connections are in it, and `inside` how many folders. */
  readonly drop: (
    folder: FolderNamed & { readonly count: number; readonly inside: number },
  ) => Promise<boolean>;
  /** Puts it before or after the folder beside it, as they stand once every move that was asked for before is made. */
  readonly move: (folder: FolderNamed, by: -1 | 1) => Promise<boolean>;
  /** Takes back the change of a revision, which was made to `of`. */
  readonly undo: (revision: number, of: string | undefined) => Promise<void>;
  /** Tells what was not saved after its sheet was closed. */
  readonly unsaved: (name: string, reason: string) => void;
  /** Tells that a folder was not deleted, because the host could not say whether that could be undone. */
  readonly undeleted: (name: string) => void;
  /** Tells that the code of the sheets did not come. */
  readonly unloaded: () => void;
};

/** The environment of a connection, as the person marked it: read while somebody follows it. `of` answers the same object while it says the same. */
export type EnvironmentSource = {
  readonly of: (plugin: string, key: string) => Environment | undefined;
  readonly follow: (plugin: string, key: string, listener: () => void) => () => void;
};
