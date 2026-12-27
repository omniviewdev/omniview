import { createContext } from 'react';
import type { ResourceReference } from '../resource/v2/reference';
import type { Binding, HandleBinding, LentBinding, ObjectBinding, ResourcesBinding } from './binding';
import { failedState, notLentState, type DataState } from './state';

// A contributor's read of the plugin whose page it is on. The host says who reads and which page it is on (`LentReaderContext`, around a contributed view), and no entry that a plugin imports exports this module: what the plugin's code writes names a plugin, a type and a handle, and never a connection
// or an address.

/** The resource that the page of a contributed view shows, with the plugin and the connection that hold it. */
export interface LentPage {
  readonly plugin: string;
  readonly connection: string;
  readonly reference: ResourceReference;
}

/** Who reads: the contributor, and the page it is on where its view is on one of a resource. */
export interface LentReader {
  readonly contributor: string;
  readonly page?: LentPage | undefined;
}

/** Provided by the host around a contributed view, and by nothing else: with none, a binding that names `of` is not read. */
export const LentReaderContext = createContext<LentReader | undefined>(undefined);

/** What a lent binding comes to: the binding of the owner's data that the host is asked for, or why nothing is asked. */
export type LentSelection =
  | { readonly binding: Binding; readonly refused?: undefined }
  | { readonly refused: DataState; readonly binding?: undefined };

const members: Readonly<Record<LentBinding['source'], Readonly<Record<string, true>>>> = {
  object: { of: true, source: true, handle: true },
  resources: { of: true, source: true, type: true, scope: true, updates: true },
};

const refusal = (message: string): LentSelection => ({ refused: Object.freeze(failedState('UNSUPPORTED', undefined, message)) });

/** What the data of a binding (`dataOf`) that names `of` comes to for this reader. A member that a lent binding does not have is refused, and not left out: a connection that is named is never read as the page's. */
export function lentSelection(asked: object, reader: LentReader): LentSelection {
  const written = asked as Partial<Record<string, unknown>>;
  const { of, source } = written;
  if (typeof of !== 'string' || of === '' || (source !== 'object' && source !== 'resources')) {
    return refusal('A lent binding names the plugin whose page this is (of), and reads an object or resources.');
  }

  const other = Object.keys(written).find((name) => !Object.hasOwn(members[source], name));
  if (other !== undefined) {
    return refusal(`A lent ${source} binding has no member ${JSON.stringify(other)}.`);
  }

  const { page } = reader;
  if (page === undefined) {
    return refusal('No resource is shown here, so there is nothing of another plugin to read.');
  }

  // Said without a word about the other plugin: whether it exists or shares anything is not told.
  if (of !== page.plugin) {
    return { refused: notLentState };
  }

  if (source === 'resources') {
    const { type, scope, updates } = written as Extract<LentBinding, { source: 'resources' }>;
    return { binding: { source, plugin: of, connection: page.connection, type, ...(scope === undefined ? {} : { scope }), ...(updates === undefined ? {} : { updates }) } satisfies ResourcesBinding };
  }

  const { handle } = written as { readonly handle?: unknown };
  return handle === undefined
    ? { binding: { source, plugin: of, subject: { route: { connection: page.connection }, reference: page.reference } } satisfies ObjectBinding }
    : { binding: { source, plugin: of, handle: handle as string } satisfies HandleBinding };
}
