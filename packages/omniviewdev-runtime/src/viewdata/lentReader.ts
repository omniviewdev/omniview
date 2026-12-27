import { createContext } from 'react';
import type { ResourceReference } from '../resource/v2/reference';
import type { LentSelection } from './lent';

// Who reads what the page's plugin lends, and where the selection of it is kept. The entry of the window holds this much: what a lent binding comes to (`lent.ts`) is loaded with a contributor's code. No entry that a plugin imports exports this module.

/** The plugin and the connection of the page a contributed view is on, and the resource that the page shows where it shows one: a view in the sidebar stands on a connection alone. */
export interface LentPage {
  readonly plugin: string;
  readonly connection: string;
  readonly reference?: ResourceReference;
}

/** Who reads: the contributor, and the page it is on where its view is on one of a connection, as the text of a `LentPage`: it is read where `lent.ts` is. */
export interface LentReader {
  readonly contributor: string;
  readonly page?: string | undefined;
}

/** Provided by the host around a contributed view, and by nothing else: with none, a binding that names `of` is not read. */
export const LentReaderContext = createContext<LentReader | undefined>(undefined);

/** `lent.ts`, once it is loaded: it puts its selection here. */
export const lentLoaded: { select?: (asked: object, reader: LentReader) => LentSelection } = {};
