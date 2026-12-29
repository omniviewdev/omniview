import type { OrganizationState, SaidPage, SaidCard, CardChange, CardResult } from './types';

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
  readonly favourite: (plugin: string, key: string, on: boolean) => Promise<boolean>;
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
